// Copyright (c) 2026 Circle Internet Services, Inc.
//
// Permission is hereby granted, free of charge, to any person obtaining a copy
// of this software and associated documentation files (the "Software"), to deal
// in the Software without restriction, including without limitation the rights
// to use, copy, modify, merge, publish, distribute, sublicense, and/or sell
// copies of the Software, and to permit persons to whom the Software is
// furnished to do so, subject to the following conditions:
//
// The above copyright notice and this permission notice shall be included in
// all copies or substantial portions of the Software.
//
// THE SOFTWARE IS PROVIDED "AS IS", WITHOUT WARRANTY OF ANY KIND, EXPRESS OR
// IMPLIED, INCLUDING BUT NOT LIMITED TO THE WARRANTIES OF MERCHANTABILITY,
// FITNESS FOR A PARTICULAR PURPOSE AND NONINFRINGEMENT. IN NO EVENT SHALL THE
// AUTHORS OR COPYRIGHT HOLDERS BE LIABLE FOR ANY CLAIM, DAMAGES OR OTHER
// LIABILITY, WHETHER IN AN ACTION OF CONTRACT, TORT OR OTHERWISE, ARISING FROM,
// OUT OF OR IN CONNECTION WITH THE SOFTWARE OR THE USE OR OTHER DEALINGS IN THE
// SOFTWARE.
//
// SPDX-License-Identifier: MIT

package cmdutil

import (
	"context"
	"net/url"
	"slices"
	"strings"

	"github.com/google/uuid"

	"github.com/CircleCI-Public/circleci-cli/internal/apiclient"
)

// upgradeFixes are the job error types a plan upgrade fixes. plans-service
// writes them when it stops a job before it starts; the message says "Please
// upgrade" but carries no link.
var upgradeFixes = map[string]bool{
	"free-plan-no-credits-available": true,
	"resource-class-not-in-plan":     true,
}

// AddUpgradeLinks sets URL on each error that a plan upgrade fixes, to the plan
// page of the org that owns projectID: the page the web app's "View upgrade
// options" button opens, tagged with utm_ parameters so a visit that started in
// the CLI can be told apart. Each of jobErrs is one job's errors, all from jobs
// in that project, so blocked jobs that fan out share one lookup.
//
// It is a stopgap until plans-service puts the link in the message itself: an
// error whose message already holds a link is left alone, so the CLI stops
// adding its own once the message carries one.
//
// The project lookup is one extra request, made only when an error qualifies.
// A failed lookup leaves the errors without links; it never fails the command.
func AddUpgradeLinks(ctx context.Context, client *apiclient.Client, projectID uuid.UUID, jobErrs ...[]apiclient.JobError) {
	var fix []*apiclient.JobError
	for _, errs := range jobErrs {
		for i := range errs {
			if e := &errs[i]; upgradeFixes[e.Type] && e.URL == "" && !hasLink(e.Message) {
				fix = append(fix, e)
			}
		}
	}
	if len(fix) == 0 || projectID == uuid.Nil {
		return
	}

	appURL, err := AppURL(ctx)
	if err != nil {
		return
	}
	project, err := client.GetProjectInfo(ctx, projectID.String())
	if err != nil {
		return
	}
	page, err := PlanURL(appURL, project.Slug)
	if err != nil {
		return
	}

	medium := "terminal"
	if name, _ := ctx.Value(agentNameKey{}).(string); name != "" {
		medium = "agent"
	}
	for _, e := range fix {
		// Written in the conventional order rather than url.Values' sorted one,
		// so the source reads first.
		e.URL = page + "?utm_source=circleci-cli&utm_medium=" + medium +
			"&utm_campaign=plan-blocked-job&utm_content=" + url.QueryEscape(e.Type)
	}
	// Counts how often the link is shown, by the reasons it was shown for: a
	// report with both kinds of block records both.
	SetTelemetryProp(ctx, "upgrade_link", upgradeReasons(fix))
}

// upgradeReasons is the distinct error types in fix, sorted and comma-joined.
func upgradeReasons(fix []*apiclient.JobError) string {
	var types []string
	for _, e := range fix {
		if !slices.Contains(types, e.Type) {
			types = append(types, e.Type)
		}
	}
	slices.Sort(types)
	return strings.Join(types, ",")
}

func hasLink(message string) bool {
	return strings.Contains(message, "http://") || strings.Contains(message, "https://")
}

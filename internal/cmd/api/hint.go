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

package api

import (
	"fmt"
	"strings"

	clierrors "github.com/CircleCI-Public/circleci-cli/clikit/errors"
)

// dedicatedCommands maps the endpoint templates callers most often reach for
// through "circleci api" to the command that already covers them. Keys are
// what endpointTemplate returns. Only read endpoints belong here: the hint is
// printed for GET requests only.
var dedicatedCommands = map[string]string{
	"me":                         "circleci auth me",
	"v1.1/me":                    "circleci auth me",
	"v2/me":                      "circleci auth me",
	"v3/me":                      "circleci auth me",
	"v2/me/collaborations":       "circleci org list",
	"v1.1/me/collaborations":     "circleci org list",
	"me/collaborations":          "circleci org list",
	"projects":                   "circleci project list",
	"v1.1/projects":              "circleci project list",
	"v2/workflow/{id}":           "circleci workflow get <workflow-id>",
	"v2/workflow/{id}/job":       "circleci workflow get <workflow-id>",
	"v2/pipeline/{id}":           "circleci run get <run-id>",
	"v2/pipeline/{id}/workflow":  "circleci workflow list <run-id>",
	"v2/project/{slug}/pipeline": "circleci run list",
	"v2/context":                 "circleci context list",
	"v3/runs":                    "circleci run list",
	"v3/runs/{id}":               "circleci run get <run-id>",
}

// dedicatedCommandHint returns a one-line hint naming the command that covers
// the endpoint, or "" when none is known.
func dedicatedCommandHint(endpoint string) string {
	cmd, ok := dedicatedCommands[endpoint]
	if !ok {
		return ""
	}
	return fmt.Sprintf("this endpoint has a dedicated command: %s (see %s --help)",
		cmd, strings.Join(strings.Fields(cmd)[:2], " "))
}

// checkPathSegments rejects a path with an empty segment or a literal "null"
// or "undefined" one. These come from an ID that was missing when the caller
// built the path, and the API answers them with an opaque error. The query
// string is ignored, and so are leading and trailing slashes.
func checkPathSegments(p string) error {
	p, _, _ = strings.Cut(p, "?")
	segments := strings.Split(strings.Trim(p, "/"), "/")
	for i, s := range segments {
		var what string
		switch s {
		case "":
			what = "is empty"
		case "null", "undefined":
			what = fmt.Sprintf("is the literal %q", s)
		default:
			continue
		}
		return clierrors.New("api.empty_path_segment", "Path has a missing ID",
			fmt.Sprintf("Segment %d of the path %q %s, so an ID was missing when the path was built.", i+1, p, what)).
			WithSuggestions(
				"Check the command or script that builds the path and make sure the ID is set.",
				"Run `circleci api --help` for the path format.",
			).
			WithExitCode(clierrors.ExitBadArguments)
	}
	return nil
}

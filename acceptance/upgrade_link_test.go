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

package acceptance_test

import (
	"encoding/json"
	"net/url"
	"strings"
	"testing"
	"time"

	"gotest.tools/v3/assert"
	"gotest.tools/v3/assert/cmp"
	"gotest.tools/v3/golden"

	"github.com/CircleCI-Public/circleci-cli/internal/testing/binary"
	testenv "github.com/CircleCI-Public/circleci-cli/internal/testing/env"
	"github.com/CircleCI-Public/circleci-cli/internal/testing/fakes"
)

const (
	creditsBlockedMessage = "This job has been blocked because no credits are available on your plan. Please upgrade to continue building."
	classBlockedMessage   = "This job has been blocked because resource-class:arm.xlarge is not available on your plan. Please upgrade to continue building."
)

// blockedJob registers a job that plans-service stopped before it started,
// and the project it belongs to unless project is empty.
func blockedJob(t *testing.T, project string, errs ...fakes.JobError) (*fakes.CircleCI, *testenv.TestEnv) {
	t.Helper()
	fake := fakes.NewCircleCI(t)
	fake.AddJobV3(fakes.JobV3{
		ID:         testJobID,
		Name:       "run-unit-tests",
		Type:       "build",
		Phase:      "ended",
		Outcome:    "failed",
		StartedAt:  "2026-05-19T20:29:13.938Z",
		EndedAt:    "2026-05-19T20:29:13.938Z",
		ProjectID:  testProjectID,
		PipelineID: "682142f3-f35d-4c94-adf7-d855321716e4",
		WorkflowID: "c266c3a7-0dad-459a-aa7b-dd13e005b9a0",
		Errors:     errs,
	})
	if project != "" {
		fake.AddProjectInfo(testProjectID, fakes.ProjectInfo{ID: testProjectID, Slug: project})
	}
	env := testenv.New(t)
	env.Token = testToken
	env.CircleCIURL = fake.URL()
	return fake, env
}

// jobErrorURLs runs "job get --json" and returns each error's url field.
func jobErrorURLs(t *testing.T, env *testenv.TestEnv) []string {
	t.Helper()
	result := binary.RunCLI(t, binary.RunOpts{
		Binary: binaryPath, Args: []string{"job", "get", testJobID, "--json"},
		Env: env.Environ(), WorkDir: t.TempDir(),
	})
	assert.Assert(t, cmp.Equal(result.ExitCode, 0), "stderr: %s", result.Stderr)
	var out struct {
		Errors []struct {
			URL string `json:"url"`
		} `json:"errors"`
	}
	assert.NilError(t, json.Unmarshal([]byte(result.Stdout), &out))
	urls := make([]string, len(out.Errors))
	for i, e := range out.Errors {
		urls[i] = e.URL
	}
	return urls
}

func projectLookups(fake *fakes.CircleCI) int {
	n := 0
	for _, req := range fake.AllRequests() {
		if req.URL.Path == "/api/v2/project/"+testProjectID {
			n++
		}
	}
	return n
}

// TestJobGet_UpgradeLink links a job blocked by the plan to the org's plan
// page, tagged so a visit from the CLI can be counted, until plans-service
// puts a link in the message itself.
func TestJobGet_UpgradeLink(t *testing.T) {
	t.Run("credit block", func(t *testing.T) {
		_, env := blockedJob(t, "gh/acme/app",
			fakes.JobError{Type: "free-plan-no-credits-available", Message: creditsBlockedMessage})

		urls := jobErrorURLs(t, env)
		assert.Assert(t, cmp.Len(urls, 1))
		u, err := url.Parse(urls[0])
		assert.NilError(t, err)
		assert.Check(t, cmp.Equal(u.Path, "/settings/plan/github/acme/overview"))
		assert.Check(t, cmp.DeepEqual(u.Query(), url.Values{
			"utm_source":   {"circleci-cli"},
			"utm_medium":   {"terminal"},
			"utm_campaign": {"plan-blocked-job"},
			"utm_content":  {"free-plan-no-credits-available"},
		}))
	})

	t.Run("resource class not in plan", func(t *testing.T) {
		_, env := blockedJob(t, "gh/acme/app",
			fakes.JobError{Type: "resource-class-not-in-plan", Message: classBlockedMessage})

		urls := jobErrorURLs(t, env)
		assert.Assert(t, cmp.Len(urls, 1))
		assert.Check(t, cmp.Contains(urls[0], "/settings/plan/github/acme/overview?"))
		assert.Check(t, cmp.Contains(urls[0], "utm_content=resource-class-not-in-plan"))
	})

	t.Run("an agent's call is tagged as one", func(t *testing.T) {
		_, env := blockedJob(t, "gh/acme/app",
			fakes.JobError{Type: "free-plan-no-credits-available", Message: creditsBlockedMessage})
		env.Extra["AI_AGENT"] = "acceptance-test-agent"

		urls := jobErrorURLs(t, env)
		assert.Assert(t, cmp.Len(urls, 1))
		assert.Check(t, cmp.Contains(urls[0], "utm_medium=agent"))
	})

	t.Run("no link once the message has one", func(t *testing.T) {
		fake, env := blockedJob(t, "gh/acme/app", fakes.JobError{
			Type:    "free-plan-no-credits-available",
			Message: creditsBlockedMessage + " Upgrade at https://app.circleci.com/settings/plan/github/acme/overview",
		})

		assert.Check(t, cmp.DeepEqual(jobErrorURLs(t, env), []string{""}))
		assert.Check(t, cmp.Equal(projectLookups(fake), 0), "no project lookup when no error needs a link")
	})

	t.Run("no link for an error an upgrade does not fix", func(t *testing.T) {
		fake, env := blockedJob(t, "gh/acme/app",
			fakes.JobError{Type: "execution-authorization-failed", Message: "Not authorized."})

		assert.Check(t, cmp.DeepEqual(jobErrorURLs(t, env), []string{""}))
		assert.Check(t, cmp.Equal(projectLookups(fake), 0))
	})

	t.Run("a failed project lookup still shows the reason", func(t *testing.T) {
		_, env := blockedJob(t, "", // project unknown: the lookup 404s
			fakes.JobError{Type: "free-plan-no-credits-available", Message: creditsBlockedMessage})

		assert.Check(t, cmp.DeepEqual(jobErrorURLs(t, env), []string{""}))
	})

	t.Run("human output", func(t *testing.T) {
		fake, env := blockedJob(t, "gh/acme/app",
			fakes.JobError{Type: "free-plan-no-credits-available", Message: creditsBlockedMessage})

		result := binary.RunCLI(t, binary.RunOpts{
			Binary: binaryPath, Args: []string{"job", "get", testJobID},
			Env: env.Environ(), WorkDir: t.TempDir(),
		})
		assert.Assert(t, cmp.Equal(result.ExitCode, 0), "stderr: %s", result.Stderr)
		assert.Check(t, golden.String(normalizeAppHost(result.Stdout, fake.URL()), t.Name()+".txt"))
	})

	t.Run("telemetry counts the link", func(t *testing.T) {
		_, env := blockedJob(t, "gh/acme/app",
			fakes.JobError{Type: "free-plan-no-credits-available", Message: creditsBlockedMessage})
		segment := fakeSegmentEnv(t, env)

		jobErrorURLs(t, env)
		props := awaitCommandProps(t, segment)
		assert.Check(t, cmp.Equal(props["upgrade_link"], "free-plan-no-credits-available"))
	})
}

// TestRunGet_FailedContext_UpgradeLink links every blocked job in a failure
// report to the plan page with one project lookup between them, and records
// each reason the link was shown for.
func TestRunGet_FailedContext_UpgradeLink(t *testing.T) {
	fake := fakes.NewCircleCI(t)
	fake.AddRunV3(fcRunID, runTestProjectID, fakeRunV3(fcRunID, runTestProjectID, "ended", "failed", "main", "abc1234def5678"))
	fake.AddRunWorkflowsV3(fcRunID, fakeWorkflowV3(fcWfID, "build", fcRunID, runTestProjectID, "ended", "failed"))
	fake.AddWorkflowJobsV3(fcWfID,
		failedJobListing(fcJob1ID, "test-linux", fcWfID, runTestProjectID),
		failedJobListing(fcJob2ID, "test-arm", fcWfID, runTestProjectID),
	)
	fake.AddProjectInfo(runTestProjectID, fakes.ProjectInfo{ID: runTestProjectID, Slug: "gh/acme/app"})

	now := time.Date(2020, 1, 1, 12, 0, 0, 0, time.UTC).Format(v3TimeFormat)
	fake.AddJobV3(fakes.JobV3{
		ID: fcJob1ID, Name: "test-linux", Type: "build", Phase: "ended", Outcome: "failed",
		StartedAt: now, EndedAt: now, WorkflowID: fcWfID, ProjectID: runTestProjectID,
		Errors: []fakes.JobError{{Type: "free-plan-no-credits-available", Message: creditsBlockedMessage}},
	})
	fake.AddJobV3(fakes.JobV3{
		ID: fcJob2ID, Name: "test-arm", Type: "build", Phase: "ended", Outcome: "failed",
		StartedAt: now, EndedAt: now, WorkflowID: fcWfID, ProjectID: runTestProjectID,
		Errors: []fakes.JobError{{Type: "resource-class-not-in-plan", Message: classBlockedMessage}},
	})

	env := testenv.New(t)
	env.Token = testToken
	env.CircleCIURL = fake.URL()

	segment := fakeSegmentEnv(t, env)

	result := binary.RunCLI(t, binary.RunOpts{
		Binary: binaryPath, Args: []string{"run", "get", fcRunID, "--failure-report"},
		Env: env.Environ(), WorkDir: t.TempDir(),
	})

	assert.Check(t, cmp.Equal(result.ExitCode, 0))
	assert.Check(t, golden.String(normalizeAppHost(result.Stdout, fake.URL()), t.Name()+".txt"))
	assert.Check(t, cmp.Equal(result.Stderr, ""))

	lookups := 0
	for _, req := range fake.AllRequests() {
		if strings.HasPrefix(req.URL.Path, "/api/v2/project/") {
			lookups++
		}
	}
	assert.Check(t, cmp.Equal(lookups, 1), "one project lookup for both blocked jobs")

	props := awaitCommandProps(t, segment)
	assert.Check(t, cmp.Equal(props["upgrade_link"], "free-plan-no-credits-available,resource-class-not-in-plan"),
		"telemetry records both reasons the link was shown for")
}

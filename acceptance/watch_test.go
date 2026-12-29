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
	"bytes"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"regexp"
	"runtime"
	"strings"
	"testing"
	"time"

	"gotest.tools/v3/assert"
	"gotest.tools/v3/assert/cmp"
	"gotest.tools/v3/golden"
	"gotest.tools/v3/skip"

	"github.com/CircleCI-Public/circleci-cli/internal/testing/binary"
	testenv "github.com/CircleCI-Public/circleci-cli/internal/testing/env"
	"github.com/CircleCI-Public/circleci-cli/internal/testing/fakes"
)

const watchSlug = "gh/testorg/testrepo"
const watchProjectID = "a0000000-0000-4000-8000-00000000fff0"

// setupWatchFake builds a fake with one run whose single workflow has the
// given status. It registers the run in both V2 (for number lookup and
// workflow fetching) and V3 (for run detail), plus project info for
// search-based lookups.
func setupWatchFake(t *testing.T, runID, wfID, wfStatus string) (*fakes.CircleCI, *testenv.TestEnv) {
	t.Helper()
	v2Run := fakeRun(runID, 75, "created", watchSlug, "main")
	v2Run.Revision = "abc1234def5678abcdef"

	// Map V2 workflow status to V3 outcome for the run.
	v3Outcome := wfStatus
	if v3Outcome == "success" {
		v3Outcome = "succeeded"
	}
	v3Run := fakeRunV3(runID, watchProjectID, "ended", v3Outcome, "main", "abc1234def5678abcdef")

	fake := fakes.NewCircleCI(t)
	addProjectBySlug(fake, watchSlug, watchProjectID)
	fake.AddRunV3(runID, watchProjectID, v3Run)
	fake.AddRun(runID, v2Run)
	fake.AddProjectRuns(watchSlug, v2Run)
	v3WfOutcome := wfStatus
	if v3WfOutcome == "success" {
		v3WfOutcome = "succeeded"
	}
	fake.AddRunWorkflowsV3(runID, fakeWorkflowV3(wfID, "build", runID, watchProjectID, "ended", v3WfOutcome))
	fake.AddWorkflowJobsV3(wfID,
		fakeJobV3("d0000000-0000-4000-8000-00000000f001", "lint", wfID, watchProjectID),
		fakeJobV3("d0000000-0000-4000-8000-00000000f002", "test", wfID, watchProjectID),
	)

	env := testenv.New(t)
	env.Token = testToken
	env.CircleCIURL = fake.URL()
	return fake, env
}

// watchElapsedPattern matches the elapsed time run watch prints, "[1m2s]" on a
// progress line and "(0s)" on the summary line.
var watchElapsedPattern = regexp.MustCompile(`([\[(])(\d+h)?(\d+m)?\d+s([\])])`)

// normalizeWatchElapsed replaces the elapsed times in run watch output with a
// placeholder, so a slow test machine does not change the golden.
func normalizeWatchElapsed(s string) string {
	return watchElapsedPattern.ReplaceAllString(s, "${1}<elapsed>${4}")
}

// --- watch by number ---

func TestRunWatch_ByNumber(t *testing.T) {
	_, env := setupWatchFake(t, "f0000000-0000-4000-8000-000000000001", "b0000000-0000-4000-8000-0000000f0001", "success")

	result := binary.RunCLI(t, binary.RunOpts{
		Binary:  binaryPath,
		Args:    []string{"run", "watch", "75", "--project", watchSlug},
		Env:     env.Environ(),
		WorkDir: t.TempDir(),
	})

	assert.Equal(t, result.ExitCode, 0, "stderr: %s", result.Stderr)
	assert.Check(t, cmp.Contains(result.Stderr, "f0000000-0000-4000-8000-000000000001"), "stderr: %s", result.Stderr)
	assert.Check(t, cmp.Contains(result.Stderr, "succeeded"), "stderr: %s", result.Stderr)
}

// --- watch by UUID (no --project or --branch needed) ---

func TestRunWatch_ByUUID(t *testing.T) {
	runID := "0b0e6eca-4e9a-43d7-b74e-a7ed4b7d11cd"
	_, env := setupWatchFake(t, runID, "b0000000-0000-4000-8000-0000000f0a01", "success")

	segment := fakeSegmentEnv(t, env)

	result := binary.RunCLI(t, binary.RunOpts{
		Binary:  binaryPath,
		Args:    []string{"run", "watch", runID},
		Env:     env.Environ(),
		WorkDir: t.TempDir(),
	})

	assert.Equal(t, result.ExitCode, 0, "stderr: %s", result.Stderr)
	assert.Check(t, cmp.Contains(result.Stderr, runID), "stderr: %s", result.Stderr)
	assert.Check(t, cmp.Contains(result.Stderr, "succeeded"), "stderr: %s", result.Stderr)

	t.Run("records telemetry", func(t *testing.T) {
		props := awaitCommandProps(t, segment)
		assert.Check(t, cmp.Equal(props["run_id_hash"], sha256Hex(runID)))
		assert.Check(t, cmp.Equal(props["project_id_hash"], sha256Hex(watchProjectID)))
		assert.Check(t, cmp.Equal(props["branch_hash"], sha256Hex(watchProjectID+":main")))
		assert.Check(t, cmp.Equal(props["commit_sha_hash"], sha256Hex("abc1234def5678abcdef")))
		assert.Check(t, cmp.Equal(props["run_status"], "succeeded"))
		assert.Check(t, cmp.Equal(props["run_final_status"], "succeeded"))
	})
}

// --- watch latest (no number arg) ---

func TestRunWatch_Latest(t *testing.T) {
	runID := "f0000000-0000-4000-8000-000000000002"
	wfID := "b0000000-0000-4000-8000-0000000f0002"

	fake := fakes.NewCircleCI(t)
	addProjectBySlug(fake, watchSlug, watchProjectID)
	fake.AddRunV3(runID, watchProjectID, fakeRunV3(runID, watchProjectID, "ended", "succeeded", "main", "abc1234def5678"))
	fake.AddRunWorkflowsV3(runID, fakeWorkflowV3(wfID, "build", runID, watchProjectID, "ended", "succeeded"))
	fake.AddWorkflowJobsV3(wfID, fakeJobV3("d0000000-0000-4000-8000-00000000f001", "test", wfID, watchProjectID))

	env := testenv.New(t)
	env.Token = testToken
	env.CircleCIURL = fake.URL()

	result := binary.RunCLI(t, binary.RunOpts{
		Binary:  binaryPath,
		Args:    []string{"run", "watch", "--project", watchSlug, "--branch", "main"},
		Env:     env.Environ(),
		WorkDir: t.TempDir(),
	})

	assert.Equal(t, result.ExitCode, 0, "stderr: %s", result.Stderr)
	assert.Check(t, cmp.Contains(result.Stderr, "succeeded"), "stderr: %s", result.Stderr)
}

// --- failed run → exit 1 ---

func TestRunWatch_Failed(t *testing.T) {
	_, env := setupWatchFake(t, "f0000000-0000-4000-8000-000000000003", "b0000000-0000-4000-8000-0000000f0003", "failed")

	segment := fakeSegmentEnv(t, env)

	result := binary.RunCLI(t, binary.RunOpts{
		Binary:  binaryPath,
		Args:    []string{"run", "watch", "75", "--project", watchSlug},
		Env:     env.Environ(),
		WorkDir: t.TempDir(),
	})

	assert.Equal(t, result.ExitCode, 1, "stderr: %s", result.Stderr)
	assert.Check(t, cmp.Contains(result.Stderr, "failed"), "stderr: %s", result.Stderr)

	t.Run("records telemetry", func(t *testing.T) {
		props := awaitCommandProps(t, segment)
		assert.Check(t, cmp.Equal(props["run_status"], "failed"))
		assert.Check(t, cmp.Equal(props["run_final_status"], "failed"))
	})
}

// --- failed workflow past the first page of the run's workflows → exit 1 ---

func TestRunWatch_FailedOnSecondPage(t *testing.T) {
	runID := "f0000000-0000-4000-8000-00000000fa21"

	fake := fakes.NewCircleCI(t)
	addProjectBySlug(fake, watchSlug, watchProjectID)
	fake.AddRunV3(runID, watchProjectID,
		fakeRunV3(runID, watchProjectID, "ended", "failed", "main", "abc1234def5678"))
	var workflows []fakes.WorkflowV3
	for i := 1; i <= 21; i++ {
		outcome := "succeeded"
		if i == 21 {
			outcome = "failed"
		}
		workflows = append(workflows, fakeWorkflowV3(
			fmt.Sprintf("b0000000-0000-4000-8000-0000000fa2%02d", i),
			fmt.Sprintf("build-%d", i), runID, watchProjectID, "ended", outcome))
	}
	fake.AddRunWorkflowsV3(runID, workflows...)

	env := testenv.New(t)
	env.Token = testToken
	env.CircleCIURL = fake.URL()

	result := binary.RunCLI(t, binary.RunOpts{
		Binary:  binaryPath,
		Args:    []string{"run", "watch", runID},
		Env:     env.Environ(),
		WorkDir: t.TempDir(),
	})

	assert.Check(t, cmp.Equal(result.ExitCode, 1), "stderr: %s", result.Stderr)
	assert.Check(t, cmp.Contains(result.Stderr, "failed"), "stderr: %s", result.Stderr)
}

// --- failed pipeline with a failed job → suggests viewing logs ---

func TestRunWatch_Failed_SuggestsJobLogs(t *testing.T) {
	runID := "f0000000-0000-4000-8000-00000000fa11"
	wfID := "b0000000-0000-4000-8000-0000000fa011"

	failedJob := fakeJobV3("d0000000-0000-4000-8000-00000000f001", "integration-test", wfID, watchProjectID)
	failedJob.Phase = "ended"
	failedJob.Outcome = "failed"

	fake := fakes.NewCircleCI(t)
	addProjectBySlug(fake, watchSlug, watchProjectID)
	fake.AddRunV3(runID, watchProjectID, fakeRunV3(runID, watchProjectID, "ended", "failed", "main", "abc1234def5678"))
	fake.AddRun(runID, fakeRun(runID, 75, "created", watchSlug, "main"))
	fake.AddProjectRuns(watchSlug, fakeRun(runID, 75, "created", watchSlug, "main"))
	fake.AddRunWorkflowsV3(runID, fakeWorkflowV3(wfID, "build", runID, watchProjectID, "ended", "failed"))
	fake.AddWorkflowJobsV3(wfID,
		failedJob,
		fakeJobV3("d0000000-0000-4000-8000-00000000f002", "lint", wfID, watchProjectID),
	)

	env := testenv.New(t)
	env.Token = testToken
	env.CircleCIURL = fake.URL()

	result := binary.RunCLI(t, binary.RunOpts{
		Binary:  binaryPath,
		Args:    []string{"run", "watch", "75", "--project", watchSlug},
		Env:     env.Environ(),
		WorkDir: t.TempDir(),
	})

	assert.Equal(t, result.ExitCode, 1, "stderr: %s", result.Stderr)
	assert.Check(t, cmp.Contains(result.Stderr,
		"circleci run get "+runID+" --failure-report"), "stderr: %s", result.Stderr)
	// The suggestions carry the failed job's and workflow's real UUIDs, not
	// placeholders, so they can be pasted straight into a shell.
	assert.Check(t, cmp.Contains(result.Stderr,
		"circleci job output list d0000000-0000-4000-8000-00000000f001"), "stderr: %s", result.Stderr)
	assert.Check(t, cmp.Contains(result.Stderr,
		"circleci workflow rerun "+wfID+" --from-failed"), "stderr: %s", result.Stderr)
	assert.Check(t, !strings.Contains(result.Stderr, "<job-id>"), "stderr: %s", result.Stderr)
	assert.Check(t, !strings.Contains(result.Stderr, "<workflow-id>"), "stderr: %s", result.Stderr)
	assert.Check(t, cmp.Equal(result.Stdout, ""))
	assert.Check(t, golden.String(normalizeWatchElapsed(result.Stderr), t.Name()+".stderr.txt"))
}

// --- cancelled run → exit 6 ---

func TestRunWatch_WithWarnings(t *testing.T) {
	runID := "f0000000-0000-4000-8000-00000000aaaa"
	wfID := "b0000000-0000-4000-8000-0000000fa0aa"

	v3Run := fakeRunV3(runID, watchProjectID, "ended", "succeeded", "main", "abc1234def5678abcdef")
	v3Run.Warnings = []fakes.RunWarning{
		{
			Type:        "config_deprecated_syntax",
			Message:     "Pipeline uses deprecated syntax",
			Description: "Update your config to avoid upcoming failures",
			URL:         "https://circleci.com/docs/deprecations",
		},
	}

	fake := fakes.NewCircleCI(t)
	addProjectBySlug(fake, watchSlug, watchProjectID)
	fake.AddRunV3(runID, watchProjectID, v3Run)
	fake.AddRun(runID, fakeRun(runID, 75, "created", watchSlug, "main"))
	fake.AddProjectRuns(watchSlug, fakeRun(runID, 75, "created", watchSlug, "main"))
	fake.AddRunWorkflowsV3(runID, fakeWorkflowV3(wfID, "build", runID, watchProjectID, "ended", "succeeded"))
	fake.AddWorkflowJobsV3(wfID,
		fakeJobV3("d0000000-0000-4000-8000-00000000f001", "lint", wfID, watchProjectID),
	)

	env := testenv.New(t)
	env.Token = testToken
	env.CircleCIURL = fake.URL()

	result := binary.RunCLI(t, binary.RunOpts{
		Binary:  binaryPath,
		Args:    []string{"run", "watch", "75", "--project", watchSlug},
		Env:     env.Environ(),
		WorkDir: t.TempDir(),
	})

	assert.Equal(t, result.ExitCode, 0)
	assert.Check(t, cmp.Contains(result.Stderr, "\u26a0"), "stderr should contain warning symbol: %s", result.Stderr)
	assert.Check(t, cmp.Contains(result.Stderr, "Pipeline uses deprecated syntax"), "stderr: %s", result.Stderr)
	assert.Check(t, cmp.Contains(result.Stderr, "Update your config to avoid upcoming failures"), "stderr: %s", result.Stderr)
	assert.Check(t, cmp.Contains(result.Stderr, "\u2192 https://circleci.com/docs/deprecations"), "stderr: %s", result.Stderr)
}

func TestRunWatch_Cancelled(t *testing.T) {
	_, env := setupWatchFake(t, "f0000000-0000-4000-8000-000000000004", "b0000000-0000-4000-8000-0000000f0004", "canceled")

	segment := fakeSegmentEnv(t, env)

	result := binary.RunCLI(t, binary.RunOpts{
		Binary:  binaryPath,
		Args:    []string{"run", "watch", "75", "--project", watchSlug},
		Env:     env.Environ(),
		WorkDir: t.TempDir(),
	})

	assert.Equal(t, result.ExitCode, 6, "stderr: %s", result.Stderr)
	assert.Check(t, cmp.Contains(result.Stderr, "cancelled"), "stderr: %s", result.Stderr)

	t.Run("records telemetry", func(t *testing.T) {
		props := awaitCommandProps(t, segment)
		assert.Check(t, cmp.Equal(props["run_status"], "canceled"))
		assert.Check(t, cmp.Equal(props["run_final_status"], "canceled"))
	})
}

// --- --sha: run already present ---

func TestRunWatch_SHA(t *testing.T) {
	_, env := setupWatchFake(t, "f0000000-0000-4000-8000-000000000005", "b0000000-0000-4000-8000-0000000f0005", "success")

	segment := fakeSegmentEnv(t, env)

	result := binary.RunCLI(t, binary.RunOpts{
		Binary: binaryPath,
		Args: []string{"run", "watch", "--sha", "abc1234",
			"--project", watchSlug, "--branch", "main"},
		Env:     env.Environ(),
		WorkDir: t.TempDir(),
	})

	assert.Equal(t, result.ExitCode, 0, "stderr: %s", result.Stderr)
	assert.Check(t, cmp.Contains(result.Stderr, "succeeded"), "stderr: %s", result.Stderr)

	t.Run("records telemetry", func(t *testing.T) {
		props := awaitCommandProps(t, segment)
		assert.Check(t, cmp.Equal(props["run_id_hash"], sha256Hex("f0000000-0000-4000-8000-000000000005")))
		assert.Check(t, cmp.Equal(props["commit_sha_hash"], sha256Hex("abc1234def5678abcdef")))
		assert.Check(t, cmp.Equal(props["run_final_status"], "succeeded"))
	})
}

// --- --sha: not found within wait window → exit 5 ---

func TestRunWatch_SHA_NotFound(t *testing.T) {
	fake := fakes.NewCircleCI(t)
	addProjectBySlug(fake, watchSlug, watchProjectID)

	env := testenv.New(t)
	env.Token = testToken
	env.CircleCIURL = fake.URL()
	env.Extra["CIRCLE_SHA_WAIT_MS"] = "50"

	segment := fakeSegmentEnv(t, env)

	result := binary.RunCLI(t, binary.RunOpts{
		Binary: binaryPath,
		Args: []string{"run", "watch", "--sha", "deadbeef",
			"--project", watchSlug, "--branch", "main"},
		Env:     env.Environ(),
		WorkDir: t.TempDir(),
	})

	assert.Equal(t, result.ExitCode, 5, "stderr: %s", result.Stderr) // ExitNotFound
	assert.Check(t, cmp.Contains(result.Stderr, "No run found"), "stderr: %s", result.Stderr)

	t.Run("records telemetry", func(t *testing.T) {
		props := awaitCommandProps(t, segment)
		for _, key := range []string{"run_id_hash", "run_status", "run_final_status"} {
			_, ok := props[key]
			assert.Check(t, !ok, "%s must be absent: %v", key, props)
		}
	})
}

// --- --failfast: exit immediately when a job fails, without waiting for the rest of the run ---

func TestRunWatch_FailFast(t *testing.T) {
	runID := "f0000000-0000-4000-8000-00000000fa22"
	wfID := "b0000000-0000-4000-8000-0000000fa022"

	failedJob := fakeJobV3("d0000000-0000-4000-8000-00000000f001", "integration-test", wfID, watchProjectID)
	failedJob.Phase = "ended"
	failedJob.Outcome = "failed"

	fake := fakes.NewCircleCI(t)
	addProjectBySlug(fake, watchSlug, watchProjectID)
	fake.AddRunV3(runID, watchProjectID, fakeRunV3(runID, watchProjectID, "started", "", "main", "abc1234def5678"))
	fake.AddRun(runID, fakeRun(runID, 79, "created", watchSlug, "main"))
	fake.AddProjectRuns(watchSlug, fakeRun(runID, 79, "created", watchSlug, "main"))
	fake.AddRunWorkflowsV3(runID, fakeWorkflowV3(wfID, "build", runID, watchProjectID, "started", ""))
	fake.AddWorkflowJobsV3(wfID,
		failedJob,
		fakeJobV3("d0000000-0000-4000-8000-00000000f002", "lint", wfID, watchProjectID),
	)

	env := testenv.New(t)
	env.Token = testToken
	env.CircleCIURL = fake.URL()

	segment := fakeSegmentEnv(t, env)

	result := binary.RunCLI(t, binary.RunOpts{
		Binary:  binaryPath,
		Args:    []string{"run", "watch", "79", "--project", watchSlug, "--failfast"},
		Env:     env.Environ(),
		WorkDir: t.TempDir(),
	})

	assert.Equal(t, result.ExitCode, 1, "stderr: %s", result.Stderr)
	assert.Check(t, cmp.Contains(result.Stderr, "failing job"), "stderr: %s", result.Stderr)
	assert.Check(t, cmp.Contains(result.Stderr, "integration-test"), "stderr: %s", result.Stderr)
	assert.Check(t, cmp.Contains(result.Stderr,
		"circleci run get "+runID+" --failure-report"), "stderr: %s", result.Stderr)
	assert.Check(t, cmp.Contains(result.Stderr,
		"circleci job output list d0000000-0000-4000-8000-00000000f001"), "stderr: %s", result.Stderr)
	// The workflow may still be running, and --failfast is for stopping to fix,
	// so there is no rerun suggestion.
	assert.Check(t, !strings.Contains(result.Stderr, "workflow rerun"), "stderr: %s", result.Stderr)
	assert.Check(t, cmp.Equal(result.Stdout, ""))
	assert.Check(t, golden.String(normalizeWatchElapsed(result.Stderr), t.Name()+".stderr.txt"))

	t.Run("records telemetry", func(t *testing.T) {
		props := awaitCommandProps(t, segment)
		assert.Check(t, cmp.Equal(props["run_status"], "in_progress"))
		assert.Check(t, cmp.Equal(props["run_final_status"], "failed"))
	})
}

// --- dynamic config: the setup workflow succeeds, the continued config is rejected ---

// TestRunWatch_ContinuationRejected covers the run the API reports as succeeded —
// its only workflow, the setup one, succeeded and no job failed — while carrying
// a config error for the continued config it would not compile. Watch used to
// report the setup workflow's success as the run's and exit 0, never mentioning
// the error.
func TestRunWatch_ContinuationRejected(t *testing.T) {
	runID := "f0000000-0000-4000-8000-00000000dc01"
	wfID := "b0000000-0000-4000-8000-0000000dc001"

	run := fakeRunV3(runID, watchProjectID, "ended", "succeeded", "main", "abc1234def5678")
	run.Errors = []fakes.RunError{{
		Type:    "config",
		Message: "Error calling workflow: 'deploy'\nCannot find a definition for job named release",
	}}

	fake := fakes.NewCircleCI(t)
	addProjectBySlug(fake, watchSlug, watchProjectID)
	fake.AddRunV3(runID, watchProjectID, run)
	fake.AddRunWorkflowsV3(runID, fakeWorkflowV3(wfID, "setup", runID, watchProjectID, "ended", "succeeded"))
	fake.AddWorkflowJobsV3(wfID, fakeJobV3("d0000000-0000-4000-8000-00000000f001", "setup-job", wfID, watchProjectID))

	env := testenv.New(t)
	env.Token = testToken
	env.CircleCIURL = fake.URL()

	result := binary.RunCLI(t, binary.RunOpts{
		Binary:  binaryPath,
		Args:    []string{"run", "watch", runID},
		Env:     env.Environ(),
		WorkDir: t.TempDir(),
	})

	assert.Equal(t, result.ExitCode, 7, "stderr: %s", result.Stderr) // ExitValidationFail
	assert.Check(t, cmp.Contains(result.Stderr, "failed"), "stderr: %s", result.Stderr)
	assert.Check(t, cmp.Contains(result.Stderr,
		"config error: Error calling workflow: 'deploy'"), "stderr: %s", result.Stderr)
	assert.Check(t, cmp.Contains(result.Stderr,
		"Cannot find a definition for job named release"), "stderr: %s", result.Stderr)
	assert.Check(t, cmp.Contains(result.Stderr,
		"For dynamic config, validate the config the setup job generates"), "stderr: %s", result.Stderr)
}

// TestRunWatch_KeepsWatchingWhileTheRunIsGoing covers the gap a dynamic-config
// run sits in: its setup workflow has ended and the continued workflow does not
// exist yet. The run is not over, so the watch waits for it — here until the
// timeout, since the fake's run never leaves that state — rather than reporting
// the setup workflow's success as the run's.
func TestRunWatch_KeepsWatchingWhileTheRunIsGoing(t *testing.T) {
	runID := "f0000000-0000-4000-8000-00000000dc02"
	wfID := "b0000000-0000-4000-8000-0000000dc002"

	fake := fakes.NewCircleCI(t)
	addProjectBySlug(fake, watchSlug, watchProjectID)
	fake.AddRunV3(runID, watchProjectID, fakeRunV3(runID, watchProjectID, "started", "", "main", "abc1234def5678"))
	fake.AddRunWorkflowsV3(runID, fakeWorkflowV3(wfID, "setup", runID, watchProjectID, "ended", "succeeded"))
	fake.AddWorkflowJobsV3(wfID, fakeJobV3("d0000000-0000-4000-8000-00000000f001", "setup-job", wfID, watchProjectID))

	env := testenv.New(t)
	env.Token = testToken
	env.CircleCIURL = fake.URL()

	result := binary.RunCLI(t, binary.RunOpts{
		Binary:  binaryPath,
		Args:    []string{"run", "watch", runID, "--timeout", "1s"},
		Env:     env.Environ(),
		WorkDir: t.TempDir(),
	})

	assert.Equal(t, result.ExitCode, 8, "stderr: %s", result.Stderr) // ExitTimeout
	assert.Check(t, cmp.Contains(result.Stderr,
		"All workflows have ended; waiting for the run itself to finish."), "stderr: %s", result.Stderr)
	assert.Check(t, !strings.Contains(result.Stderr, "succeeded ("), "stderr: %s", result.Stderr)
}

// --- watch timeout while run still running → exit 8 ---

func TestRunWatch_Timeout(t *testing.T) {
	runID := "f0000000-0000-4000-8000-000000000006"
	wfID := "b0000000-0000-4000-8000-0000000f0006"

	fake := fakes.NewCircleCI(t)
	addProjectBySlug(fake, watchSlug, watchProjectID)
	fake.AddRunV3(runID, watchProjectID, fakeRunV3(runID, watchProjectID, "started", "", "main", "abc1234def5678"))
	fake.AddRun(runID, fakeRun(runID, 77, "created", watchSlug, "main"))
	fake.AddProjectRuns(watchSlug, fakeRun(runID, 77, "created", watchSlug, "main"))
	fake.AddRunWorkflowsV3(runID, fakeWorkflowV3(wfID, "build", runID, watchProjectID, "started", ""))
	fake.AddWorkflowJobsV3(wfID, fakeJobV3("d0000000-0000-4000-8000-00000000f001", "test", wfID, watchProjectID))

	env := testenv.New(t)
	env.Token = testToken
	env.CircleCIURL = fake.URL()

	segment := fakeSegmentEnv(t, env)

	result := binary.RunCLI(t, binary.RunOpts{
		Binary:  binaryPath,
		Args:    []string{"run", "watch", "77", "--project", watchSlug, "--timeout", "1s"},
		Env:     env.Environ(),
		WorkDir: t.TempDir(),
	})

	assert.Equal(t, result.ExitCode, 8, "stderr: %s", result.Stderr) // ExitTimeout

	t.Run("records telemetry", func(t *testing.T) {
		props := awaitCommandProps(t, segment)
		assert.Check(t, cmp.Equal(props["run_status"], "in_progress"))
		for _, key := range []string{"run_final_status"} {
			_, ok := props[key]
			assert.Check(t, !ok, "%s must be absent: %v", key, props)
		}
	})
}

// --- Ctrl-C during polling exits within a poll interval (regression: was stuck for 5–30s) ---

func TestRunWatch_InterruptDuringPolling(t *testing.T) {
	skip.If(t, runtime.GOOS == "windows", "os.Interrupt is not supported on Windows")

	runID := "f0000000-0000-4000-8000-00000000ff33"
	wfID := "b0000000-0000-4000-8000-0000000ff033"

	fake := fakes.NewCircleCI(t)
	addProjectBySlug(fake, watchSlug, watchProjectID)
	fake.AddRunV3(runID, watchProjectID, fakeRunV3(runID, watchProjectID, "started", "", "main", "abc1234def5678"))
	fake.AddRun(runID, fakeRun(runID, 78, "created", watchSlug, "main"))
	fake.AddProjectRuns(watchSlug, fakeRun(runID, 78, "created", watchSlug, "main"))
	fake.AddRunWorkflowsV3(runID, fakeWorkflowV3(wfID, "build", runID, watchProjectID, "started", ""))
	fake.AddWorkflowJobsV3(wfID, fakeJobV3("d0000000-0000-4000-8000-00000000f001", "test", wfID, watchProjectID))

	env := testenv.New(t)
	env.Token = testToken
	env.CircleCIURL = fake.URL()

	// Start the CLI directly (not via RunCLI) so we can deliver SIGINT.
	args := []string{
		"--insecure-storage", "--theme=dark",
		"run", "watch", "78", "--project", watchSlug,
	}
	var stdout, stderr bytes.Buffer
	cmd := exec.Command(binaryPath, args...)
	cmd.Dir = t.TempDir()
	cmd.Env = env.Environ()
	cmd.Stdout = io.MultiWriter(os.Stdout, &stdout)
	cmd.Stderr = io.MultiWriter(os.Stderr, &stderr)

	assert.NilError(t, cmd.Start())

	// Let the watch loop enter its first sleep.
	time.Sleep(1 * time.Second)
	assert.NilError(t, cmd.Process.Signal(os.Interrupt))

	done := make(chan error, 1)
	go func() { done <- cmd.Wait() }()

	// With ctx-aware sleep, the process should exit within a fraction of a
	// second. Allow a generous 3s budget — but well below the 5s minimum
	// poll interval that would prove the bug is back.
	select {
	case err := <-done:
		var exitCode int
		var exitErr *exec.ExitError
		switch {
		case err == nil:
			exitCode = 0
		case errors.As(err, &exitErr):
			exitCode = exitErr.ExitCode()
		default:
			t.Fatalf("unexpected wait error: %v", err)
		}
		assert.Equal(t, exitCode, 6, "expected ExitCancelled (6); stderr: %s", stderr.String())
	case <-time.After(3 * time.Second):
		_ = cmd.Process.Kill()
		<-done
		t.Fatalf("watch did not exit within 3s of SIGINT — stuck in time.Sleep?")
	}
}

// --- no token → exit 3 ---

func TestRunWatch_NoToken(t *testing.T) {
	env := testenv.New(t)

	result := binary.RunCLI(t, binary.RunOpts{
		Binary:  binaryPath,
		Args:    []string{"run", "watch", "75", "--project", watchSlug},
		Env:     env.Environ(),
		WorkDir: t.TempDir(),
	})

	assert.Equal(t, result.ExitCode, 3, "stderr: %s", result.Stderr)
}

// --- emoji shortcodes must never leak into watch's raw output ---

// statusEmojiShortcodes are the emoji shortcodes apiclient.PhaseOutcomeStatus
// embeds in its status strings (e.g. ":white_check_mark: succeeded"). Those
// only render as emoji when passed through glamour markdown; watch prints its
// status lines raw, so it uses the emoji-free PhaseOutcomeSymbol/PhaseOutcomeText
// pair instead — none of these shortcodes may appear literally in watch output.
var statusEmojiShortcodes = []string{
	":white_check_mark:", ":x:", ":white_circle:", ":lock:", ":no_entry_sign:",
	":warning:", ":hourglass:", ":hourglass_flowing_sand:", ":red_circle:",
	":large_blue_circle:",
}

func assertNoEmojiShortcodes(t *testing.T, output string) {
	t.Helper()
	for _, sc := range statusEmojiShortcodes {
		assert.Check(t, !strings.Contains(output, sc),
			"emoji shortcode %q leaked into raw watch output:\n%s", sc, output)
	}
}

// TestRunWatch_NoEmojiShortcodes guards the non-TTY per-change status line,
// which used to print ":white_check_mark: succeeded" literally. It must now show
// the plain status word.
func TestRunWatch_NoEmojiShortcodes(t *testing.T) {
	_, env := setupWatchFake(t, "f0000000-0000-4000-8000-0000000000e1", "b0000000-0000-4000-8000-0000000000e1", "success")

	result := binary.RunCLI(t, binary.RunOpts{
		Binary:  binaryPath,
		Args:    []string{"run", "watch", "75", "--project", watchSlug},
		Env:     env.Environ(),
		WorkDir: t.TempDir(),
	})

	assert.Equal(t, result.ExitCode, 0, "stderr: %s", result.Stderr)
	assertNoEmojiShortcodes(t, result.Stderr)
	// The non-TTY progress line reports the plain status word, e.g. "build=succeeded".
	assert.Check(t, cmp.Contains(result.Stderr, "build=succeeded"), "stderr: %s", result.Stderr)
}

// TestRunWatch_TTY_PlainStatusGlyphs guards the live TTY table renderers, which
// used to embed emoji shortcodes in each row. Under a PTY the status column must
// render a plain Unicode glyph + word (e.g. "✓ succeeded"), never a shortcode.
// The expect PTY merges the child's stdout and stderr, so the watch output lands
// in result.Stdout.
func TestRunWatch_TTY_PlainStatusGlyphs(t *testing.T) {
	_, env := setupWatchFake(t, "f0000000-0000-4000-8000-0000000000e2", "b0000000-0000-4000-8000-0000000000e2", "success")

	result := binary.RunCLI(t, binary.RunOpts{
		Binary:  binaryPath,
		Args:    []string{"run", "watch", "75", "--project", watchSlug},
		Env:     env.Environ(),
		WorkDir: t.TempDir(),
		TTY:     true,
	})

	assert.Equal(t, result.ExitCode, 0, "output: %s", result.Stdout)
	assertNoEmojiShortcodes(t, result.Stdout)
	// The table renders a plain status glyph and word rather than an emoji.
	assert.Check(t, cmp.Contains(result.Stdout, "✓"), "output: %s", result.Stdout)
	assert.Check(t, cmp.Contains(result.Stdout, "succeeded"), "output: %s", result.Stdout)
}

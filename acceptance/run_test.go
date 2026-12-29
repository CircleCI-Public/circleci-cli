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
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"image"
	"image/color"
	"image/png"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/CircleCI-Public/circleci-cli/internal/httpcl"
	"github.com/pete-woods/go-expect"
	"gotest.tools/v3/assert"
	"gotest.tools/v3/assert/cmp"
	"gotest.tools/v3/golden"

	"github.com/CircleCI-Public/circleci-cli/internal/testing/binary"
	testenv "github.com/CircleCI-Public/circleci-cli/internal/testing/env"
	"github.com/CircleCI-Public/circleci-cli/internal/testing/fakes"
	"github.com/CircleCI-Public/circleci-cli/internal/testing/httprecorder"
)

const (
	getRunID         = "5034460f-c7c4-4c43-9457-de07e2029e7b"
	testWfID         = "b0000000-0000-4000-8000-000000000001"
	runTestProjectID = "a0000000-0000-4000-8000-000000000001"

	// Shared across multiple test files.
	testPipelineID = "aaaaaaaa-0000-0000-0000-000000000001"
	testWorkflowID = "bbbbbbbb-0000-0000-0000-000000000001"
	testSlug       = "gh/testorg/testrepo"
)

var v3TimeFormat = time.RFC3339

// fakeRunV3 returns a V3 run payload for the fake server.
func fakeRunV3(id, projectID, phase, outcome, branch, revision string) fakes.RunV3 {
	createdAt := time.Date(2020, 1, 1, 12, 0, 0, 0, time.UTC)
	// The real V3 runs API reports only current_outcome, never outcome, and
	// carries a commit block only for a run that resolved a revision — the
	// fake's renderer derives both from these fields.
	return fakes.RunV3{
		ID:             id,
		ProjectID:      projectID,
		UserID:         "c0000000-0000-4000-8000-000000000001",
		Phase:          phase,
		CurrentOutcome: outcome,
		CreatedAt:      createdAt.Format(v3TimeFormat),
		Branch:         branch,
		Revision:       revision,
	}
}

// sha256Hex is the hash the CLI records for an identifier in telemetry.
func sha256Hex(s string) string {
	sum := sha256.Sum256([]byte(s))
	return hex.EncodeToString(sum[:])
}

// fakeRunV3Tag returns a V3 run payload for a tag-triggered run: no branch,
// with the tag carried on the event reference's VCS.
func fakeRunV3Tag(id, projectID, phase, outcome, tag, revision string) fakes.RunV3 {
	run := fakeRunV3(id, projectID, phase, outcome, "", revision)
	run.Tag = tag
	return run
}

// fakeWorkflowV3 returns a V3 workflow payload for the fake server.
func fakeWorkflowV3(id, name, runID, projectID, phase, outcome string) fakes.WorkflowV3 {
	created := time.Date(2020, 1, 1, 12, 0, 0, 0, time.UTC)
	wf := fakes.WorkflowV3{
		ID:        id,
		Name:      name,
		RunID:     runID,
		ProjectID: projectID,
		UserID:    "c0000000-0000-4000-8000-000000000001",
		Phase:     phase,
		Outcome:   outcome,
		CreatedAt: created.Format(v3TimeFormat),
	}
	if phase == "ended" {
		wf.EndedAt = created.Add(2*time.Minute + 34*time.Second).Format(v3TimeFormat)
	}
	return wf
}

// fakeRun returns a V2 pipeline payload — still needed for workflows/jobs
// and commands that haven't migrated to V3 yet (cancel, trigger).
func fakeRun(id string, number int, state, slug, branch string) fakes.PipelineV2 {
	now := time.Date(2020, 1, 1, 12, 0, 0, 0, time.UTC).Format(time.RFC3339)
	return fakes.PipelineV2{
		ID:          id,
		Number:      number,
		State:       state,
		ProjectSlug: slug,
		Branch:      branch,
		Revision:    "abc1234def5678",
		CreatedAt:   now,
		UpdatedAt:   now,
	}
}

func fakeJobV3(id, name, workflowID, projectID string) fakes.JobV3 {
	// Fixed stamps, five seconds after the fake run's creation and a minute
	// apart, so the started_at/stopped_at/duration that run get and workflow
	// get print for the job are stable in goldens.
	started := time.Date(2020, 1, 1, 12, 0, 5, 0, time.UTC)
	return fakes.JobV3{
		ID:         id,
		Name:       name,
		Type:       "build",
		Phase:      "ended",
		Outcome:    "succeeded",
		StartedAt:  started.Format(v3TimeFormat),
		EndedAt:    started.Add(time.Minute).Format(v3TimeFormat),
		WorkflowID: workflowID,
		ProjectID:  projectID,
	}
}

func addProjectBySlug(fake *fakes.CircleCI, slug, projectID string) {
	fake.AddProjectBySlug(slug, projectID, "testrepo", "a0000000-0000-4000-8000-0000000d0001")
}

// --- run get (V3) ---

func TestRunGet_ByID(t *testing.T) {
	fake := fakes.NewCircleCI(t)
	runID := getRunID
	wfID := testWfID
	fake.AddRunV3(runID, runTestProjectID, fakeRunV3(runID, runTestProjectID, "ended", "succeeded", "main", "abc1234def5678"))
	fake.AddRunWorkflowsV3(runID, fakeWorkflowV3(wfID, "build", runID, runTestProjectID, "ended", "succeeded"))
	fake.AddWorkflowJobsV3(wfID,
		fakeJobV3("d0000000-0000-4000-8000-000000000001", "run-tests", wfID, runTestProjectID),
		fakeJobV3("d0000000-0000-4000-8000-000000000002", "deploy", wfID, runTestProjectID),
	)

	env := testenv.New(t)
	env.Token = testToken
	env.CircleCIURL = fake.URL()
	segment := fakeSegmentEnv(t, env)

	result := binary.RunCLI(t, binary.RunOpts{
		Binary:  binaryPath,
		Args:    []string{"run", "get", runID},
		Env:     env.Environ(),
		WorkDir: t.TempDir(),
	})

	assert.Equal(t, result.ExitCode, 0)
	assert.Check(t, golden.String(normalizeAppHost(result.Stdout, fake.URL()), t.Name()+".txt"))

	t.Run("records run telemetry", func(t *testing.T) {
		props := awaitCommandProps(t, segment)
		assert.Check(t, cmp.Equal(props["run_id_hash"], sha256Hex(runID)))
		assert.Check(t, cmp.Equal(props["project_id_hash"], sha256Hex(runTestProjectID)))
		assert.Check(t, cmp.Equal(props["branch_hash"], sha256Hex(runTestProjectID+":main")))
		assert.Check(t, cmp.Equal(props["commit_sha_hash"], sha256Hex("abc1234def5678")))
		assert.Check(t, cmp.Equal(props["run_status"], "succeeded"))
	})
}

func TestRunGet_Telemetry_TagRunInProgress(t *testing.T) {
	fake := fakes.NewCircleCI(t)
	runID := getRunID
	wfID := testWfID
	fake.AddRunV3(runID, runTestProjectID, fakeRunV3Tag(runID, runTestProjectID, "started", "", "v1.2.3", ""))
	fake.AddRunWorkflowsV3(runID, fakeWorkflowV3(wfID, "build", runID, runTestProjectID, "started", ""))
	fake.AddWorkflowJobsV3(wfID,
		fakeJobV3("d0000000-0000-4000-8000-000000000001", "run-tests", wfID, runTestProjectID),
	)

	env := testenv.New(t)
	env.Token = testToken
	env.CircleCIURL = fake.URL()
	segment := fakeSegmentEnv(t, env)

	result := binary.RunCLI(t, binary.RunOpts{
		Binary:  binaryPath,
		Args:    []string{"run", "get", runID, "--json"},
		Env:     env.Environ(),
		WorkDir: t.TempDir(),
	})

	assert.Assert(t, cmp.Equal(result.ExitCode, 0))
	props := awaitCommandProps(t, segment)
	t.Run("records the identifiers", func(t *testing.T) {
		assert.Check(t, cmp.Equal(props["run_id_hash"], sha256Hex(runID)))
		assert.Check(t, cmp.Equal(props["project_id_hash"], sha256Hex(runTestProjectID)))
	})
	t.Run("records in_progress", func(t *testing.T) {
		assert.Check(t, cmp.Equal(props["run_status"], "in_progress"))
	})
	t.Run("records no branch or commit", func(t *testing.T) {
		for _, key := range []string{"branch_hash", "commit_sha_hash"} {
			_, ok := props[key]
			assert.Check(t, !ok, "%s must be absent: %v", key, props)
		}
	})
}

func TestRunGet_ByID_WorkflowsNotFound(t *testing.T) {
	fake := fakes.NewCircleCI(t)
	runID := getRunID
	fake.AddRunV3(runID, runTestProjectID, fakeRunV3(runID, runTestProjectID, "created", "", "main", "abc1234def5678"))
	fake.SetRunWorkflowsV3NotFound(runID)

	env := testenv.New(t)
	env.Token = testToken
	env.CircleCIURL = fake.URL()

	result := binary.RunCLI(t, binary.RunOpts{
		Binary:  binaryPath,
		Args:    []string{"run", "get", runID},
		Env:     env.Environ(),
		WorkDir: t.TempDir(),
	})

	assert.Equal(t, result.ExitCode, 0)
	assert.Check(t, golden.String(normalizeAppHost(result.Stdout, fake.URL()), t.Name()+".txt"))
}

func TestRunGet_ByID_Color(t *testing.T) {
	fake := fakes.NewCircleCI(t)
	runID := getRunID
	wfID := testWfID
	fake.AddRunV3(runID, runTestProjectID, fakeRunV3(runID, runTestProjectID, "ended", "succeeded", "main", "abc1234def5678"))
	fake.AddRunWorkflowsV3(runID, fakeWorkflowV3(wfID, "build", runID, runTestProjectID, "ended", "succeeded"))
	fake.AddWorkflowJobsV3(wfID,
		fakeJobV3("d0000000-0000-4000-8000-000000000001", "run-tests", wfID, runTestProjectID),
		fakeJobV3("d0000000-0000-4000-8000-000000000002", "deploy", wfID, runTestProjectID),
	)

	env := testenv.New(t)
	env.Token = testToken
	env.CircleCIURL = fake.URL()

	result := binary.RunCLI(t, binary.RunOpts{
		Binary:  binaryPath,
		Args:    []string{"run", "get", runID},
		Env:     env.Environ(),
		WorkDir: t.TempDir(),
		TTY:     true,
	})

	assert.Equal(t, result.ExitCode, 0)
	assert.Check(t, golden.String(normalizeAppHost(result.Stdout, fake.URL()), t.Name()+".txt"))
}

func TestRunGet_ByID_JSON(t *testing.T) {
	fake := fakes.NewCircleCI(t)
	runID := getRunID
	wfID := testWfID
	fake.AddRunV3(runID, runTestProjectID, fakeRunV3(runID, runTestProjectID, "ended", "succeeded", "main", "abc1234def5678"))
	fake.AddRunWorkflowsV3(runID, fakeWorkflowV3(wfID, "build", runID, runTestProjectID, "ended", "succeeded"))
	fake.AddWorkflowJobsV3(wfID, fakeJobV3("d0000000-0000-4000-8000-000000000001", "run-tests", wfID, runTestProjectID))

	env := testenv.New(t)
	env.Token = testToken
	env.CircleCIURL = fake.URL()

	result := binary.RunCLI(t, binary.RunOpts{
		Binary:  binaryPath,
		Args:    []string{"run", "get", "--json", runID},
		Env:     env.Environ(),
		WorkDir: t.TempDir(),
	})

	assert.Equal(t, result.ExitCode, 0)

	var out map[string]any
	err := json.Unmarshal([]byte(result.Stdout), &out)
	assert.NilError(t, err)
	assert.Check(t, cmp.Equal(out["id"], runID))
	assert.Check(t, cmp.Equal(out["phase"], "ended"))
	assert.Check(t, cmp.Equal(out["current_outcome"], "succeeded"))

	commit := out["commit"].(map[string]any)
	assert.Check(t, cmp.Equal(commit["subject"], "Fix the widget"))
	assert.Check(t, cmp.Equal(commit["author_name"], "Ada Lovelace"))

	wfs := out["workflows"].([]any)
	assert.Check(t, cmp.Len(wfs, 1))
	jobs := wfs[0].(map[string]any)["jobs"].([]any)
	assert.Check(t, cmp.Len(jobs, 1))
	assert.Check(t, cmp.Equal(jobs[0].(map[string]any)["name"], "run-tests"))

	assert.Check(t, golden.String(result.Stdout, t.Name()+".json"))
}

// addFailedRun registers an ended run whose workflow has one failed and one
// succeeded job, the shape that offers a rerun.
func addFailedRun(fake *fakes.CircleCI) (runID, wfID string) {
	runID, wfID = getRunID, testWfID
	failed := fakeJobV3("d0000000-0000-4000-8000-000000000001", "run-tests", wfID, runTestProjectID)
	failed.Outcome = "failed"
	fake.AddRunV3(runID, runTestProjectID, fakeRunV3(runID, runTestProjectID, "ended", "failed", "main", "abc1234def5678"))
	fake.AddRunWorkflowsV3(runID, fakeWorkflowV3(wfID, "build", runID, runTestProjectID, "ended", "failed"))
	fake.AddWorkflowJobsV3(wfID, failed,
		fakeJobV3("d0000000-0000-4000-8000-000000000002", "lint", wfID, runTestProjectID))
	return runID, wfID
}

func TestRunGet_FailedWorkflow_OffersRerun(t *testing.T) {
	fake := fakes.NewCircleCI(t)
	runID, wfID := addFailedRun(fake)

	env := testenv.New(t)
	env.Token = testToken
	env.CircleCIURL = fake.URL()

	t.Run("human output names the rerun command", func(t *testing.T) {
		result := binary.RunCLI(t, binary.RunOpts{
			Binary:  binaryPath,
			Args:    []string{"run", "get", runID},
			Env:     env.Environ(),
			WorkDir: t.TempDir(),
		})
		assert.Check(t, cmp.Equal(result.ExitCode, 0))
		assert.Check(t, golden.String(normalizeAppHost(result.Stdout, fake.URL()), t.Name()+".txt"))
	})

	t.Run("json carries rerun_command on the failed workflow", func(t *testing.T) {
		result := binary.RunCLI(t, binary.RunOpts{
			Binary:  binaryPath,
			Args:    []string{"run", "get", "--json", "--jq", ".workflows[0].rerun_command", runID},
			Env:     env.Environ(),
			WorkDir: t.TempDir(),
		})
		assert.Check(t, cmp.Equal(result.ExitCode, 0))
		assert.Check(t, cmp.Equal(strings.TrimSpace(result.Stdout), "circleci workflow rerun "+wfID+" --from-failed"))
	})
}

func TestRunGet_SucceededWorkflow_NoRerun(t *testing.T) {
	fake := fakes.NewCircleCI(t)
	runID, wfID := getRunID, testWfID
	fake.AddRunV3(runID, runTestProjectID, fakeRunV3(runID, runTestProjectID, "ended", "succeeded", "main", "abc1234def5678"))
	fake.AddRunWorkflowsV3(runID, fakeWorkflowV3(wfID, "build", runID, runTestProjectID, "ended", "succeeded"))
	fake.AddWorkflowJobsV3(wfID, fakeJobV3("d0000000-0000-4000-8000-000000000001", "run-tests", wfID, runTestProjectID))

	env := testenv.New(t)
	env.Token = testToken
	env.CircleCIURL = fake.URL()

	result := binary.RunCLI(t, binary.RunOpts{
		Binary:  binaryPath,
		Args:    []string{"run", "get", "--json", "--jq", `.workflows[0] | has("rerun_command")`, runID},
		Env:     env.Environ(),
		WorkDir: t.TempDir(),
	})
	assert.Check(t, cmp.Equal(result.ExitCode, 0))
	assert.Check(t, cmp.Equal(strings.TrimSpace(result.Stdout), "false"))
}

func TestRunGet_ByID_JQ(t *testing.T) {
	fake := fakes.NewCircleCI(t)
	runID := getRunID
	wfID := testWfID
	fake.AddRunV3(runID, runTestProjectID, fakeRunV3(runID, runTestProjectID, "ended", "succeeded", "main", "abc1234def5678"))
	fake.AddRunWorkflowsV3(runID, fakeWorkflowV3(wfID, "build", runID, runTestProjectID, "ended", "succeeded"))
	fake.AddWorkflowJobsV3(wfID, fakeJobV3("d0000000-0000-4000-8000-000000000001", "run-tests", wfID, runTestProjectID))

	env := testenv.New(t)
	env.Token = testToken
	env.CircleCIURL = fake.URL()

	result := binary.RunCLI(t, binary.RunOpts{
		Binary:  binaryPath,
		Args:    []string{"run", "get", "--json", "--jq", ".id", runID},
		Env:     env.Environ(),
		WorkDir: t.TempDir(),
	})

	assert.Equal(t, result.ExitCode, 0, "stderr: %s", result.Stderr)
	assert.Check(t, cmp.Equal(strings.TrimSpace(result.Stdout), runID))
}

func TestRunGet_ByID_JSON_Color(t *testing.T) {
	fake := fakes.NewCircleCI(t)
	runID := getRunID
	wfID := testWfID
	fake.AddRunV3(runID, runTestProjectID, fakeRunV3(runID, runTestProjectID, "ended", "succeeded", "main", "abc1234def5678"))
	fake.AddRunWorkflowsV3(runID, fakeWorkflowV3(wfID, "build", runID, runTestProjectID, "ended", "succeeded"))
	fake.AddWorkflowJobsV3(wfID, fakeJobV3("d0000000-0000-4000-8000-000000000001", "run-tests", wfID, runTestProjectID))

	env := testenv.New(t)
	env.Token = testToken
	env.CircleCIURL = fake.URL()

	result := binary.RunCLI(t, binary.RunOpts{
		Binary:  binaryPath,
		Args:    []string{"run", "get", "--json", runID},
		Env:     env.Environ(),
		WorkDir: t.TempDir(),
		TTY:     true,
	})

	assert.Equal(t, result.ExitCode, 0)
	assert.Check(t, golden.String(result.Stdout, t.Name()+".json"))
}

func TestRunGet_WithErrors(t *testing.T) {
	fake := fakes.NewCircleCI(t)
	runID := getRunID

	run := fakeRunV3(runID, runTestProjectID, "ended", "failed", "main", "abc1234def5678")
	run.Errors = []fakes.RunError{
		{Type: "config", Message: "Could not find config file"},
	}
	fake.AddRunV3(runID, runTestProjectID, run)

	env := testenv.New(t)
	env.Token = testToken
	env.CircleCIURL = fake.URL()
	segment := fakeSegmentEnv(t, env)

	result := binary.RunCLI(t, binary.RunOpts{
		Binary:  binaryPath,
		Args:    []string{"run", "get", runID},
		Env:     env.Environ(),
		WorkDir: t.TempDir(),
	})

	assert.Equal(t, result.ExitCode, 0)
	assert.Check(t, golden.String(normalizeAppHost(result.Stdout, fake.URL()), t.Name()+".txt"))

	t.Run("records run telemetry", func(t *testing.T) {
		props := awaitCommandProps(t, segment)
		assert.Check(t, cmp.Equal(props["run_status"], "failed"))
	})
}

func TestRunGet_WithErrors_JSON(t *testing.T) {
	fake := fakes.NewCircleCI(t)
	runID := getRunID

	run := fakeRunV3(runID, runTestProjectID, "ended", "failed", "main", "abc1234def5678")
	run.Errors = []fakes.RunError{
		{Type: "config", Message: "Could not find config file"},
	}
	fake.AddRunV3(runID, runTestProjectID, run)

	env := testenv.New(t)
	env.Token = testToken
	env.CircleCIURL = fake.URL()

	result := binary.RunCLI(t, binary.RunOpts{
		Binary:  binaryPath,
		Args:    []string{"run", "get", "--json", runID},
		Env:     env.Environ(),
		WorkDir: t.TempDir(),
	})

	assert.Equal(t, result.ExitCode, 0)

	var out map[string]any
	err := json.Unmarshal([]byte(result.Stdout), &out)
	assert.NilError(t, err)
	errs := out["errors"].([]any)
	assert.Check(t, cmp.Len(errs, 1))
	assert.Check(t, cmp.Equal(errs[0].(map[string]any)["type"], "config"))
	assert.Check(t, cmp.Equal(errs[0].(map[string]any)["message"], "Could not find config file"))
}

func TestRunGet_WithWarnings(t *testing.T) {
	fake := fakes.NewCircleCI(t)
	runID := getRunID

	run := fakeRunV3(runID, runTestProjectID, "ended", "succeeded", "main", "abc1234def5678")
	run.Warnings = []fakes.RunWarning{
		{Type: "config_deprecated_syntax", Message: "Pipeline uses deprecated syntax", URL: "https://circleci.com/docs/deprecations"},
	}
	fake.AddRunV3(runID, runTestProjectID, run)

	env := testenv.New(t)
	env.Token = testToken
	env.CircleCIURL = fake.URL()

	result := binary.RunCLI(t, binary.RunOpts{
		Binary:  binaryPath,
		Args:    []string{"run", "get", runID},
		Env:     env.Environ(),
		WorkDir: t.TempDir(),
	})

	assert.Equal(t, result.ExitCode, 0)
	assert.Check(t, golden.String(normalizeAppHost(result.Stdout, fake.URL()), t.Name()+".txt"))
}

func TestRunGet_WithWarnings_JSON(t *testing.T) {
	fake := fakes.NewCircleCI(t)
	runID := getRunID

	run := fakeRunV3(runID, runTestProjectID, "ended", "succeeded", "main", "abc1234def5678")
	run.Warnings = []fakes.RunWarning{
		{Type: "config_deprecated_syntax", Message: "Pipeline uses deprecated syntax", URL: "https://circleci.com/docs/deprecations"},
	}
	fake.AddRunV3(runID, runTestProjectID, run)

	env := testenv.New(t)
	env.Token = testToken
	env.CircleCIURL = fake.URL()

	result := binary.RunCLI(t, binary.RunOpts{
		Binary:  binaryPath,
		Args:    []string{"run", "get", "--json", runID},
		Env:     env.Environ(),
		WorkDir: t.TempDir(),
	})

	assert.Equal(t, result.ExitCode, 0)

	var out map[string]any
	err := json.Unmarshal([]byte(result.Stdout), &out)
	assert.NilError(t, err)
	warns, ok := out["warnings"].([]any)
	assert.Assert(t, ok)
	assert.Assert(t, cmp.Len(warns, 1))
	assert.Check(t, cmp.Equal(warns[0].(map[string]any)["type"], "config_deprecated_syntax"))
	assert.Check(t, cmp.Equal(warns[0].(map[string]any)["message"], "Pipeline uses deprecated syntax"))
	assert.Check(t, cmp.Equal(warns[0].(map[string]any)["url"], "https://circleci.com/docs/deprecations"))
}

func TestRunGet_NotFound(t *testing.T) {
	fake := fakes.NewCircleCI(t)

	env := testenv.New(t)
	env.Token = testToken
	env.CircleCIURL = fake.URL()
	segment := fakeSegmentEnv(t, env)

	result := binary.RunCLI(t, binary.RunOpts{
		Binary:  binaryPath,
		Args:    []string{"run", "get", "00000000-0000-0000-0000-000000000000"},
		Env:     env.Environ(),
		WorkDir: t.TempDir(),
	})

	assert.Equal(t, result.ExitCode, 5) // ExitNotFound
	assert.Check(t, golden.String(result.Stderr, t.Name()+".stderr.txt"))

	t.Run("records no run props", func(t *testing.T) {
		props := awaitCommandProps(t, segment)
		for _, key := range []string{"run_id_hash", "project_id_hash", "branch_hash", "commit_sha_hash", "run_status"} {
			_, ok := props[key]
			assert.Check(t, !ok, "%s must be absent: %v", key, props)
		}
		assert.Check(t, cmp.Equal(props["exit_code"], float64(5)))
	})
}

func TestRunGet_NoToken(t *testing.T) {
	env := testenv.New(t)
	// No token set

	result := binary.RunCLI(t, binary.RunOpts{
		Binary:  binaryPath,
		Args:    []string{"run", "get", "any-id"},
		Env:     env.Environ(),
		WorkDir: t.TempDir(),
	})

	assert.Equal(t, result.ExitCode, 3) // ExitAuthError
	assert.Check(t, golden.String(result.Stderr, t.Name()+".stderr.txt"))
}

// TestRunGet_ProjectDefaultsBranchToMain confirms that with --project given (and
// no --branch), the latest-run lookup defaults to the main branch without
// consulting the local git remote — the checkout is meaningless for a possibly
// different project. Run from a bare temp dir (no repo): it must not error, and
// must resolve the main-branch run rather than the feature-branch one.
func TestRunGet_ProjectDefaultsBranchToMain(t *testing.T) {
	fake := fakes.NewCircleCI(t)
	addProjectBySlug(fake, testSlug, runTestProjectID)
	mainRunID := "e0000000-0000-4000-8000-0000000000b1"
	featureRunID := "e0000000-0000-4000-8000-0000000000b2"
	fake.AddRunV3(mainRunID, runTestProjectID, fakeRunV3(mainRunID, runTestProjectID, "ended", "succeeded", "main", "abc1234def5678"))
	fake.AddRunV3(featureRunID, runTestProjectID, fakeRunV3(featureRunID, runTestProjectID, "ended", "failed", "feature", "deadbeef12345678"))

	env := testenv.New(t)
	env.Token = testToken
	env.CircleCIURL = fake.URL()
	segment := fakeSegmentEnv(t, env)

	result := binary.RunCLI(t, binary.RunOpts{
		Binary:  binaryPath,
		Args:    []string{"run", "get", "--project", testSlug, "--json"},
		Env:     env.Environ(),
		WorkDir: t.TempDir(), // not a git repo → must not be required
	})

	assert.Check(t, cmp.Equal(result.ExitCode, 0))
	var out map[string]any
	assert.NilError(t, json.Unmarshal([]byte(result.Stdout), &out))
	assert.Check(t, cmp.Equal(out["id"], mainRunID)) // the main-branch run, not feature

	t.Run("records run telemetry", func(t *testing.T) {
		props := awaitCommandProps(t, segment)
		assert.Check(t, cmp.Equal(props["run_id_hash"], sha256Hex(mainRunID)))
		assert.Check(t, cmp.Equal(props["branch_hash"], sha256Hex(runTestProjectID+":main")))
		assert.Check(t, cmp.Equal(props["run_status"], "succeeded"))
	})
}

// TestRunGet_NoInteractive_SkipsPicker confirms --no-interactive bypasses the
// picker even in a PTY: a session that would otherwise open the run picker
// instead resolves the latest run and prints its summary, which carries the
// run's full UUID (the picker's first screen never does).
func TestRunGet_NoInteractive_SkipsPicker(t *testing.T) {
	fake := fakes.NewCircleCI(t)
	addProjectBySlug(fake, testSlug, runTestProjectID)
	runID := "e0000000-0000-4000-8000-0000000000c1"
	fake.AddRunV3(runID, runTestProjectID, fakeRunV3(runID, runTestProjectID, "ended", "succeeded", "main", "abc1234def5678"))

	env := testenv.New(t)
	env.Token = testToken
	env.CircleCIURL = fake.URL()

	console := binary.RunCLIInteractive(t, binary.RunOpts{
		Binary:  binaryPath,
		Args:    []string{"run", "get", "--project", testSlug, "--branch", "main", "--no-interactive"},
		Env:     env.Environ(),
		WorkDir: t.TempDir(),
	})

	// The run summary prints the run's full UUID; the picker would show
	// "Select a run" instead.
	_, err := console.ExpectString(runID)
	assert.NilError(t, err)
}

// --- run get (interactive picker) ---

const (
	irunRun1ID = "e0000000-0000-4000-8000-0000000000a1"
	irunRun2ID = "e0000000-0000-4000-8000-0000000000a2"
	irunRun3ID = "e0000000-0000-4000-8000-0000000000a3"
	irunRun4ID = "e0000000-0000-4000-8000-0000000000a4"
	irunWfID   = "b0000000-0000-4000-8000-0000000000a1"
	irunJob1ID = "d0000000-0000-4000-8000-0000000000a1"
	irunJob2ID = "d0000000-0000-4000-8000-0000000000a2"
	irunJob3ID = "d0000000-0000-4000-8000-0000000000a3"

	// keyEsc is a lone Escape byte. In the interactive picker esc means "go
	// back a step" (except on the first picker, where it quits).
	keyEsc = "\x1b"
	keyUp  = "\x1b[A"
	// keyTop is the picker's "jump to the first row" key. Selecting a leading
	// job-wide option by counting ups from the cursor's landing row breaks
	// whenever an option is added, so these tests jump to the top and count down
	// from there instead.
	keyTop = "g"
	// keyCtrlC is the ETX byte; in raw mode the picker decodes it as ctrl+c and
	// quits the whole flow.
	keyCtrlC = "\x03"
)

// setupRunGetInteractiveFake wires a project with two recent runs on branch
// main — one succeeded, one failed — where the first run has a "build" workflow
// containing two jobs. The "run-tests" job has a single execution with two steps
// (one failed); the "deploy" job has parallelism 2 (execution 0 succeeded,
// execution 1 failed) so it exercises the execution picker. Step output is
// registered for the failing steps. It registers the per-resource GET endpoints
// the drill-down reaches, so "see all workflows" (run summary), "all jobs"
// (workflow summary), the job report and full output report, the execution
// picker, and a single step's output all resolve.
func setupRunGetInteractiveFake(t *testing.T) *testenv.TestEnv {
	t.Helper()
	fake := fakes.NewCircleCI(t)

	addProjectBySlug(fake, testSlug, runTestProjectID)
	fake.AddRunV3(irunRun1ID, runTestProjectID, fakeRunV3(irunRun1ID, runTestProjectID, "ended", "succeeded", "main", "abc1234def5678"))
	fake.AddRunV3(irunRun2ID, runTestProjectID, fakeRunV3(irunRun2ID, runTestProjectID, "ended", "failed", "main", "deadbeef12345678"))
	// A run on a different branch, surfaced only when the picker is toggled to
	// "all branches" (the search filters by branch otherwise).
	fake.AddRunV3(irunRun3ID, runTestProjectID, fakeRunV3(irunRun3ID, runTestProjectID, "ended", "succeeded", "feature", "facefeed12345678"))
	// A cross-project run surfaced only under the "my runs" scope (user-filtered,
	// not branch-filtered). Its distinct revision gives the toggle a unique token.
	// It carries a repository URL, which the picker folds into its ref bracket as
	// "[org/repo:branch]".
	myRun := fakeRunV3(irunRun4ID, runTestProjectID, "ended", "succeeded", "mine", "cafed00d12345678")
	myRun.OriginRepoURL = "https://github.com/testorg/testrepo"
	fake.SetUserRuns(myRun)

	wf := fakeWorkflowV3(irunWfID, "build", irunRun1ID, runTestProjectID, "ended", "succeeded")
	fake.AddRunWorkflowsV3(irunRun1ID, wf)
	fake.AddWorkflowV3(irunWfID, wf)
	// A job that has not started, wired the way the API really reports one. The
	// jobs *list* calls it "started" the moment the workflow dispatches it and
	// simply omits started_at; the job's own detail endpoint says "queued" and
	// carries no parallel executions. Reported verbatim the row would draw the
	// running ● and then have no steps to drill into.
	queuedListJob := fakeJobV3(irunJob3ID, "publish", irunWfID, runTestProjectID)
	queuedListJob.Phase = "started"
	queuedListJob.Outcome = ""
	queuedListJob.StartedAt = ""
	queuedListJob.EndedAt = ""

	queuedDetailJob := fakeJobV3(irunJob3ID, "publish", irunWfID, runTestProjectID)
	queuedDetailJob.Phase = "queued"
	queuedDetailJob.Outcome = ""
	queuedDetailJob.StartedAt = ""
	queuedDetailJob.EndedAt = ""

	fake.AddWorkflowJobsV3(irunWfID,
		fakeJobV3(irunJob1ID, "run-tests", irunWfID, runTestProjectID),
		fakeJobV3(irunJob2ID, "deploy", irunWfID, runTestProjectID),
		queuedListJob,
	)
	fake.AddJobV3(queuedDetailJob)

	// The job the step picker drills into: two steps, the second failed.
	now := time.Date(2020, 1, 1, 12, 0, 0, 0, time.UTC).Format(v3TimeFormat)
	fake.AddJobV3(fakes.JobV3{
		ID: irunJob1ID, Name: "run-tests", Type: "build", Phase: "ended", Outcome: "failed",
		StartedAt: now, EndedAt: now, WorkflowID: irunWfID, ProjectID: runTestProjectID,
		Executions: [][]fakes.JobStep{{
			{Name: "Spin up environment", Type: "spinup_environment", Num: 0, Phase: "ended", Outcome: "succeeded", StartedAt: now, EndedAt: now},
			{Name: "run tests", Type: "run", Num: 101, Phase: "ended", Outcome: "failed", ExitCode: new(1), StartedAt: now, EndedAt: now},
		}},
	})
	fake.AddJobStdout(irunJob1ID, 0, 0, []byte("environment ready\n"))
	fake.AddJobStderr(irunJob1ID, 0, 0, []byte(""))
	fake.AddJobStdout(irunJob1ID, 0, 101, []byte("FAILURE: 2 tests failed\n"))
	fake.AddJobStderr(irunJob1ID, 0, 101, []byte(""))
	// Test metadata for the "Failed tests" meta option (served as JSONL).
	fake.AddJobTests(irunJob1ID,
		fakes.TestResult{Classname: "pkg/foo", Name: "TestThatFailed", Result: "failure", RunTime: 0.5, Message: "assertion failed: want 1 got 2"},
		fakes.TestResult{Classname: "pkg/foo", Name: "TestThatPassed", Result: "success", RunTime: 0.1, Message: ""},
	)
	// Sampled usage for the "Resource usage" meta option. The CPU series touches
	// the resource class limit, so the report's peak-of-limit reads 100% — a
	// distinctive string for the test to expect.
	fake.AddJobResourceUsage(irunJob1ID, fakes.ResourceUsage{
		ClassName: "large", CPUCount: 4, MemoryLimitBytes: 8 * 1024 * 1024 * 1024,
		Executions: []fakes.ResourceUsageExecution{{
			Index: 0, IntervalMS: 15000,
			CPUCores:       []float64{0.5, 2.25, 4},
			MemoryBytes:    []int64{256 << 20, 1024 << 20, 2048 << 20},
			NetworkRxBytes: 350 << 20, NetworkTxBytes: 2 << 20,
		}},
	})

	// Artifacts for the "Artifacts" meta option, nested so the browser has a
	// directory to descend into, with bodies registered so a download and a view
	// both resolve.
	fake.AddJobArtifactsV3(irunJob1ID,
		fakes.Artifact{Path: "coverage.out", URL: fake.URL() + "/artifacts/coverage.out"},
		fakes.Artifact{Path: "reports/junit/results.xml", URL: fake.URL() + "/artifacts/results.xml"},
		fakes.Artifact{Path: "reports/summary.txt", URL: fake.URL() + "/artifacts/summary.txt"},
		fakes.Artifact{Path: "screenshots/login.png", URL: fake.URL() + "/artifacts/login.png"},
	)
	fake.AddStaticFile("/artifacts/coverage.out", "mode: set\ntotal: 91.2%\n")
	fake.AddStaticFile("/artifacts/login.png", string(gradientPNG(t, 120, 60)))
	fake.AddStaticFile("/artifacts/results.xml", "<testsuite/>\n")
	fake.AddStaticFile("/artifacts/summary.txt", "2 failed\n")

	// A parallel job (parallelism 2): execution 0 succeeded, execution 1 failed.
	deployStep := func(outcome string, exit int) []fakes.JobStep {
		return []fakes.JobStep{
			{Name: "Spin up environment", Type: "spinup_environment", Num: 0, Phase: "ended", Outcome: "succeeded", StartedAt: now, EndedAt: now},
			{Name: "deploy", Type: "run", Num: 50, Phase: "ended", Outcome: outcome, ExitCode: new(exit), StartedAt: now, EndedAt: now},
		}
	}
	fake.AddJobV3(fakes.JobV3{
		ID: irunJob2ID, Name: "deploy", Type: "build", Phase: "ended", Outcome: "failed",
		StartedAt: now, EndedAt: now, WorkflowID: irunWfID, ProjectID: runTestProjectID,
		Executions: [][]fakes.JobStep{
			deployStep("succeeded", 0),
			deployStep("failed", 1),
		},
	})
	fake.AddJobStdout(irunJob2ID, 1, 50, []byte("deploy failed\n"))
	fake.AddJobStderr(irunJob2ID, 1, 50, []byte(""))

	env := testenv.New(t)
	env.Token = testToken
	env.CircleCIURL = fake.URL()
	return env
}

// drillToStepPicker drives the flow run → workflow (build) → job (run-tests)
// and returns once the step picker is showing.
func drillToStepPicker(t *testing.T, console *expect.Console) {
	t.Helper()
	_, err := console.ExpectString("Select a run")
	assert.NilError(t, err)
	_, err = console.Send("\r")
	assert.NilError(t, err)

	_, err = console.ExpectString("build")
	assert.NilError(t, err)
	_, err = console.Send(keyDown + "\r") // skip "see all workflows"
	assert.NilError(t, err)

	_, err = console.ExpectString("run-tests")
	assert.NilError(t, err)
	_, err = console.Send(keyDown + "\r") // skip "all jobs in workflow"
	assert.NilError(t, err)

	// The step picker is ready once a step row has rendered.
	_, err = console.ExpectString("Spin up environment")
	assert.NilError(t, err)
}

// drillToExecutionPicker drives the flow run → workflow (build) → job (deploy,
// which has parallelism 2) and returns once the execution picker is showing.
func drillToExecutionPicker(t *testing.T, console *expect.Console) {
	t.Helper()
	_, err := console.ExpectString("Select a run")
	assert.NilError(t, err)
	_, err = console.Send("\r")
	assert.NilError(t, err)

	_, err = console.ExpectString("build")
	assert.NilError(t, err)
	_, err = console.Send(keyDown + "\r") // skip "see all workflows"
	assert.NilError(t, err)

	// Pick "deploy": skip "all jobs in workflow" and "run-tests".
	_, err = console.ExpectString("deploy")
	assert.NilError(t, err)
	_, err = console.Send(keyDown + keyDown + "\r")
	assert.NilError(t, err)

	// The execution picker is ready once an execution row has rendered.
	_, err = console.ExpectString("Execution 1")
	assert.NilError(t, err)
}

// startRunGetInteractive launches "run get" with no run ID in interactive mode,
// pinning the project and branch so the flow does not depend on a git remote.
func startRunGetInteractive(t *testing.T, env *testenv.TestEnv) *expect.Console {
	t.Helper()
	return startRunGetInteractiveIn(t, env, t.TempDir())
}

// startRunGetInteractiveIn is startRunGetInteractive in a given working
// directory, for the tests that assert on what the flow wrote to disk.
func startRunGetInteractiveIn(t *testing.T, env *testenv.TestEnv, workDir string) *expect.Console {
	t.Helper()
	return binary.RunCLIInteractive(t, binary.RunOpts{
		Binary:  binaryPath,
		Args:    []string{"run", "get", "--project", testSlug, "--branch", "main"},
		Env:     env.Environ(),
		WorkDir: workDir,
	})
}

// Because the whole flow is one long-lived bubbletea program, its renderer
// diffs against the previous frame: a changed title line (e.g. "Select a run" →
// "Select a workflow") is emitted as a partial update and never appears
// contiguously in the PTY stream. The picker option lines, however, differ
// wholesale between stages and so are rewritten in full — so these tests assert
// on option text and final output, matching the title only on the first frame.

// TestRunGet_Interactive_SelectStep drills run → workflow → job and lands on the
// step picker, whose cursor defaults to the first failed step. Selecting it
// prints that step's raw output after the program exits.
func TestRunGet_Interactive_SelectStep(t *testing.T) {
	env := setupRunGetInteractiveFake(t)
	console := startRunGetInteractive(t, env)
	drillToStepPicker(t, console)

	// The cursor defaults to the first failed step ("run tests"); select it.
	_, err := console.Send("\r")
	assert.NilError(t, err)

	// Its output streams into the pager.
	_, err = console.ExpectString("FAILURE: 2 tests failed")
	assert.NilError(t, err)

	// esc returns to the step picker, resuming on the same step.
	_, err = console.Send(keyEsc)
	assert.NilError(t, err)
	_, err = console.ExpectString("Spin up environment")
	assert.NilError(t, err)

	// ctrl+c quits the flow.
	_, err = console.Send(keyCtrlC)
	assert.NilError(t, err)
}

// TestRunGet_Interactive_JobReport picks the "Job report (summary)" option at the
// top of the step picker, which pages the short job summary in-flow. The summary
// lists the workflow ID, which the full output report does not — so it confirms
// the summary (not the full report) was shown. ctrl+c then quits.
func TestRunGet_Interactive_JobReport(t *testing.T) {
	env := setupRunGetInteractiveFake(t)
	console := startRunGetInteractive(t, env)
	drillToStepPicker(t, console)

	// "Job report (summary)" is the first of the leading job-wide options.
	_, err := console.Send(keyTop + "\r")
	assert.NilError(t, err)

	_, err = console.ExpectString(irunWfID)
	assert.NilError(t, err)

	// The summary is paged in-flow, so the program is still running; ctrl+c quits.
	_, err = console.Send(keyCtrlC)
	assert.NilError(t, err)
}

// TestRunGet_Interactive_FullOutputReport picks the "Full job report" option,
// which pages every step's rendered output in-flow. ctrl+c then quits.
func TestRunGet_Interactive_FullOutputReport(t *testing.T) {
	env := setupRunGetInteractiveFake(t)
	console := startRunGetInteractive(t, env)
	drillToStepPicker(t, console)

	// "Full job report (including step output)" is the second option.
	_, err := console.Send(keyTop + keyDown + "\r")
	assert.NilError(t, err)

	_, err = console.ExpectString("FAILURE: 2 tests failed")
	assert.NilError(t, err)

	// The report is paged in-flow, so the program is still running; ctrl+c quits.
	_, err = console.Send(keyCtrlC)
	assert.NilError(t, err)
}

// TestRunGet_Interactive_QueuedJobReport drills into a job that has not started —
// one the jobs list optimistically calls "started" with no started_at (see
// setupRunGetInteractiveFake). The row must read "(queued)" rather than draw the
// running dot, and since the job has no steps the flow pages its job report
// in-flow: esc returns to the job picker instead of the program quitting to print
// the report.
func TestRunGet_Interactive_QueuedJobReport(t *testing.T) {
	env := setupRunGetInteractiveFake(t)
	console := startRunGetInteractive(t, env)

	_, err := console.ExpectString("Select a run")
	assert.NilError(t, err)
	_, err = console.Send("\r")
	assert.NilError(t, err)

	_, err = console.ExpectString("build")
	assert.NilError(t, err)
	_, err = console.Send(keyDown + "\r") // skip "see all workflows"
	assert.NilError(t, err)

	// Pick "publish": past "all jobs in workflow", "run-tests" and "deploy".
	_, err = console.ExpectString("publish (queued)")
	assert.NilError(t, err)
	_, err = console.Send(keyDown + keyDown + keyDown + "\r")
	assert.NilError(t, err)

	// The job report is paged in-flow; it carries the job's own UUID.
	_, err = console.ExpectString(irunJob3ID)
	assert.NilError(t, err)

	// esc returns to the job picker, which rewrites its rows in full.
	_, err = console.Send(keyEsc)
	assert.NilError(t, err)
	_, err = console.ExpectString("publish (queued)")
	assert.NilError(t, err)

	// The flow is still running, so ctrl+c quits.
	_, err = console.Send(keyCtrlC)
	assert.NilError(t, err)
}

// TestRunGet_Interactive_FailedTests picks the "Failed tests" meta option, then
// selects the one failed test and reads its message in the pager.
func TestRunGet_Interactive_FailedTests(t *testing.T) {
	env := setupRunGetInteractiveFake(t)
	console := startRunGetInteractive(t, env)
	drillToStepPicker(t, console)

	// "Failed tests" is the third option.
	_, err := console.Send(keyTop + keyDown + keyDown + "\r")
	assert.NilError(t, err)

	// The failed-test picker lists the one failing test (passing tests excluded).
	_, err = console.ExpectString("TestThatFailed (pkg/foo)")
	assert.NilError(t, err)
	_, err = console.Send("\r")
	assert.NilError(t, err)

	// Its message opens in the pager.
	_, err = console.ExpectString("assertion failed: want 1 got 2")
	assert.NilError(t, err)

	// ctrl+c quits the flow from the pager.
	_, err = console.Send(keyCtrlC)
	assert.NilError(t, err)
}

// TestRunGet_Interactive_ResourceUsage picks the "Resource usage" meta option and
// confirms the CPU and memory charts page in-flow. It is the fourth of the
// leading job-wide options.
func TestRunGet_Interactive_ResourceUsage(t *testing.T) {
	env := setupRunGetInteractiveFake(t)
	console := startRunGetInteractive(t, env)
	drillToStepPicker(t, console)

	_, err := console.Send(keyTop + keyDown + keyDown + keyDown + "\r")
	assert.NilError(t, err)

	// The job saturated its 4 cores, which only the usage report says.
	_, err = console.ExpectString("100%")
	assert.NilError(t, err)

	// The report is paged in-flow, so the program is still running; ctrl+c quits.
	_, err = console.Send(keyCtrlC)
	assert.NilError(t, err)
}

// TestRunGet_Interactive_ParallelExecution drills into a job with parallelism > 1,
// which inserts an execution picker before the step picker. The execution cursor
// defaults to the failed execution; its step picker then defaults to the failed
// step, whose output is printed.
func TestRunGet_Interactive_ParallelExecution(t *testing.T) {
	env := setupRunGetInteractiveFake(t)
	console := startRunGetInteractive(t, env)
	drillToExecutionPicker(t, console)

	// Cursor defaults to the failed Execution 1; select it.
	_, err := console.Send("\r")
	assert.NilError(t, err)

	// The step picker is scoped to execution 1 and has no summary options (those
	// live on the execution picker); its cursor defaults to the failed step.
	_, err = console.ExpectString("deploy [exit: 1]")
	assert.NilError(t, err)
	_, err = console.Send("\r")
	assert.NilError(t, err)

	// The step's output streams into the pager.
	_, err = console.ExpectString("deploy failed")
	assert.NilError(t, err)

	// ctrl+c quits the flow from the pager.
	_, err = console.Send(keyCtrlC)
	assert.NilError(t, err)
}

// TestRunGet_Interactive_Artifacts drives the artifact browser end to end against
// the real binary: it filters with "/", downloads a directory to ./artifacts, and
// views a file in the pager. Artifacts are the fifth of the leading job-wide
// options.
//
// Every esc is followed by an ExpectString before the next key is sent: a lone
// ESC arriving immediately before another byte is decoded as alt+<key>, so the
// wait for the repaint is what keeps the two apart.
func TestRunGet_Interactive_Artifacts(t *testing.T) {
	env := setupRunGetInteractiveFake(t)
	workDir := t.TempDir()
	console := startRunGetInteractiveIn(t, env, workDir)
	drillToStepPicker(t, console)

	assert.Assert(t, t.Run("the tree opens at the root, directories first", func(t *testing.T) {
		_, err := console.Send(keyTop + keyDown + keyDown + keyDown + keyDown + "\r")
		assert.NilError(t, err)
		_, err = console.ExpectString("reports/  (2 files)")
		assert.NilError(t, err)
	}))

	assert.Assert(t, t.Run("/ filters recursively, esc clears it", func(t *testing.T) {
		_, err := console.Send("/xml")
		assert.NilError(t, err)
		_, err = console.ExpectString("reports/junit/results.xml")
		assert.NilError(t, err)
		_, err = console.Send(keyEsc)
		assert.NilError(t, err)
		_, err = console.ExpectString("coverage.out")
		assert.NilError(t, err)
	}))

	assert.Assert(t, t.Run("d asks, then takes every file under the directory", func(t *testing.T) {
		_, err := console.Send("d")
		assert.NilError(t, err)
		_, err = console.ExpectString("[y/N]")
		assert.NilError(t, err)
		_, err = console.Send("y")
		assert.NilError(t, err)
		_, err = console.ExpectString("Downloaded 2 files")
		assert.NilError(t, err)
	}))

	assert.Assert(t, t.Run("a text file opens in the pager", func(t *testing.T) {
		_, err := console.Send("\r")
		assert.NilError(t, err)
		_, err = console.ExpectString("summary.txt")
		assert.NilError(t, err)
		_, err = console.Send(keyDown + "\r")
		assert.NilError(t, err)
		_, err = console.ExpectString("2 failed")
		assert.NilError(t, err)
	}))

	assert.Assert(t, t.Run("esc leaves the pager for the browser, still inside reports/", func(t *testing.T) {
		_, err := console.Send(keyEsc)
		assert.NilError(t, err)
		_, err = console.ExpectString("junit/  (1 file)")
		assert.NilError(t, err)
		_, err = console.Send(keyCtrlC)
		assert.NilError(t, err)
	}))

	t.Run("both files landed under ./artifacts, keeping their artifact paths", func(t *testing.T) {
		body, err := os.ReadFile(filepath.Join(workDir, "artifacts", "reports", "junit", "results.xml"))
		assert.NilError(t, err)
		assert.Check(t, cmp.Equal(string(body), "<testsuite/>\n"))

		body, err = os.ReadFile(filepath.Join(workDir, "artifacts", "reports", "summary.txt"))
		assert.NilError(t, err)
		assert.Check(t, cmp.Equal(string(body), "2 failed\n"))
	})
}

// TestRunGet_Interactive_ArtifactImage confirms an image artifact is rendered in
// the terminal by the real binary: the footer names the format and pixel size, and
// the frame carries block glyphs rather than the file's bytes.
func TestRunGet_Interactive_ArtifactImage(t *testing.T) {
	env := setupRunGetInteractiveFake(t)
	console := startRunGetInteractive(t, env)
	drillToStepPicker(t, console)

	assert.Assert(t, t.Run("open the artifact browser", func(t *testing.T) {
		_, err := console.Send(keyTop + keyDown + keyDown + keyDown + keyDown + "\r")
		assert.NilError(t, err)
		_, err = console.ExpectString("screenshots/  (1 file)")
		assert.NilError(t, err)
	}))

	assert.Assert(t, t.Run("filter to the image and open it", func(t *testing.T) {
		// The filtered row is a file, so one enter commits the pattern and the next
		// views it.
		_, err := console.Send("/png")
		assert.NilError(t, err)
		_, err = console.ExpectString("screenshots/login.png")
		assert.NilError(t, err)
		_, err = console.Send("\r\r")
		assert.NilError(t, err)
	}))

	t.Run("the pager footer names the format and pixel size", func(t *testing.T) {
		_, err := console.ExpectString("png 120×60")
		assert.NilError(t, err)
		_, err = console.Send(keyCtrlC)
		assert.NilError(t, err)
	})
}

// gradientPNG encodes a w×h gradient PNG, so a rendering has something to vary
// over rather than one flat color.
func gradientPNG(t *testing.T, w, h int) []byte {
	t.Helper()
	img := image.NewRGBA(image.Rect(0, 0, w, h))
	for y := range h {
		for x := range w {
			img.Set(x, y, color.RGBA{R: uint8(x * 255 / w), G: uint8(y * 255 / h), B: 90, A: 255})
		}
	}
	var buf bytes.Buffer
	assert.NilError(t, png.Encode(&buf, img))
	return buf.Bytes()
}

// TestRunGet_Interactive_ParallelJobReport confirms the job summaries live on the
// execution picker for a parallel job: picking "Job report (summary)" there
// prints the short job summary (which lists the workflow ID).
func TestRunGet_Interactive_ParallelJobReport(t *testing.T) {
	env := setupRunGetInteractiveFake(t)
	console := startRunGetInteractive(t, env)
	drillToExecutionPicker(t, console)

	// "Job report (summary)" is the first of the leading job-wide options.
	_, err := console.Send(keyTop + "\r")
	assert.NilError(t, err)

	_, err = console.ExpectString(irunWfID)
	assert.NilError(t, err)

	// The summary is paged in-flow, so the program is still running; ctrl+c quits.
	_, err = console.Send(keyCtrlC)
	assert.NilError(t, err)
}

// TestRunGet_Interactive_AllWorkflows picks a run then chooses "see all
// workflows", which pages the same run summary as "run get <id>" — but in an
// in-flow pager, so ctrl+c is needed to quit rather than the summary printing and
// the program exiting on its own.
func TestRunGet_Interactive_AllWorkflows(t *testing.T) {
	env := setupRunGetInteractiveFake(t)
	segment := fakeSegmentEnv(t, env)
	console := startRunGetInteractive(t, env)

	_, err := console.ExpectString("Select a run")
	assert.NilError(t, err)
	_, err = console.Send("\r")
	assert.NilError(t, err)

	_, err = console.ExpectString("See all workflows")
	assert.NilError(t, err)
	_, err = console.Send("\r") // "see all workflows" is the first option
	assert.NilError(t, err)

	// The run summary carries the run UUID, which never appears in the pickers.
	_, err = console.ExpectString(irunRun1ID)
	assert.NilError(t, err)

	// The summary is paged in-flow, so the program is still running; ctrl+c quits.
	_, err = console.Send(keyCtrlC)
	assert.NilError(t, err)

	t.Run("records the paged run's telemetry", func(t *testing.T) {
		props := awaitCommandProps(t, segment)
		assert.Check(t, cmp.Equal(props["run_id_hash"], sha256Hex(irunRun1ID)))
		assert.Check(t, cmp.Equal(props["run_status"], "succeeded"))
	})
}

// TestRunGet_Interactive_Back exercises esc as back-navigation: from the
// workflow picker, esc returns to the run picker (it does not quit). After
// re-selecting, choosing "all jobs in workflow" pages the workflow summary
// in-flow (ctrl+c then quits).
func TestRunGet_Interactive_Back(t *testing.T) {
	env := setupRunGetInteractiveFake(t)
	console := startRunGetInteractive(t, env)

	_, err := console.ExpectString("Select a run")
	assert.NilError(t, err)
	_, err = console.Send("\r")
	assert.NilError(t, err)

	// At the workflow picker, esc goes back to the run picker.
	_, err = console.ExpectString("See all workflows")
	assert.NilError(t, err)
	_, err = console.Send(keyEsc)
	assert.NilError(t, err)

	// The run picker is shown again rather than the program exiting; its option
	// lines are rewritten in full, so the run row reappears.
	_, err = console.ExpectString("[main] abc1234")
	assert.NilError(t, err)
	_, err = console.Send("\r")
	assert.NilError(t, err)

	// Back at the workflow picker, pick the build workflow this time.
	_, err = console.ExpectString("build")
	assert.NilError(t, err)
	_, err = console.Send(keyDown + "\r")
	assert.NilError(t, err)

	// Choose "all jobs in workflow", which prints the workflow summary.
	_, err = console.ExpectString("All jobs in workflow")
	assert.NilError(t, err)
	_, err = console.Send("\r")
	assert.NilError(t, err)

	// The workflow summary carries the workflow UUID.
	_, err = console.ExpectString(irunWfID)
	assert.NilError(t, err)

	// The summary is paged in-flow, so the program is still running; ctrl+c quits.
	_, err = console.Send(keyCtrlC)
	assert.NilError(t, err)
}

// TestRunGet_Interactive_SwitchBranch toggles the run picker from the current
// branch (main) to "all branches": the feature-branch run, hidden while scoped
// to main, appears once the search is unfiltered. The switch key is the
// platform's binding — shift+tab normally, plain Tab on Windows, where the
// ConPTY/ultraviolet input stack does not deliver shift+tab.
func TestRunGet_Interactive_SwitchBranch(t *testing.T) {
	env := setupRunGetInteractiveFake(t)
	console := startRunGetInteractive(t, env)

	// Scoped to main: the main run shows, the feature run does not yet.
	_, err := console.ExpectString("[main] abc1234")
	assert.NilError(t, err)

	// Cycle main → all branches (no default branch is known here; the cycle is
	// main → all branches → my runs), re-fetching without a branch filter.
	switchSeq := "\x1b[Z" // shift+tab (CSI Z)
	if runtime.GOOS == "windows" {
		switchSeq = "\t" // Windows binds plain Tab
	}
	_, err = console.Send(switchSeq)
	assert.NilError(t, err)

	// The feature-branch run is now listed.
	_, err = console.ExpectString("[feature] facefee")
	assert.NilError(t, err)

	// esc on the first picker quits, so the program exits cleanly.
	_, err = console.Send(keyEsc)
	assert.NilError(t, err)
}

// TestRunGet_Interactive_SwitchToMyRuns cycles the run picker past "all branches"
// to the "my runs" scope, which lists the authenticated user's runs across all
// projects (via GET /api/v3/runs?filter[user_id]=me) rather than filtering by
// branch. The cross-project run — hidden under both branch scopes — appears once
// the scope reaches "my runs".
func TestRunGet_Interactive_SwitchToMyRuns(t *testing.T) {
	env := setupRunGetInteractiveFake(t)
	console := startRunGetInteractive(t, env)

	// Scoped to main: the main run shows, the my-runs entry does not yet.
	_, err := console.ExpectString("[main] abc1234")
	assert.NilError(t, err)

	switchSeq := "\x1b[Z" // shift+tab (CSI Z)
	if runtime.GOOS == "windows" {
		switchSeq = "\t" // Windows binds plain Tab
	}
	// main → all branches → my runs.
	_, err = console.Send(switchSeq)
	assert.NilError(t, err)
	_, err = console.ExpectString("[feature] facefee")
	assert.NilError(t, err)
	_, err = console.Send(switchSeq)
	assert.NilError(t, err)

	// The user's cross-project run is now listed, its project (the "org/repo" slug
	// from its repository URL) folded into the ref bracket as "[project:branch]".
	// (The picker title also names the scope "[my runs]", asserted in the ui
	// package's flow test — the PTY renderer diffs the title line so it does not
	// appear contiguously here.)
	_, err = console.ExpectString("[testorg/testrepo:mine] cafed00")
	assert.NilError(t, err)

	// esc on the first picker quits, so the program exits cleanly.
	_, err = console.Send(keyEsc)
	assert.NilError(t, err)
}

// TestRunGet_Interactive_NoProject runs "run get" interactively with neither a
// --project flag nor a resolvable git remote (a bare temp dir). Rather than
// erroring that no project could be inferred, the flow falls back to the
// cross-project "my runs" scope and opens directly on the user's runs.
func TestRunGet_Interactive_NoProject(t *testing.T) {
	env := setupRunGetInteractiveFake(t)
	console := binary.RunCLIInteractive(t, binary.RunOpts{
		Binary:  binaryPath,
		Args:    []string{"run", "get"},
		Env:     env.Environ(),
		WorkDir: t.TempDir(), // not a git repo → detection fails
	})

	// The picker opens straight on the user's cross-project runs, its project
	// folded into the ref bracket as "[project:branch]".
	_, err := console.ExpectString("[testorg/testrepo:mine] cafed00")
	assert.NilError(t, err)

	// esc on the first picker quits, so the program exits cleanly.
	_, err = console.Send(keyEsc)
	assert.NilError(t, err)
}

// TestRunGet_Interactive_ProjectNoBranch runs the interactive picker with
// --project but no --branch, outside a git repo. It must not require a remote:
// the branch defaults to main, so the project's main-branch runs load directly.
func TestRunGet_Interactive_ProjectNoBranch(t *testing.T) {
	env := setupRunGetInteractiveFake(t)
	console := binary.RunCLIInteractive(t, binary.RunOpts{
		Binary:  binaryPath,
		Args:    []string{"run", "get", "--project", testSlug},
		Env:     env.Environ(),
		WorkDir: t.TempDir(), // not a git repo → must not be required
	})

	// The defaulted main branch's run loads (not the feature-branch one).
	_, err := console.ExpectString("[main] abc1234")
	assert.NilError(t, err)

	// esc on the first picker quits, so the program exits cleanly.
	_, err = console.Send(keyEsc)
	assert.NilError(t, err)
}

// TestRunGet_Interactive_FilterStatus presses "s" to narrow the run picker by
// pipeline status. The first status in the cycle is "canceled", which no
// main-branch run has, so the picker keeps its list and shows the empty-status
// note — confirming "s" issues a status-filtered fetch (the fake filters on
// pipeline.status).
func TestRunGet_Interactive_FilterStatus(t *testing.T) {
	env := setupRunGetInteractiveFake(t)
	segment := fakeSegmentEnv(t, env)
	console := startRunGetInteractive(t, env)

	_, err := console.ExpectString("[main] abc1234")
	assert.NilError(t, err)

	// all statuses → canceled (no canceled runs on main). Match a contiguous
	// slice of the note: the PTY renderer rewrites the line char-by-char and may
	// splice escape sequences between the first letters ("N\x1b[4ho canceled…").
	_, err = console.Send("s")
	assert.NilError(t, err)
	_, err = console.ExpectString("canceled runs on main")
	assert.NilError(t, err)

	// esc on the first picker quits, so the program exits cleanly.
	_, err = console.Send(keyEsc)
	assert.NilError(t, err)

	t.Run("records no run props", func(t *testing.T) {
		props := awaitCommandProps(t, segment)
		for _, key := range []string{"run_id_hash", "run_status"} {
			_, ok := props[key]
			assert.Check(t, !ok, "%s must be absent: %v", key, props)
		}
		assert.Check(t, cmp.Equal(props["exit_code"], float64(0)))
	})
}

// TestRunGet_Interactive_FilterStatusMyRuns filters the cross-project "my runs"
// scope by status. That scope lists via GET /api/v3/runs, which has no status
// filter — the CLI converts the status to filter[phase]/filter[current_outcome]
// (apiclient.StatusPhaseOutcome). The only user run succeeded, so filtering to
// "canceled" empties the list, exercising that conversion end-to-end.
func TestRunGet_Interactive_FilterStatusMyRuns(t *testing.T) {
	env := setupRunGetInteractiveFake(t)
	console := startRunGetInteractive(t, env)

	_, err := console.ExpectString("[main] abc1234")
	assert.NilError(t, err)

	switchSeq := "\x1b[Z" // shift+tab (CSI Z)
	if runtime.GOOS == "windows" {
		switchSeq = "\t" // Windows binds plain Tab
	}
	// main → all branches → my runs.
	_, err = console.Send(switchSeq)
	assert.NilError(t, err)
	_, err = console.ExpectString("[feature] facefee")
	assert.NilError(t, err)
	_, err = console.Send(switchSeq)
	assert.NilError(t, err)
	_, err = console.ExpectString("[testorg/testrepo:mine] cafed00")
	assert.NilError(t, err)

	// my runs, all statuses → canceled: the one user run succeeded, so the
	// phase=ended/current_outcome=canceled filter matches nothing.
	_, err = console.Send("s")
	assert.NilError(t, err)
	_, err = console.ExpectString("canceled runs in my runs")
	assert.NilError(t, err)

	_, err = console.Send(keyEsc)
	assert.NilError(t, err)
}

// --- run list (V3 search) ---

func TestRunList(t *testing.T) {
	fake := fakes.NewCircleCI(t)
	slug := watchSlug
	addProjectBySlug(fake, slug, runTestProjectID)
	fake.AddRunV3("e0000000-0000-4000-8000-000000000001", runTestProjectID, fakeRunV3("e0000000-0000-4000-8000-000000000001", runTestProjectID, "ended", "succeeded", "main", "abc1234def5678"))
	fake.AddRunV3("e0000000-0000-4000-8000-000000000002", runTestProjectID, fakeRunV3("e0000000-0000-4000-8000-000000000002", runTestProjectID, "ended", "failed", "feature", "deadbeef12345678"))
	fake.AddRunV3("e0000000-0000-4000-8000-000000000003", runTestProjectID, fakeRunV3("e0000000-0000-4000-8000-000000000003", runTestProjectID, "ended", "succeeded", "main", "1111111122222222"))

	env := testenv.New(t)
	env.Token = testToken
	env.CircleCIURL = fake.URL()

	result := binary.RunCLI(t, binary.RunOpts{
		Binary:  binaryPath,
		Args:    []string{"run", "list", "--project", slug},
		Env:     env.Environ(),
		WorkDir: t.TempDir(),
	})

	assert.Equal(t, result.ExitCode, 0, "stderr: %s", result.Stderr)
	assert.Check(t, golden.String(result.Stdout, t.Name()+".txt"))
}

// TestRunList_TZ checks that the table shows created times in the zone TZ
// names, while --json stays RFC 3339 in UTC whatever the zone.
func TestRunList_TZ(t *testing.T) {
	fake := fakes.NewCircleCI(t)
	slug := watchSlug
	addProjectBySlug(fake, slug, runTestProjectID)
	fake.AddRunV3("e0000000-0000-4000-8000-000000000001", runTestProjectID, fakeRunV3("e0000000-0000-4000-8000-000000000001", runTestProjectID, "ended", "succeeded", "main", "abc1234def5678"))

	env := testenv.New(t)
	env.Token = testToken
	env.CircleCIURL = fake.URL()
	env.Extra["TZ"] = "America/New_York"

	t.Run("table uses the local zone", func(t *testing.T) {
		result := binary.RunCLI(t, binary.RunOpts{
			Binary:  binaryPath,
			Args:    []string{"run", "list", "--project", slug},
			Env:     env.Environ(),
			WorkDir: t.TempDir(),
		})
		assert.Equal(t, result.ExitCode, 0, "stderr: %s", result.Stderr)
		assert.Check(t, golden.String(result.Stdout, t.Name()+".txt"))
	})

	t.Run("json stays in UTC", func(t *testing.T) {
		result := binary.RunCLI(t, binary.RunOpts{
			Binary:  binaryPath,
			Args:    []string{"run", "list", "--project", slug, "--json"},
			Env:     env.Environ(),
			WorkDir: t.TempDir(),
		})
		assert.Equal(t, result.ExitCode, 0, "stderr: %s", result.Stderr)
		var out []map[string]any
		assert.NilError(t, json.Unmarshal([]byte(result.Stdout), &out))
		assert.Assert(t, cmp.Len(out, 1))
		assert.Check(t, cmp.Equal(out[0]["created_at"], "2020-01-01T12:00:00Z"))
	})
}

// TestRunList_NoVCS covers a run that resolved no commit — e.g. a not_run run
// whose config could not be fetched. The Ref and Revision cells should show "-"
// rather than blank, and the status should read "not run".
func TestRunList_NoVCS(t *testing.T) {
	fake := fakes.NewCircleCI(t)
	slug := watchSlug
	addProjectBySlug(fake, slug, runTestProjectID)
	fake.AddRunV3("e0000000-0000-4000-8000-000000000001", runTestProjectID, fakeRunV3("e0000000-0000-4000-8000-000000000001", runTestProjectID, "ended", "not_run", "", ""))

	env := testenv.New(t)
	env.Token = testToken
	env.CircleCIURL = fake.URL()

	result := binary.RunCLI(t, binary.RunOpts{
		Binary:  binaryPath,
		Args:    []string{"run", "list", "--project", slug},
		Env:     env.Environ(),
		WorkDir: t.TempDir(),
	})

	assert.Equal(t, result.ExitCode, 0, "stderr: %s", result.Stderr)
	assert.Check(t, strings.Contains(result.Stdout, "not run"), "status should read 'not run': %s", result.Stdout)
	assert.Check(t, strings.Contains(result.Stdout, " - "), "empty ref/revision cells should show '-': %s", result.Stdout)
	assert.Check(t, golden.String(result.Stdout, t.Name()+".txt"))
}

func TestRunList_Tag(t *testing.T) {
	fake := fakes.NewCircleCI(t)
	slug := watchSlug
	addProjectBySlug(fake, slug, runTestProjectID)
	fake.AddRunV3("e0000000-0000-4000-8000-000000000001", runTestProjectID, fakeRunV3("e0000000-0000-4000-8000-000000000001", runTestProjectID, "ended", "succeeded", "main", "abc1234def5678"))
	fake.AddRunV3("e0000000-0000-4000-8000-000000000002", runTestProjectID, fakeRunV3Tag("e0000000-0000-4000-8000-000000000002", runTestProjectID, "ended", "succeeded", "v1.2.3", "deadbeef12345678"))

	env := testenv.New(t)
	env.Token = testToken
	env.CircleCIURL = fake.URL()

	result := binary.RunCLI(t, binary.RunOpts{
		Binary:  binaryPath,
		Args:    []string{"run", "list", "--project", slug},
		Env:     env.Environ(),
		WorkDir: t.TempDir(),
	})

	assert.Equal(t, result.ExitCode, 0, "stderr: %s", result.Stderr)
	assert.Check(t, strings.Contains(result.Stdout, "🏷 v1.2.3"))
	assert.Check(t, golden.String(result.Stdout, t.Name()+".txt"))
}

func TestRunList_Tag_JSON(t *testing.T) {
	fake := fakes.NewCircleCI(t)
	slug := watchSlug
	addProjectBySlug(fake, slug, runTestProjectID)
	fake.AddRunV3("e0000000-0000-4000-8000-000000000002", runTestProjectID, fakeRunV3Tag("e0000000-0000-4000-8000-000000000002", runTestProjectID, "ended", "succeeded", "v1.2.3", "deadbeef12345678"))

	env := testenv.New(t)
	env.Token = testToken
	env.CircleCIURL = fake.URL()

	result := binary.RunCLI(t, binary.RunOpts{
		Binary:  binaryPath,
		Args:    []string{"run", "list", "--project", slug, "--json"},
		Env:     env.Environ(),
		WorkDir: t.TempDir(),
	})

	assert.Equal(t, result.ExitCode, 0, "stderr: %s", result.Stderr)

	var out []map[string]any
	err := json.Unmarshal([]byte(result.Stdout), &out)
	assert.NilError(t, err)
	assert.Check(t, cmp.Len(out, 1))
	assert.Check(t, cmp.Equal(out[0]["tag"], "v1.2.3"))
	_, hasBranch := out[0]["branch"]
	assert.Check(t, !hasBranch) // omitempty: tag runs carry no branch
}

func TestRunList_Color(t *testing.T) {
	fake := fakes.NewCircleCI(t)
	slug := watchSlug
	addProjectBySlug(fake, slug, runTestProjectID)
	fake.AddRunV3("e0000000-0000-4000-8000-000000000001", runTestProjectID, fakeRunV3("e0000000-0000-4000-8000-000000000001", runTestProjectID, "ended", "succeeded", "main", "abc1234def5678"))
	fake.AddRunV3("e0000000-0000-4000-8000-000000000002", runTestProjectID, fakeRunV3("e0000000-0000-4000-8000-000000000002", runTestProjectID, "ended", "failed", "feature", "deadbeef12345678"))
	fake.AddRunV3("e0000000-0000-4000-8000-000000000003", runTestProjectID, fakeRunV3("e0000000-0000-4000-8000-000000000003", runTestProjectID, "ended", "succeeded", "main", "1111111122222222"))

	env := testenv.New(t)
	env.Token = testToken
	env.CircleCIURL = fake.URL()

	result := binary.RunCLI(t, binary.RunOpts{
		Binary:  binaryPath,
		Args:    []string{"run", "list", "--project", slug},
		Env:     env.Environ(),
		WorkDir: t.TempDir(),
		TTY:     true,
	})

	assert.Equal(t, result.ExitCode, 0)
	assert.Check(t, golden.String(result.Stdout, t.Name()+".txt"))
}

func TestRunList_Limit(t *testing.T) {
	fake := fakes.NewCircleCI(t)
	slug := watchSlug
	addProjectBySlug(fake, slug, runTestProjectID)
	fake.AddRunV3("e0000000-0000-4000-8000-000000000001", runTestProjectID, fakeRunV3("e0000000-0000-4000-8000-000000000001", runTestProjectID, "ended", "succeeded", "main", "abc1234def5678"))
	fake.AddRunV3("e0000000-0000-4000-8000-000000000002", runTestProjectID, fakeRunV3("e0000000-0000-4000-8000-000000000002", runTestProjectID, "ended", "succeeded", "main", "deadbeef12345678"))
	fake.AddRunV3("e0000000-0000-4000-8000-000000000003", runTestProjectID, fakeRunV3("e0000000-0000-4000-8000-000000000003", runTestProjectID, "ended", "succeeded", "main", "1111111122222222"))

	env := testenv.New(t)
	env.Token = testToken
	env.CircleCIURL = fake.URL()

	result := binary.RunCLI(t, binary.RunOpts{
		Binary:  binaryPath,
		Args:    []string{"run", "list", "--project", slug, "--limit", "2"},
		Env:     env.Environ(),
		WorkDir: t.TempDir(),
	})

	assert.Equal(t, result.ExitCode, 0, "stderr: %s", result.Stderr)
	assert.Check(t, golden.String(result.Stdout, t.Name()+".txt"))
}

func TestRunList_Limit_Color(t *testing.T) {
	fake := fakes.NewCircleCI(t)
	slug := watchSlug
	addProjectBySlug(fake, slug, runTestProjectID)
	fake.AddRunV3("e0000000-0000-4000-8000-000000000001", runTestProjectID, fakeRunV3("e0000000-0000-4000-8000-000000000001", runTestProjectID, "ended", "succeeded", "main", "abc1234def5678"))
	fake.AddRunV3("e0000000-0000-4000-8000-000000000002", runTestProjectID, fakeRunV3("e0000000-0000-4000-8000-000000000002", runTestProjectID, "ended", "succeeded", "main", "deadbeef12345678"))
	fake.AddRunV3("e0000000-0000-4000-8000-000000000003", runTestProjectID, fakeRunV3("e0000000-0000-4000-8000-000000000003", runTestProjectID, "ended", "succeeded", "main", "1111111122222222"))

	env := testenv.New(t)
	env.Token = testToken
	env.CircleCIURL = fake.URL()

	result := binary.RunCLI(t, binary.RunOpts{
		Binary:  binaryPath,
		Args:    []string{"run", "list", "--project", slug, "--limit", "2"},
		Env:     env.Environ(),
		WorkDir: t.TempDir(),
		TTY:     true,
	})

	assert.Equal(t, result.ExitCode, 0)
	assert.Check(t, golden.String(result.Stdout, t.Name()+".txt"))
}

func TestRunList_JSON(t *testing.T) {
	fake := fakes.NewCircleCI(t)
	slug := watchSlug
	addProjectBySlug(fake, slug, runTestProjectID)
	fake.AddRunV3("e0000000-0000-4000-8000-000000000001", runTestProjectID, fakeRunV3("e0000000-0000-4000-8000-000000000001", runTestProjectID, "ended", "succeeded", "main", "abc1234def5678"))
	fake.AddRunV3("e0000000-0000-4000-8000-000000000002", runTestProjectID, fakeRunV3("e0000000-0000-4000-8000-000000000002", runTestProjectID, "ended", "failed", "feature", "deadbeef12345678"))

	env := testenv.New(t)
	env.Token = testToken
	env.CircleCIURL = fake.URL()

	result := binary.RunCLI(t, binary.RunOpts{
		Binary:  binaryPath,
		Args:    []string{"run", "list", "--project", slug, "--json"},
		Env:     env.Environ(),
		WorkDir: t.TempDir(),
	})

	assert.Equal(t, result.ExitCode, 0, "stderr: %s", result.Stderr)

	var out []map[string]any
	err := json.Unmarshal([]byte(result.Stdout), &out)
	assert.NilError(t, err)
	assert.Check(t, cmp.Len(out, 2))
	assert.Check(t, cmp.Equal(out[0]["id"], "e0000000-0000-4000-8000-000000000001"))
	assert.Check(t, cmp.Equal(out[0]["phase"], "ended"))
	assert.Check(t, cmp.Equal(out[0]["current_outcome"], "succeeded"))
	assert.Check(t, cmp.Equal(out[1]["current_outcome"], "failed"))

	// The JSON carries the full commit detail (the markdown shows only the subject).
	commit := out[0]["commit"].(map[string]any)
	assert.Check(t, cmp.Equal(commit["subject"], "Fix the widget"))
	assert.Check(t, cmp.Equal(commit["author_name"], "Ada Lovelace"))
	assert.Check(t, cmp.Equal(commit["author_login"], "ada"))

	assert.Check(t, golden.String(result.Stdout, t.Name()+".json"))
}

func TestRunList_JSON_Color(t *testing.T) {
	fake := fakes.NewCircleCI(t)
	slug := watchSlug
	addProjectBySlug(fake, slug, runTestProjectID)
	fake.AddRunV3("e0000000-0000-4000-8000-000000000001", runTestProjectID, fakeRunV3("e0000000-0000-4000-8000-000000000001", runTestProjectID, "ended", "succeeded", "main", "abc1234def5678"))
	fake.AddRunV3("e0000000-0000-4000-8000-000000000002", runTestProjectID, fakeRunV3("e0000000-0000-4000-8000-000000000002", runTestProjectID, "ended", "failed", "feature", "deadbeef12345678"))

	env := testenv.New(t)
	env.Token = testToken
	env.CircleCIURL = fake.URL()

	result := binary.RunCLI(t, binary.RunOpts{
		Binary:  binaryPath,
		Args:    []string{"run", "list", "--project", slug, "--json"},
		Env:     env.Environ(),
		WorkDir: t.TempDir(),
		TTY:     true,
	})

	assert.Equal(t, result.ExitCode, 0)
	assert.Check(t, golden.String(result.Stdout, t.Name()+".json"))
}

func TestRunList_WithWarnings(t *testing.T) {
	fake := fakes.NewCircleCI(t)
	slug := watchSlug
	addProjectBySlug(fake, slug, runTestProjectID)

	run1 := fakeRunV3("e0000000-0000-4000-8000-000000000001", runTestProjectID, "ended", "succeeded", "main", "abc1234def5678")
	run1.Warnings = []fakes.RunWarning{{Type: "config_deprecated_syntax", Message: "Deprecated syntax"}}
	fake.AddRunV3("e0000000-0000-4000-8000-000000000001", runTestProjectID, run1)

	run2 := fakeRunV3("e0000000-0000-4000-8000-000000000002", runTestProjectID, "ended", "succeeded", "feature", "deadbeef12345678")
	fake.AddRunV3("e0000000-0000-4000-8000-000000000002", runTestProjectID, run2)

	env := testenv.New(t)
	env.Token = testToken
	env.CircleCIURL = fake.URL()

	result := binary.RunCLI(t, binary.RunOpts{
		Binary:  binaryPath,
		Args:    []string{"run", "list", "--project", slug},
		Env:     env.Environ(),
		WorkDir: t.TempDir(),
	})

	assert.Equal(t, result.ExitCode, 0, "stderr: %s", result.Stderr)
	assert.Check(t, golden.String(result.Stdout, t.Name()+".txt"))
}

func TestRunList_WithWarnings_JSON(t *testing.T) {
	fake := fakes.NewCircleCI(t)
	slug := watchSlug
	addProjectBySlug(fake, slug, runTestProjectID)

	run1 := fakeRunV3("e0000000-0000-4000-8000-000000000001", runTestProjectID, "ended", "succeeded", "main", "abc1234def5678")
	run1.Warnings = []fakes.RunWarning{
		{Type: "config_deprecated_syntax", Message: "Deprecated syntax", URL: "https://circleci.com/docs/deprecations"},
	}
	fake.AddRunV3("e0000000-0000-4000-8000-000000000001", runTestProjectID, run1)

	env := testenv.New(t)
	env.Token = testToken
	env.CircleCIURL = fake.URL()

	result := binary.RunCLI(t, binary.RunOpts{
		Binary:  binaryPath,
		Args:    []string{"run", "list", "--project", slug, "--json"},
		Env:     env.Environ(),
		WorkDir: t.TempDir(),
	})

	assert.Equal(t, result.ExitCode, 0, "stderr: %s", result.Stderr)

	var out []map[string]any
	err := json.Unmarshal([]byte(result.Stdout), &out)
	assert.NilError(t, err)
	assert.Assert(t, cmp.Len(out, 1))
	warns, ok := out[0]["warnings"].([]any)
	assert.Assert(t, ok)
	assert.Assert(t, cmp.Len(warns, 1))
	assert.Check(t, cmp.Equal(warns[0].(map[string]any)["type"], "config_deprecated_syntax"))
	assert.Check(t, cmp.Equal(warns[0].(map[string]any)["message"], "Deprecated syntax"))
	assert.Check(t, cmp.Equal(warns[0].(map[string]any)["url"], "https://circleci.com/docs/deprecations"))
}

func TestRunList_NoToken(t *testing.T) {
	env := testenv.New(t)

	result := binary.RunCLI(t, binary.RunOpts{
		Binary:  binaryPath,
		Args:    []string{"run", "list", "--project", "gh/org/repo"},
		Env:     env.Environ(),
		WorkDir: t.TempDir(),
	})

	assert.Equal(t, result.ExitCode, 3, "stderr: %s", result.Stderr) // ExitAuthError
	assert.Check(t, golden.String(result.Stderr, t.Name()+".stderr.txt"))
}

// TestRunList_PaginatesMultiPage verifies that run list transparently paginates
// when the requested limit exceeds the API's max page size (20). With 25 runs
// in the fake and --limit 25, the client must make two requests and return all
// 25 results — not just the first page of 20.
func TestRunList_PaginatesMultiPage(t *testing.T) {
	fake := fakes.NewCircleCI(t)
	slug := watchSlug
	addProjectBySlug(fake, slug, runTestProjectID)
	for i := 1; i <= 25; i++ {
		id := fmt.Sprintf("e0000000-0000-4000-8000-%012x", i)
		rev := fmt.Sprintf("%016x", i)
		fake.AddRunV3(id, runTestProjectID, fakeRunV3(id, runTestProjectID, "ended", "succeeded", "main", rev))
	}

	env := testenv.New(t)
	env.Token = testToken
	env.CircleCIURL = fake.URL()

	result := binary.RunCLI(t, binary.RunOpts{
		Binary:  binaryPath,
		Args:    []string{"run", "list", "--project", slug, "--limit", "25", "--json"},
		Env:     env.Environ(),
		WorkDir: t.TempDir(),
	})

	assert.Equal(t, result.ExitCode, 0, "stderr: %s", result.Stderr)
	var out []map[string]any
	assert.NilError(t, json.Unmarshal([]byte(result.Stdout), &out))
	assert.Check(t, cmp.Len(out, 25), "expected 25 runs across two pages, got %d", len(out))
	assert.Check(t, cmp.Equal(out[0]["id"], "e0000000-0000-4000-8000-000000000001"))
	assert.Check(t, cmp.Equal(out[24]["id"], "e0000000-0000-4000-8000-000000000019"))
}

// TestRunList_PaginatesExhausted verifies that run list stops fetching pages as
// soon as the server signals there are no more results, even when the requested
// limit has not been reached. With 15 runs and --limit 25, a single page covers
// all results (next is nil) and the client returns 15, not 25.
func TestRunList_PaginatesExhausted(t *testing.T) {
	fake := fakes.NewCircleCI(t)
	slug := watchSlug
	addProjectBySlug(fake, slug, runTestProjectID)
	for i := 1; i <= 15; i++ {
		id := fmt.Sprintf("e0000000-0000-4000-8000-%012x", i)
		rev := fmt.Sprintf("%016x", i)
		fake.AddRunV3(id, runTestProjectID, fakeRunV3(id, runTestProjectID, "ended", "succeeded", "main", rev))
	}

	env := testenv.New(t)
	env.Token = testToken
	env.CircleCIURL = fake.URL()

	result := binary.RunCLI(t, binary.RunOpts{
		Binary:  binaryPath,
		Args:    []string{"run", "list", "--project", slug, "--limit", "25", "--json"},
		Env:     env.Environ(),
		WorkDir: t.TempDir(),
	})

	assert.Equal(t, result.ExitCode, 0, "stderr: %s", result.Stderr)
	var out []map[string]any
	assert.NilError(t, json.Unmarshal([]byte(result.Stdout), &out))
	assert.Check(t, cmp.Len(out, 15), "expected 15 runs (server exhausted before limit), got %d", len(out))
}

// TestRunList_Status checks that --status narrows the list server-side: of a
// newer failed run and an older successful one, only the successful one is
// listed.
func TestRunList_Status(t *testing.T) {
	fake := fakes.NewCircleCI(t)
	slug := watchSlug
	addProjectBySlug(fake, slug, runTestProjectID)
	failedID := "e0000000-0000-4000-8000-0000000000d1"
	successID := "e0000000-0000-4000-8000-0000000000d2"
	fake.AddRunV3(failedID, runTestProjectID, fakeRunV3(failedID, runTestProjectID, "ended", "failed", "main", "deadbeef12345678"))
	fake.AddRunV3(successID, runTestProjectID, fakeRunV3(successID, runTestProjectID, "ended", "succeeded", "main", "abc1234def5678"))

	env := testenv.New(t)
	env.Token = testToken
	env.CircleCIURL = fake.URL()

	result := binary.RunCLI(t, binary.RunOpts{
		Binary:  binaryPath,
		Args:    []string{"run", "list", "--project", slug, "--status", "success"},
		Env:     env.Environ(),
		WorkDir: t.TempDir(),
	})

	assert.Equal(t, result.ExitCode, 0, "stderr: %s", result.Stderr)
	assert.Check(t, golden.String(result.Stdout, t.Name()+".txt"))
	assert.Check(t, !strings.Contains(result.Stdout, failedID), "the failed run must be filtered out")
}

// TestRunList_InvalidStatus checks that an unknown --status value is rejected
// as a bad argument before any API call.
func TestRunList_InvalidStatus(t *testing.T) {
	fake := fakes.NewCircleCI(t)

	env := testenv.New(t)
	env.Token = testToken
	env.CircleCIURL = fake.URL()

	result := binary.RunCLI(t, binary.RunOpts{
		Binary:  binaryPath,
		Args:    []string{"run", "list", "--project", testSlug, "--status", "succeeded"},
		Env:     env.Environ(),
		WorkDir: t.TempDir(),
	})

	assert.Check(t, cmp.Equal(result.ExitCode, 2)) // ExitBadArguments
	assert.Check(t, golden.String(result.Stderr, t.Name()+".stderr.txt"))
	assert.Check(t, cmp.Nil(fake.LastRequest()), "no API call should be made")
}

func TestRunList_CurrentBranch_DetachedHead(t *testing.T) {
	fake := fakes.NewCircleCI(t)

	env := testenv.New(t)
	env.Token = testToken
	env.CircleCIURL = fake.URL()

	dir := t.TempDir()
	initGitRepoWithRemote(t, dir, "https://github.com/myorg/myrepo.git")
	cmd := exec.Command("git", "checkout", "--detach")
	cmd.Dir = dir
	out, err := cmd.CombinedOutput()
	assert.NilError(t, err, "git checkout --detach: %s", out)

	result := binary.RunCLI(t, binary.RunOpts{
		Binary:  binaryPath,
		Args:    []string{"run", "list", "--current-branch"},
		Env:     env.Environ(),
		WorkDir: dir,
	})

	assert.Check(t, cmp.Equal(result.ExitCode, 2)) // ExitBadArguments
	assert.Check(t, golden.String(result.Stderr, t.Name()+".stderr.txt"))
	assert.Check(t, cmp.Nil(fake.LastRequest()), "no API call should be made")
}

// --- arg whitespace trimming (tested via run get; trimming lives in PersistentPreRunE) ---

func TestArgWhitespaceTrimmed(t *testing.T) {
	fake := fakes.NewCircleCI(t)
	runID := getRunID
	wfID := testWfID
	fake.AddRunV3(runID, runTestProjectID, fakeRunV3(runID, runTestProjectID, "ended", "succeeded", "main", "abc1234"))
	fake.AddRunWorkflowsV3(runID, fakeWorkflowV3(wfID, "build", runID, runTestProjectID, "ended", "succeeded"))
	fake.AddWorkflowJobsV3(wfID, fakeJobV3("d0000000-0000-4000-8000-000000000001", "run-tests", wfID, runTestProjectID))

	env := testenv.New(t)
	env.Token = testToken
	env.CircleCIURL = fake.URL()

	for _, arg := range []string{runID + " ", " " + runID, " " + runID + " ", runID + "\t"} {
		result := binary.RunCLI(t, binary.RunOpts{
			Binary:  binaryPath,
			Args:    []string{"run", "get", arg},
			Env:     env.Environ(),
			WorkDir: t.TempDir(),
		})
		assert.Equal(t, result.ExitCode, 0, "arg %q: whitespace should be trimmed; stderr: %s", arg, result.Stderr)
	}
}

// --- run cancel (still V2 for pipeline lookup) ---

func TestRunCancel(t *testing.T) {
	fake := fakes.NewCircleCI(t)
	runID := getRunID
	wfID := "b0000000-0000-4000-8000-00000000c001"
	fake.AddRun(runID, fakeRun(runID, 42, "created", watchSlug, "main"))
	fake.AddRunWorkflowsV3(runID, fakeWorkflowV3(wfID, "build", runID, "a0000000-0000-4000-8000-00000000c001", "started", ""))
	fake.SetCancelResponse(wfID, 202)

	env := testenv.New(t)
	env.Token = testToken
	env.CircleCIURL = fake.URL()

	result := binary.RunCLI(t, binary.RunOpts{
		Binary:  binaryPath,
		Args:    []string{"run", "cancel", "--force", runID},
		Env:     env.Environ(),
		WorkDir: t.TempDir(),
	})

	assert.Equal(t, result.ExitCode, 0, "stderr: %s", result.Stderr)
	assert.Check(t, golden.String(result.Stdout, t.Name()+".txt"))

	t.Run("check request", func(t *testing.T) {
		assert.Check(t, cmp.DeepEqual(fake.LastRequest(), &httprecorder.Request{
			Method: http.MethodPost,
			URL:    url.URL{Path: "/api/v3/workflows/" + wfID + "/cancel"},
			Header: http.Header{
				"Authorization": {"Bearer test-token"},
				"User-Agent":    {httpcl.UserAgent(runtime.GOOS, runtime.GOARCH, "dev", "")},
			},
			Body: new(""),
		}, ignoreCommonHeaders))
	})
}

func TestRunCancel_Started(t *testing.T) {
	fake := fakes.NewCircleCI(t)
	runID := getRunID
	wfID := "b0000000-0000-4000-8000-00000000c002"
	fake.AddRun(runID, fakeRun(runID, 42, "running", watchSlug, "main"))
	fake.AddRunWorkflowsV3(runID, fakeWorkflowV3(wfID, "build", runID, "a0000000-0000-4000-8000-00000000c001", "started", ""))
	fake.SetCancelResponse(wfID, 202)

	env := testenv.New(t)
	env.Token = testToken
	env.CircleCIURL = fake.URL()

	result := binary.RunCLI(t, binary.RunOpts{
		Binary:  binaryPath,
		Args:    []string{"run", "cancel", "--force", runID},
		Env:     env.Environ(),
		WorkDir: t.TempDir(),
	})

	assert.Equal(t, result.ExitCode, 0, "stderr: %s", result.Stderr)
}

func TestRunCancel_RequiresForce(t *testing.T) {
	fake := fakes.NewCircleCI(t)
	runID := getRunID
	fake.AddRun(runID, fakeRun(runID, 42, "created", watchSlug, "main"))

	env := testenv.New(t)
	env.Token = testToken
	env.CircleCIURL = fake.URL()

	result := binary.RunCLI(t, binary.RunOpts{
		Binary:  binaryPath,
		Args:    []string{"run", "cancel", runID},
		Env:     env.Environ(),
		WorkDir: t.TempDir(),
	})

	assert.Equal(t, result.ExitCode, 6, "stderr: %s", result.Stderr) // ExitCancelled
	assert.Check(t, golden.String(result.Stderr, t.Name()+".stderr.txt"))
}

func TestRunCancel_AlreadyDone(t *testing.T) {
	fake := fakes.NewCircleCI(t)
	runID := "5034460f-c7c4-4c43-9457-de07e2029e7c"
	wfID := "b0000000-0000-4000-8000-00000000c003"
	fake.AddRun(runID, fakeRun(runID, 43, "created", watchSlug, "main"))
	fake.AddRunWorkflowsV3(runID, fakeWorkflowV3(wfID, "build", runID, "a0000000-0000-4000-8000-00000000c001", "ended", "succeeded"))

	env := testenv.New(t)
	env.Token = testToken
	env.CircleCIURL = fake.URL()

	result := binary.RunCLI(t, binary.RunOpts{
		Binary:  binaryPath,
		Args:    []string{"run", "cancel", "--force", runID},
		Env:     env.Environ(),
		WorkDir: t.TempDir(),
	})

	assert.Equal(t, result.ExitCode, 2, "stderr: %s", result.Stderr) // ExitBadArguments
	assert.Check(t, golden.String(result.Stderr, t.Name()+".stderr.txt"))
}

func TestRunCancel_NotFound(t *testing.T) {
	fake := fakes.NewCircleCI(t)

	env := testenv.New(t)
	env.Token = testToken
	env.CircleCIURL = fake.URL()

	result := binary.RunCLI(t, binary.RunOpts{
		Binary:  binaryPath,
		Args:    []string{"run", "cancel", "--force", "00000000-0000-0000-0000-000000000000"},
		Env:     env.Environ(),
		WorkDir: t.TempDir(),
	})

	assert.Equal(t, result.ExitCode, 2, "stderr: %s", result.Stderr) // ExitBadArguments (no active workflows)
	assert.Check(t, golden.String(result.Stderr, t.Name()+".stderr.txt"))
}

func TestRunCancel_MissingArg(t *testing.T) {
	env := testenv.New(t)
	env.Token = testToken

	result := binary.RunCLI(t, binary.RunOpts{
		Binary:  binaryPath,
		Args:    []string{"run", "cancel"},
		Env:     env.Environ(),
		WorkDir: t.TempDir(),
	})

	assert.Equal(t, result.ExitCode, 2, "stderr: %s", result.Stderr)
}

func TestRunCancel_NoToken(t *testing.T) {
	env := testenv.New(t)

	result := binary.RunCLI(t, binary.RunOpts{
		Binary:  binaryPath,
		Args:    []string{"run", "cancel", "--force", getRunID},
		Env:     env.Environ(),
		WorkDir: t.TempDir(),
	})

	assert.Equal(t, result.ExitCode, 3, "stderr: %s", result.Stderr)
}

// A failed lookup by ID still records run_id_hash: the hash of the UUID
// argument, or for run watch by number, of the pipeline ID the number resolved
// to. Nothing about the run is recorded, since it was never fetched.
func TestRunTelemetry_FailedLookupRecordsArgHash(t *testing.T) {
	unknownID := "e0000000-0000-4000-8000-00000000dead"
	numberRunID := "e0000000-0000-4000-8000-00000000beef"

	tests := []struct {
		name     string
		args     []string
		wantHash string
		setup    func(fake *fakes.CircleCI)
	}{
		{
			name:     "run get",
			args:     []string{"run", "get", unknownID},
			wantHash: sha256Hex(unknownID),
		},
		{
			name:     "run watch",
			args:     []string{"run", "watch", unknownID},
			wantHash: sha256Hex(unknownID),
		},
		{
			name:     "run watch by number",
			args:     []string{"run", "watch", "81", "--project", watchSlug},
			wantHash: sha256Hex(numberRunID),
			setup: func(fake *fakes.CircleCI) {
				addProjectBySlug(fake, watchSlug, watchProjectID)
				fake.AddRun(numberRunID, fakeRun(numberRunID, 81, "created", watchSlug, "main"))
				fake.AddProjectRuns(watchSlug, fakeRun(numberRunID, 81, "created", watchSlug, "main"))
			},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			fake := fakes.NewCircleCI(t)
			if tt.setup != nil {
				tt.setup(fake)
			}

			env := testenv.New(t)
			env.Token = testToken
			env.CircleCIURL = fake.URL()
			segment := fakeSegmentEnv(t, env)

			result := binary.RunCLI(t, binary.RunOpts{
				Binary:  binaryPath,
				Args:    tt.args,
				Env:     env.Environ(),
				WorkDir: t.TempDir(),
			})

			assert.Check(t, cmp.Equal(result.ExitCode, 5), "stderr: %s", result.Stderr) // ExitNotFound

			props := awaitCommandProps(t, segment)
			assert.Check(t, cmp.Equal(props["run_id_hash"], tt.wantHash))
			for _, key := range []string{"run_status", "project_id_hash", "branch_hash", "commit_sha_hash"} {
				_, ok := props[key]
				assert.Check(t, !ok, "%s must be absent: %v", key, props)
			}
		})
	}
}

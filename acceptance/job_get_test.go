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
	"testing"

	"gotest.tools/v3/assert"
	"gotest.tools/v3/assert/cmp"
	"gotest.tools/v3/golden"

	"github.com/CircleCI-Public/circleci-cli/internal/testing/binary"
	testenv "github.com/CircleCI-Public/circleci-cli/internal/testing/env"
	"github.com/CircleCI-Public/circleci-cli/internal/testing/fakes"
)

const (
	testJobID         = "8e50c384-0083-43d0-bc8f-93f0db589d6b"
	testProjectID     = "3936b1ba-3289-44a2-96d8-d0b4fe366795"
	testJobWorkflowID = "c266c3a7-0dad-459a-aa7b-dd13e005b9a0"
	testJobRunID      = "682142f3-f35d-4c94-adf7-d855321716e4"
)

func setupJobGetFake(t *testing.T) (*fakes.CircleCI, *testenv.TestEnv) {
	t.Helper()
	fake := fakes.NewCircleCI(t)

	fake.AddJobV3(fakes.JobV3{
		ID:         testJobID,
		Name:       "yaml-lint",
		Type:       "build",
		Phase:      "ended",
		Outcome:    "succeeded",
		StartedAt:  "2026-05-19T20:29:13.938Z",
		EndedAt:    "2026-05-19T20:29:22.564Z",
		ProjectID:  testProjectID,
		PipelineID: testJobRunID,
		WorkflowID: testJobWorkflowID,
		UserID:     "206f4e13-bac7-48c2-aedf-ebdd8282fba8",
		Executions: [][]fakes.JobStep{
			{
				{Name: "Spin up environment", Type: "spinup_environment", Num: 0, Phase: "ended", Outcome: "succeeded", StartedAt: "2026-05-19T20:29:13.521Z", EndedAt: "2026-05-19T20:29:14.871Z"},
				{Name: "Checkout code", Type: "checkout", Num: 101, Phase: "ended", Outcome: "succeeded", StartedAt: "2026-05-19T20:29:15.235Z", EndedAt: "2026-05-19T20:29:16.204Z"},
				{Name: "task lint-yaml", Type: "run", Num: 103, Phase: "ended", Outcome: "succeeded", ExitCode: new(0), Command: "#!/bin/bash -eo pipefail\ntask lint-yaml", StartedAt: "2026-05-19T20:29:19.964Z", EndedAt: "2026-05-19T20:29:20.613Z"},
			},
			{
				{Name: "Spin up environment", Type: "spinup_environment", Num: 0, Phase: "ended", Outcome: "succeeded", StartedAt: "2026-05-19T20:29:13.800Z", EndedAt: "2026-05-19T20:29:15.100Z"},
				{Name: "Checkout code", Type: "checkout", Num: 101, Phase: "ended", Outcome: "succeeded", StartedAt: "2026-05-19T20:29:15.500Z", EndedAt: "2026-05-19T20:29:16.450Z"},
				{Name: "task lint-yaml", Type: "run", Num: 103, Phase: "ended", Outcome: "failed", ExitCode: new(1), Command: "#!/bin/bash -eo pipefail\ntask lint-yaml\ntask lint-extra", StartedAt: "2026-05-19T20:29:20.100Z", EndedAt: "2026-05-19T20:29:21.750Z"},
			},
		},
	})

	env := testenv.New(t)
	env.Token = testToken
	env.CircleCIURL = fake.URL()

	return fake, env
}

func TestJobGet(t *testing.T) {
	fake, env := setupJobGetFake(t)
	segment := fakeSegmentEnv(t, env)

	result := binary.RunCLI(t, binary.RunOpts{
		Binary:  binaryPath,
		Args:    []string{"job", "get", testJobID},
		Env:     env.Environ(),
		WorkDir: t.TempDir(),
	})

	assert.Equal(t, result.ExitCode, 0, "stderr: %s", result.Stderr)
	assert.Check(t, golden.String(normalizeAppHost(result.Stdout, fake.URL()), t.Name()+".txt"))

	t.Run("records job telemetry", func(t *testing.T) {
		props := awaitCommandProps(t, segment)
		assert.Check(t, cmp.Equal(props["job_id_hash"], sha256Hex(testJobID)))
		assert.Check(t, cmp.Equal(props["run_id_hash"], sha256Hex(testJobRunID)))
		assert.Check(t, cmp.Equal(props["workflow_id_hash"], sha256Hex(testJobWorkflowID)))
		assert.Check(t, cmp.Equal(props["project_id_hash"], sha256Hex(testProjectID)))
		for _, key := range []string{"run_status", "workflow_status"} {
			_, ok := props[key]
			assert.Check(t, !ok, "%s must be absent: %v", key, props)
		}
	})
}

// A failed lookup still records job_id_hash, the hash of the ID the user gave,
// but nothing read from the job.
func TestJobGet_Telemetry_NotFound(t *testing.T) {
	const unknownJobID = "d0000000-0000-4000-8000-0000000000ff"
	fake := fakes.NewCircleCI(t)
	env := testenv.New(t)
	env.Token = testToken
	env.CircleCIURL = fake.URL()
	segment := fakeSegmentEnv(t, env)

	result := binary.RunCLI(t, binary.RunOpts{
		Binary:  binaryPath,
		Args:    []string{"job", "get", unknownJobID},
		Env:     env.Environ(),
		WorkDir: t.TempDir(),
	})

	assert.Check(t, cmp.Equal(result.ExitCode, 5), "stderr: %s", result.Stderr) // ExitNotFound
	props := awaitCommandProps(t, segment)
	assert.Check(t, cmp.Equal(props["job_id_hash"], sha256Hex(unknownJobID)))
	for _, key := range []string{"workflow_id_hash", "project_id_hash"} {
		_, ok := props[key]
		assert.Check(t, !ok, "%s must be absent: %v", key, props)
	}
}

func TestJobGet_JSON(t *testing.T) {
	_, env := setupJobGetFake(t)

	result := binary.RunCLI(t, binary.RunOpts{
		Binary:  binaryPath,
		Args:    []string{"job", "get", testJobID, "--json"},
		Env:     env.Environ(),
		WorkDir: t.TempDir(),
	})

	assert.Equal(t, result.ExitCode, 0, "stderr: %s", result.Stderr)
	assert.Check(t, golden.String(result.Stdout, t.Name()+".json"))
}

func TestJobGet_NotFound(t *testing.T) {
	fake := fakes.NewCircleCI(t)
	env := testenv.New(t)
	env.Token = testToken
	env.CircleCIURL = fake.URL()

	result := binary.RunCLI(t, binary.RunOpts{
		Binary:  binaryPath,
		Args:    []string{"job", "get", "00000000-0000-0000-0000-000000000000"},
		Env:     env.Environ(),
		WorkDir: t.TempDir(),
	})

	assert.Equal(t, result.ExitCode, 5, "stderr: %s", result.Stderr) // ExitNotFound
	assert.Check(t, golden.String(result.Stderr, t.Name()+".stderr.txt"))
}

func TestJobGet_MissingArg(t *testing.T) {
	fake := fakes.NewCircleCI(t)
	env := testenv.New(t)
	env.Token = testToken
	env.CircleCIURL = fake.URL()

	result := binary.RunCLI(t, binary.RunOpts{
		Binary:  binaryPath,
		Args:    []string{"job", "get"},
		Env:     env.Environ(),
		WorkDir: t.TempDir(),
	})

	assert.Equal(t, result.ExitCode, 2, "stderr: %s", result.Stderr) // ExitBadArguments
	assert.Check(t, golden.String(result.Stderr, t.Name()+".stderr.txt"))
}

func setupJobGetWarningFake(t *testing.T) (*fakes.CircleCI, *testenv.TestEnv) {
	t.Helper()
	fake := fakes.NewCircleCI(t)

	fake.AddJobV3(fakes.JobV3{
		ID:         testJobID,
		Name:       "run-unit-tests",
		Type:       "build",
		Phase:      "ended",
		Outcome:    "succeeded",
		StartedAt:  "2026-05-19T20:29:13.938Z",
		EndedAt:    "2026-05-19T20:29:22.564Z",
		ProjectID:  testProjectID,
		PipelineID: "682142f3-f35d-4c94-adf7-d855321716e4",
		WorkflowID: "c266c3a7-0dad-459a-aa7b-dd13e005b9a0",
		Warnings: []fakes.JobWarning{
			{Type: "image-deprecation-warning", Message: "This job is using a deprecated image 'xcode:16.2.0', please update to a newer image"},
		},
		Executions: [][]fakes.JobStep{
			{
				{Name: "Spin up environment", Type: "spinup_environment", Num: 0, Phase: "ended", Outcome: "succeeded", StartedAt: "2026-05-19T20:29:13.521Z", EndedAt: "2026-05-19T20:29:14.871Z"},
			},
		},
	})

	env := testenv.New(t)
	env.Token = testToken
	env.CircleCIURL = fake.URL()

	return fake, env
}

func TestJobGet_Warnings(t *testing.T) {
	fake, env := setupJobGetWarningFake(t)

	t.Run("human", func(t *testing.T) {
		result := binary.RunCLI(t, binary.RunOpts{
			Binary:  binaryPath,
			Args:    []string{"job", "get", testJobID},
			Env:     env.Environ(),
			WorkDir: t.TempDir(),
		})

		assert.Equal(t, result.ExitCode, 0, "stderr: %s", result.Stderr)
		assert.Check(t, golden.String(normalizeAppHost(result.Stdout, fake.URL()), t.Name()+".txt"))
	})

	t.Run("json", func(t *testing.T) {
		result := binary.RunCLI(t, binary.RunOpts{
			Binary:  binaryPath,
			Args:    []string{"job", "get", testJobID, "--json"},
			Env:     env.Environ(),
			WorkDir: t.TempDir(),
		})

		assert.Equal(t, result.ExitCode, 0, "stderr: %s", result.Stderr)
		assert.Check(t, golden.String(result.Stdout, t.Name()+".json"))
	})
}

func TestJobGet_Errors(t *testing.T) {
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
		Errors: []fakes.JobError{
			{Type: "free-plan-no-credits-available", Message: "This job has been blocked because no credits are available on your plan. Please upgrade to continue building."},
		},
	})

	env := testenv.New(t)
	env.Token = testToken
	env.CircleCIURL = fake.URL()

	t.Run("human", func(t *testing.T) {
		result := binary.RunCLI(t, binary.RunOpts{
			Binary:  binaryPath,
			Args:    []string{"job", "get", testJobID},
			Env:     env.Environ(),
			WorkDir: t.TempDir(),
		})

		assert.Equal(t, result.ExitCode, 0, "stderr: %s", result.Stderr)
		assert.Check(t, golden.String(normalizeAppHost(result.Stdout, fake.URL()), t.Name()+".txt"))
	})

	t.Run("json", func(t *testing.T) {
		result := binary.RunCLI(t, binary.RunOpts{
			Binary:  binaryPath,
			Args:    []string{"job", "get", testJobID, "--json"},
			Env:     env.Environ(),
			WorkDir: t.TempDir(),
		})

		assert.Equal(t, result.ExitCode, 0, "stderr: %s", result.Stderr)
		assert.Check(t, golden.String(result.Stdout, t.Name()+".json"))
	})
}

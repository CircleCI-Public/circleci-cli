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
	"regexp"
	"strings"
	"testing"

	"github.com/charmbracelet/x/ansi"
	"gotest.tools/v3/assert"
	"gotest.tools/v3/assert/cmp"
	"gotest.tools/v3/golden"

	"github.com/CircleCI-Public/circleci-cli/internal/testing/binary"
	testenv "github.com/CircleCI-Public/circleci-cli/internal/testing/env"
	"github.com/CircleCI-Public/circleci-cli/internal/testing/fakes"
)

const (
	testJobID     = "8e50c384-0083-43d0-bc8f-93f0db589d6b"
	testProjectID = "3936b1ba-3289-44a2-96d8-d0b4fe366795"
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
		PipelineID: "682142f3-f35d-4c94-adf7-d855321716e4",
		WorkflowID: "c266c3a7-0dad-459a-aa7b-dd13e005b9a0",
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

	result := binary.RunCLI(t, binary.RunOpts{
		Binary:  binaryPath,
		Args:    []string{"job", "get", testJobID},
		Env:     env.Environ(),
		WorkDir: t.TempDir(),
	})

	assert.Equal(t, result.ExitCode, 0, "stderr: %s", result.Stderr)
	assert.Check(t, golden.String(normalizeAppHost(result.Stdout, fake.URL()), t.Name()+".txt"))
}

func TestJobGet_JobIDLink(t *testing.T) {
	fake, env := setupJobGetFake(t)
	link := "http://app.circleci.test/workflow/c266c3a7-0dad-459a-aa7b-dd13e005b9a0/job/" + testJobID
	osc8 := regexp.MustCompile("\x1b\\]8;id=link;" + regexp.QuoteMeta(link) + "\a([^\a]+)\x1b\\]8;;\a")

	t.Run("styled terminal", func(t *testing.T) {
		result := binary.RunCLI(t, binary.RunOpts{
			Binary: binaryPath, Args: []string{"job", "get", testJobID},
			Env: env.Environ(), WorkDir: t.TempDir(), TTY: true,
		})
		assert.Equal(t, result.ExitCode, 0)
		output := normalizeAppHost(result.Stdout, fake.URL())
		for _, match := range osc8.FindAllStringSubmatch(output, -1) {
			if ansi.Strip(match[1]) == testJobID {
				return
			}
		}
		t.Fatal("job ID was not the label of an OSC 8 link to " + link)
	})

	t.Run("no color", func(t *testing.T) {
		result := binary.RunCLI(t, binary.RunOpts{
			Binary: binaryPath, Args: []string{"job", "get", testJobID, "--no-color"},
			Env: env.Environ(), WorkDir: t.TempDir(), TTY: true,
		})
		assert.Equal(t, result.ExitCode, 0)
		assert.Check(t, !strings.Contains(result.Stdout, "\x1b]8;"))
		assert.Check(t, cmp.Contains(result.Stdout, "- ID: `"+testJobID+"`"))
	})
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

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
	"os"
	"path/filepath"
	"regexp"
	"testing"

	"gotest.tools/v3/assert"
	"gotest.tools/v3/assert/cmp"
	"gotest.tools/v3/golden"

	clierrors "github.com/CircleCI-Public/circleci-cli/clikit/errors"
	"github.com/CircleCI-Public/circleci-cli/internal/testing/binary"
)

// writeRepoFile writes body to rel inside the checkout at dir, creating parents.
func writeRepoFile(t *testing.T, dir, rel, body string) {
	t.Helper()
	path := filepath.Join(dir, filepath.FromSlash(rel))
	assert.NilError(t, os.MkdirAll(filepath.Dir(path), 0o755))
	assert.NilError(t, os.WriteFile(path, []byte(body), 0o644))
}

// TestOnboard_ConfigFile_UsedForPipelineDefinition pins the path for a repository
// that already has a config outside .circleci/config.yml: onboard uses it as is,
// writes no starter config, and records it in the pipeline definition.
func TestOnboard_ConfigFile_UsedForPipelineDefinition(t *testing.T) {
	dir, fake, env := onboardRepo(t)
	addFirstPipelineResponses(fake)
	writeRepoFile(t, dir, "ci/circleci.yml", "version: 2.1\n")

	result := binary.RunCLI(t, binary.RunOpts{
		Binary:  binaryPath,
		Args:    []string{"onboard", "--scan", "--repo-id", onboardRepoExternalID, "--config-file", "ci/circleci.yml"},
		Env:     env.Environ(),
		WorkDir: dir,
	})
	assert.Assert(t, cmp.Equal(result.ExitCode, 0), "stderr: %s", result.Stderr)

	t.Run("uses the existing config", func(t *testing.T) {
		// The prefix is the checkout's real path, which on macOS differs from dir.
		assert.Check(t, cmp.Regexp(`Using existing config at \S*`+regexp.QuoteMeta(filepath.Join("ci", "circleci.yml"))+`\n`, result.Stdout))
		_, err := os.Stat(filepath.Join(dir, ".circleci", "config.yml"))
		assert.Check(t, os.IsNotExist(err), "no starter config may be written")
	})

	t.Run("records it in the pipeline definition", func(t *testing.T) {
		defs := requestBodies(fake, "/api/v3/pipelines")
		assert.Assert(t, cmp.Len(defs, 1))
		assert.Check(t, cmp.Contains(defs[0], `"file_path":"ci/circleci.yml"`))
	})

	t.Run("tells the user to commit it", func(t *testing.T) {
		assert.Check(t, cmp.Contains(result.Stdout, "git add .circleci/ ci/circleci.yml"))
	})
}

// TestOnboard_ConfigFile_AbsolutePathInRepo pins that an absolute path inside the
// repository is accepted and recorded relative to its root.
func TestOnboard_ConfigFile_AbsolutePathInRepo(t *testing.T) {
	dir, fake, env := onboardRepo(t)
	addFirstPipelineResponses(fake)
	writeRepoFile(t, dir, ".circleci/main.yml", "version: 2.1\n")

	result := binary.RunCLI(t, binary.RunOpts{
		Binary:  binaryPath,
		Args:    []string{"onboard", "--scan", "--repo-id", onboardRepoExternalID, "--config-file", filepath.Join(dir, ".circleci", "main.yml")},
		Env:     env.Environ(),
		WorkDir: dir,
	})
	assert.Assert(t, cmp.Equal(result.ExitCode, 0), "stderr: %s", result.Stderr)

	defs := requestBodies(fake, "/api/v3/pipelines")
	assert.Assert(t, cmp.Len(defs, 1))
	assert.Check(t, cmp.Contains(defs[0], `"file_path":".circleci/main.yml"`))
	assert.Check(t, cmp.Contains(result.Stdout, "git add .circleci/\n"))
}

func TestOnboard_ConfigFile_NotFound(t *testing.T) {
	dir, fake, env := onboardRepo(t)

	result := binary.RunCLI(t, binary.RunOpts{
		Binary:  binaryPath,
		Args:    []string{"onboard", "--scan", "--config-file", "ci/missing.yml"},
		Env:     env.Environ(),
		WorkDir: dir,
	})

	assert.Check(t, cmp.Equal(result.ExitCode, clierrors.ExitBadArguments))
	assert.Check(t, golden.String(result.Stderr, t.Name()+".stderr.txt"))
	assert.Check(t, cmp.Len(fake.AllRequests(), 0), "a bad flag must fail before any request")
	_, err := os.Stat(filepath.Join(dir, ".circleci", "config.yml"))
	assert.Check(t, os.IsNotExist(err), "no starter config may be written")
}

func TestOnboard_ConfigFile_OutsideRepo(t *testing.T) {
	dir, fake, env := onboardRepo(t)
	// The file exists, so it is refused for where it is, not for being missing.
	assert.NilError(t, os.WriteFile(filepath.Join(filepath.Dir(dir), "config.yml"), []byte("version: 2.1\n"), 0o644))

	result := binary.RunCLI(t, binary.RunOpts{
		Binary:  binaryPath,
		Args:    []string{"onboard", "--scan", "--config-file", "../config.yml"},
		Env:     env.Environ(),
		WorkDir: dir,
	})

	assert.Check(t, cmp.Equal(result.ExitCode, clierrors.ExitBadArguments))
	assert.Check(t, cmp.Contains(result.Stderr, `"../config.yml" is not a file inside the repository`))
	assert.Check(t, cmp.Len(fake.AllRequests(), 0), "a bad flag must fail before any request")
}

func TestOnboard_ConfigFile_WithSignup(t *testing.T) {
	dir, _, env := onboardRepo(t)

	result := binary.RunCLI(t, binary.RunOpts{
		Binary:  binaryPath,
		Args:    []string{"onboard", "--signup", "--config-file", "ci/circleci.yml"},
		Env:     env.Environ(),
		WorkDir: dir,
	})

	assert.Check(t, cmp.Equal(result.ExitCode, clierrors.ExitBadArguments))
	assert.Check(t, cmp.Contains(result.Stderr, "[config-file signup]"))
}

// TestOnboard_Preamble_DescribesConfigStep pins that the preamble says what
// onboard will do with the config, so a user with one is not told it will be
// replaced.
func TestOnboard_Preamble_DescribesConfigStep(t *testing.T) {
	tests := []struct {
		name     string
		existing string
		args     []string
		want     string
	}{
		{name: "no config", want: "Generate a starter .circleci/config.yml"},
		{name: "existing default config", existing: ".circleci/config.yml", want: "Use your existing .circleci/config.yml"},
		{
			name:     "existing config elsewhere",
			existing: "ci/circleci.yml",
			args:     []string{"--config-file", "ci/circleci.yml"},
			want:     "Use your existing ci/circleci.yml",
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			dir, _, env := onboardRepo(t)
			if tc.existing != "" {
				writeRepoFile(t, dir, tc.existing, "version: 2.1\n")
			}

			console := binary.RunCLIInteractiveExitCode(t, binary.RunOpts{
				Binary:  binaryPath,
				Args:    append([]string{"onboard", "--scan"}, tc.args...),
				Env:     env.Environ(),
				WorkDir: dir,
			}, clierrors.ExitCancelled)

			_, err := console.ExpectString(tc.want)
			assert.Check(t, err)
			_, err = console.ExpectString("Press Enter to continue")
			assert.Check(t, err)
			_, err = console.Send("\x1b")
			assert.Check(t, err)
		})
	}
}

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

// Package live_test runs the CLI against the real circleci.com, with no token,
// to catch the API starting to turn away anonymous callers.
//
// The acceptance tests next door run against fakes, so they pin what the CLI
// sends but cannot see the server change its mind. On 2026-11-16 a
// public-api-service change made anonymous POST /api/v3/configs/compile and
// GET /api/v3/tool/releases answer 401; every acceptance test stayed green while
// `circleci config validate` failed for users without a token (CLI issue #1993).
//
// These tests only run when CIRCLE_LIVE_TESTS=1, because they need the network
// and depend on a service this repo does not control. `task ci:live` sets it; CI
// runs it on a schedule and after every release.
package live_test

import (
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"testing"
	"time"

	"gotest.tools/v3/assert"
	"gotest.tools/v3/assert/cmp"

	"github.com/CircleCI-Public/circleci-cli/internal/testing/binary"
	testenv "github.com/CircleCI-Public/circleci-cli/internal/testing/env"
)

// host is circleci.com unless CIRCLE_LIVE_HOST names another, such as a staging
// host, or a local server answering 401 to check that these tests can fail.
var host = "https://circleci.com"

var binaryPath string

func TestMain(m *testing.M) {
	if os.Getenv("CIRCLE_LIVE_TESTS") != "1" {
		_, _ = fmt.Fprintln(os.Stderr, "skipping live tests: set CIRCLE_LIVE_TESTS=1 to run them")
		os.Exit(0)
	}
	if h := os.Getenv("CIRCLE_LIVE_HOST"); h != "" {
		host = h
	}

	path, cleanup, err := binary.Build("circleci", "../..", "./cmd/circleci")
	if err != nil {
		// Unlike the acceptance suite, fail rather than skip: a canary that
		// quietly skips is one nobody notices has stopped working.
		_, _ = fmt.Fprintf(os.Stderr, "build circleci: %v\n", err)
		os.Exit(1)
	}
	binaryPath = path

	code := m.Run()
	cleanup()
	os.Exit(code)
}

// config uses a public orb so the compile has to resolve one anonymously, which
// is the path a pre-commit hook or a tokenless CI job takes.
const config = `version: 2.1
orbs:
  go: circleci/go@1.0.0
jobs:
  hello:
    docker:
      - image: cimg/base:current
    steps:
      - run: echo hello
workflows:
  main:
    jobs:
      - hello
`

// anonymousEnv is an isolated home with no token. RunCLI passes only this
// environment, so a CIRCLE_TOKEN set on the CI job never reaches the binary.
func anonymousEnv(t *testing.T) []string {
	t.Helper()
	env := testenv.New(t)
	env.CircleCIURL = host
	assert.Check(t, cmp.Equal(env.Token, ""))
	return env.Environ()
}

func writeConfig(t *testing.T) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "config.yml")
	assert.NilError(t, os.WriteFile(path, []byte(config), 0o600))
	return path
}

func TestAnonymousConfigValidate(t *testing.T) {
	result := binary.RunCLI(t, binary.RunOpts{
		Binary:  binaryPath,
		Args:    []string{"config", "validate", "--json", writeConfig(t)},
		Env:     anonymousEnv(t),
		WorkDir: t.TempDir(),
	})

	assert.Check(t, cmp.Equal(result.ExitCode, 0), "stderr: %s", result.Stderr)

	var out struct {
		Valid  bool     `json:"valid"`
		Errors []string `json:"errors"`
	}
	assert.NilError(t, json.Unmarshal([]byte(result.Stdout), &out), "stdout: %s", result.Stdout)
	assert.Check(t, out.Valid, "errors: %v", out.Errors)
}

func TestAnonymousConfigProcess(t *testing.T) {
	result := binary.RunCLI(t, binary.RunOpts{
		Binary:  binaryPath,
		Args:    []string{"config", "process", writeConfig(t)},
		Env:     anonymousEnv(t),
		WorkDir: t.TempDir(),
	})

	assert.Check(t, cmp.Equal(result.ExitCode, 0), "stderr: %s", result.Stderr)
	// The compiled output names the job, so this fails on an empty or error body
	// without pinning the rest of the server's formatting.
	assert.Check(t, cmp.Contains(result.Stdout, "hello:"))
}

// TestAnonymousToolReleases calls the endpoint behind the update check directly.
// The update check swallows its own errors by design, so a 401 there never
// reaches the CLI's exit code or output; only a direct request can see it.
func TestAnonymousToolReleases(t *testing.T) {
	req, err := http.NewRequestWithContext(t.Context(), http.MethodGet,
		host+"/api/v3/tool/releases?filter[tool]=circleci-cli", nil)
	assert.NilError(t, err)

	client := &http.Client{Timeout: 30 * time.Second}
	resp, err := client.Do(req)
	assert.NilError(t, err)
	defer func() { _ = resp.Body.Close() }()

	assert.Check(t, cmp.Equal(resp.StatusCode, http.StatusOK))
}

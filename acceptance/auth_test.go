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
	"os"
	"path/filepath"
	"strings"
	"testing"

	"gotest.tools/v3/assert"
	"gotest.tools/v3/assert/cmp"
	"gotest.tools/v3/golden"

	clierrors "github.com/CircleCI-Public/circleci-cli/clikit/errors"
	"github.com/CircleCI-Public/circleci-cli/internal/testing/binary"
	testenv "github.com/CircleCI-Public/circleci-cli/internal/testing/env"
	"github.com/CircleCI-Public/circleci-cli/internal/testing/fakes"
)

func setupAuthFake(t *testing.T) (*fakes.CircleCI, *testenv.TestEnv) {
	t.Helper()
	fake := fakes.NewCircleCI(t)
	fake.SetMe(fakes.User{
		ID:        "e4a72497-7c55-400d-a72d-dadc4b92255d",
		Name:      "Test User",
		Login:     "testuser",
		AvatarURL: "https://example.com/avatar.png",
	})
	env := testenv.New(t)
	env.Token = testToken
	env.CircleCIURL = fake.URL()
	return fake, env
}

// --- auth me ---

func TestAuthMe(t *testing.T) {
	_, env := setupAuthFake(t)

	result := binary.RunCLI(t, binary.RunOpts{
		Binary:  binaryPath,
		Args:    []string{"auth", "me"},
		Env:     env.Environ(),
		WorkDir: t.TempDir(),
	})

	assert.Equal(t, result.ExitCode, 0, "stderr: %s", result.Stderr)
	assert.Check(t, golden.String(result.Stdout, t.Name()+".txt"))
}

func TestAuthMe_Color(t *testing.T) {
	_, env := setupAuthFake(t)

	result := binary.RunCLI(t, binary.RunOpts{
		Binary:  binaryPath,
		Args:    []string{"auth", "me"},
		Env:     env.Environ(),
		WorkDir: t.TempDir(),
		TTY:     true,
	})

	assert.Equal(t, result.ExitCode, 0)
	assert.Check(t, golden.String(result.Stdout, t.Name()+".txt"))
}

func TestAuthMe_JSON(t *testing.T) {
	_, env := setupAuthFake(t)

	result := binary.RunCLI(t, binary.RunOpts{
		Binary:  binaryPath,
		Args:    []string{"auth", "me", "--json"},
		Env:     env.Environ(),
		WorkDir: t.TempDir(),
	})

	assert.Equal(t, result.ExitCode, 0, "stderr: %s", result.Stderr)
	var out map[string]any
	err := json.Unmarshal([]byte(result.Stdout), &out)
	assert.NilError(t, err)
	assert.Check(t, cmp.Equal(out["login"], "testuser"))
	assert.Check(t, cmp.Equal(out["name"], "Test User"))
	assert.Check(t, cmp.Equal(out["id"], "e4a72497-7c55-400d-a72d-dadc4b92255d"))

	assert.Check(t, golden.String(result.Stdout, t.Name()+".json"))
}

func TestAuthMe_JSON_Color(t *testing.T) {
	_, env := setupAuthFake(t)

	result := binary.RunCLI(t, binary.RunOpts{
		Binary:  binaryPath,
		Args:    []string{"auth", "me", "--json"},
		Env:     env.Environ(),
		WorkDir: t.TempDir(),
		TTY:     true,
	})

	assert.Equal(t, result.ExitCode, 0)
	assert.Check(t, golden.String(result.Stdout, t.Name()+".json"))
}

func TestAuthMe_NoToken(t *testing.T) {
	_, env := setupAuthFake(t)
	env.Token = ""

	result := binary.RunCLI(t, binary.RunOpts{
		Binary:  binaryPath,
		Args:    []string{"auth", "me"},
		Env:     env.Environ(),
		WorkDir: t.TempDir(),
	})

	assert.Check(t, result.ExitCode != 0)
	assert.Check(t, golden.String(result.Stderr, t.Name()+".stderr.txt"))
}

func TestAuthMe_EnvTokenRejected(t *testing.T) {
	_, env := setupAuthFake(t)
	env.Token = "expired-token"

	result := binary.RunCLI(t, binary.RunOpts{
		Binary:  binaryPath,
		Args:    []string{"auth", "me"},
		Env:     env.Environ(),
		WorkDir: t.TempDir(),
	})

	assert.Check(t, cmp.Equal(result.ExitCode, clierrors.ExitAuthError))
	assert.Check(t, cmp.Equal(result.Stdout, ""))
	assert.Check(t, golden.String(result.Stderr, t.Name()+".stderr.txt"))
}

func TestAuthMe_EnvTokenRejected_JSON(t *testing.T) {
	_, env := setupAuthFake(t)
	env.Token = "expired-token"

	result := binary.RunCLI(t, binary.RunOpts{
		Binary:  binaryPath,
		Args:    []string{"auth", "me", "--json"},
		Env:     env.Environ(),
		WorkDir: t.TempDir(),
	})

	assert.Check(t, cmp.Equal(result.ExitCode, clierrors.ExitAuthError))
	assert.Check(t, cmp.Equal(result.Stdout, ""))
	var out map[string]any
	err := json.Unmarshal([]byte(result.Stderr), &out)
	assert.Check(t, err)
	assert.Check(t, cmp.Equal(out["code"], "auth.token_invalid"))
	assert.Check(t, golden.String(result.Stderr, t.Name()+".stderr.json"))
}

func TestAuthMe_StoredTokenRejected(t *testing.T) {
	_, env := setupAuthFake(t)
	env.Token = ""

	cfgPath := filepath.Join(env.HomeDir, ".config", "circleci", "config.yml")
	err := os.MkdirAll(filepath.Dir(cfgPath), 0700)
	assert.NilError(t, err)
	err = os.WriteFile(cfgPath, []byte("token: stale-token\n"), 0600)
	assert.NilError(t, err)

	result := binary.RunCLI(t, binary.RunOpts{
		Binary:  binaryPath,
		Args:    []string{"auth", "me"},
		Env:     env.Environ(),
		WorkDir: t.TempDir(),
	})

	assert.Check(t, cmp.Equal(result.ExitCode, clierrors.ExitAuthError))
	assert.Check(t, !strings.Contains(result.Stderr, "report it"), "a rejected token is not a CLI bug")
	assert.Check(t, golden.String(result.Stderr, t.Name()+".stderr.txt"))
}

// --- auth logout ---

func TestAuthLogout(t *testing.T) {
	_, env := setupAuthFake(t)

	cfgPath := filepath.Join(env.HomeDir, ".config", "circleci", "config.yml")

	t.Run("config", func(t *testing.T) {
		err := os.MkdirAll(filepath.Dir(cfgPath), 0700)
		assert.NilError(t, err)

		err = os.WriteFile(cfgPath, []byte(`host: https://circleci.com
device_id: cef63ec3-7a14-41ea-85c1-4e174a432fdb
user_id: 09b83eae-ecb5-43c7-8186-e0f7869ada95
telemetry: false
`), 0600)
		assert.NilError(t, err)
	})

	t.Run("logout", func(t *testing.T) {
		result := binary.RunCLI(t, binary.RunOpts{
			Binary:  binaryPath,
			Args:    []string{"auth", "logout"},
			Env:     env.Environ(),
			WorkDir: t.TempDir(),
		})
		assert.Check(t, cmp.Equal(result.ExitCode, 0))
		assert.Check(t, golden.String(result.Stdout, t.Name()+".txt"))
		// Acceptance tests run with --insecure-storage, so the token lives in
		// the config file, not the keyring. Normalise the per-run temp path to a
		// stable placeholder for the golden comparison.
		stderr := strings.ReplaceAll(result.Stderr, cfgPath, "<config>")
		assert.Check(t, golden.String(stderr, t.Name()+".stderr.txt"))
	})

	t.Run("deleted", func(t *testing.T) {
		body, err := os.ReadFile(cfgPath)
		assert.NilError(t, err)
		assert.Check(t, golden.String(string(body), t.Name()+".config.yml"))
	})
}

func TestAuthLogoutJSON(t *testing.T) {
	_, env := setupAuthFake(t)

	cfgPath := filepath.Join(env.HomeDir, ".config", "circleci", "config.yml")
	err := os.MkdirAll(filepath.Dir(cfgPath), 0700)
	assert.NilError(t, err)
	err = os.WriteFile(cfgPath, []byte("token: sometoken\n"), 0600)
	assert.NilError(t, err)

	result := binary.RunCLI(t, binary.RunOpts{
		Binary:  binaryPath,
		Args:    []string{"auth", "logout", "--json"},
		Env:     env.Environ(),
		WorkDir: t.TempDir(),
	})
	assert.Check(t, cmp.Equal(result.ExitCode, 0))

	var out map[string]any
	err = json.Unmarshal([]byte(result.Stdout), &out)
	assert.NilError(t, err)
	// Acceptance tests run with --insecure-storage, so the token lives in the
	// config file and its path is reported.
	assert.Check(t, cmp.DeepEqual(out, map[string]any{
		"storage": "file",
		"path":    cfgPath,
	}))
}

// TestAuthLogout_ConfigFlag checks that logout removes the token from the file
// named by -c, not the default config (issue #1901).
func TestAuthLogout_ConfigFlag(t *testing.T) {
	_, env := setupAuthFake(t)
	dir := t.TempDir()
	probe := filepath.Join(dir, "probe.yml")
	defaultPath := filepath.Join(env.ConfigDir(), "circleci", "config.yml")

	assert.Assert(t, t.Run("config", func(t *testing.T) {
		writeConfigFile(t, defaultPath, "token: default-token\n")
		writeConfigFile(t, probe, "token: probe-token\n")
	}))

	assert.Assert(t, t.Run("logout", func(t *testing.T) {
		result := binary.RunCLI(t, binary.RunOpts{
			Binary:  binaryPath,
			Args:    []string{"-c", "probe.yml", "auth", "logout"},
			Env:     env.Environ(),
			WorkDir: dir,
		})
		assert.Check(t, cmp.Equal(result.ExitCode, 0))
		assert.Check(t, golden.String(result.Stdout, t.Name()+".txt"))
		assert.Check(t, golden.String(result.Stderr, t.Name()+".stderr.txt"))
	}))

	t.Run("probe cleared", func(t *testing.T) {
		_, ok := readConfigFile(t, probe)["token"]
		assert.Check(t, !ok, "token should be removed from the -c file")
	})

	t.Run("default untouched", func(t *testing.T) {
		assert.Check(t, cmp.Equal(readConfigFile(t, defaultPath)["token"], "default-token"))
	})
}

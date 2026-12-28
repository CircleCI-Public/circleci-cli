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
	"context"
	"encoding/json"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/segmentio/analytics-go/v3"
	"github.com/shirou/gopsutil/v4/host"
	"gotest.tools/v3/assert"
	"gotest.tools/v3/assert/cmp"
	"gotest.tools/v3/golden"
	"gotest.tools/v3/poll"

	clierrors "github.com/CircleCI-Public/circleci-cli/clikit/errors"
	"github.com/CircleCI-Public/circleci-cli/clikit/iostream"
	"github.com/CircleCI-Public/circleci-cli/internal/config"
	"github.com/CircleCI-Public/circleci-cli/internal/telemetry"
	"github.com/CircleCI-Public/circleci-cli/internal/testing/binary"
	testenv "github.com/CircleCI-Public/circleci-cli/internal/testing/env"
	"github.com/CircleCI-Public/circleci-cli/internal/testing/fakesegment"
)

func TestSettingListJSON_Defaults(t *testing.T) {
	ctx := iostream.Testing(context.Background())

	env := testenv.New(t)
	env.Telemetry = true
	fs := fakesegment.New(ctx, telemetry.SegmentKey)
	fsSrv := httptest.NewServer(fs)
	t.Cleanup(fsSrv.Close)
	env.Extra["CIRCLE_TELEMETRY_ENDPOINT"] = fsSrv.URL

	result := binary.RunCLI(t, binary.RunOpts{
		Binary:  binaryPath,
		Args:    []string{"setting", "list", "--json"},
		Env:     env.Environ(),
		WorkDir: t.TempDir(),
	})

	assert.Equal(t, result.ExitCode, 0, "stderr: %s", result.Stderr)
	var out map[string]any
	assert.NilError(t, json.Unmarshal([]byte(result.Stdout), &out))
	assert.Check(t, cmp.Equal(out["token_set"], false))
	assert.Check(t, cmp.Equal(out["host"], "https://circleci.com"))
	assert.Check(t, cmp.Equal(out["telemetry"], true))
	assert.Check(t, golden.String(result.Stdout, t.Name()+".json"))
	waitForInvocations(t, fs, 1)
}

func TestSettingListJSON_WithToken(t *testing.T) {
	ctx := iostream.Testing(context.Background())

	env := testenv.New(t)
	env.Telemetry = true
	fs := fakesegment.New(ctx, telemetry.SegmentKey)
	fsSrv := httptest.NewServer(fs)
	t.Cleanup(fsSrv.Close)
	env.Extra["CIRCLE_TELEMETRY_ENDPOINT"] = fsSrv.URL
	env.Token = "testtoken123"

	result := binary.RunCLI(t, binary.RunOpts{
		Binary:  binaryPath,
		Args:    []string{"setting", "list", "--json"},
		Env:     env.Environ(),
		WorkDir: t.TempDir(),
	})

	assert.Equal(t, result.ExitCode, 0, "stderr: %s", result.Stderr)
	var out map[string]any
	assert.NilError(t, json.Unmarshal([]byte(result.Stdout), &out))
	assert.Check(t, cmp.Equal(out["token_set"], true))
	assert.Check(t, golden.String(result.Stdout, t.Name()+".json"))
	waitForInvocations(t, fs, 1)
}

func TestSettingListJSON_WithCustomHost(t *testing.T) {
	ctx := iostream.Testing(context.Background())

	env := testenv.New(t)
	env.Telemetry = true
	fs := fakesegment.New(ctx, telemetry.SegmentKey)
	fsSrv := httptest.NewServer(fs)
	t.Cleanup(fsSrv.Close)
	env.Extra["CIRCLE_TELEMETRY_ENDPOINT"] = fsSrv.URL
	dir := t.TempDir()

	set := binary.RunCLI(t, binary.RunOpts{
		Binary:  binaryPath,
		Args:    []string{"setting", "set", "host", "https://circleci.example.com"},
		Env:     env.Environ(),
		WorkDir: dir,
	})
	assert.Equal(t, set.ExitCode, 0, "stderr: %s", set.Stderr)

	result := binary.RunCLI(t, binary.RunOpts{
		Binary:  binaryPath,
		Args:    []string{"setting", "list", "--json"},
		Env:     env.Environ(),
		WorkDir: dir,
	})

	assert.Equal(t, result.ExitCode, 0, "stderr: %s", result.Stderr)
	var out map[string]any
	assert.NilError(t, json.Unmarshal([]byte(result.Stdout), &out))
	assert.Check(t, cmp.Equal(out["host"], "https://circleci.example.com"))
	assert.Check(t, golden.String(result.Stdout, t.Name()+".json"))
	waitForInvocations(t, fs, 2)
}

func TestSettingListJSON_TelemetryEnvVarOverride(t *testing.T) {
	env := testenv.New(t)
	env.Extra["CIRCLE_NO_TELEMETRY"] = "1"

	result := binary.RunCLI(t, binary.RunOpts{
		Binary:  binaryPath,
		Args:    []string{"setting", "list", "--json"},
		Env:     env.Environ(),
		WorkDir: t.TempDir(),
	})

	assert.Equal(t, result.ExitCode, 0, "stderr: %s", result.Stderr)
	var out map[string]any
	assert.NilError(t, json.Unmarshal([]byte(result.Stdout), &out))
	assert.Check(t, cmp.Equal(out["telemetry"], false))
	assert.Check(t, golden.String(result.Stdout, t.Name()+".json"))
}

func TestSettingList_TextOutput(t *testing.T) {
	ctx := iostream.Testing(context.Background())

	env := testenv.New(t)
	env.Telemetry = true
	fs := fakesegment.New(ctx, telemetry.SegmentKey)
	fsSrv := httptest.NewServer(fs)
	t.Cleanup(fsSrv.Close)
	env.Extra["CIRCLE_TELEMETRY_ENDPOINT"] = fsSrv.URL

	result := binary.RunCLI(t, binary.RunOpts{
		Binary:  binaryPath,
		Args:    []string{"setting", "list"},
		Env:     env.Environ(),
		WorkDir: t.TempDir(),
	})

	assert.Equal(t, result.ExitCode, 0, "stderr: %s", result.Stderr)
	// Strip the path line since it contains a temp directory that changes each run.
	var stable []string
	for _, line := range strings.Split(result.Stdout, "\n") {
		if !strings.HasPrefix(line, "- Path:") {
			stable = append(stable, line)
		}
	}
	assert.Check(t, golden.String(strings.Join(stable, "\n"), t.Name()+".txt"))

	t.Run("telemetry", func(t *testing.T) {
		cfg, err := config.Load(ctx, filepath.Join(env.ConfigDir(), "circleci", "config.yml"), false)
		assert.NilError(t, err)

		hostInfo, err := host.Info()
		assert.NilError(t, err)

		poll.WaitOn(t, func(t poll.LogT) poll.Result {
			batches := fs.Batches()
			now := time.Now()
			return poll.Compare(cmp.DeepEqual(batches, []fakesegment.Batch{
				{
					SentAt: now,
					Messages: []analytics.Track{
						{
							Type:      "track",
							MessageId: "ignored",
							Timestamp: now,
							UserId:    telemetry.AnonymousID.String(),
							Event:     "command_invocation",
							Properties: analytics.Properties{
								"command":   "circleci setting list",
								"flags":     "debug,insecure-storage,theme",
								"exit_code": float64(clierrors.ExitSuccess),
								"app_name":  "circleci-cli",
							},
							Context: &analytics.Context{
								App: analytics.AppInfo{Name: "circleci-cli", Version: "dev"},
								Device: analytics.DeviceInfo{
									Id:    cfg.DeviceID().String(),
									Model: hostInfo.KernelArch,
									Type:  hostInfo.PlatformFamily,
								},
								OS: analytics.OSInfo{Name: hostInfo.OS, Version: hostInfo.PlatformVersion},
								Traits: map[string]any{
									"agent":           "",
									"install_method":  "other", // the test binary is built into a temp dir
									"is_self_hosted":  false,
									"is_source_build": false,
									"is_tty":          false,
								},
							},
							Integrations: analytics.NewIntegrations().Enable("Amplitude"),
						},
					},
				},
			}, fakesegment.CompareTrack, fakesegment.CompareTime))
		})

	})
}

func TestSettingList_TextOutput_Color(t *testing.T) {
	ctx := iostream.Testing(context.Background())

	env := testenv.New(t)
	env.Telemetry = true
	fs := fakesegment.New(ctx, telemetry.SegmentKey)
	fsSrv := httptest.NewServer(fs)
	t.Cleanup(fsSrv.Close)
	env.Extra["CIRCLE_TELEMETRY_ENDPOINT"] = fsSrv.URL
	env.Extra["AI_AGENT"] = "chunk"

	result := binary.RunCLI(t, binary.RunOpts{
		Binary:  binaryPath,
		Args:    []string{"setting", "list"},
		Env:     env.Environ(),
		WorkDir: t.TempDir(),
		TTY:     true,
	})

	assert.Equal(t, result.ExitCode, 0, "stderr: %s", result.Stderr)

	t.Run("telemetry", func(t *testing.T) {
		cfg, err := config.Load(ctx, filepath.Join(env.ConfigDir(), "circleci", "config.yml"), false)
		assert.NilError(t, err)

		hostInfo, err := host.Info()
		assert.NilError(t, err)

		poll.WaitOn(t, func(t poll.LogT) poll.Result {
			batches := fs.Batches()
			now := time.Now()
			return poll.Compare(cmp.DeepEqual(batches, []fakesegment.Batch{
				{
					SentAt: now,
					Messages: []analytics.Track{
						{
							Type:      "track",
							MessageId: "ignored",
							Timestamp: now,
							UserId:    telemetry.AnonymousID.String(),
							Event:     "command_invocation",
							Properties: analytics.Properties{
								"command":   "circleci setting list",
								"flags":     "insecure-storage,theme",
								"exit_code": float64(clierrors.ExitSuccess),
								"agent":     "chunk",
								"app_name":  "circleci-cli",
							},
							Context: &analytics.Context{
								App: analytics.AppInfo{Name: "circleci-cli", Version: "dev"},
								Device: analytics.DeviceInfo{
									Id:    cfg.DeviceID().String(),
									Model: hostInfo.KernelArch,
									Type:  hostInfo.PlatformFamily,
								},
								OS: analytics.OSInfo{Name: hostInfo.OS, Version: hostInfo.PlatformVersion},
								Traits: map[string]any{
									"agent":           "chunk",
									"install_method":  "other", // the test binary is built into a temp dir
									"is_self_hosted":  false,
									"is_source_build": false,
									"is_tty":          true,
								},
							},
							Integrations: analytics.NewIntegrations().Enable("Amplitude"),
						},
					},
				},
			}, fakesegment.CompareTrack, fakesegment.CompareTime))
		})

	})
}

func TestTelemetryEnable(t *testing.T) {
	ctx := iostream.Testing(context.Background())

	env := testenv.New(t)
	env.Telemetry = true
	fs := fakesegment.New(ctx, telemetry.SegmentKey)
	fsSrv := httptest.NewServer(fs)
	t.Cleanup(fsSrv.Close)
	env.Extra["CIRCLE_TELEMETRY_ENDPOINT"] = fsSrv.URL
	dir := t.TempDir()

	result := binary.RunCLI(t, binary.RunOpts{
		Binary:  binaryPath,
		Args:    []string{"setting", "set", "telemetry", "on"},
		Env:     env.Environ(),
		WorkDir: dir,
	})
	assert.Equal(t, result.ExitCode, 0, "stderr: %s", result.Stderr)
	assert.Check(t, strings.Contains(result.Stderr, "Telemetry enabled"),
		"expected 'Telemetry enabled' in stderr, got: %q", result.Stderr)

	verify := binary.RunCLI(t, binary.RunOpts{
		Binary:  binaryPath,
		Args:    []string{"setting", "list", "--json"},
		Env:     env.Environ(),
		WorkDir: dir,
	})
	assert.Equal(t, verify.ExitCode, 0, "stderr: %s", verify.Stderr)
	assert.Check(t, strings.Contains(verify.Stdout, `"telemetry":true`),
		"expected telemetry:true in setting list output, got: %q", verify.Stdout)
	waitForInvocations(t, fs, 2)
}

func TestTelemetryDisable(t *testing.T) {
	env := testenv.New(t)
	dir := t.TempDir()

	result := binary.RunCLI(t, binary.RunOpts{
		Binary:  binaryPath,
		Args:    []string{"setting", "set", "telemetry", "off"},
		Env:     env.Environ(),
		WorkDir: dir,
	})
	assert.Equal(t, result.ExitCode, 0, "stderr: %s", result.Stderr)
	assert.Check(t, strings.Contains(result.Stderr, "Telemetry disabled"),
		"expected 'Telemetry disabled' in stderr, got: %q", result.Stderr)

	verify := binary.RunCLI(t, binary.RunOpts{
		Binary:  binaryPath,
		Args:    []string{"setting", "list", "--json"},
		Env:     env.Environ(),
		WorkDir: dir,
	})
	assert.Equal(t, verify.ExitCode, 0, "stderr: %s", verify.Stderr)
	assert.Check(t, strings.Contains(verify.Stdout, `"telemetry":false`),
		"expected telemetry:false in setting list output, got: %q", verify.Stdout)
}

func TestTelemetryEnableWithEnvVarOverride(t *testing.T) {
	env := testenv.New(t)
	env.Extra["CIRCLE_NO_TELEMETRY"] = "1"

	result := binary.RunCLI(t, binary.RunOpts{
		Binary:  binaryPath,
		Args:    []string{"setting", "set", "telemetry", "on"},
		Env:     env.Environ(),
		WorkDir: t.TempDir(),
	})

	assert.Equal(t, result.ExitCode, 0, "stderr: %s", result.Stderr)
	assert.Check(t, strings.Contains(result.Stderr, "Telemetry enabled"),
		"expected 'Telemetry enabled' in stderr, got: %q", result.Stderr)
	assert.Check(t, strings.Contains(result.Stderr, "CIRCLE_NO_TELEMETRY"),
		"expected env var override notice in stderr, got: %q", result.Stderr)
}

func TestTelemetryInvalidValue(t *testing.T) {
	env := testenv.New(t)

	result := binary.RunCLI(t, binary.RunOpts{
		Binary:  binaryPath,
		Args:    []string{"setting", "set", "telemetry", "bogus"},
		Env:     env.Environ(),
		WorkDir: t.TempDir(),
	})

	assert.Equal(t, result.ExitCode, 2, "expected exit code 2 for invalid telemetry value")
}

// TestSettingSetTheme_Interactive drives the interactive theme picker shown
// when "setting set theme" is run with no value in a terminal. It asserts the
// cursor defaults to "auto" and that selecting a different theme persists it.
func TestSettingSetTheme_Interactive(t *testing.T) {
	env := testenv.New(t)

	console := binary.RunCLIInteractive(t, binary.RunOpts{
		Binary:  binaryPath,
		Args:    []string{"setting", "set", "theme"},
		Env:     env.Environ(),
		WorkDir: t.TempDir(),
	})

	// The picker appears with the default theme marked and the cursor (›)
	// defaulting to "auto" (no theme is configured yet).
	_, err := console.ExpectString("Select a theme")
	assert.NilError(t, err)
	_, err = console.ExpectString("› auto (default)")
	assert.NilError(t, err)

	// Move down twice (auto → dark → dracula) and confirm with Enter.
	_, err = console.Send("jj\r")
	assert.NilError(t, err)

	// The chosen theme is validated and persisted.
	_, err = console.ExpectString("Saved theme")
	assert.NilError(t, err)

	cfg, err := config.Load(context.Background(),
		filepath.Join(env.ConfigDir(), "circleci", "config.yml"), false)
	assert.NilError(t, err)
	assert.Equal(t, cfg.EffectiveTheme(), "dracula")
}

// TestSettingSetTheme_Interactive_StartsAtCurrent verifies the picker opens
// with the cursor on the already-configured theme rather than the default.
func TestSettingSetTheme_Interactive_StartsAtCurrent(t *testing.T) {
	env := testenv.New(t)
	dir := t.TempDir()

	// Pre-configure a non-default theme.
	set := binary.RunCLI(t, binary.RunOpts{
		Binary:  binaryPath,
		Args:    []string{"setting", "set", "theme", "dracula"},
		Env:     env.Environ(),
		WorkDir: dir,
	})
	assert.Equal(t, set.ExitCode, 0, "stderr: %s", set.Stderr)

	console := binary.RunCLIInteractive(t, binary.RunOpts{
		Binary:  binaryPath,
		Args:    []string{"setting", "set", "theme"},
		Env:     env.Environ(),
		WorkDir: dir,
	})

	// The cursor (›) starts on the currently-configured theme.
	_, err := console.ExpectString("Select a theme")
	assert.NilError(t, err)
	_, err = console.ExpectString("› dracula")
	assert.NilError(t, err)

	// Confirm the current selection with Enter; it persists unchanged.
	_, err = console.Send("\r")
	assert.NilError(t, err)
	_, err = console.ExpectString("Saved theme")
	assert.NilError(t, err)

	cfg, err := config.Load(context.Background(),
		filepath.Join(env.ConfigDir(), "circleci", "config.yml"), false)
	assert.NilError(t, err)
	assert.Equal(t, cfg.EffectiveTheme(), "dracula")
}

func TestSettingUnsetToken(t *testing.T) {
	env := testenv.New(t)
	dir := t.TempDir()

	// Set a token first, confirm it is stored.
	set := binary.RunCLI(t, binary.RunOpts{
		Binary:  binaryPath,
		Args:    []string{"setting", "set", "token", "mytoken123"},
		Env:     env.Environ(),
		WorkDir: dir,
	})
	assert.Equal(t, set.ExitCode, 0, "stderr: %s", set.Stderr)

	list := binary.RunCLI(t, binary.RunOpts{
		Binary:  binaryPath,
		Args:    []string{"setting", "list", "--json"},
		Env:     env.Environ(),
		WorkDir: dir,
	})
	assert.Equal(t, list.ExitCode, 0, "stderr: %s", list.Stderr)
	var before map[string]any
	assert.NilError(t, json.Unmarshal([]byte(list.Stdout), &before))
	assert.Check(t, cmp.Equal(before["token_set"], true))

	// Unset the token.
	unset := binary.RunCLI(t, binary.RunOpts{
		Binary:  binaryPath,
		Args:    []string{"setting", "unset", "token"},
		Env:     env.Environ(),
		WorkDir: dir,
	})
	assert.Equal(t, unset.ExitCode, 0, "stderr: %s", unset.Stderr)
	assert.Check(t, strings.Contains(unset.Stderr, "Removed token"),
		"expected 'Removed token' in stderr, got: %q", unset.Stderr)

	// Confirm the token is gone.
	verify := binary.RunCLI(t, binary.RunOpts{
		Binary:  binaryPath,
		Args:    []string{"setting", "list", "--json"},
		Env:     env.Environ(),
		WorkDir: dir,
	})
	assert.Equal(t, verify.ExitCode, 0, "stderr: %s", verify.Stderr)
	var after map[string]any
	assert.NilError(t, json.Unmarshal([]byte(verify.Stdout), &after))
	assert.Check(t, cmp.Equal(after["token_set"], false))
}

func TestSettingUnsetToken_UnknownKey(t *testing.T) {
	env := testenv.New(t)

	result := binary.RunCLI(t, binary.RunOpts{
		Binary:  binaryPath,
		Args:    []string{"setting", "unset", "bogus"},
		Env:     env.Environ(),
		WorkDir: t.TempDir(),
	})

	assert.Equal(t, result.ExitCode, 2, "expected exit code 2 for unknown key")
}

// waitForInvocations waits until the fake Segment server has received want
// command_invocation events. Each CLI run hands its events to a detached
// receive-telemetry process; returning before it has delivered them closes the
// fake server under it, and on Windows the still-running process keeps the
// test's temp dir from being removed.
func waitForInvocations(t *testing.T, fs *fakesegment.Service, want int) {
	t.Helper()
	poll.WaitOn(t, func(poll.LogT) poll.Result {
		got := 0
		for _, batch := range fs.Batches() {
			for _, msg := range batch.Messages {
				if msg.Event == "command_invocation" {
					got++
				}
			}
		}
		if got < want {
			return poll.Continue("received %d of %d command_invocation events", got, want)
		}
		return poll.Success()
	})
}

// TestSetting_ConfigFlag checks that every setting write lands in the -c file
// (issue #1901). The relative -c path keeps the reported path stable for the goldens.
func TestSetting_ConfigFlag(t *testing.T) {
	env := testenv.New(t)
	dir := t.TempDir()
	probe := filepath.Join(dir, "probe.yml")
	defaultPath := filepath.Join(env.ConfigDir(), "circleci", "config.yml")

	run := func(t *testing.T, args ...string) binary.CLIResult {
		t.Helper()
		result := binary.RunCLI(t, binary.RunOpts{
			Binary:  binaryPath,
			Args:    append([]string{"-c", "probe.yml"}, args...),
			Env:     env.Environ(),
			WorkDir: dir,
		})
		assert.Check(t, cmp.Equal(result.ExitCode, 0))
		assert.Check(t, golden.String(result.Stdout, t.Name()+".txt"))
		assert.Check(t, golden.String(result.Stderr, t.Name()+".stderr.txt"))
		return result
	}

	assert.Assert(t, t.Run("seed default", func(t *testing.T) {
		writeConfigFile(t, defaultPath, "token: default-token\n")
	}))

	for _, tc := range []struct {
		key, value string
		field      string
		want       any
	}{
		{key: "token", value: "probe-token", field: "token", want: "probe-token"},
		{key: "host", value: "https://example.invalid", field: "host", want: "https://example.invalid"},
		{key: "theme", value: "dracula", field: "theme", want: "dracula"},
		{key: "telemetry", value: "off", field: "telemetry", want: false},
		{key: "update-check", value: "off", field: "update_check", want: false},
	} {
		assert.Assert(t, t.Run("set "+tc.key, func(t *testing.T) {
			run(t, "setting", "set", tc.key, tc.value)
			assert.Check(t, cmp.DeepEqual(readConfigFile(t, probe)[tc.field], tc.want))
		}))
	}

	t.Run("list", func(t *testing.T) {
		run(t, "setting", "list")
	})

	assert.Assert(t, t.Run("unset token", func(t *testing.T) {
		run(t, "setting", "unset", "token")
		_, ok := readConfigFile(t, probe)["token"]
		assert.Check(t, !ok, "token should be removed from the -c file")
	}))

	t.Run("default untouched", func(t *testing.T) {
		assert.Check(t, cmp.DeepEqual(readConfigFile(t, defaultPath), map[string]any{
			"token": "default-token",
		}))
	})
}

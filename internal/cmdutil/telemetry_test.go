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

package cmdutil_test

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"slices"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/segmentio/analytics-go/v3"
	"github.com/shirou/gopsutil/v4/host"
	"github.com/spf13/cobra"
	"gotest.tools/v3/assert"
	"gotest.tools/v3/assert/cmp"

	clierrors "github.com/CircleCI-Public/circleci-cli/clikit/errors"
	"github.com/CircleCI-Public/circleci-cli/clikit/iostream"
	"github.com/CircleCI-Public/circleci-cli/internal/cmdutil"
	"github.com/CircleCI-Public/circleci-cli/internal/telemetry"
	"github.com/CircleCI-Public/circleci-cli/internal/testing/fakesegment"
)

func TestRecordTelemetry(t *testing.T) {
	t.Run("records command path and flags", func(t *testing.T) {
		recorder, client := newTelemetry(t)

		cmd := &cobra.Command{
			Use:  "list",
			RunE: func(cmd *cobra.Command, args []string) error { return nil },
		}
		cmd.Flags().Bool("bool-flag", false, "")
		cmd.Flags().String("string-flag", "", "")

		parent := &cobra.Command{Use: "banana"}
		root := &cobra.Command{Use: "circleci"}
		root.AddCommand(parent)
		parent.AddCommand(cmd)

		cmd.SetContext(cmdutil.WithTelemetry(context.Background(), client))

		cmdutil.RecordTelemetry(cmd)
		assert.NilError(t, cmd.Flags().Set("bool-flag", "true"))
		assert.NilError(t, cmd.Flags().Set("string-flag", "string-value"))
		assert.NilError(t, cmd.RunE(cmd, nil))
		assert.NilError(t, client.Close())

		// The CLI's own commands never carry the extension status.
		tracks := recorder.Tracks()
		assert.Assert(t, cmp.Len(tracks, 1))
		_, hasStatus := tracks[0].Properties["extension_attributes_status"]
		assert.Check(t, !hasStatus, "extension_attributes_status must be absent: %v", tracks[0].Properties)

		now := time.Now()
		assert.Check(t, cmp.DeepEqual(recorder.Tracks(), []analytics.Track{
			{
				Timestamp: now,
				UserId:    userID,
				Event:     "command_invocation",
				Properties: analytics.Properties{
					"app_name":  "circleci-cli",
					"command":   "circleci banana list",
					"flags":     "bool-flag,string-flag",
					"exit_code": clierrors.ExitSuccess,
				},
				Context: &analytics.Context{
					App: analytics.AppInfo{
						Name:    "circleci-cli",
						Version: "1.2.3",
					},
					Device: analytics.DeviceInfo{
						Id:    instanceID,
						Model: "x86_64",
						Type:  "debian",
					},
					OS: analytics.OSInfo{Name: "linux", Version: "24.04"},
				},
				Integrations: analytics.NewIntegrations().Enable("Amplitude"),
			},
		}, fakesegment.CompareTrack, fakesegment.CompareTime))
	})

	t.Run("is a no-op when original RunE is nil", func(t *testing.T) {
		recorder, client := newTelemetry(t)
		cmd := &cobra.Command{Use: "test"}
		cmd.SetContext(cmdutil.WithTelemetry(context.Background(), client))
		cmdutil.RecordTelemetry(cmd)

		assert.Check(t, cmp.Nil(cmd.RunE))
		assert.Check(t, cmp.Len(recorder.Tracks(), 0))
	})

	t.Run("propagates error from original RunE", func(t *testing.T) {
		recorder, client := newTelemetry(t)
		expectedErr := fmt.Errorf("something went wrong")
		cmd := &cobra.Command{
			Use:  "fail",
			RunE: func(cmd *cobra.Command, args []string) error { return expectedErr },
		}

		cmd.SetContext(cmdutil.WithTelemetry(context.Background(), client))

		cmdutil.RecordTelemetry(cmd)

		err := cmd.RunE(cmd, nil)
		assert.Check(t, cmp.ErrorIs(err, expectedErr))
		assert.Assert(t, cmp.ErrorIs(err, expectedErr))
		assert.NilError(t, client.Close())

		now := time.Now()
		assert.Check(t, cmp.DeepEqual(recorder.Tracks(), []analytics.Track{
			{
				Timestamp: now,
				UserId:    userID,
				Event:     "command_invocation",
				Properties: analytics.Properties{
					"app_name":   "circleci-cli",
					"command":    "fail",
					"flags":      "",
					"exit_code":  clierrors.ExitGeneralError,
					"error_code": "unclassified",
				},
				Context: &analytics.Context{
					App: analytics.AppInfo{
						Name:    "circleci-cli",
						Version: "1.2.3",
					},
					Device: analytics.DeviceInfo{
						Id:    instanceID,
						Model: "x86_64",
						Type:  "debian",
					},
					OS: analytics.OSInfo{Name: "linux", Version: "24.04"},
				},
				Integrations: analytics.NewIntegrations().Enable("Amplitude"),
			},
		}, fakesegment.CompareTrack, fakesegment.CompareTime))
	})

	// A CLIError already carries the exit code the process will use and the
	// machine-readable code the user was shown, so telemetry reports those rather
	// than inventing a classification of its own.
	t.Run("records a structured error's code and exit code", func(t *testing.T) {
		recorder, client := newTelemetry(t)
		wantErr := clierrors.New("run.timeout", "Watch timed out", "Run did not complete in time.").
			WithExitCode(clierrors.ExitTimeout)
		cmd := &cobra.Command{
			Use:  "watch",
			RunE: func(cmd *cobra.Command, args []string) error { return wantErr },
		}

		cmd.SetContext(cmdutil.WithTelemetry(context.Background(), client))
		cmdutil.RecordTelemetry(cmd)
		assert.Check(t, cmp.ErrorIs(cmd.RunE(cmd, nil), wantErr))
		assert.NilError(t, client.Close())

		assert.Check(t, cmp.DeepEqual(properties(recorder.Tracks()), []analytics.Properties{
			{
				"command":    "watch",
				"flags":      "",
				"exit_code":  clierrors.ExitTimeout,
				"error_code": "run.timeout",
			},
		}))
	})

	t.Run("records an exit status error's own status and code", func(t *testing.T) {
		recorder, client := newTelemetry(t)
		wantErr := exitStatusErr{status: 42}
		cmd := &cobra.Command{
			Use:  "ext",
			RunE: func(cmd *cobra.Command, args []string) error { return wantErr },
		}

		cmd.SetContext(cmdutil.WithTelemetry(context.Background(), client))
		cmdutil.RecordTelemetry(cmd)
		assert.Check(t, cmp.ErrorIs(cmd.RunE(cmd, nil), wantErr))
		assert.NilError(t, client.Close())

		assert.Check(t, cmp.DeepEqual(properties(recorder.Tracks()), []analytics.Properties{
			{
				"command":    "ext",
				"flags":      "",
				"exit_code":  42,
				"error_code": "test.exited",
			},
		}))
	})

	// Handlers wrap as an error travels back up, so the classification has to look
	// through the error tree rather than at the outermost error alone.
	t.Run("records a structured error wrapped by its caller", func(t *testing.T) {
		recorder, client := newTelemetry(t)
		cliErr := clierrors.New("auth.token_missing", "Authentication required", "No API token.").
			WithExitCode(clierrors.ExitAuthError)
		cmd := &cobra.Command{
			Use: "me",
			RunE: func(cmd *cobra.Command, args []string) error {
				return fmt.Errorf("resolving the current user: %w", cliErr)
			},
		}

		cmd.SetContext(cmdutil.WithTelemetry(context.Background(), client))
		cmdutil.RecordTelemetry(cmd)
		assert.Check(t, cmp.ErrorIs(cmd.RunE(cmd, nil), cliErr))
		assert.NilError(t, client.Close())

		assert.Check(t, cmp.DeepEqual(properties(recorder.Tracks()), []analytics.Properties{
			{
				"command":    "me",
				"flags":      "",
				"exit_code":  clierrors.ExitAuthError,
				"error_code": "auth.token_missing",
			},
		}))
	})

	// The help and usage paths record an event without running a handler, so
	// nothing wraps them to classify an error and default the exit code.
	t.Run("records success for a path with no handler", func(t *testing.T) {
		recorder, client := newTelemetry(t)
		cmd := &cobra.Command{Use: "help"}
		cmd.SetContext(cmdutil.WithTelemetry(context.Background(), client))

		cmdutil.RecordTelemetryNow(cmd)
		assert.NilError(t, client.Close())

		assert.Check(t, cmp.DeepEqual(properties(recorder.Tracks()), []analytics.Properties{
			{"command": "help", "flags": "", "exit_code": clierrors.ExitSuccess},
		}))
	})

	t.Run("flags are sorted alphabetically", func(t *testing.T) {
		recorder, client := newTelemetry(t)
		cmd := &cobra.Command{
			Use:  "test",
			RunE: func(cmd *cobra.Command, args []string) error { return nil },
		}
		cmd.Flags().Bool("zebra", false, "")
		cmd.Flags().Bool("alpha", false, "")
		cmd.Flags().Bool("middle", false, "")

		cmd.SetContext(cmdutil.WithTelemetry(context.Background(), client))

		cmdutil.RecordTelemetry(cmd)
		assert.NilError(t, cmd.Flags().Set("zebra", "true"))
		assert.NilError(t, cmd.Flags().Set("alpha", "true"))
		assert.NilError(t, cmd.Flags().Set("middle", "true"))
		assert.NilError(t, cmd.RunE(cmd, nil))
		assert.NilError(t, client.Close())

		now := time.Now()
		assert.Check(t, cmp.DeepEqual(recorder.Tracks(), []analytics.Track{
			{
				Timestamp: now,
				UserId:    userID,
				Event:     "command_invocation",
				Properties: analytics.Properties{
					"app_name":  "circleci-cli",
					"command":   "test",
					"flags":     "alpha,middle,zebra",
					"exit_code": clierrors.ExitSuccess,
				},
				Context: &analytics.Context{
					App: analytics.AppInfo{
						Name:    "circleci-cli",
						Version: "1.2.3",
					},
					Device: analytics.DeviceInfo{
						Id:    instanceID,
						Model: "x86_64",
						Type:  "debian",
					},
					OS: analytics.OSInfo{Name: "linux", Version: "24.04"},
				},
				Integrations: analytics.NewIntegrations().Enable("Amplitude"),
			},
		}, fakesegment.CompareTrack, fakesegment.CompareTime))
	})

	t.Run("no flags set records empty flags string", func(t *testing.T) {
		recorder, client := newTelemetry(t)
		cmd := &cobra.Command{
			Use:  "test",
			RunE: func(cmd *cobra.Command, args []string) error { return nil },
		}
		cmd.Flags().Bool("unused", false, "")

		cmd.SetContext(cmdutil.WithTelemetry(context.Background(), client))

		cmdutil.RecordTelemetry(cmd)
		assert.NilError(t, cmd.RunE(cmd, nil))
		assert.NilError(t, client.Close())

		now := time.Now()
		assert.Check(t, cmp.DeepEqual(recorder.Tracks(), []analytics.Track{
			{
				Timestamp: now,
				UserId:    userID,
				Event:     "command_invocation",
				Properties: analytics.Properties{
					"app_name":  "circleci-cli",
					"command":   "test",
					"flags":     "",
					"exit_code": clierrors.ExitSuccess,
				},
				Context: &analytics.Context{
					App: analytics.AppInfo{
						Name:    "circleci-cli",
						Version: "1.2.3",
					},
					Device: analytics.DeviceInfo{
						Id:    instanceID,
						Model: "x86_64",
						Type:  "debian",
					},
					OS: analytics.OSInfo{Name: "linux", Version: "24.04"},
				},
				Integrations: analytics.NewIntegrations().Enable("Amplitude"),
			},
		}, fakesegment.CompareTrack, fakesegment.CompareTime))
	})

	t.Run("skips commands with telemetry disabled", func(t *testing.T) {
		recorder, client := newTelemetry(t)
		cmd := &cobra.Command{
			Use:  "internal",
			RunE: func(cmd *cobra.Command, args []string) error { return nil },
		}
		cmdutil.DisableTelemetry(cmd)
		cmd.SetContext(cmdutil.WithTelemetry(context.Background(), client))
		cmdutil.RecordTelemetry(cmd)
		assert.NilError(t, client.Close())

		assert.NilError(t, cmd.RunE(cmd, nil))
		assert.Check(t, cmp.Len(recorder.Tracks(), 0))
	})

	t.Run("includes extra props set from a context-only caller", func(t *testing.T) {
		recorder, client := newTelemetry(t)
		cmd := &cobra.Command{
			Use: "onboard",
			RunE: func(cmd *cobra.Command, args []string) error {
				// Stands in for a business logic package, which is handed a ctx and
				// must not reach for the running command.
				setFromBusinessLogic(cmd.Context())
				return nil
			},
		}
		ctx := cmdutil.WithTelemetry(context.Background(), client)
		cmd.SetContext(ctx)
		cmdutil.RecordTelemetry(cmd)
		assert.NilError(t, cmd.RunE(cmd, nil))
		assert.NilError(t, client.Close())

		assert.Check(t, cmp.DeepEqual(properties(recorder.Tracks()), []analytics.Properties{
			{
				"command":        "onboard",
				"flags":          "",
				"exit_code":      clierrors.ExitSuccess,
				"onboard_mode":   "scan",
				"onboard_signup": "completed",
			},
		}))
	})

	// A later write replaces an earlier one, which is what lets a step be seeded
	// with a placeholder before the run and overwritten by its real outcome.
	t.Run("last write of a prop wins", func(t *testing.T) {
		recorder, client := newTelemetry(t)
		cmd := &cobra.Command{
			Use: "onboard",
			RunE: func(cmd *cobra.Command, args []string) error {
				cmdutil.SetTelemetryProp(cmd.Context(), "onboard_signup", "not_reached")
				cmdutil.SetTelemetryProp(cmd.Context(), "onboard_signup", "completed")
				return nil
			},
		}
		ctx := cmdutil.WithTelemetry(context.Background(), client)
		cmd.SetContext(ctx)
		cmdutil.RecordTelemetry(cmd)
		assert.NilError(t, cmd.RunE(cmd, nil))
		assert.NilError(t, client.Close())

		assert.Check(t, cmp.DeepEqual(properties(recorder.Tracks()), []analytics.Properties{
			{
				"command":        "onboard",
				"flags":          "",
				"exit_code":      clierrors.ExitSuccess,
				"onboard_signup": "completed",
			},
		}))
	})

	t.Run("typed setters record native types", func(t *testing.T) {
		recorder, client := newTelemetry(t)
		id := uuid.MustParse("5c1a0000-0000-4000-8000-000000000001")
		sum := sha256.Sum256([]byte(id.String()))
		wantProjectHash := hex.EncodeToString(sum[:])
		cmd := &cobra.Command{
			Use: "banana",
			RunE: func(cmd *cobra.Command, args []string) error {
				ctx := cmd.Context()
				cmdutil.SetInt(ctx, "ext_configoptimizer_suggestions", 3)
				cmdutil.SetBool(ctx, "example_flag", true)
				cmdutil.SetEnum(ctx, "ext_configoptimizer_validation_outcome", "savings_confirmed", "savings_confirmed", "error")
				cmdutil.SetEnum(ctx, "ext_configoptimizer_validation_outcome", "made_up", "savings_confirmed", "error")
				cmdutil.SetHashedProp(ctx, "run_id_hash", "abc")
				cmdutil.SetHashedProp(ctx, "commit_sha_hash", "")
				cmdutil.SetHashedID(ctx, "workflow_id_hash", uuid.Nil)
				cmdutil.SetHashedID(ctx, "project_id_hash", id)
				cmdutil.SetUUID(ctx, "ext_configoptimizer_project_id", "7B20E4C0-0000-4000-8000-000000000001")
				cmdutil.SetUUID(ctx, "ext_configoptimizer_project_id", "gh/org/repo")
				cmdutil.SetUUID(ctx, "not_a_uuid", "{7b20e4c0-0000-4000-8000-000000000001}")
				cmdutil.SetUUID(ctx, "not_a_uuid", "urn:uuid:7b20e4c0-0000-4000-8000-000000000001")
				cmdutil.SetUUID(ctx, "not_a_uuid", "7b20e4c0000040008000000000000001")
				cmdutil.SetUUID(ctx, "not_a_uuid", "")
				return nil
			},
		}
		cmd.SetContext(cmdutil.WithTelemetry(context.Background(), client))
		cmdutil.RecordTelemetry(cmd)
		err := cmd.RunE(cmd, nil)
		assert.NilError(t, err)
		err = client.Close()
		assert.NilError(t, err)

		assert.Check(t, cmp.DeepEqual(properties(recorder.Tracks()), []analytics.Properties{
			{
				"command":                                "banana",
				"flags":                                  "",
				"exit_code":                              clierrors.ExitSuccess,
				"ext_configoptimizer_suggestions":        3,
				"example_flag":                           true,
				"ext_configoptimizer_validation_outcome": "savings_confirmed",
				"run_id_hash":                            "ba7816bf8f01cfea414140de5dae2223b00361a396177a9cb410ff61f20015ad", // sha256("abc")
				"project_id_hash":                        wantProjectHash,
				"ext_configoptimizer_project_id":         "7b20e4c0-0000-4000-8000-000000000001",
			},
		}))
	})

	t.Run("typed setters keep zero values", func(t *testing.T) {
		recorder, client := newTelemetry(t)
		cmd := &cobra.Command{
			Use: "banana",
			RunE: func(cmd *cobra.Command, args []string) error {
				cmdutil.SetInt(cmd.Context(), "count", 0)
				cmdutil.SetBool(cmd.Context(), "flag", false)
				return nil
			},
		}
		cmd.SetContext(cmdutil.WithTelemetry(context.Background(), client))
		cmdutil.RecordTelemetry(cmd)
		err := cmd.RunE(cmd, nil)
		assert.NilError(t, err)
		err = client.Close()
		assert.NilError(t, err)

		assert.Check(t, cmp.DeepEqual(properties(recorder.Tracks()), []analytics.Properties{
			{
				"command":   "banana",
				"flags":     "",
				"exit_code": clierrors.ExitSuccess,
				"count":     0,
				"flag":      false,
			},
		}))
	})

	t.Run("SetEnum drops a value when the allowed list is empty", func(t *testing.T) {
		recorder, client := newTelemetry(t)
		cmd := &cobra.Command{
			Use: "banana",
			RunE: func(cmd *cobra.Command, args []string) error {
				cmdutil.SetEnum(cmd.Context(), "mode", "scan")
				return nil
			},
		}
		cmd.SetContext(cmdutil.WithTelemetry(context.Background(), client))
		cmdutil.RecordTelemetry(cmd)
		err := cmd.RunE(cmd, nil)
		assert.NilError(t, err)
		err = client.Close()
		assert.NilError(t, err)

		assert.Check(t, cmp.DeepEqual(properties(recorder.Tracks()), []analytics.Properties{
			{
				"command":   "banana",
				"flags":     "",
				"exit_code": clierrors.ExitSuccess,
			},
		}))
	})

	t.Run("last write of a typed prop wins", func(t *testing.T) {
		recorder, client := newTelemetry(t)
		cmd := &cobra.Command{
			Use: "banana",
			RunE: func(cmd *cobra.Command, args []string) error {
				cmdutil.SetInt(cmd.Context(), "n", 1)
				cmdutil.SetInt(cmd.Context(), "n", 2)
				return nil
			},
		}
		cmd.SetContext(cmdutil.WithTelemetry(context.Background(), client))
		cmdutil.RecordTelemetry(cmd)
		err := cmd.RunE(cmd, nil)
		assert.NilError(t, err)
		err = client.Close()
		assert.NilError(t, err)

		assert.Check(t, cmp.DeepEqual(properties(recorder.Tracks()), []analytics.Properties{
			{
				"command":   "banana",
				"flags":     "",
				"exit_code": clierrors.ExitSuccess,
				"n":         2,
			},
		}))
	})

	t.Run("typed setters on a context without telemetry are no-ops", func(t *testing.T) {
		cmdutil.SetInt(context.Background(), "count", 3)
		cmdutil.SetBool(context.Background(), "flag", true)
		cmdutil.SetEnum(context.Background(), "mode", "scan", "scan")
		cmdutil.SetUUID(context.Background(), "project_id", "7b20e4c0-0000-4000-8000-000000000001")
	})

	// Props are recorded after the handler returns, so an outcome set before a
	// failure still reaches the event.
	t.Run("records props set before a failing RunE returned", func(t *testing.T) {
		recorder, client := newTelemetry(t)
		wantErr := fmt.Errorf("trigger could not be created")
		cmd := &cobra.Command{
			Use: "onboard",
			RunE: func(cmd *cobra.Command, args []string) error {
				cmdutil.SetTelemetryProp(cmd.Context(), "onboard_project_setup", "trigger_failed")
				return wantErr
			},
		}
		ctx := cmdutil.WithTelemetry(context.Background(), client)
		cmd.SetContext(ctx)
		cmdutil.RecordTelemetry(cmd)
		assert.Check(t, cmp.ErrorIs(cmd.RunE(cmd, nil), wantErr))
		assert.NilError(t, client.Close())

		assert.Check(t, cmp.DeepEqual(properties(recorder.Tracks()), []analytics.Properties{
			{
				"command":               "onboard",
				"flags":                 "",
				"exit_code":             clierrors.ExitGeneralError,
				"error_code":            "unclassified",
				"onboard_project_setup": "trigger_failed",
			},
		}))
	})

	// Telemetry is best-effort. WithTelemetry installs the property set, so a
	// context without one has no sender either and nothing to attach a property
	// to: business logic that records an outcome while running under a bare
	// context must be dropped quietly rather than panic.
	t.Run("recording a prop without telemetry in the context is a no-op", func(t *testing.T) {
		cmdutil.SetTelemetryProp(context.Background(), "onboard_mode", "scan")
	})

	// A sender re-installed mid-run must not discard outcomes already recorded,
	// since properties belong to the invocation rather than to the sender.
	t.Run("reinstalling telemetry keeps props already recorded", func(t *testing.T) {
		recorder, client := newTelemetry(t)
		cmd := &cobra.Command{
			Use: "onboard",
			RunE: func(cmd *cobra.Command, args []string) error {
				cmdutil.SetTelemetryProp(cmd.Context(), "onboard_mode", "scan")
				cmd.SetContext(cmdutil.WithTelemetry(cmd.Context(), client))
				return nil
			},
		}
		cmd.SetContext(cmdutil.WithTelemetry(context.Background(), client))
		cmdutil.RecordTelemetry(cmd)
		assert.NilError(t, cmd.RunE(cmd, nil))
		assert.NilError(t, client.Close())

		assert.Check(t, cmp.DeepEqual(properties(recorder.Tracks()), []analytics.Properties{
			{
				"command":      "onboard",
				"flags":        "",
				"exit_code":    clierrors.ExitSuccess,
				"onboard_mode": "scan",
			},
		}))
	})

	t.Run("includes extra props set via SetTelemetryProp", func(t *testing.T) {
		recorder, client := newTelemetry(t)
		cmd := &cobra.Command{
			Use: "api",
			RunE: func(cmd *cobra.Command, args []string) error {
				cmdutil.SetTelemetryProp(cmd.Context(), "api_path", "api/v2/me")
				return nil
			},
		}
		cmd.SetContext(cmdutil.WithTelemetry(context.Background(), client))
		cmdutil.RecordTelemetry(cmd)
		assert.NilError(t, cmd.RunE(cmd, nil))
		assert.NilError(t, client.Close())

		now := time.Now()
		assert.Check(t, cmp.DeepEqual(recorder.Tracks(), []analytics.Track{
			{
				Timestamp: now,
				UserId:    userID,
				Event:     "command_invocation",
				Properties: analytics.Properties{
					"app_name":  "circleci-cli",
					"command":   "api",
					"flags":     "",
					"exit_code": clierrors.ExitSuccess,
					"api_path":  "api/v2/me",
				},
				Context: &analytics.Context{
					App: analytics.AppInfo{
						Name:    "circleci-cli",
						Version: "1.2.3",
					},
					Device: analytics.DeviceInfo{
						Id:    instanceID,
						Model: "x86_64",
						Type:  "debian",
					},
					OS: analytics.OSInfo{Name: "linux", Version: "24.04"},
				},
				Integrations: analytics.NewIntegrations().Enable("Amplitude"),
			},
		}, fakesegment.CompareTrack, fakesegment.CompareTime))
	})
}

func TestTypedSettersDropCoreKeys(t *testing.T) {
	recorder, client := newTelemetry(t)
	cmd := &cobra.Command{
		Use:  "banana",
		RunE: func(cmd *cobra.Command, args []string) error { return nil },
	}
	cmd.SetContext(cmdutil.WithTelemetry(context.Background(), client))
	ctx := cmd.Context()

	cmdutil.SetInt(ctx, "exit_code", 99)
	cmdutil.SetBool(ctx, "flags", true)
	cmdutil.SetEnum(ctx, "command", "x", "x")
	cmdutil.SetUUID(ctx, "command", "7b20e4c0-0000-4000-8000-000000000001")
	cmdutil.SetInt(ctx, "error_code", 1)
	cmdutil.SetInt(ctx, "app_name", 1)
	cmdutil.SetInt(ctx, "ext_x", 1)
	cmdutil.RecordTelemetryNow(cmd)
	assert.NilError(t, client.Close())

	tracks := recorder.Tracks()
	assert.Assert(t, cmp.Len(tracks, 1))
	props := tracks[0].Properties
	t.Run("keeps the CLI's own values", func(t *testing.T) {
		assert.Check(t, cmp.Equal(props["command"], "banana"))
		assert.Check(t, cmp.Equal(props["flags"], ""))
		assert.Check(t, cmp.Equal(props["exit_code"], clierrors.ExitSuccess))
	})
	t.Run("sets no error_code", func(t *testing.T) {
		_, ok := props["error_code"]
		assert.Check(t, !ok, "error_code must be absent: %v", props)
	})
	// The sender stamps app_name after copying the caller's properties, so a
	// value that reached it would show here as 1.
	t.Run("leaves app_name to the sender", func(t *testing.T) {
		assert.Check(t, cmp.Equal(props["app_name"], "circleci-cli"))
	})
	t.Run("keeps an ext_ key", func(t *testing.T) {
		assert.Check(t, cmp.Equal(props["ext_x"], 1))
	})
}

func TestRecordTelemetryForSubcommands(t *testing.T) {
	t.Run("instruments nested subcommands", func(t *testing.T) {
		recorder, client := newTelemetry(t)

		root := &cobra.Command{Use: "circleci"}
		parent := &cobra.Command{Use: "subcommand"}
		child := &cobra.Command{
			Use:  "list",
			RunE: func(cmd *cobra.Command, args []string) error { return nil },
		}
		root.AddCommand(parent)
		parent.AddCommand(child)

		root.SetContext(cmdutil.WithTelemetry(context.Background(), client))
		parent.SetContext(root.Context())
		child.SetContext(root.Context())

		cmdutil.RecordTelemetryForSubcommands(root)
		assert.NilError(t, child.RunE(child, nil))
		assert.NilError(t, client.Close())

		now := time.Now()
		assert.Check(t, cmp.DeepEqual(recorder.Tracks(), []analytics.Track{
			{
				Timestamp: now,
				UserId:    userID,
				Event:     "command_invocation",
				Properties: analytics.Properties{
					"app_name":  "circleci-cli",
					"command":   "circleci subcommand list",
					"flags":     "",
					"exit_code": clierrors.ExitSuccess,
				},
				Context: &analytics.Context{
					App: analytics.AppInfo{
						Name:    "circleci-cli",
						Version: "1.2.3",
					},
					Device: analytics.DeviceInfo{
						Id:    instanceID,
						Model: "x86_64",
						Type:  "debian",
					},
					OS: analytics.OSInfo{Name: "linux", Version: "24.04"},
				},
				Integrations: analytics.NewIntegrations().Enable("Amplitude"),
			},
		}, fakesegment.CompareTrack, fakesegment.CompareTime))
	})

	t.Run("skips subcommands with nil RunE", func(t *testing.T) {
		recorder, client := newTelemetry(t)

		root := &cobra.Command{Use: "circleci"}
		child := &cobra.Command{Use: "help"} // no RunE
		root.AddCommand(child)
		root.SetContext(cmdutil.WithTelemetry(context.Background(), client))

		cmdutil.RecordTelemetryForSubcommands(root)
		assert.NilError(t, client.Close())

		assert.Check(t, cmp.Nil(child.RunE))
		assert.Check(t, cmp.Len(recorder.Tracks(), 0))
	})

	t.Run("skips subcommands with telemetry disabled", func(t *testing.T) {
		recorder, client := newTelemetry(t)

		root := &cobra.Command{Use: "circleci"}
		child := &cobra.Command{
			Use:  "send-telemetry",
			RunE: func(cmd *cobra.Command, args []string) error { return nil },
		}
		cmdutil.DisableTelemetry(child)
		root.AddCommand(child)

		root.SetContext(cmdutil.WithTelemetry(context.Background(), client))

		cmdutil.RecordTelemetryForSubcommands(root)
		assert.NilError(t, child.RunE(child, nil))
		assert.NilError(t, client.Close())

		assert.Check(t, cmp.Len(recorder.Tracks(), 0))
	})
}

// recordingDestination is a telemetry destination that records the events it
// receives so tests can assert on them synchronously, without spawning the
// out-of-process sender or hitting the network.
type recordingDestination struct {
	mu     sync.Mutex
	tracks []analytics.Track
}

func (r *recordingDestination) Enqueue(track analytics.Track) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.tracks = append(r.tracks, track)
	return nil
}

func (r *recordingDestination) Close() error { return nil }

func (r *recordingDestination) Tracks() []analytics.Track {
	r.mu.Lock()
	defer r.mu.Unlock()
	return slices.Clone(r.tracks)
}

func newTelemetry(t *testing.T) (*recordingDestination, *telemetry.Sender) {
	t.Helper()

	ctx := iostream.Testing(context.Background())

	recorder := &recordingDestination{}

	client, err := telemetry.NewSender(ctx, telemetry.Config{
		Send:            false,
		Log:             true,
		TestDestination: recorder,
		Metadata: telemetry.Meta{
			Version:    "1.2.3",
			InstanceID: uuid.MustParse(instanceID),
			UserID:     uuid.MustParse(userID),
			HostInfo: &host.InfoStat{
				OS:              "linux",
				Platform:        "ubuntu",
				PlatformFamily:  "debian",
				PlatformVersion: "24.04",
				KernelVersion:   "7.0.3",
				KernelArch:      "x86_64",
			},
		},
	})
	assert.NilError(t, err)
	t.Cleanup(func() {
		_ = client.Close()
	})

	return recorder, client
}

const (
	userID     = "cb3ce909-79b7-4a12-baa4-ecb986047e37"
	instanceID = "536bbd16-bf6c-4d1c-bf2c-fc2bb474fb42"
)

// setFromBusinessLogic records props the way a package outside internal/cmd does:
// from a ctx alone, with no access to the cobra command.
func setFromBusinessLogic(ctx context.Context) {
	cmdutil.SetTelemetryProp(ctx, "onboard_mode", "scan")
	cmdutil.SetTelemetryProp(ctx, "onboard_signup", "completed")
}

// properties reduces recorded tracks to their properties, for tests asserting on
// the props alone. The full event shape is pinned by the subtests above, which
// also pin app_name; here the sender's own app_name is left out.
func properties(tracks []analytics.Track) []analytics.Properties {
	props := make([]analytics.Properties, 0, len(tracks))
	for _, track := range tracks {
		p := analytics.Properties{}
		for k, v := range track.Properties {
			if k != "app_name" {
				p[k] = v
			}
		}
		props = append(props, p)
	}
	return props
}

// exitStatusErr is a stand-in for an error that carries its own exit status,
// such as an extension's.
type exitStatusErr struct{ status int }

func (e exitStatusErr) Error() string     { return fmt.Sprintf("exited %d", e.status) }
func (e exitStatusErr) ExitStatus() int   { return e.status }
func (e exitStatusErr) ErrorCode() string { return "test.exited" }

func TestRecordTelemetryNow_Agent(t *testing.T) {
	run := func(t *testing.T, ctx context.Context) analytics.Properties {
		t.Helper()
		recorder, client := newTelemetry(t)
		cmd := &cobra.Command{
			Use:  "banana",
			RunE: func(cmd *cobra.Command, args []string) error { return nil },
		}
		cmd.SetContext(cmdutil.WithTelemetry(ctx, client))
		cmdutil.RecordTelemetryNow(cmd)
		assert.NilError(t, client.Close())
		tracks := recorder.Tracks()
		assert.Assert(t, cmp.Len(tracks, 1))
		return tracks[0].Properties
	}

	t.Run("records the detected agent on the event", func(t *testing.T) {
		props := run(t, cmdutil.WithAgentName(context.Background(), "codex"))
		assert.Check(t, cmp.Equal(props["agent"], "codex"))
	})

	t.Run("leaves the property out when no agent is detected", func(t *testing.T) {
		props := run(t, cmdutil.WithAgentName(context.Background(), ""))
		_, ok := props["agent"]
		assert.Check(t, !ok, "agent must be absent: %v", props)
	})

	t.Run("a command cannot overwrite it", func(t *testing.T) {
		ctx := cmdutil.WithAgentName(context.Background(), "codex")
		recorder, client := newTelemetry(t)
		cmd := &cobra.Command{
			Use: "banana",
			RunE: func(cmd *cobra.Command, args []string) error {
				cmdutil.SetEnum(cmd.Context(), "agent", "spoofed", "spoofed")
				return nil
			},
		}
		cmd.SetContext(cmdutil.WithTelemetry(ctx, client))
		cmdutil.RecordTelemetry(cmd)
		assert.NilError(t, cmd.RunE(cmd, nil))
		assert.NilError(t, client.Close())
		tracks := recorder.Tracks()
		assert.Assert(t, cmp.Len(tracks, 1))
		assert.Check(t, cmp.Equal(tracks[0].Properties["agent"], "codex"))
	})
}

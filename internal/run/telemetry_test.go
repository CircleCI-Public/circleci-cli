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

package run_test

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"slices"
	"sync"
	"testing"

	"github.com/google/uuid"
	"github.com/segmentio/analytics-go/v3"
	"github.com/shirou/gopsutil/v4/host"
	"github.com/spf13/cobra"
	"gotest.tools/v3/assert"
	"gotest.tools/v3/assert/cmp"

	"github.com/CircleCI-Public/circleci-cli/clikit/iostream"
	"github.com/CircleCI-Public/circleci-cli/internal/apiclient"
	"github.com/CircleCI-Public/circleci-cli/internal/cmdutil"
	"github.com/CircleCI-Public/circleci-cli/internal/run"
	"github.com/CircleCI-Public/circleci-cli/internal/telemetry"
)

func TestTelemetryStatus(t *testing.T) {
	tests := []struct {
		name           string
		phase          string
		outcome        string
		currentOutcome string
		want           string
	}{
		{
			name:  "created",
			phase: "created",
			want:  run.TelemetryInProgress,
		},
		{
			name:  "queued",
			phase: "queued",
			want:  run.TelemetryInProgress,
		},
		{
			name:  "started",
			phase: "started",
			want:  run.TelemetryInProgress,
		},
		{
			name:           "started but failing",
			phase:          "started",
			currentOutcome: "failed",
			want:           run.TelemetryInProgress,
		},
		{
			name:  "held",
			phase: "held",
			want:  run.TelemetryInProgress,
		},
		{
			name:  "unknown phase",
			phase: "pondering",
			want:  run.TelemetryInProgress,
		},
		{
			name:           "ended succeeded via current_outcome",
			phase:          "ended",
			currentOutcome: "succeeded",
			want:           "succeeded",
		},
		{
			name:    "ended succeeded via outcome",
			phase:   "ended",
			outcome: "succeeded",
			want:    "succeeded",
		},
		{
			name:           "outcome wins over current_outcome",
			phase:          "ended",
			outcome:        "failed",
			currentOutcome: "succeeded",
			want:           "failed",
		},
		{
			name:           "ended canceled",
			phase:          "ended",
			currentOutcome: "canceled",
			want:           run.TelemetryCanceled,
		},
		{
			name:           "ended errored",
			phase:          "ended",
			currentOutcome: "errored",
			want:           "errored",
		},
		{
			name:           "ended infrastructure_fail",
			phase:          "ended",
			currentOutcome: "infrastructure_fail",
			want:           "infrastructure_fail",
		},
		{
			name:           "ended not_run",
			phase:          "ended",
			currentOutcome: "not_run",
			want:           "not_run",
		},
		{
			name:  "ended with no outcome at all",
			phase: "ended",
			want:  "",
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			assert.Check(t, cmp.Equal(run.TelemetryStatus(tc.phase, tc.outcome, tc.currentOutcome), tc.want))
		})
	}
}

func TestRecordRunTelemetry_Status(t *testing.T) {
	tests := []struct {
		name    string
		phase   string
		outcome string
		want    string
	}{
		{
			name:    "succeeded",
			phase:   "ended",
			outcome: "succeeded",
			want:    "succeeded",
		},
		{
			name:    "failed",
			phase:   "ended",
			outcome: "failed",
			want:    "failed",
		},
		{
			name:    "canceled",
			phase:   "ended",
			outcome: "canceled",
			want:    "canceled",
		},
		{
			name:    "errored",
			phase:   "ended",
			outcome: "errored",
			want:    "errored",
		},
		{
			name:    "infrastructure_fail",
			phase:   "ended",
			outcome: "infrastructure_fail",
			want:    "infrastructure_fail",
		},
		{
			name:    "timedout",
			phase:   "ended",
			outcome: "timedout",
			want:    "timedout",
		},
		{
			name:    "not_run",
			phase:   "ended",
			outcome: "not_run",
			want:    "not_run",
		},
		{
			name:    "unauthorized",
			phase:   "ended",
			outcome: "unauthorized",
			want:    "unauthorized",
		},
		{
			name:    "unknown outcome is dropped",
			phase:   "ended",
			outcome: "mystery",
		},
		{
			name:  "ended with no outcome is dropped",
			phase: "ended",
		},
		{
			name:  "started is in_progress",
			phase: "started",
			want:  run.TelemetryInProgress,
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			props := recordRun(t, &apiclient.RunV3{
				ID:             uuid.MustParse("5c1a0000-0000-4000-8000-000000000002"),
				Phase:          tc.phase,
				CurrentOutcome: tc.outcome,
			})
			got, ok := props["run_status"]
			if tc.want == "" {
				assert.Check(t, !ok, "run_status must be absent: %v", props)
				return
			}
			assert.Check(t, cmp.Equal(got, tc.want))
		})
	}
}

func TestRecordRunTelemetry_BranchHash(t *testing.T) {
	projectID := uuid.MustParse("a0000000-0000-4000-8000-000000000001")
	sum := sha256.Sum256([]byte("a0000000-0000-4000-8000-000000000001:main"))

	tests := []struct {
		name      string
		branch    string
		projectID uuid.UUID
		want      string
	}{
		{
			name:      "branch with a project",
			branch:    "main",
			projectID: projectID,
			want:      hex.EncodeToString(sum[:]),
		},
		{
			name:   "branch without a project",
			branch: "main",
		},
		{
			name:      "tag run with no branch",
			projectID: projectID,
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			props := recordRun(t, &apiclient.RunV3{
				ID:             uuid.MustParse("5c1a0000-0000-4000-8000-000000000002"),
				Phase:          "ended",
				CurrentOutcome: "succeeded",
				Branch:         tc.branch,
				ProjectID:      tc.projectID,
			})
			got, ok := props["branch_hash"]
			if tc.want == "" {
				assert.Check(t, !ok, "branch_hash must be absent: %v", props)
				if tc.projectID == uuid.Nil {
					_, ok := props["project_id_hash"]
					assert.Check(t, !ok, "project_id_hash must be absent: %v", props)
				}
				return
			}
			assert.Check(t, cmp.Equal(got, tc.want))
		})
	}
}

// recordRun records r through RecordRunTelemetry and returns the properties of
// the single command_invocation event it produced.
func recordRun(t *testing.T, r *apiclient.RunV3) analytics.Properties {
	t.Helper()

	rec := &recorder{}
	client, err := telemetry.NewSender(iostream.Testing(context.Background()), telemetry.Config{
		Send:            false,
		TestDestination: rec,
		Metadata: telemetry.Meta{
			Version:    "1.2.3",
			InstanceID: uuid.MustParse("536bbd16-bf6c-4d1c-bf2c-fc2bb474fb42"),
			UserID:     uuid.MustParse("cb3ce909-79b7-4a12-baa4-ecb986047e37"),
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
	t.Cleanup(func() { _ = client.Close() })

	cmd := &cobra.Command{Use: "banana"}
	cmd.SetContext(cmdutil.WithTelemetry(context.Background(), client))
	run.RecordRunTelemetry(cmd.Context(), r)
	cmdutil.RecordTelemetryNow(cmd)
	err = client.Close()
	assert.NilError(t, err)

	tracks := rec.Tracks()
	assert.Assert(t, cmp.Len(tracks, 1))
	return tracks[0].Properties
}

// recorder collects the tracks the sender enqueues.
type recorder struct {
	mu     sync.Mutex
	tracks []analytics.Track
}

func (r *recorder) Enqueue(track analytics.Track) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.tracks = append(r.tracks, track)
	return nil
}

func (r *recorder) Close() error { return nil }

func (r *recorder) Tracks() []analytics.Track {
	r.mu.Lock()
	defer r.mu.Unlock()
	return slices.Clone(r.tracks)
}

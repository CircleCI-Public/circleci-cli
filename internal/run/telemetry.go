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

package run

import (
	"context"

	"github.com/google/uuid"

	"github.com/CircleCI-Public/circleci-cli/internal/apiclient"
	"github.com/CircleCI-Public/circleci-cli/internal/cmdutil"
)

// Telemetry status values for run_status, workflow_status and run_final_status.
const (
	TelemetryInProgress = "in_progress"
	TelemetrySucceeded  = "succeeded"
	TelemetryFailed     = "failed"
	TelemetryCanceled   = "canceled"
)

// telemetryStatuses is the set run_status and workflow_status may take. An
// outcome outside it is dropped.
var telemetryStatuses = []string{TelemetryInProgress, "succeeded", "failed", "canceled", "errored", "infrastructure_fail", "timedout", "not_run", "unauthorized"}

// TelemetryStatus is in_progress until the phase is ended, then the outcome
// verbatim, or the current outcome when the outcome is empty. An ended entity
// with neither returns "".
func TelemetryStatus(phase, outcome, currentOutcome string) string {
	if phase != apiclient.PhaseEnded {
		return TelemetryInProgress
	}
	if outcome != "" {
		return outcome
	}
	return currentOutcome
}

// RecordRunTelemetry records the hashed run, project, branch and commit
// identifiers and the run's status on the current invocation's event.
func RecordRunTelemetry(ctx context.Context, r *apiclient.RunV3) {
	cmdutil.SetHashedID(ctx, "run_id_hash", r.ID)
	cmdutil.SetHashedID(ctx, "project_id_hash", r.ProjectID)
	if r.Branch != "" && r.ProjectID != uuid.Nil {
		cmdutil.SetHashedProp(ctx, "branch_hash", r.ProjectID.String()+":"+r.Branch)
	}
	cmdutil.SetHashedProp(ctx, "commit_sha_hash", r.Revision)
	cmdutil.SetEnum(ctx, "run_status", TelemetryStatus(r.Phase, r.Outcome, r.CurrentOutcome), telemetryStatuses...)
}

// RecordWorkflowTelemetry records the hashed workflow, run and project
// identifiers and the workflow's status on the current invocation's event.
func RecordWorkflowTelemetry(ctx context.Context, wf *apiclient.WorkflowV3) {
	cmdutil.SetHashedID(ctx, "workflow_id_hash", wf.ID)
	cmdutil.SetHashedID(ctx, "run_id_hash", wf.RunID)
	cmdutil.SetHashedID(ctx, "project_id_hash", wf.ProjectID)
	cmdutil.SetEnum(ctx, "workflow_status", TelemetryStatus(wf.Phase, wf.Outcome, wf.CurrentOutcome), telemetryStatuses...)
}

// RecordJobTelemetry records the hashed run, workflow and project identifiers
// of a job on the current invocation's event, so a read of the job's details or
// output joins with workflow get and the run commands. A job's pipeline ID is
// its run's ID.
func RecordJobTelemetry(ctx context.Context, j *apiclient.JobV3) {
	cmdutil.SetHashedID(ctx, "run_id_hash", j.PipelineID)
	cmdutil.SetHashedID(ctx, "workflow_id_hash", j.WorkflowID)
	cmdutil.SetHashedID(ctx, "project_id_hash", j.ProjectID)
}

// RecordRunFinalStatus records how a watched run ended: succeeded, failed or
// canceled. Any other value records nothing.
func RecordRunFinalStatus(ctx context.Context, status string) {
	cmdutil.SetEnum(ctx, "run_final_status", status, TelemetrySucceeded, TelemetryFailed, TelemetryCanceled)
}

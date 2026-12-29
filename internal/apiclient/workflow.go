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

package apiclient

import (
	"context"
	"net/http"
	"time"

	"github.com/google/uuid"

	"github.com/CircleCI-Public/circleci-cli/internal/httpcl"
)

// --- V3 wire types ---

type workflowAttributesWire struct {
	Name           string     `json:"name"`
	Phase          string     `json:"phase"`
	Outcome        string     `json:"outcome"`
	CurrentOutcome string     `json:"current_outcome,omitempty"`
	CreatedAt      time.Time  `json:"created_at"`
	EndedAt        *time.Time `json:"ended_at"`
}

type workflowReferencesWire struct {
	Run struct {
		ID uuid.UUID `json:"id"`
	} `json:"run"`
	Project struct {
		ID uuid.UUID `json:"id"`
	} `json:"project"`
	User struct {
		ID uuid.UUID `json:"id"`
	} `json:"user"`
}

type workflowWire struct {
	ID         uuid.UUID              `json:"id"`
	Attributes workflowAttributesWire `json:"attributes"`
	References workflowReferencesWire `json:"references"`
}

func (w workflowWire) toWorkflowV3() WorkflowV3 {
	a := w.Attributes
	return WorkflowV3{
		ID:             w.ID,
		Name:           a.Name,
		Phase:          a.Phase,
		Outcome:        a.Outcome,
		CurrentOutcome: a.CurrentOutcome,
		CreatedAt:      a.CreatedAt,
		EndedAt:        a.EndedAt,
		RunID:          w.References.Run.ID,
		ProjectID:      w.References.Project.ID,
	}
}

// --- V3 domain types ---

// WorkflowV3 holds workflow detail from the V3 API.
type WorkflowV3 struct {
	ID             uuid.UUID  `json:"id"`
	Name           string     `json:"name"`
	Phase          string     `json:"phase"`
	Outcome        string     `json:"outcome,omitempty"`
	CurrentOutcome string     `json:"current_outcome,omitempty"`
	CreatedAt      time.Time  `json:"created_at"`
	EndedAt        *time.Time `json:"ended_at,omitempty"`
	RunID          uuid.UUID  `json:"run_id"`
	ProjectID      uuid.UUID  `json:"project_id"`
}

// Status derives a display status from phase and outcome.
func (w WorkflowV3) Status() string {
	return PhaseOutcomeStatus(w.Phase, w.Outcome, w.CurrentOutcome)
}

// GetWorkflowV3 fetches a single workflow by UUID from the V3 API.
func (c *Client) GetWorkflowV3(ctx context.Context, id uuid.UUID) (*WorkflowV3, error) {
	var env v3Entity[workflowWire]
	_, err := c.main.Call(ctx, httpcl.NewRequest(http.MethodGet, "/api/v3/workflows/%s",
		httpcl.RouteParams(id),
		httpcl.JSONDecoder(&env),
	))
	if err != nil {
		return nil, err
	}
	wf := env.Data.toWorkflowV3()
	return &wf, nil
}

// GetRunWorkflowsV3 fetches workflows for a run from the V3 API.
func (c *Client) GetRunWorkflowsV3(ctx context.Context, runID uuid.UUID) ([]WorkflowV3, error) {
	workflows := []WorkflowV3{}
	cursor := ""
	for {
		var resp v3List[workflowWire]
		_, err := c.main.Call(ctx, httpcl.NewRequest(http.MethodGet, "/api/v3/workflows",
			filterParam("run_id", runID.String()),
			pageCursor(cursor),
			httpcl.JSONDecoder(&resp),
		))
		if err != nil {
			return nil, err
		}
		for _, w := range resp.Data {
			workflows = append(workflows, w.toWorkflowV3())
		}
		if resp.Page.Next == nil || *resp.Page.Next == "" {
			return workflows, nil
		}
		cursor = *resp.Page.Next
	}
}

// RerunOptions selects what a workflow rerun reruns. The zero value reruns every
// job from scratch.
type RerunOptions struct {
	// FromFailed reruns only the failed jobs (and their dependents).
	FromFailed bool
	// EnableSSH reruns Jobs with SSH access for the user who triggers the rerun.
	// The API only accepts it together with Jobs.
	EnableSSH bool
	// Jobs limits the rerun to these job IDs. The API rejects it together with
	// FromFailed.
	Jobs []uuid.UUID
}

// rerunRequest is the v3 request body. The field names are the v3 ones —
// "is_from_failed" and "is_ssh_enabled", not the v2 "from_failed" and
// "enable_ssh" that the service's own internal client still uses. The v3
// handler tolerates unknown fields rather than rejecting them, so sending a v2
// name silently drops the option: it once reran everything from scratch, with a
// 201 and a new workflow to make it look like it had worked.
//
// is_ssh_enabled and jobs are omitted when unset, so a plain rerun sends only
// is_from_failed.
type rerunRequest struct {
	IsFromFailed bool        `json:"is_from_failed"`
	IsSSHEnabled bool        `json:"is_ssh_enabled,omitempty"`
	Jobs         []uuid.UUID `json:"jobs,omitempty"`
}

// RerunWorkflow triggers a rerun of the given workflow, as opts selects.
//
// It returns the id of the *new* workflow the rerun created, which is what the
// caller needs to follow the run they just started — the id passed in belongs to
// the old workflow and is of no further use.
func (c *Client) RerunWorkflow(ctx context.Context, id string, opts RerunOptions) (string, error) {
	body := rerunRequest{
		IsFromFailed: opts.FromFailed,
		IsSSHEnabled: opts.EnableSSH,
		Jobs:         opts.Jobs,
	}
	var resp v3Entity[struct {
		ID string `json:"id"`
	}]
	_, err := c.main.Call(ctx, httpcl.NewRequest(http.MethodPost, "/api/v3/workflows/%s/rerun",
		httpcl.RouteParams(id),
		httpcl.Body(body),
		httpcl.JSONDecoder(&resp),
	))
	if err != nil {
		return "", err
	}
	return resp.Data.ID, nil
}

// CancelWorkflow requests cancellation of a running workflow. Cancellation
// is processed asynchronously; the V3 API acknowledges with the workflow id.
func (c *Client) CancelWorkflow(ctx context.Context, id uuid.UUID) error {
	var resp v3Entity[struct {
		ID uuid.UUID `json:"id"`
	}]
	_, err := c.main.Call(ctx, httpcl.NewRequest(http.MethodPost, "/api/v3/workflows/%s/cancel",
		httpcl.RouteParams(id),
		httpcl.JSONDecoder(&resp),
	))
	return err
}

// ApproveJob approves an approval job that is on hold, letting the jobs that
// require it start. The V3 API has no approve endpoint, so this uses
// POST /api/v2/workflow/{id}/approve/{approval_request_id}. An approval job's
// approval_request_id is its job id, so the V3 job id is passed as it is.
func (c *Client) ApproveJob(ctx context.Context, workflowID, jobID uuid.UUID) error {
	_, err := c.main.Call(ctx, httpcl.NewRequest(http.MethodPost, "/api/v2/workflow/%s/approve/%s",
		httpcl.RouteParams(workflowID, jobID),
	))
	return err
}

// --- V3 workflow jobs ---

// JobTypeApproval is the job type of an approval job: a manual gate in a
// workflow that holds the jobs requiring it until someone approves it.
const JobTypeApproval = "approval"

type workflowJobAttributesWire struct {
	Name           string     `json:"name"`
	Phase          string     `json:"phase"`
	Type           string     `json:"type,omitempty"`
	Outcome        string     `json:"outcome,omitempty"`
	CurrentOutcome string     `json:"current_outcome,omitempty"`
	StartedAt      *time.Time `json:"started_at,omitempty"`
	EndedAt        *time.Time `json:"ended_at,omitempty"`
}

type workflowJobReferencesWire struct {
	Workflow struct {
		ID uuid.UUID `json:"id"`
	} `json:"workflow"`
	Project struct {
		ID uuid.UUID `json:"id"`
	} `json:"project"`
}

type workflowJobWire struct {
	ID         uuid.UUID                 `json:"id"`
	Attributes workflowJobAttributesWire `json:"attributes"`
	References workflowJobReferencesWire `json:"references"`
}

// WorkflowJobV3 is a job belonging to a workflow from the V3 API.
type WorkflowJobV3 struct {
	ID             uuid.UUID  `json:"id"`
	Name           string     `json:"name"`
	Phase          string     `json:"phase"`
	Outcome        string     `json:"outcome,omitempty"`
	CurrentOutcome string     `json:"current_outcome,omitempty"`
	Type           string     `json:"type,omitempty"`
	ProjectID      uuid.UUID  `json:"project_id"`
	StartedAt      *time.Time `json:"started_at,omitempty"`
	EndedAt        *time.Time `json:"ended_at,omitempty"`
}

// Failed reports whether the job ended in failure: failed, errored, an
// infrastructure failure or a timeout. Like runs, an ended job may report only
// current_outcome, so that is read when outcome is empty. A job still running
// is not failed, whatever its current_outcome says.
func (w WorkflowJobV3) Failed() bool {
	switch w.endedOutcome() {
	case "failed", "errored", "infrastructure_fail", "timedout":
		return true
	default:
		return false
	}
}

// Succeeded reports whether the job ended successfully, reading current_outcome
// the same way Failed does. A job still running has not succeeded.
func (w WorkflowJobV3) Succeeded() bool {
	return w.endedOutcome() == "succeeded"
}

// endedOutcome is the job's outcome, falling back to current_outcome for an
// ended job that reports only that.
func (w WorkflowJobV3) endedOutcome() string {
	if w.Outcome == "" && w.Phase == PhaseEnded {
		return w.CurrentOutcome
	}
	return w.Outcome
}

// Status derives a display status from phase and outcome.
func (w WorkflowJobV3) Status() string {
	return PhaseOutcomeStatus(w.Phase, w.Outcome, w.CurrentOutcome)
}

// Duration is how long the job ran, from started_at to ended_at. The bool is
// false until the job has both: a job still running, or one that never started
// (an approval job, a job not run), has no duration yet. A negative span, which
// two clocks can produce, reads as zero rather than as a duration in the past.
func (w WorkflowJobV3) Duration() (time.Duration, bool) {
	if w.StartedAt == nil || w.EndedAt == nil {
		return 0, false
	}
	return max(w.EndedAt.Sub(*w.StartedAt), 0), true
}

func (w workflowJobWire) toDomain() WorkflowJobV3 {
	a := w.Attributes
	return WorkflowJobV3{
		ID:             w.ID,
		Name:           a.Name,
		Phase:          effectiveJobPhase(a.Phase, a.StartedAt),
		Outcome:        a.Outcome,
		CurrentOutcome: a.CurrentOutcome,
		Type:           a.Type,
		ProjectID:      w.References.Project.ID,
		StartedAt:      a.StartedAt,
		EndedAt:        a.EndedAt,
	}
}

// effectiveJobPhase corrects the phase the jobs *list* endpoint reports, which is
// optimistic: it flips a job to "started" as soon as its workflow dispatches the
// job, while the job is still waiting for an executor. Observed on one workflow's
// list response, all six jobs at once:
//
//	list   GET /jobs?filter[workflow_id]=…  → phase "started", started_at null
//	detail GET /jobs/{id}                   → phase "queued",  started_at null,
//	                                          parallel_executions []
//
// started_at is stamped only when the job really begins. Taking the list's phase
// verbatim therefore shows a queued job as running — a blue ● in the interactive
// picker, "🔵 running" in the summary tables, "phase":"started" in --json — and
// then finds no steps to drill into. A "started" job with no start time is
// reported as queued instead, which is what the job's own detail says.
//
// The list also lags by a second or two the other way: a job that has just begun
// can still show a null started_at, so it reads as queued until the next poll.
// That is the lesser error — the phase and started_at it returns contradict each
// other, and the row is only ever mislabelled, never made unreachable.
func effectiveJobPhase(phase string, startedAt *time.Time) string {
	if phase == PhaseStarted && startedAt == nil {
		return PhaseQueued
	}
	return phase
}

// GetWorkflowJobsV3 returns all jobs for a workflow via the V3 API.
func (c *Client) GetWorkflowJobsV3(ctx context.Context, workflowID uuid.UUID) ([]WorkflowJobV3, error) {
	jobs := []WorkflowJobV3{}
	cursor := ""
	for {
		var resp v3List[workflowJobWire]
		_, err := c.main.Call(ctx, httpcl.NewRequest(http.MethodGet, "/api/v3/jobs",
			filterParam("workflow_id", workflowID.String()),
			pageCursor(cursor),
			httpcl.JSONDecoder(&resp),
		))
		if err != nil {
			return nil, err
		}
		for _, w := range resp.Data {
			jobs = append(jobs, w.toDomain())
		}
		if resp.Page.Next == nil || *resp.Page.Next == "" {
			return jobs, nil
		}
		cursor = *resp.Page.Next
	}
}

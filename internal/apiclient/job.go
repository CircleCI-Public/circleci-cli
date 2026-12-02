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
	"fmt"
	"net/http"
	"strconv"
	"time"

	"github.com/google/uuid"

	"github.com/CircleCI-Public/circleci-cli/internal/httpcl"
)

// Job holds the details of a CircleCI job including its steps.
type Job struct {
	Number    int64      `json:"job_number"`
	Name      string     `json:"name"`
	Status    string     `json:"status"`
	StartedAt time.Time  `json:"started_at"`
	StoppedAt *time.Time `json:"stopped_at"`
	Steps     []JobStep  `json:"steps"`
}

// JobStep is a named step within a job.
type JobStep struct {
	Name    string       `json:"name"`
	Actions []StepAction `json:"actions"`
}

// StepAction is a single action within a step, carrying the output URL.
type StepAction struct {
	Index     int        `json:"index"`
	Step      int        `json:"step"`
	Name      string     `json:"name"`
	Status    string     `json:"status"`
	ExitCode  *int       `json:"exit_code"`
	StartedAt time.Time  `json:"start_time"`
	StoppedAt *time.Time `json:"end_time"`
}

// LogLine is a single line of output from a step action.
type LogLine struct {
	Type    string `json:"type"` // "out" or "err"
	Time    string `json:"time"`
	Message string `json:"message"`
}

// --- V3 wire types ---

type jobAttributesWire struct {
	Name               string                  `json:"name"`
	Type               string                  `json:"type"`
	Phase              string                  `json:"phase"`
	Outcome            string                  `json:"outcome"`
	StartedAt          time.Time               `json:"started_at"`
	EndedAt            *time.Time              `json:"ended_at"`
	ParallelExecutions []parallelExecutionWire `json:"parallel_executions"`
	Errors             []runErrorWire          `json:"errors,omitempty"`
	Warnings           []runWarningWire        `json:"warnings,omitempty"`
}

type parallelExecutionWire struct {
	Steps []jobStepWire `json:"steps"`
}

type jobStepWire struct {
	Name      string     `json:"name"`
	Type      string     `json:"type"`
	Num       int        `json:"num"`
	Phase     string     `json:"phase"`
	Outcome   string     `json:"outcome"`
	ExitCode  *int       `json:"exit_code,omitempty"`
	StartedAt time.Time  `json:"started_at"`
	EndedAt   *time.Time `json:"ended_at"`
	Command   string     `json:"command"`
}

type jobReferencesWire struct {
	Project struct {
		ID uuid.UUID `json:"id"`
	} `json:"project"`
	Pipeline struct {
		ID uuid.UUID `json:"id"`
	} `json:"pipeline"`
	Workflow struct {
		ID uuid.UUID `json:"id"`
	} `json:"workflow"`
	User struct {
		ID uuid.UUID `json:"id"`
	} `json:"user"`
}

type jobWire struct {
	ID         uuid.UUID         `json:"id"`
	Attributes jobAttributesWire `json:"attributes"`
	References jobReferencesWire `json:"references"`
}

// --- V3 domain types ---

// JobV3 holds job detail from the V3 API.
type JobV3 struct {
	ID         uuid.UUID        `json:"id"`
	Name       string           `json:"name"`
	Type       string           `json:"type"`
	Phase      string           `json:"phase"`
	Outcome    string           `json:"outcome,omitempty"`
	StartedAt  time.Time        `json:"started_at"`
	StoppedAt  *time.Time       `json:"stopped_at,omitempty"`
	Executions []JobV3Execution `json:"executions"`
	ProjectID  uuid.UUID        `json:"project_id"`
	PipelineID uuid.UUID        `json:"pipeline_id"`
	WorkflowID uuid.UUID        `json:"workflow_id"`
	Errors     []JobError       `json:"errors,omitempty"`
	Warnings   []JobWarning     `json:"warnings,omitempty"`
}

// JobError holds an error the V3 API attaches to a job, such as the
// free-plan-no-credits-available reason a job is blocked with. A blocked job
// never starts, so it has no steps and this is the only explanation for it.
//
// URL is not from the API: the CLI sets it to the org's plan page when a plan
// upgrade fixes the error (see cmdutil.AddUpgradeLinks).
type JobError struct {
	Type    string `json:"type"`
	Message string `json:"message"`
	URL     string `json:"url,omitempty"`
}

// JobWarning holds a non-fatal warning the V3 API attaches to a job, such as
// the image deprecation notice the web app shows as a banner on the job page.
type JobWarning struct {
	Type        string `json:"type"`
	Message     string `json:"message"`
	Description string `json:"description,omitempty"`
	URL         string `json:"url,omitempty"`
}

// Status derives a display status from phase and outcome.
func (j JobV3) Status() string {
	return PhaseOutcomeStatus(j.Phase, j.Outcome, "")
}

// JobV3Execution groups the steps that ran on a single executor.
type JobV3Execution struct {
	Index int         `json:"index"`
	Steps []JobV3Step `json:"steps"`
}

// JobV3Step is a single step within a V3 job response.
type JobV3Step struct {
	Name      string     `json:"name"`
	Type      string     `json:"type"`
	Num       int        `json:"num"`
	Phase     string     `json:"phase"`
	Outcome   string     `json:"outcome,omitempty"`
	ExitCode  *int       `json:"exit_code,omitempty"`
	Command   string     `json:"command,omitempty"`
	StartedAt time.Time  `json:"started_at"`
	StoppedAt *time.Time `json:"stopped_at,omitempty"`
}

// Status derives a display status from phase and outcome.
func (s JobV3Step) Status() string {
	return PhaseOutcomeStatus(s.Phase, s.Outcome, "")
}

// GetJobV3 fetches job detail from the V3 API by UUID.
func (c *Client) GetJobV3(ctx context.Context, id uuid.UUID) (*JobV3, error) {
	var env v3Entity[jobWire]
	_, err := c.main.Call(ctx, httpcl.NewRequest(http.MethodGet, "/api/v3/jobs/%s",
		httpcl.RouteParams(id),
		httpcl.JSONDecoder(&env),
	))
	if err != nil {
		return nil, err
	}
	return env.Data.toJobV3(), nil
}

func (w jobWire) toJobV3() *JobV3 {
	a := w.Attributes
	j := &JobV3{
		ID:         w.ID,
		Name:       a.Name,
		Type:       a.Type,
		Phase:      a.Phase,
		Outcome:    a.Outcome,
		StartedAt:  a.StartedAt,
		StoppedAt:  a.EndedAt,
		ProjectID:  w.References.Project.ID,
		PipelineID: w.References.Pipeline.ID,
		WorkflowID: w.References.Workflow.ID,
	}
	for _, e := range a.Errors {
		j.Errors = append(j.Errors, JobError{Type: e.Type, Message: e.Message})
	}
	for _, w := range a.Warnings {
		j.Warnings = append(j.Warnings, JobWarning{
			Type:        w.Type,
			Message:     w.Message,
			Description: w.Description,
			URL:         w.url(),
		})
	}
	for i, pe := range a.ParallelExecutions {
		exec := JobV3Execution{Index: i}
		for _, s := range pe.Steps {
			step := JobV3Step{
				Name:      s.Name,
				Type:      s.Type,
				Num:       s.Num,
				Phase:     s.Phase,
				Outcome:   s.Outcome,
				ExitCode:  s.ExitCode,
				StartedAt: s.StartedAt,
				StoppedAt: s.EndedAt,
				Command:   s.Command,
			}
			exec.Steps = append(exec.Steps, step)
		}
		j.Executions = append(j.Executions, exec)
	}
	return j
}

// V3 lifecycle phases, as reported in the phase field of a run, workflow, job or
// step. The API is free to report others (it has its own vocabulary for the
// pre-start states); see PhaseNotStarted.
const (
	PhaseCreated = "created"
	PhaseQueued  = "queued"
	// PhaseHeld is a job, run or workflow that waits for approval.
	PhaseHeld    = "held"
	PhaseStarted = "started"
	PhaseEnded   = "ended"
)

// PhaseNotStarted reports whether a phase means the work has not begun: the
// "created", "queued" and "held" phases, and — deliberately — any phase this client does
// not recognise. Only "started" and "ended" describe work that has produced
// something to look at, so an unfamiliar phase is presumed to be another
// pre-start state rather than a synonym for one of those two. An unrecognised
// phase has no glyph of its own (PhaseOutcomeSymbol falls back to a neutral
// bullet, easily read as "running"), so the caller needs to be able to tell it
// apart from a job that is genuinely running.
func PhaseNotStarted(phase string) bool {
	return phase != PhaseStarted && phase != PhaseEnded
}

// PhaseOutcomeStatus derives a human-readable status string from V3
// phase, outcome, and current_outcome fields, prefixed with a status emoji.
// The emoji is a real Unicode glyph (e.g. "✅ succeeded"), not a ":shortcode:",
// so it renders whether or not the output is passed through glamour — piped and
// CI output show the emoji rather than a literal ":white_check_mark:". Contexts
// that lay out raw fixed-width columns (the interactive pickers, run watch)
// should use PhaseOutcomeSymbol/PhaseOutcomeText instead, since a width-2 emoji
// throws off "%-Ns" padding.
func PhaseOutcomeStatus(phase, outcome, currentOutcome string) string {
	emoji, text := phaseOutcomeParts(phase, outcome, currentOutcome)
	if emoji == "" {
		return text
	}
	return emoji + " " + text
}

// PhaseOutcomeText is PhaseOutcomeStatus without the leading emoji — the plain
// status word (e.g. "running", "not run", "succeeded"). Use it in raw
// fixed-width layouts (the interactive list pickers, run watch) where a width-2
// status emoji would misalign the columns, pairing it with PhaseOutcomeSymbol
// for a plain single-width glyph.
func PhaseOutcomeText(phase, outcome, currentOutcome string) string {
	_, text := phaseOutcomeParts(phase, outcome, currentOutcome)
	return text
}

// phaseOutcomeParts splits a V3 phase/outcome/current_outcome into its status
// emoji and human word, the single source of truth behind PhaseOutcomeStatus
// and PhaseOutcomeText. An empty emoji means the word stands alone.
func phaseOutcomeParts(phase, outcome, currentOutcome string) (emoji, text string) {
	switch phase {
	case PhaseCreated:
		return "⏳", "created"
	case PhaseQueued:
		return "⌛", "queued"
	case PhaseHeld:
		return "⏸️", "on hold"
	case PhaseStarted:
		switch currentOutcome {
		case "failed":
			return "🔴", "failing"
		case "canceled":
			return "🚫", "canceling"
		case "errored":
			return "⚠️", "erroring"
		default:
			return "🔵", "running"
		}
	case PhaseEnded:
		// The V3 runs API reports only current_outcome, never outcome,
		// even once a run has ended (a rerun can change it later).
		if outcome == "" {
			return outcomeParts(currentOutcome)
		}
		return outcomeParts(outcome)
	default:
		return "", phase
	}
}

// PhaseOutcomeSymbol is like PhaseOutcomeStatus but returns a single plain,
// single-width Unicode glyph (e.g. "✓") rather than a status emoji. Use it in
// raw fixed-width layouts — the interactive list pickers, run watch — where the
// width-2 emoji from PhaseOutcomeStatus would throw off column padding.
func PhaseOutcomeSymbol(phase, outcome, currentOutcome string) string {
	switch phase {
	case PhaseCreated, PhaseQueued:
		return "○"
	case PhaseHeld:
		return "‖"
	case PhaseStarted:
		switch currentOutcome {
		case "failed":
			return "✗"
		case "canceled":
			return "⊘"
		case "errored":
			return "!"
		default:
			return "●"
		}
	case PhaseEnded:
		// As in PhaseOutcomeStatus, the V3 runs API reports only
		// current_outcome once a run has ended.
		if outcome == "" {
			return outcomeSymbol(currentOutcome)
		}
		return outcomeSymbol(outcome)
	default:
		return "•"
	}
}

// outcomeSymbol maps a terminal outcome to a plain Unicode glyph, the
// emoji-free counterpart of outcomeParts. Unknown outcomes fall back to a
// neutral bullet.
func outcomeSymbol(outcome string) string {
	switch outcome {
	case "succeeded":
		return "✓"
	case "failed":
		return "✗"
	case "canceled":
		return "⊘"
	case "unauthorized":
		return "⊘"
	case "not_run":
		return "⊘"
	case "errored", "infrastructure_fail", "timedout":
		return "!"
	default:
		return "•"
	}
}

// outcomeParts splits a terminal run/job outcome into its status emoji and
// human word. An empty emoji means the word stands alone, so unknown outcomes
// pass through undecorated and new API values stay readable.
func outcomeParts(outcome string) (emoji, text string) {
	switch outcome {
	case "succeeded":
		return "✅", "succeeded"
	case "failed":
		return "❌", "failed"
	case "canceled":
		return "⚪", "canceled"
	case "unauthorized":
		return "🔒", "unauthorized"
	case "not_run":
		// A run that never executed (e.g. its config could not be fetched or
		// compiled) — a no-entry glyph, not a warning, since nothing ran. The
		// underscore-free wording reads better than the raw "not_run" outcome.
		return "🚫", "not run"
	case "errored", "infrastructure_fail", "timedout":
		return "⚠️", outcome
	default:
		return "", outcome
	}
}

// GetJobStdoutRange fetches a step's stdout starting at byte offset, returning
// the bytes from that offset and whether stdout has finished — the API reports
// completion via the "X-Terminal: true" response header. Pass offset 0 for the
// first read and the number of bytes already consumed thereafter to resume
// (sent as "Range: bytes=<offset>-"). Bytes are returned raw, with ANSI styling
// intact, for colored display in a pager.
func (c *Client) GetJobStdoutRange(ctx context.Context, jobID uuid.UUID, execution, stepNum int, offset int64) (data []byte, terminal bool, err error) {
	var output []byte
	var header http.Header
	_, err = c.main.Call(ctx, httpcl.NewRequest(http.MethodGet, "/api/v3/jobs/%s/stdout",
		httpcl.RouteParams(jobID),
		filterParam("execution", strconv.Itoa(execution)),
		filterParam("step_num", strconv.Itoa(stepNum)),
		httpcl.Header("Range", fmt.Sprintf("bytes=%d-", offset)),
		httpcl.BytesDecoder(&output),
		httpcl.CaptureHeader(&header),
	))
	if err != nil {
		return nil, false, err
	}
	terminal = header.Get("X-Terminal") == "true"
	return output, terminal, nil
}

func (c *Client) GetJobStdout(ctx context.Context, jobID uuid.UUID, execution, stepNum int) ([]byte, error) {
	var output []byte
	_, err := c.main.Call(ctx, httpcl.NewRequest(http.MethodGet, "/api/v3/jobs/%s/stdout",
		httpcl.RouteParams(jobID),
		filterParam("execution", strconv.Itoa(execution)),
		filterParam("step_num", strconv.Itoa(stepNum)),
		httpcl.BytesDecoder(&output),
	))
	if err != nil {
		return nil, err
	}

	return output, nil
}

// GetJobStdoutCondensed fetches a step's stdout condensed to its most
// error-relevant lines (noisy/repetitive output filtered out server-side).
// The endpoint returns raw text (octet-stream).
func (c *Client) GetJobStdoutCondensed(ctx context.Context, jobID uuid.UUID, execution, stepNum int) ([]byte, error) {
	var output []byte
	_, err := c.main.Call(ctx, httpcl.NewRequest(http.MethodGet, "/api/v3/jobs/%s/stdout/condensed",
		httpcl.RouteParams(jobID),
		filterParam("execution", strconv.Itoa(execution)),
		filterParam("step_num", strconv.Itoa(stepNum)),
		httpcl.BytesDecoder(&output),
	))
	if err != nil {
		return nil, err
	}
	return output, nil
}

func (c *Client) GetJobStderr(ctx context.Context, jobID uuid.UUID, execution, stepNum int) ([]byte, error) {
	var output []byte
	_, err := c.main.Call(ctx, httpcl.NewRequest(http.MethodGet, "/api/v3/jobs/%s/stderr",
		httpcl.RouteParams(jobID),
		filterParam("execution", strconv.Itoa(execution)),
		filterParam("step_num", strconv.Itoa(stepNum)),
		httpcl.BytesDecoder(&output),
	))
	if err != nil {
		return nil, err
	}

	return output, nil
}

// JobByNumber is the v2 job detail looked up by project-scoped job number. The
// v2 endpoint does not carry the job's UUID; it names the job's pipeline and
// latest workflow, which is enough to find the UUID through the v3 workflow
// jobs list (see cmdutil.ResolveJobRef).
type JobByNumber struct {
	Name           string `json:"name"`
	Number         int64  `json:"number"`
	LatestWorkflow struct {
		ID   uuid.UUID `json:"id"`
		Name string    `json:"name"`
	} `json:"latest_workflow"`
	Pipeline struct {
		ID uuid.UUID `json:"id"`
	} `json:"pipeline"`
}

// GetJobByNumber fetches a job by its project slug and job number from the v2
// API.
func (c *Client) GetJobByNumber(ctx context.Context, projectSlug string, number int64) (*JobByNumber, error) {
	var j JobByNumber
	_, err := c.main.Call(ctx, httpcl.NewRequest(http.MethodGet, "/api/v2/project/%s/job/%d",
		httpcl.RouteParams(httpcl.PathSegments(projectSlug), number),
		httpcl.JSONDecoder(&j),
	))
	if err != nil {
		return nil, err
	}
	return &j, nil
}

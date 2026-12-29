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

package workflow

import (
	"context"
	"fmt"
	"strings"
	"time"

	"github.com/MakeNowJust/heredoc"
	"github.com/google/uuid"
	"github.com/spf13/cobra"

	"github.com/CircleCI-Public/circleci-cli/clikit/iostream"
	"github.com/CircleCI-Public/circleci-cli/clikit/mdtable"
	"github.com/CircleCI-Public/circleci-cli/internal/apiclient"
	"github.com/CircleCI-Public/circleci-cli/internal/cmdutil"
	"github.com/CircleCI-Public/circleci-cli/internal/run"
	"github.com/CircleCI-Public/circleci-cli/internal/ui"
)

func newGetCmd() *cobra.Command {
	var jsonOut bool

	cmd := &cobra.Command{
		Use:   "get <workflow-id>",
		Short: "Get workflow details",
		Annotations: map[string]string{
			"help:arguments": heredoc.Docf(`
				%[1]s<workflow-id>%[1]s is the UUID of the workflow to look up. Workflow IDs are
				shown in the output of %[1]scircleci run get%[1]s.
			`, "`"),
		},
		Long: heredoc.Doc(`
			Display the status and jobs of a CircleCI workflow.

			Workflow IDs are shown in the output of 'circleci run get'.

			JSON fields: id, name, phase, outcome, current_outcome, run_id, created_at, ended_at,
			jobs[].id/name/phase/outcome/current_outcome/type/started_at/stopped_at/duration
		`),
		Example: heredoc.Doc(`
			# Get workflow details
			$ circleci workflow get 5034460f-c7c4-4c43-9457-de07e2029e7b

			# Output as JSON
			$ circleci workflow get 5034460f-c7c4-4c43-9457-de07e2029e7b --json

			# Get workflow ID from a run
			$ circleci run get | grep -A1 "Workflows"
		`),
		Args: cobra.MaximumNArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			if cliErr := cmdutil.RequireArgs(args, "workflow-id"); cliErr != nil {
				return cliErr
			}
			ctx := cmd.Context()
			client, err := cmdutil.LoadClient(ctx)
			if err != nil {
				return err
			}
			return runGet(ctx, client, args[0], jsonOut, true)
		},
	}

	cmdutil.AddJSONFlag(cmd, &jsonOut)
	cmdutil.AddJQFlag(cmd)
	return cmd
}

type workflowGetOutput struct {
	ID             uuid.UUID   `json:"id"`
	Name           string      `json:"name"`
	Phase          string      `json:"phase"`
	Outcome        string      `json:"outcome,omitempty"`
	CurrentOutcome string      `json:"current_outcome,omitempty"`
	RunID          uuid.UUID   `json:"run_id"`
	CreatedAt      time.Time   `json:"created_at"`
	EndedAt        *time.Time  `json:"ended_at,omitempty"`
	Jobs           []jobOutput `json:"jobs"`
}

type jobOutput struct {
	ID             uuid.UUID `json:"id"`
	Name           string    `json:"name"`
	Phase          string    `json:"phase"`
	Outcome        string    `json:"outcome,omitempty"`
	CurrentOutcome string    `json:"current_outcome,omitempty"`
	Type           string    `json:"type,omitempty"`
	// StartedAt, StoppedAt and Duration come from the jobs listing, so the
	// workflow's per-job timing needs no "job get" per job. All three are omitted
	// for a job that has not started; StoppedAt and Duration for one still
	// running. The names match "circleci job get --json".
	StartedAt *time.Time `json:"started_at,omitempty"`
	StoppedAt *time.Time `json:"stopped_at,omitempty"`
	Duration  string     `json:"duration,omitempty"`
}

// jobOutputFrom adapts a listed workflow job to the JSON output shape.
func jobOutputFrom(j apiclient.WorkflowJobV3) jobOutput {
	out := jobOutput{
		ID:             j.ID,
		Name:           j.Name,
		Phase:          j.Phase,
		Outcome:        j.Outcome,
		CurrentOutcome: j.CurrentOutcome,
		Type:           j.Type,
	}
	if j.StartedAt != nil {
		started := j.StartedAt.UTC()
		out.StartedAt = &started
	}
	if j.EndedAt != nil {
		stopped := j.EndedAt.UTC()
		out.StoppedAt = &stopped
	}
	if d, ok := j.Duration(); ok {
		out.Duration = ui.FormatElapsed(d)
	}
	return out
}

// Get renders a workflow's details exactly as "circleci workflow get" does.
// It is exported so interactive callers (e.g. "circleci run get") can reuse
// the same output without duplicating the formatting code. It records no
// telemetry.
func Get(ctx context.Context, client *apiclient.Client, idStr string, jsonOut bool) error {
	return runGet(ctx, client, idStr, jsonOut, false)
}

func runGet(ctx context.Context, client *apiclient.Client, idStr string, jsonOut, recordTelemetry bool) error {
	id, err := uuid.Parse(idStr)
	if err != nil {
		return err
	}

	if recordTelemetry {
		cmdutil.SetHashedID(ctx, "workflow_id_hash", id)
	}

	wf, out, err := fetchWorkflowOutput(ctx, client, id)
	if err != nil {
		return err
	}
	if recordTelemetry {
		run.RecordWorkflowTelemetry(ctx, wf)
	}

	if jsonOut {
		return iostream.PrintJSON(ctx, out)
	}

	appURL, err := cmdutil.AppURL(ctx)
	if err != nil {
		return err
	}

	printGet(ctx, out, appURL)
	return nil
}

// fetchWorkflowOutput loads a workflow and its jobs into the display struct.
// Shared by runGet and SummaryMarkdown.
func fetchWorkflowOutput(ctx context.Context, client *apiclient.Client, id uuid.UUID) (*apiclient.WorkflowV3, workflowGetOutput, error) {
	wf, err := client.GetWorkflowV3(ctx, id)
	if err != nil {
		return nil, workflowGetOutput{}, apiErr(err, id.String())
	}

	jobs, err := client.GetWorkflowJobsV3(ctx, id)
	if err != nil {
		return nil, workflowGetOutput{}, apiErr(err, id.String())
	}

	out := workflowGetOutput{
		ID:             wf.ID,
		Name:           wf.Name,
		Phase:          wf.Phase,
		Outcome:        wf.Outcome,
		CurrentOutcome: wf.CurrentOutcome,
		RunID:          wf.RunID,
		CreatedAt:      wf.CreatedAt.UTC(),
	}
	if wf.EndedAt != nil {
		ended := wf.EndedAt.UTC()
		out.EndedAt = &ended
	}
	for _, j := range jobs {
		out.Jobs = append(out.Jobs, jobOutputFrom(j))
	}
	return wf, out, nil
}

// SummaryMarkdown assembles the workflow summary as markdown, for the interactive
// run-get flow's in-flow "all jobs in workflow" pager (the RenderWorkflowSummary
// callback). It mirrors runGet's non-JSON path but returns the markdown rather
// than paging it, so the flow can page it in its own program.
func SummaryMarkdown(ctx context.Context, client *apiclient.Client, id uuid.UUID) (string, error) {
	_, out, err := fetchWorkflowOutput(ctx, client, id)
	if err != nil {
		return "", err
	}
	appURL, err := cmdutil.AppURL(ctx)
	if err != nil {
		return "", err
	}
	return workflowMarkdown(ctx, out, appURL), nil
}

func printGet(ctx context.Context, w workflowGetOutput, appURL string) {
	iostream.PrintMarkdown(iostream.WithInlineHyperlinks(ctx), workflowMarkdown(ctx, w, appURL))
}

// workflowMarkdown builds the workflow summary as markdown (the workflow and its
// jobs). printGet pages it via iostream; the interactive run-get flow renders it
// into its own in-flow pager (see SummaryMarkdown) so esc returns to the job
// picker instead of quitting.
func workflowMarkdown(ctx context.Context, w workflowGetOutput, appURL string) string {
	var md strings.Builder
	md.WriteString("# Workflow\n")

	_, _ = fmt.Fprintf(&md, "- ID: `%s`\n", w.ID)
	_, _ = fmt.Fprintf(&md, "- Name: %s\n", w.Name)
	_, _ = fmt.Fprintf(&md, "- Run: `%s`\n", w.RunID)
	_, _ = fmt.Fprintf(&md, "- URL: %s\n", cmdutil.WorkflowURL(appURL, w.ID))
	_, _ = fmt.Fprintf(&md, "- Status: %s\n", apiclient.PhaseOutcomeStatus(w.Phase, w.Outcome, w.CurrentOutcome))
	_, _ = fmt.Fprintf(&md, "- Created: %s\n", cmdutil.DisplayTimeSeconds(w.CreatedAt))
	if w.EndedAt != nil {
		_, _ = fmt.Fprintf(&md, "- Ended: %s\n", cmdutil.DisplayTimeSeconds(*w.EndedAt))
	}

	if len(w.Jobs) > 0 {
		_, _ = fmt.Fprintf(&md, "\n## Jobs\n")
		table := mdtable.New("Name", "Status", "Duration", "Type", "ID")
		for _, j := range w.Jobs {
			table.Row(j.Name, apiclient.PhaseOutcomeStatus(j.Phase, j.Outcome, j.CurrentOutcome), j.Duration, j.Type, cmdutil.JobIDMarkdown(ctx, j.ID, cmdutil.JobURL(appURL, w.ID, j.ID)))
		}
		md.WriteString(table.Render())
	}
	return md.String()
}

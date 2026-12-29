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

package run

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	tea "charm.land/bubbletea/v2"
	"github.com/MakeNowJust/heredoc"
	"github.com/google/uuid"
	"github.com/spf13/cobra"
	"golang.org/x/sync/errgroup"

	"github.com/CircleCI-Public/circleci-cli/clikit/browser"
	clierrors "github.com/CircleCI-Public/circleci-cli/clikit/errors"
	"github.com/CircleCI-Public/circleci-cli/clikit/iostream"
	"github.com/CircleCI-Public/circleci-cli/clikit/mdtable"
	"github.com/CircleCI-Public/circleci-cli/internal/apiclient"
	"github.com/CircleCI-Public/circleci-cli/internal/artifacts"
	"github.com/CircleCI-Public/circleci-cli/internal/cmd/job"
	"github.com/CircleCI-Public/circleci-cli/internal/cmd/workflow"
	"github.com/CircleCI-Public/circleci-cli/internal/cmdutil"
	"github.com/CircleCI-Public/circleci-cli/internal/gitremote"
	"github.com/CircleCI-Public/circleci-cli/internal/httpcl"
	runpkg "github.com/CircleCI-Public/circleci-cli/internal/run"
	"github.com/CircleCI-Public/circleci-cli/internal/ui"
)

const (
	statusCanceled     = "canceled"
	maxWorkflowFetches = 8

	// defaultBranchGuess is the branch assumed for latest-run lookup when
	// --project is given explicitly but --branch is not. The local checkout's
	// current branch is meaningless for a (possibly different) project, so rather
	// than consulting git we guess the common default branch name.
	defaultBranchGuess = "main"

	// latestRunWindowDays is how far back latestRun searches for a run.
	latestRunWindowDays = 90
)

func newGetCmd() *cobra.Command {
	var (
		projectSlug   string
		branch        string
		jsonOut       bool
		mine          bool
		noInteractive bool
		failureReport bool
		timing        bool
	)

	cmd := &cobra.Command{
		Use:   "get [<run-id>]",
		Short: "Get a run's status",
		Annotations: map[string]string{
			"help:arguments": heredoc.Docf(`
				%[1]s<run-id>%[1]s is optional: a run UUID, a run number in the project, or a
				CircleCI URL for a pipeline, workflow or job. When omitted, the latest run
				is resolved from the project and branch inferred from the git remote and
				checked-out branch (override with %[1]s--project%[1]s and %[1]s--branch%[1]s). With
				%[1]s--project%[1]s set, the branch defaults to main unless %[1]s--branch%[1]s is given.
			`, "`"),
		},
		Long: heredoc.Doc(`
			Display the status of a CircleCI run and its workflows, with every job's duration.
			With no run in an interactive terminal, a picker walks you through the recent runs.

			JSON fields: id, phase, outcome, current_outcome, branch, tag, revision, repository_url,
			commit.subject/url/author_name/author_login, created_at, errors[].type/message,
			warnings[].type/message/description/url, workflows[].id/name/phase/outcome/current_outcome/duration/rerun_command/
			jobs[].id/name/phase/outcome/current_outcome/type/started_at/stopped_at/duration
		`),
		Example: heredoc.Doc(`
			# Get the latest run for the current branch
			$ circleci run get

			# Get a run by UUID
			$ circleci run get 5034460f-c7c4-4c43-9457-de07e2029e7b

			# Get a run from a URL copied from the CircleCI app
			$ circleci run get https://app.circleci.com/pipelines/gh/org/repo/1234

			# Output as JSON for scripting
			$ circleci run get --json

			# Get only your runs
			$ circleci run get --mine

			# Which jobs are slowest in the latest run
			$ circleci run get --timing
		`),
		Args: cobra.MaximumNArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			ctx := cmd.Context()
			if failureReport && (jsonOut || cmd.Flags().Changed("jq")) {
				return clierrors.New("run.failure_report_no_json",
					"--failure-report cannot be combined with --json or --jq",
					"--failure-report prints plain-text output for agent consumption and does not support JSON formatting.").
					WithExitCode(clierrors.ExitBadArguments)
			}
			if timing && (jsonOut || cmd.Flags().Changed("jq")) {
				return clierrors.New("run.timing_no_json",
					"--timing cannot be combined with --json or --jq",
					"--timing prints plain-text output for agent consumption. For the same per-job timing as JSON, use --json: each jobs[] entry carries started_at, stopped_at and duration.").
					WithExitCode(clierrors.ExitBadArguments)
			}
			client, err := cmdutil.LoadClient(ctx)
			if err != nil {
				return err
			}
			return runGet(ctx, client, args, projectSlug, branch, jsonOut, mine, noInteractive, failureReport, timing)
		},
	}

	cmd.Flags().StringVar(&projectSlug, "project", "", "Project slug (e.g. gh/org/repo); used for latest-run lookup")
	cmd.Flags().StringVarP(&branch, "branch", "b", "", "Branch name (defaults to the current branch, or main when --project is set)")
	cmd.Flags().BoolVarP(&mine, "mine", "m", false, "Filter to runs owned by you.")
	cmd.Flags().BoolVar(&noInteractive, "no-interactive", false, "Skip the interactive picker and resolve the latest run directly")
	cmd.Flags().BoolVar(&failureReport, "failure-report", false, "Print condensed output for every failed step; intended for agent consumption")
	cmd.Flags().BoolVar(&timing, "timing", false, "Print every job's duration, slowest first; intended for agent consumption")
	cmd.MarkFlagsMutuallyExclusive("failure-report", "timing")
	cmdutil.AddJSONFlag(cmd, &jsonOut)
	cmdutil.AddJQFlag(cmd)

	return cmd
}

type runGetOutput struct {
	ID             uuid.UUID        `json:"id"`
	Phase          string           `json:"phase"`
	Outcome        string           `json:"outcome,omitempty"`
	CurrentOutcome string           `json:"current_outcome,omitempty"`
	Branch         string           `json:"branch,omitempty"`
	Tag            string           `json:"tag,omitempty"`
	Revision       string           `json:"revision,omitempty"`
	RepositoryURL  string           `json:"repository_url,omitempty"`
	Commit         *commitOutput    `json:"commit,omitempty"`
	CreatedAt      time.Time        `json:"created_at"`
	Errors         []errorOutput    `json:"errors,omitempty"`
	Warnings       []warningOutput  `json:"warnings,omitempty"`
	Workflows      []workflowOutput `json:"workflows"`
}

type errorOutput struct {
	Type    string `json:"type"`
	Message string `json:"message"`
}

type warningOutput struct {
	Type        string `json:"type"`
	Message     string `json:"message"`
	Description string `json:"description,omitempty"`
	URL         string `json:"url,omitempty"`
}

// commitOutput is the JSON shape for a run's head commit, shared by run get and
// run list. Fields are omitted when empty so a run that resolved no commit
// carries no commit object at all.
type commitOutput struct {
	Subject     string `json:"subject,omitempty"`
	URL         string `json:"url,omitempty"`
	AuthorName  string `json:"author_name,omitempty"`
	AuthorLogin string `json:"author_login,omitempty"`
}

// commitOutputFrom adapts an apiclient commit to the JSON output shape, or nil
// when the run carries no commit.
func commitOutputFrom(c *apiclient.RunCommit) *commitOutput {
	if c == nil {
		return nil
	}
	return &commitOutput{
		Subject:     c.Subject,
		URL:         c.URL,
		AuthorName:  c.AuthorName,
		AuthorLogin: c.AuthorLogin,
	}
}

type workflowOutput struct {
	ID             uuid.UUID `json:"id"`
	Name           string    `json:"name"`
	Phase          string    `json:"phase"`
	Outcome        string    `json:"outcome,omitempty"`
	CurrentOutcome string    `json:"current_outcome,omitempty"`
	Duration       string    `json:"duration,omitempty"`
	// RerunCommand is the command that reruns only this workflow's failed
	// jobs. It is set only for an ended workflow with a failed job, so its
	// presence is itself the signal that a rerun is possible.
	RerunCommand string      `json:"rerun_command,omitempty"`
	Jobs         []jobOutput `json:"jobs"`
}

type jobOutput struct {
	ID             uuid.UUID `json:"id"`
	Name           string    `json:"name"`
	Phase          string    `json:"phase"`
	Outcome        string    `json:"outcome,omitempty"`
	CurrentOutcome string    `json:"current_outcome,omitempty"`
	Type           string    `json:"type,omitempty"`
	// StartedAt, StoppedAt and Duration come from the workflow jobs listing, so
	// a run's per-job timing is available without a "job get" per job. All three
	// are omitted for a job that has not started; StoppedAt and Duration for one
	// still running. The names match "circleci job get --json".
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

// failed reports whether the job ended in failure; see WorkflowJobV3.Failed.
func (j jobOutput) failed() bool {
	return apiclient.WorkflowJobV3{Phase: j.Phase, Outcome: j.Outcome, CurrentOutcome: j.CurrentOutcome}.Failed()
}

func runGet(ctx context.Context, client *apiclient.Client, args []string, projectSlug, branch string, jsonOut, mine, noInteractive, failureReport, timing bool) error {
	// --failure-report and --timing always bypass the TUI — they are output-mode
	// flags. With no run ID and an interactive terminal, walk the user through a
	// series of pickers (run → workflow → job) instead of silently resolving the
	// latest run. JSON output stays non-interactive so scripting is unaffected,
	// and --no-interactive forces the same direct latest-run lookup in a TTY.
	if len(args) == 0 && !jsonOut && !noInteractive && !failureReport && !timing && iostream.IsInteractive(ctx) {
		return runGetInteractive(ctx, client, projectSlug, branch, mine)
	}

	var r *apiclient.RunV3

	if len(args) == 1 {
		id, name, err := resolveRunRef(ctx, client, "get", args[0], projectSlug)
		if err != nil {
			return err
		}
		cmdutil.SetHashedID(ctx, "run_id_hash", id)

		r, err = client.GetRunV3(ctx, id)
		if err != nil {
			return apiErr(err, name)
		}
	} else {
		latest, slug, br, err := latestRun(ctx, client, "get", projectSlug, branch, "", !jsonOut)
		if err != nil {
			return err
		}
		if latest == nil {
			return apiErr(fmt.Errorf("no runs found"), fmt.Sprintf("%s@%s", slug, br))
		}
		r = latest
	}
	runpkg.RecordRunTelemetry(ctx, r)

	if failureReport {
		return FailureReport(ctx, client, r)
	}
	if timing {
		return TimingReport(ctx, client, r)
	}
	return displayRun(ctx, client, r, jsonOut)
}

// latestRun finds the most recent run for a project and branch, narrowed to
// status when it is set. It returns the slug and branch it searched, and a nil
// run when none matches, leaving the caller to word that error. verb names the
// subcommand in the git-detection suggestion.
func latestRun(ctx context.Context, client *apiclient.Client, verb, projectSlug, branch, status string, spinner bool) (*apiclient.RunV3, string, string, error) {
	if projectSlug == "" {
		// No --project: infer both the project and (when not supplied) the
		// branch from the current git repository.
		info, err := gitremote.Detect()
		if err != nil {
			return nil, "", "", cmdutil.GitDetectErr(err, "Or provide a run UUID: circleci run "+verb+" <uuid>")
		}
		projectSlug = info.Slug
		if branch == "" {
			branch = info.Branch
		}
	} else if branch == "" {
		// --project was given explicitly; the local branch is meaningless for a
		// (possibly different) project, so default to "main" rather than the
		// checked-out branch.
		branch = defaultBranchGuess
	}

	proj, err := client.GetProjectBySlug(ctx, projectSlug)
	if err != nil {
		return nil, projectSlug, branch, apiErr(err, projectSlug)
	}

	sp := iostream.Spinner(ctx, spinner, fmt.Sprintf("Fetching latest run for %s on branch %s", projectSlug, branch))
	now := time.Now().UTC()
	runs, err := client.SearchRunsV3(ctx, apiclient.RunSearchParams{
		ProjectIDs: []string{proj.ID.String()},
		From:       now.AddDate(0, 0, -latestRunWindowDays),
		To:         now,
		Filter:     apiclient.BuildRunFilter(branch, status),
		Limit:      1,
	})
	sp.Stop()
	if err != nil {
		return nil, projectSlug, branch, apiErr(err, fmt.Sprintf("%s@%s", projectSlug, branch))
	}
	if len(runs) == 0 {
		return nil, projectSlug, branch, nil
	}
	return &runs[0], projectSlug, branch, nil
}

// displayRun fetches a run's workflows and their jobs, then renders the run
// summary as JSON or markdown. This is the shared output path for both the
// direct "circleci run get" invocation and the interactive picker's
// "see all workflows" choice, so both produce identical output.
func displayRun(ctx context.Context, client *apiclient.Client, r *apiclient.RunV3, jsonOut bool) error {
	out, err := fetchRunOutput(ctx, client, r)
	if err != nil {
		return err
	}

	if jsonOut {
		return iostream.PrintJSON(ctx, out)
	}

	appURL, err := cmdutil.AppURL(ctx)
	if err != nil {
		return err
	}

	printRun(ctx, out, appURL)
	return nil
}

// fetchRunOutput loads a run's workflows and their jobs and assembles the
// display struct. The workflows API can 404 for a run that exists (e.g.
// workflows not yet materialised) — that is treated as "no workflows" so the run
// still displays. Shared by displayRun and runSummaryMarkdown.
func fetchRunOutput(ctx context.Context, client *apiclient.Client, r *apiclient.RunV3) (runGetOutput, error) {
	workflows, err := client.GetRunWorkflowsV3(ctx, r.ID)
	if err != nil {
		if !httpcl.HasStatusCode(err, http.StatusNotFound) {
			return runGetOutput{}, apiErr(err, r.ID.String())
		}
		workflows = nil
	}

	wfJobs := make([][]apiclient.WorkflowJobV3, len(workflows))
	for i, wf := range workflows {
		g, ctx := errgroup.WithContext(ctx)
		g.SetLimit(maxWorkflowFetches)
		g.Go(func() error {
			jobs, err := client.GetWorkflowJobsV3(ctx, wf.ID)
			if err != nil {
				return apiErr(err, wf.ID.String())
			}
			wfJobs[i] = jobs
			return nil
		})
		if err := g.Wait(); err != nil {
			return runGetOutput{}, err
		}
	}

	return buildOutput(r, workflows, wfJobs), nil
}

// runSummaryMarkdown assembles the run summary as markdown, for the interactive
// run-get flow's in-flow "see all workflows" pager (the RenderRunSummary
// callback). It mirrors displayRun's non-JSON path but returns the markdown
// rather than paging it, so the flow can page it in its own program.
func runSummaryMarkdown(ctx context.Context, client *apiclient.Client, r *apiclient.RunV3) (string, error) {
	out, err := fetchRunOutput(ctx, client, r)
	if err != nil {
		return "", err
	}
	appURL, err := cmdutil.AppURL(ctx)
	if err != nil {
		return "", err
	}
	return runMarkdown(ctx, out, appURL), nil
}

// createdWindow resolves the explicit [from, to] creation-time window for an
// active "Created" filter, measured from now. Both bounds are always set —
// including a 90-day floor on the lower bound for an "older than" query — so the
// runs endpoints never fall back to their implicit (~14-day) default window. That
// matters most for "my runs", where an implicit lower bound also narrows the
// recently-active project set and can hide every matching run (see
// RUN_DATE_RANGES.md). Call only when created.Active().
//
// The relative-age buckets are all well under 90 days, so the older-than window
// [now-90d, now-duration] is always a valid, non-empty range.
func createdWindow(created ui.RunCreatedFilter, now time.Time) (from, to time.Time) {
	cut := now.Add(-created.Duration)
	if created.Newer {
		return cut, now // newer than the cut, up to now
	}
	return now.AddDate(0, 0, -90), cut // older than the cut, floored at 90 days
}

// runGetInteractive drives the interactive picker flow used when "circleci run
// get" is run in a terminal with no run ID:
//
//  1. Pick from the 10 most recent runs on the current branch.
//  2. Pick a workflow, or "see all workflows" to print the run summary
//     (identical to "circleci run get <id>").
//  3. For a chosen workflow, pick a job, or "all jobs in workflow" to print the
//     workflow summary (identical to "circleci workflow get <id>"). Picking a
//     job prints the job summary (identical to "circleci job get <id>").
//
// Each terminal choice reuses the existing command's output code so the
// rendered markdown matches its non-interactive counterpart exactly. The
// pickers are cancellable with esc/ctrl+c, which returns nil (no output).
func runGetInteractive(ctx context.Context, client *apiclient.Client, projectSlug, branch string, mine bool) error {
	effectiveBranch := branch
	var defaultBranch string

	// Resolve the project slug and branch from the git remote when not given
	// explicitly. When --project is set the local checkout is irrelevant, so
	// git is not consulted. When no project can be inferred (not inside a
	// repository), FetchRuns stays nil and the UI falls back to the "my runs"
	// scope automatically.
	if projectSlug != "" {
		if effectiveBranch == "" {
			effectiveBranch = defaultBranchGuess
		}
	} else {
		info, err := gitremote.Detect()
		if err == nil {
			projectSlug = info.Slug
			if effectiveBranch == "" {
				effectiveBranch = info.Branch
			}
			defaultBranch = info.DefaultBranch
		}
	}

	// Build the project-scoped fetch callback when a project is available.
	// When nil, the UI offers only the "my runs" scope.
	var fetchRuns func(ctx context.Context, branch, status string, created ui.RunCreatedFilter) ([]ui.RunGetItem, error)
	if projectSlug != "" {
		proj, err := client.GetProjectBySlug(ctx, projectSlug)
		if err != nil {
			return apiErr(err, projectSlug)
		}
		projectID := proj.ID.String()
		fetchRuns = func(ctx context.Context, br, status string, created ui.RunCreatedFilter) ([]ui.RunGetItem, error) {
			now := time.Now().UTC()
			from, to := now.AddDate(0, 0, -90), now
			if created.Active() {
				from, to = createdWindow(created, now)
			}
			runs, err := client.SearchRunsV3(ctx, apiclient.RunSearchParams{
				ProjectIDs: []string{projectID},
				From:       from,
				To:         to,
				Filter:     apiclient.BuildRunFilter(br, status),
				Limit:      10,
			})
			if err != nil {
				return nil, apiErr(err, fmt.Sprintf("%s@%s", projectSlug, br))
			}
			return runItems(runs), nil
		}
	}

	fetchMyRuns := func(ctx context.Context, status string, created ui.RunCreatedFilter) ([]ui.RunGetItem, error) {
		params := apiclient.MyRunsParams{Limit: 10, Status: status}
		if created.Active() {
			from, to := createdWindow(created, time.Now().UTC())
			params.From, params.To = &from, &to
		}
		runs, err := client.ListMyRunsV3(ctx, params)
		if err != nil {
			return nil, apiErr(err, "your runs")
		}
		return runItemsWithProjects(runs, true), nil
	}

	initialScope := ui.ScopeCurrentBranch
	if mine || fetchRuns == nil {
		initialScope = ui.ScopeMyRuns
	}

	model := ui.NewRunGetFlow(ctx, ui.RunGetFlowOptions{
		Color:            iostream.ColorEnabled(ctx),
		Animate:          iostream.SpinnerEnabled(ctx),
		CurrentBranch:    effectiveBranch,
		DefaultBranch:    defaultBranch,
		InitialScope:     initialScope,
		FetchRuns:        fetchRuns,
		FetchMyRuns:      fetchMyRuns,
		StatusFilters:    runStatusFilters,
		FetchWorkflows:   workflowItems(client),
		FetchJobs:        jobItems(client),
		FetchExecutions:  executionItems(client),
		FetchStepStdout:  stepStdout(client),
		FetchStepStderr:  stepStderr(client),
		FetchFailedTests: failedTestItems(client),
		// The artifact browser: list, view, download, open. Every one of these is
		// optional to the flow; supplying them all is what lights up the whole
		// browser.
		FetchArtifacts:       artifactItems(client),
		FetchArtifactContent: artifactContent(client),
		DownloadArtifacts:    downloadArtifacts(client),
		OpenArtifactURL:      browser.OpenURL,
		RenderRunSummary: func(ctx context.Context, runID uuid.UUID) (string, error) {
			r, err := client.GetRunV3(ctx, runID)
			if err != nil {
				return "", apiErr(err, runID.String())
			}
			runpkg.RecordRunTelemetry(ctx, r)
			return runSummaryMarkdown(ctx, client, r)
		},
		RenderWorkflowSummary: func(ctx context.Context, workflowID uuid.UUID) (string, error) {
			return workflow.SummaryMarkdown(ctx, client, workflowID)
		},
		RenderJobSummary: func(ctx context.Context, jobID uuid.UUID) (string, error) {
			return job.SummaryMarkdown(ctx, client, jobID)
		},
		RenderJobOutput: func(ctx context.Context, jobID uuid.UUID) (string, error) {
			return jobOutputMarkdown(ctx, client, jobID)
		},
		RenderResourceUsage: func(ctx context.Context, jobID uuid.UUID) (string, error) {
			return job.ResourceUsageMarkdown(ctx, client, jobID)
		},
		RenderMarkdown: func(md string, width int) string {
			return iostream.RenderMarkdownAt(iostream.WithInlineHyperlinks(ctx), md, width)
		},
	})

	final, err := tea.NewProgram(model,
		tea.WithContext(ctx),
		tea.WithInput(iostream.In(ctx)),
		tea.WithOutput(iostream.Err(ctx)),
	).Run()
	if err != nil {
		return err
	}

	res := final.(ui.RunGetFlowModel).Result()
	if res.Err != nil {
		return res.Err
	}

	// The picker only collected the choice; the matching summary is printed now,
	// after the program has exited, reusing each command's existing output code.
	switch res.Action {
	case ui.RunGetActionShowRun:
		// Fetch the run by ID rather than reusing the picker list: a branch toggle
		// may have left the chosen run out of the currently loaded slice.
		r, err := client.GetRunV3(ctx, res.RunID)
		if err != nil {
			return apiErr(err, res.RunID.String())
		}
		return displayRun(ctx, client, r, false)
	case ui.RunGetActionShowWorkflow:
		return workflow.Get(ctx, client, res.WorkflowID.String(), false)
	case ui.RunGetActionShowJob:
		return job.Get(ctx, client, res.JobID.String(), false)
	case ui.RunGetActionShowJobOutput:
		return showJobOutput(ctx, client, res.JobID)
	case ui.RunGetActionShowResourceUsage:
		return job.ResourceUsageGet(ctx, client, res.JobID, false)
	case ui.RunGetActionCancel:
		return nil
	default:
		return nil
	}
}

// artifactItems returns a fetch closure for the run-get flow's artifact browser:
// it lists a job's artifacts as browsable paths.
func artifactItems(client *apiclient.Client) func(context.Context, uuid.UUID) ([]ui.RunGetArtifactItem, error) {
	return func(ctx context.Context, jobID uuid.UUID) ([]ui.RunGetArtifactItem, error) {
		entries, err := artifacts.ForJob(ctx, client, jobID.String())
		if err != nil {
			return nil, apiErr(err, jobID.String())
		}
		items := make([]ui.RunGetArtifactItem, len(entries))
		for i, e := range entries {
			items[i] = ui.RunGetArtifactItem{Path: e.Path, URL: e.URL, Execution: e.Execution}
		}
		return items, nil
	}
}

// maxArtifactPreview caps how much of an artifact is pulled in to be viewed. An
// artifact can be a multi-gigabyte build output, and the whole thing is held in
// memory — re-wrapped on every resize for text, decoded and scaled for an image —
// so a browse action must not be able to pull one down in full. 8 MiB clears any
// screenshot while keeping a stray log file from filling memory; past it the
// browser says so and points at the download key.
const maxArtifactPreview = 8 << 20 // 8 MiB

// artifactContent returns the closure the browser uses to view one artifact,
// reporting whether the bytes are displayable text. Images are recognised by the
// UI (which renders them as a block mosaic), so this only has to say whether the
// bytes are safe to page verbatim.
func artifactContent(client *apiclient.Client) func(context.Context, ui.RunGetArtifactItem) ([]byte, bool, error) {
	return func(ctx context.Context, item ui.RunGetArtifactItem) ([]byte, bool, error) {
		w := &cappedBuffer{limit: maxArtifactPreview}
		if err := client.DownloadArtifact(ctx, item.URL, w); err != nil {
			if errors.Is(err, errArtifactTooLarge) {
				return nil, false, fmt.Errorf("%s is over %d MiB — too large to view, press d to download it",
					item.Path, maxArtifactPreview>>20)
			}
			return nil, false, apiErr(err, item.Path)
		}
		data := w.buf.Bytes()
		return data, displayableText(data), nil
	}
}

// errArtifactTooLarge aborts a preview download once it passes the cap. It
// travels back through the transport's io.Copy, so the transfer stops rather than
// buffering a file no one is going to look at.
var errArtifactTooLarge = errors.New("artifact is larger than the preview limit")

// cappedBuffer accumulates up to limit bytes and then fails the write.
type cappedBuffer struct {
	buf   bytes.Buffer
	limit int
}

func (w *cappedBuffer) Write(p []byte) (int, error) {
	if w.buf.Len()+len(p) > w.limit {
		return 0, errArtifactTooLarge
	}
	return w.buf.Write(p)
}

// displayableText reports whether data can be shown in the pager: valid UTF-8
// with no NUL byte. Empty content counts as text, so an empty artifact opens to
// an empty page rather than looking like a binary.
func displayableText(data []byte) bool {
	return utf8.Valid(data) && !bytes.ContainsRune(data, 0)
}

// downloadArtifacts returns the closure the browser's download key uses. Each
// item's path is the one the browser displayed, so DownloadPaths writes it
// verbatim rather than re-deriving a layout from the subset it was handed; the
// path-traversal guard is shared with "circleci artifact --output".
func downloadArtifacts(client *apiclient.Client) func(context.Context, []ui.RunGetArtifactItem, string) error {
	return func(ctx context.Context, items []ui.RunGetArtifactItem, dir string) error {
		entries := make([]artifacts.Entry, len(items))
		for i, item := range items {
			entries[i] = artifacts.Entry{Path: item.Path, URL: item.URL, Execution: item.Execution}
		}
		return artifacts.DownloadPaths(ctx, client, entries, dir)
	}
}

// workflowItems returns a fetch closure for the run-get picker: it lists a
// run's workflows as selectable items labelled with a status symbol and name. A
// 404 means the run exists but has no workflows yet, returned as an empty list
// so the picker still offers the run summary.
func workflowItems(client *apiclient.Client) func(context.Context, uuid.UUID) ([]ui.RunGetItem, error) {
	return func(ctx context.Context, runID uuid.UUID) ([]ui.RunGetItem, error) {
		wfs, err := client.GetRunWorkflowsV3(ctx, runID)
		if err != nil {
			if httpcl.HasStatusCode(err, http.StatusNotFound) {
				return nil, nil
			}
			return nil, apiErr(err, runID.String())
		}
		items := make([]ui.RunGetItem, len(wfs))
		for i, w := range wfs {
			items[i] = ui.RunGetItem{
				ID:    w.ID,
				Icon:  apiclient.PhaseOutcomeSymbol(w.Phase, w.Outcome, w.CurrentOutcome),
				Label: w.Name,
			}
		}
		return items, nil
	}
}

// jobItems returns a fetch closure for the run-get picker: it lists a
// workflow's jobs as selectable items labelled with a status symbol and name.
func jobItems(client *apiclient.Client) func(context.Context, uuid.UUID) ([]ui.RunGetItem, error) {
	return func(ctx context.Context, workflowID uuid.UUID) ([]ui.RunGetItem, error) {
		jobs, err := client.GetWorkflowJobsV3(ctx, workflowID)
		if err != nil {
			return nil, apiErr(err, workflowID.String())
		}
		items := make([]ui.RunGetItem, len(jobs))
		for i, j := range jobs {
			items[i] = ui.RunGetItem{
				ID:      j.ID,
				Icon:    apiclient.PhaseOutcomeSymbol(j.Phase, j.Outcome, j.CurrentOutcome),
				Label:   j.Name,
				Pending: pendingJobStatus(j),
			}
		}
		return items, nil
	}
}

// pendingJobStatus names the status of a job that has not started — "queued",
// "created", or the phase verbatim for a pre-start state this client does not know
// — and is empty once the job is running or finished. Such a job has no steps yet,
// so the picker labels the row with the status rather than letting a hollow or
// neutral dot pass for a running job (see ui.RunGetItem.Pending). The phase it
// reads has already been corrected for the jobs list's optimistic "started" (see
// apiclient.effectiveJobPhase), which is what made a queued job indistinguishable
// from a running one here.
func pendingJobStatus(j apiclient.WorkflowJobV3) string {
	if !apiclient.PhaseNotStarted(j.Phase) {
		return ""
	}
	return apiclient.PhaseOutcomeText(j.Phase, j.Outcome, j.CurrentOutcome)
}

// executionItems returns a fetch closure for the run-get picker: it lists a
// job's parallel executions, each carrying its steps. The flow shows the
// execution picker only when there is more than one; otherwise it goes straight
// to the single execution's steps.
func executionItems(client *apiclient.Client) func(context.Context, uuid.UUID) ([]ui.RunGetExecution, error) {
	return func(ctx context.Context, jobID uuid.UUID) ([]ui.RunGetExecution, error) {
		j, err := client.GetJobV3(ctx, jobID)
		if err != nil {
			return nil, cmdutil.APIErr(err, jobID.String(), "job.not_found", "No job found for %q.")
		}
		// Right-align the index so the durations line up when indices differ in
		// width (e.g. "Execution  9" vs "Execution 10").
		var idxW int
		for _, exec := range j.Executions {
			idxW = max(idxW, len(strconv.Itoa(exec.Index)))
		}

		execs := make([]ui.RunGetExecution, len(j.Executions))
		for i, exec := range j.Executions {
			label := fmt.Sprintf("Execution %*d", idxW, exec.Index)
			if d, ok := executionDuration(exec); ok {
				label += " - " + ui.FormatElapsed(d)
			}
			execs[i] = ui.RunGetExecution{
				Index: exec.Index,
				Icon:  executionIcon(exec),
				Label: label,
				Steps: stepRows(exec),
			}
		}
		return execs, nil
	}
}

// stepStdout returns the run-get step pager's stdout reader: a ranged fetch from
// byte offset that reports whether stdout has terminated, so the pager can poll
// until it completes. Output is returned raw (ANSI intact) for colored display.
func stepStdout(client *apiclient.Client) func(context.Context, uuid.UUID, int, int, int64) ([]byte, bool, error) {
	return func(ctx context.Context, jobID uuid.UUID, execution, stepNum int, offset int64) ([]byte, bool, error) {
		data, terminal, err := client.GetJobStdoutRange(ctx, jobID, execution, stepNum, offset)
		if err != nil {
			return nil, false, cmdutil.APIErr(err, fmt.Sprintf("step %d of job %s", stepNum, jobID),
				"job.output_not_found", "No output found for %s.")
		}
		return data, terminal, nil
	}
}

// stepStderr returns the run-get step pager's stderr reader, fetched once stdout
// terminates. A missing stderr (404) is treated as empty rather than an error.
func stepStderr(client *apiclient.Client) func(context.Context, uuid.UUID, int, int) ([]byte, error) {
	return func(ctx context.Context, jobID uuid.UUID, execution, stepNum int) ([]byte, error) {
		data, err := client.GetJobStderr(ctx, jobID, execution, stepNum)
		if err != nil {
			if httpcl.HasStatusCode(err, http.StatusNotFound) {
				return nil, nil
			}
			return nil, cmdutil.APIErr(err, fmt.Sprintf("step %d of job %s", stepNum, jobID),
				"job.output_not_found", "No output found for %s.")
		}
		return data, nil
	}
}

// failedTestItems returns a fetch closure for the run-get failed-test picker: it
// streams the job's test results and keeps the failures, each carrying its
// message for the pager. The message is passed through verbatim (ANSI intact) so
// the pager can colorize it just like step output.
func failedTestItems(client *apiclient.Client) func(context.Context, uuid.UUID) ([]ui.RunGetTestItem, error) {
	return func(ctx context.Context, jobID uuid.UUID) ([]ui.RunGetTestItem, error) {
		var items []ui.RunGetTestItem
		err := client.StreamJobTests(ctx, jobID, func(tr apiclient.TestResult) {
			if tr.Result != "failure" {
				return
			}
			label := tr.Name
			if tr.Classname != "" {
				label = fmt.Sprintf("%s (%s)", tr.Name, tr.Classname)
			}
			items = append(items, ui.RunGetTestItem{
				Icon:    "✗",
				Label:   label,
				Message: tr.Message,
			})
		})
		if err != nil {
			return nil, cmdutil.APIErr(err, jobID.String(),
				"job.tests_not_found", "No test results found for job %q.")
		}
		return items, nil
	}
}

// executionDuration is an execution's wall-clock time: from the earliest step
// start to the latest step end. The bool is false until at least one step has
// finished, so a still-running execution shows no duration.
func executionDuration(exec apiclient.JobV3Execution) (time.Duration, bool) {
	var start, end time.Time
	for _, s := range exec.Steps {
		if start.IsZero() || s.StartedAt.Before(start) {
			start = s.StartedAt
		}
		if s.StoppedAt != nil && s.StoppedAt.After(end) {
			end = *s.StoppedAt
		}
	}
	if start.IsZero() || end.IsZero() || end.Before(start) {
		return 0, false
	}
	return end.Sub(start), true
}

// stepRows builds the selectable step rows for one execution, e.g.
// "101 - 1m4s - run tests [exit: 1]". The number column is right-aligned and the
// duration column left-aligned, each sized to the widest value in the execution
// and followed by " - ".
func stepRows(exec apiclient.JobV3Execution) []ui.RunGetStepItem {
	type row struct {
		step     apiclient.JobV3Step
		num, dur string
	}
	rows := make([]row, len(exec.Steps))
	var numW, durW int
	for i, s := range exec.Steps {
		num := strconv.Itoa(s.Num)
		// A step with no stop time is still running (or never started); show "~"
		// in the duration column rather than a blank gap.
		dur := "~"
		if s.StoppedAt != nil {
			dur = ui.FormatElapsed(s.StoppedAt.Sub(s.StartedAt))
		}
		numW = max(numW, len(num))
		durW = max(durW, len(dur))
		rows[i] = row{step: s, num: num, dur: dur}
	}

	items := make([]ui.RunGetStepItem, len(rows))
	for i, r := range rows {
		label := fmt.Sprintf("%*s - %-*s - %s", numW, r.num, durW, r.dur, r.step.Name)
		if r.step.ExitCode != nil {
			label += fmt.Sprintf(" [exit: %d]", *r.step.ExitCode)
		}
		items[i] = ui.RunGetStepItem{
			Icon:      apiclient.PhaseOutcomeSymbol(r.step.Phase, r.step.Outcome, ""),
			Label:     label,
			Execution: exec.Index,
			StepNum:   r.step.Num,
		}
	}
	return items
}

// executionIcon derives a status symbol for a whole execution: failed if any of
// its steps failed or errored, otherwise succeeded.
func executionIcon(exec apiclient.JobV3Execution) string {
	for _, s := range exec.Steps {
		switch apiclient.PhaseOutcomeSymbol(s.Phase, s.Outcome, "") {
		case "✗", "!":
			return "✗"
		}
	}
	return "✓"
}

// showJobOutput prints the full per-step output report for every execution of a
// job. The "full output report" summary is job-level, so a parallel job shows
// all executions rather than only one — job.OutputList renders one at a time.
func showJobOutput(ctx context.Context, client *apiclient.Client, jobID uuid.UUID) error {
	j, err := client.GetJobV3(ctx, jobID)
	if err != nil {
		return cmdutil.APIErr(err, jobID.String(), "job.not_found", "No job found for %q.")
	}
	for _, exec := range j.Executions {
		if err := job.OutputList(ctx, client, jobID, exec.Index, job.DefaultStepOutputTail, false); err != nil {
			return err
		}
	}
	return nil
}

// jobOutputMarkdown assembles the full per-step output report (every execution)
// as a single markdown document, for the interactive run-get flow's in-flow
// "full job report" pager (the RenderJobOutput callback). It mirrors
// showJobOutput but returns the concatenated markdown rather than paging each
// execution separately.
func jobOutputMarkdown(ctx context.Context, client *apiclient.Client, jobID uuid.UUID) (string, error) {
	j, err := client.GetJobV3(ctx, jobID)
	if err != nil {
		return "", cmdutil.APIErr(err, jobID.String(), "job.not_found", "No job found for %q.")
	}
	var sb strings.Builder
	for i, exec := range j.Executions {
		md, err := job.OutputListMarkdown(ctx, client, jobID, exec.Index, job.DefaultStepOutputTail)
		if err != nil {
			return "", err
		}
		if i > 0 {
			sb.WriteString("\n")
		}
		sb.WriteString(md)
	}
	return sb.String(), nil
}

func buildOutput(r *apiclient.RunV3, workflows []apiclient.WorkflowV3, wfJobs [][]apiclient.WorkflowJobV3) runGetOutput {
	wflows := make([]workflowOutput, len(workflows))
	for i, w := range workflows {
		wj := wfJobs[i]
		jobs := make([]jobOutput, 0, len(wj))
		for _, j := range wj {
			jobs = append(jobs, jobOutputFrom(j))
		}
		var dur string
		if w.EndedAt != nil {
			dur = ui.FormatElapsed(w.EndedAt.Sub(w.CreatedAt))
		}
		var rerun string
		if w.Phase == apiclient.PhaseEnded && slices.ContainsFunc(wj, apiclient.WorkflowJobV3.Failed) {
			rerun = rerunFromFailedCommand(w.ID)
		}
		wflows[i] = workflowOutput{
			ID:             w.ID,
			Name:           w.Name,
			Phase:          w.Phase,
			Outcome:        w.Outcome,
			CurrentOutcome: w.CurrentOutcome,
			Duration:       dur,
			RerunCommand:   rerun,
			Jobs:           jobs,
		}
	}

	revision := r.Revision
	if len(revision) > 7 {
		revision = revision[:7]
	}

	errs := make([]errorOutput, len(r.Errors))
	for i, e := range r.Errors {
		errs[i] = errorOutput{Type: e.Type, Message: e.Message}
	}

	warns := make([]warningOutput, len(r.Warnings))
	for i, w := range r.Warnings {
		warns[i] = warningOutput{Type: w.Type, Message: w.Message, Description: w.Description, URL: w.URL}
	}

	return runGetOutput{
		ID:             r.ID,
		Phase:          r.Phase,
		Outcome:        r.Outcome,
		CurrentOutcome: r.CurrentOutcome,
		Branch:         r.Branch,
		Tag:            r.Tag,
		Revision:       revision,
		RepositoryURL:  r.RepositoryURL,
		Commit:         commitOutputFrom(r.Commit),
		CreatedAt:      r.CreatedAt.UTC(),
		Errors:         errs,
		Warnings:       warns,
		Workflows:      wflows,
	}
}

// deriveDisplayStatus computes a meaningful overall display status from
// workflow phases and outcomes.
//
// A run carrying errors of its own is failed whatever its workflows say. That is
// the dynamic-config case: the setup workflow succeeds, the continued config is
// rejected, no continued workflow is ever created — and the API still reports the
// run as succeeded, so the error it carries is the only thing that says
// otherwise. A run that has produced no workflows at all is left to its own
// phase and outcome, which already describe it.
func deriveDisplayStatus(r runGetOutput) string {
	if len(r.Workflows) == 0 {
		return apiclient.PhaseOutcomeStatus(r.Phase, r.Outcome, r.CurrentOutcome)
	}
	if len(r.Errors) > 0 {
		return "failed"
	}
	for _, wf := range r.Workflows {
		if wf.Outcome == "failed" || wf.Outcome == "errored" || wf.CurrentOutcome == "failed" {
			return "failed"
		}
	}
	allHeldOrEnded := true
	anyHeld := false
	for _, wf := range r.Workflows {
		if wf.Phase == apiclient.PhaseHeld {
			anyHeld = true
		} else if wf.Phase != "ended" {
			allHeldOrEnded = false
		}
	}
	if anyHeld && allHeldOrEnded {
		return apiclient.PhaseOutcomeStatus(apiclient.PhaseHeld, "", "")
	}
	for _, wf := range r.Workflows {
		if wf.Phase != "ended" {
			return "running"
		}
	}
	for _, wf := range r.Workflows {
		if wf.Outcome == statusCanceled {
			return statusCanceled
		}
	}
	for _, wf := range r.Workflows {
		if wf.Outcome == "succeeded" {
			return "succeeded"
		}
	}
	return apiclient.PhaseOutcomeStatus(r.Phase, r.Outcome, r.CurrentOutcome)
}

func printRun(ctx context.Context, r runGetOutput, appURL string) {
	iostream.PrintMarkdown(iostream.WithInlineHyperlinks(ctx), runMarkdown(ctx, r, appURL))
}

// runMarkdown builds the run summary as markdown (the whole run and every
// workflow's jobs). printRun pages it via iostream; the interactive run-get flow
// renders it into its own in-flow pager (see RenderRunSummary) so esc returns to
// the workflow picker instead of quitting.
func runMarkdown(ctx context.Context, r runGetOutput, appURL string) string {
	var md strings.Builder
	md.WriteString("# Run\n")

	_, _ = fmt.Fprintf(&md, "- ID: `%s`\n", r.ID)
	if r.Branch != "" {
		_, _ = fmt.Fprintf(&md, "- Branch: %s\n", r.Branch)
	}
	if r.Tag != "" {
		_, _ = fmt.Fprintf(&md, "- Tag: %s\n", r.Tag)
	}
	if r.Revision != "" {
		_, _ = fmt.Fprintf(&md, "- Commit: %s\n", r.Revision)
	}
	if r.Commit != nil {
		if s := subjectDisplay(r.Commit.Subject, pickerSubjectMax); s != "" {
			_, _ = fmt.Fprintf(&md, "- Subject: %s\n", s)
		}
		if r.Commit.AuthorName != "" {
			_, _ = fmt.Fprintf(&md, "- Author: %s\n", r.Commit.AuthorName)
		}
	}
	_, _ = fmt.Fprintf(&md, "- URL: %s\n", cmdutil.RunURL(appURL, r.ID))
	_, _ = fmt.Fprintf(&md, "- Status: %s\n", deriveDisplayStatus(r))
	_, _ = fmt.Fprintf(&md, "- Created: %s\n", cmdutil.DisplayTimeSeconds(r.CreatedAt))

	if len(r.Errors) > 0 {
		md.WriteString("\n## Errors\n")
		for _, e := range r.Errors {
			_, _ = fmt.Fprintf(&md, "- **%s**: %s\n", e.Type, e.Message)
		}
	}
	if len(r.Warnings) > 0 {
		md.WriteString("\n## Warnings\n")
		for _, w := range r.Warnings {
			_, _ = fmt.Fprintf(&md, "- %s\n", w.Message)
			if w.Description != "" {
				_, _ = fmt.Fprintf(&md, "  %s\n", w.Description)
			}
			if w.URL != "" {
				_, _ = fmt.Fprintf(&md, "  \u2192 %s\n", w.URL)
			}
		}
	}
	md.WriteString("\n")

	if len(r.Workflows) == 0 {
		md.WriteString("No workflows found for this run.\n")
	} else {
		md.WriteString("## Workflows\n")
		for _, w := range r.Workflows {
			_, _ = fmt.Fprintf(&md, "### %s\n", w.Name)
			_, _ = fmt.Fprintf(&md, "- ID: `%s`\n", w.ID)
			_, _ = fmt.Fprintf(&md, "- Status: %s\n", apiclient.PhaseOutcomeStatus(w.Phase, w.Outcome, w.CurrentOutcome))
			if w.Duration != "" {
				_, _ = fmt.Fprintf(&md, "- Duration: %s\n", w.Duration)
			}
			if w.RerunCommand != "" {
				_, _ = fmt.Fprintf(&md, "- Rerun failed jobs: `%s`\n", w.RerunCommand)
			}
			md.WriteString("#### Jobs\n")
			mdTable := mdtable.New("Name", "Status", "Duration", "Type", "ID")
			for _, j := range w.Jobs {
				mdTable.Row(j.Name, apiclient.PhaseOutcomeStatus(j.Phase, j.Outcome, j.CurrentOutcome), j.Duration, j.Type, cmdutil.JobIDMarkdown(ctx, j.ID, cmdutil.JobURL(appURL, w.ID, j.ID)))
			}
			md.WriteString(mdTable.Render())
		}
		md.WriteString("\n")
	}

	return md.String()
}

// runStatusFilters are the pipeline statuses the run picker's "s" key cycles
// through, in order (the picker prepends an "all statuses" entry). The values
// are apiclient pipeline.status tokens; the labels are the human wording.
// The icons reuse the picker's status glyphs (see colorizeStatusIcon in the ui
// package), so the filter dialog colors them the same as the run rows: ✓ green,
// ✗ red, ! yellow, ● blue, ○ / ⊘ muted.
var runStatusFilters = []ui.RunStatusFilter{
	{Value: apiclient.StatusCanceled, Label: "canceled", Icon: "⊘"},
	{Value: apiclient.StatusFailed, Label: "failed", Icon: "✗"},
	{Value: apiclient.StatusFailing, Label: "failing", Icon: "!"},
	{Value: apiclient.StatusNotRun, Label: "not run", Icon: "⊘"},
	{Value: apiclient.StatusQueued, Label: "queued", Icon: "○"},
	{Value: apiclient.StatusRunning, Label: "running", Icon: "●"},
	{Value: apiclient.StatusSuccess, Label: "success", Icon: "✓"},
}

// runItems maps recent runs to selectable picker items. The status symbol is
// supplied as an icon (the picker colors it and renders raw text, so it cannot
// use the emoji from PhaseOutcomeStatus); the label is e.g.
// "03d8295 [main] - 20 seconds ago".
func runItems(runs []apiclient.RunV3) []ui.RunGetItem {
	return runItemsWithProjects(runs, false)
}

// runItemsWithProjects maps runs to picker items. When withProject is set (the
// cross-project "my runs" scope), each run's project — its "org/repo" slug from
// the repository URL — is folded into the ref bracket as "[project:branch]";
// otherwise (a single-project branch scope) the bracket is just the branch/tag.
func runItemsWithProjects(runs []apiclient.RunV3, withProject bool) []ui.RunGetItem {
	items := make([]ui.RunGetItem, len(runs))
	for i := range runs {
		project := ""
		if withProject {
			project = cmdutil.RepoSlug(runs[i].RepositoryURL)
		}
		items[i] = ui.RunGetItem{
			ID:       runs[i].ID,
			Icon:     apiclient.PhaseOutcomeSymbol(runs[i].Phase, runs[i].Outcome, runs[i].CurrentOutcome),
			Label:    runItemLabel(&runs[i], project),
			Errors:   runItemErrors(runs[i].Errors),
			Warnings: runItemWarnings(runs[i].Warnings),
		}
	}
	return items
}

// runItemErrors adapts a run's API errors to the picker's error type, so the
// flow can show them under the workflow picker's title.
func runItemErrors(errs []apiclient.RunError) []ui.RunGetError {
	if len(errs) == 0 {
		return nil
	}
	out := make([]ui.RunGetError, len(errs))
	for i, e := range errs {
		out[i] = ui.RunGetError{Type: e.Type, Message: e.Message}
	}
	return out
}

func runItemWarnings(warns []apiclient.RunWarning) []ui.RunGetWarning {
	if len(warns) == 0 {
		return nil
	}
	out := make([]ui.RunGetWarning, len(warns))
	for i, w := range warns {
		out[i] = ui.RunGetWarning{Type: w.Type, Message: w.Message, Description: w.Description, URL: w.URL}
	}
	return out
}

// runItemLabel renders a run's picker label: the commit subject, ref bracket and
// short revision, followed by a relative time — e.g.
// "Fix the auth bug [main] 03d8295 - 20 seconds ago". Each identifying part is
// omitted when absent, so a run with no subject reads "[main] 03d8295" and one
// with only a revision reads "03d8295". When project is set (the cross-project
// "my runs" scope) the bracket leads with it as "[project:main]". A run that
// never resolved a commit, branch or revision — an errored run whose config could
// not be fetched, or one from an unknown trigger — would leave the label blank
// but for the timestamp; for those, fall back to the run's first error, then its
// status word, so the row still says something.
func runItemLabel(r *apiclient.RunV3, project string) string {
	e := toListEntry(r)
	ref := e.Branch
	if ref == "" {
		ref = e.Tag
	}
	// Fold the project (when set) into the ref bracket: "[project:main]", or just
	// "[project]" for a run with no branch/tag.
	bracket := ref
	switch {
	case project != "" && ref != "":
		bracket = project + ":" + ref
	case project != "":
		bracket = project
	}
	// Assemble the row lead-first: commit subject (what the run was for), then the
	// ref bracket, then the short revision. Absent parts are dropped, so the row
	// gracefully collapses to whatever identifiers the run has.
	var parts []string
	if subject := commitSubject(r); subject != "" {
		parts = append(parts, subject)
	}
	if bracket != "" {
		parts = append(parts, "["+bracket+"]")
	}
	if e.Revision != "" {
		parts = append(parts, e.Revision)
	}
	desc := strings.Join(parts, " ")
	if desc == "" {
		// No commit, branch or revision resolved — say something rather than
		// showing a bare timestamp.
		if len(r.Errors) > 0 {
			desc = errorSummary(r.Errors[0])
		} else {
			desc = apiclient.PhaseOutcomeText(r.Phase, r.Outcome, r.CurrentOutcome)
		}
	}
	label := desc + " - " + relativeTime(r.CreatedAt)
	if len(r.Warnings) > 0 {
		label += " ⚠"
	}
	return label
}

// Commit-subject display caps. The picker and the run get detail view give a
// subject room to breathe; the run list table is tighter so each row stays on a
// single line (the markdown table must not wrap).
const (
	pickerSubjectMax  = 50
	runListSubjectMax = 29
)

// commitSubject returns the run's commit subject as a single capped line for a
// picker row, or "" when the run resolved no commit — an errored run whose config
// never loaded, or a trigger that carries none.
func commitSubject(r *apiclient.RunV3) string {
	if r.Commit == nil {
		return ""
	}
	return subjectDisplay(r.Commit.Subject, pickerSubjectMax)
}

// subjectDisplay condenses a commit subject to a single line for a picker row or
// table cell: its first line, trimmed, capped at maxLen runes with a … when it
// overflows (git convention keeps subjects short, but nothing enforces it).
// Empty in yields empty out.
func subjectDisplay(subject string, maxLen int) string {
	subject = strings.TrimSpace(subject)
	if i := strings.IndexAny(subject, "\r\n"); i >= 0 {
		subject = strings.TrimSpace(subject[:i])
	}
	if rs := []rune(subject); len(rs) > maxLen {
		subject = strings.TrimSpace(string(rs[:maxLen])) + "…"
	}
	return subject
}

// errorSummary condenses a run error into a single short line for a picker row:
// its first sentence, capped in length, falling back to the error type when the
// message is empty.
func errorSummary(e apiclient.RunError) string {
	msg := strings.TrimSpace(e.Message)
	if i := strings.IndexAny(msg, "\r\n"); i >= 0 {
		msg = msg[:i]
	}
	if i := strings.Index(msg, ". "); i >= 0 {
		msg = msg[:i+1]
	}
	if msg == "" {
		msg = e.Type
	}
	const maxLen = 60
	if len(msg) > maxLen {
		msg = strings.TrimSpace(msg[:maxLen]) + "…"
	}
	return msg
}

// relativeTime renders how long ago t was in coarse, human-friendly units
// (e.g. "20 seconds ago", "3 minutes ago"). Future times clamp to "0 seconds
// ago" so clock skew never produces a negative count.
func relativeTime(t time.Time) string {
	d := time.Since(t)
	if d < 0 {
		d = 0
	}
	switch {
	case d < time.Minute:
		return pluralAgo(int(d.Seconds()), "second")
	case d < time.Hour:
		return pluralAgo(int(d.Minutes()), "minute")
	case d < 24*time.Hour:
		return pluralAgo(int(d.Hours()), "hour")
	default:
		return pluralAgo(int(d.Hours()/24), "day")
	}
}

func pluralAgo(n int, unit string) string {
	if n == 1 {
		return fmt.Sprintf("1 %s ago", unit)
	}
	return fmt.Sprintf("%d %ss ago", n, unit)
}

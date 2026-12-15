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
	"fmt"
	"net/http"
	"strings"
	"time"

	"github.com/google/uuid"
	"golang.org/x/sync/errgroup"

	"github.com/CircleCI-Public/circleci-cli/clikit/iostream"
	"github.com/CircleCI-Public/circleci-cli/internal/apiclient"
	"github.com/CircleCI-Public/circleci-cli/internal/bulkhead"
	"github.com/CircleCI-Public/circleci-cli/internal/cmd/job"
	"github.com/CircleCI-Public/circleci-cli/internal/cmdutil"
	"github.com/CircleCI-Public/circleci-cli/internal/httpcl"
	"github.com/CircleCI-Public/circleci-cli/internal/termrender"
)

// maxTestFetches bounds how many failed jobs' test results are read at once.
const maxTestFetches = 8

// maxReportFetches bounds how many reads the report makes at once while it
// gathers job lists, job details and step output.
const maxReportFetches = 8

// testReadBudget caps the time spent reading failed jobs' test results, for all
// of them together, so the hint never slows the report by more than this. A var
// so tests can shorten it.
var testReadBudget = 10 * time.Second

// reportJob is a job the failure report printed failed steps for.
type reportJob struct {
	name          string
	id            uuid.UUID
	hasFailedTest bool
}

// blockedJob is a job that has errors but no failed steps.
type blockedJob struct {
	name   string
	errors []apiclient.JobError
}

// FailureReport prints condensed output for every failed step in the run,
// organised as workflow → job → execution → step headers, followed by next
// steps. It is the output path for --failure-report (on "run get" and
// "my runs") and never enters the TUI.
//
// Output is written to stdout so it can be piped directly into an agent's
// context window. Empty output (no failed steps, or run not in a failed state)
// is valid and exits 0.
func FailureReport(ctx context.Context, client *apiclient.Client, r *apiclient.RunV3) error {
	workflows, err := client.GetRunWorkflowsV3(ctx, r.ID)
	if err != nil {
		if httpcl.HasStatusCode(err, http.StatusNotFound) {
			return nil // no workflows yet — nothing to report
		}
		return apiErr(err, r.ID.String())
	}

	jobs, err := listReportJobs(ctx, client, workflows)
	if err != nil {
		return err
	}
	if err := fetchJobDetails(ctx, client, jobs); err != nil {
		return err
	}
	if err := fetchStepOutputs(ctx, client, jobs); err != nil {
		return err
	}

	var out strings.Builder

	writeRunNotices(&out, r)

	var failedWorkflows []apiclient.WorkflowV3
	var failedJobs []reportJob
	var blocked []blockedJob
	lastWorkflow := -1
	for _, j := range jobs {
		if len(j.failed) == 0 {
			// A job blocked before it started (no credits, resource class not in
			// plan) has no steps; its errors are the only explanation.
			if j.detail != nil && len(j.detail.Errors) > 0 {
				blocked = append(blocked, blockedJob{name: j.job.Name, errors: j.detail.Errors})
			}
			continue
		}

		// Write the workflow header the first time it has a job with output.
		if j.workflow != lastWorkflow {
			wf := workflows[j.workflow]
			fmt.Fprintf(&out, "## workflow: %s\n\n", wf.Name)
			failedWorkflows = append(failedWorkflows, wf)
			lastWorkflow = j.workflow
		}
		failedJobs = append(failedJobs, reportJob{name: j.job.Name, id: j.job.ID})
		writeFailedJob(&out, j)
	}

	addBlockedUpgradeLinks(ctx, client, r, blocked)
	writeBlockedJobs(&out, blocked)

	writeNextSteps(ctx, client, &out, r, failedWorkflows, failedJobs)

	if out.Len() > 0 {
		iostream.Print(ctx, out.String())
	}
	return nil
}

// failureJob is a job the report may cover, and what the report has read
// about it.
type failureJob struct {
	workflow int // index into the run's workflows
	job      apiclient.WorkflowJobV3
	detail   *apiclient.JobV3 // nil when the API has no detail for the job (404)
	failed   []failedExec     // the executions with at least one failed step
}

// failedExec is an execution of a job and its failed steps.
type failedExec struct {
	exec  apiclient.JobV3Execution
	steps []*failedStep
}

// failedStep is a failed step and its condensed output.
type failedStep struct {
	step   apiclient.JobV3Step
	output []byte
}

// listReportJobs lists every workflow's jobs, in workflow order then job order,
// leaving out the jobs that succeeded: they have no failed step and no errors,
// so reading their detail only slows the report down.
func listReportJobs(ctx context.Context, client *apiclient.Client, workflows []apiclient.WorkflowV3) ([]*failureJob, error) {
	lists := make([][]apiclient.WorkflowJobV3, len(workflows))
	err := bulkhead.Do(ctx, maxReportFetches, workflows, func(wf apiclient.WorkflowV3, i int) error {
		jobs, err := client.GetWorkflowJobsV3(ctx, wf.ID)
		if err != nil {
			return apiErr(err, wf.ID.String())
		}
		lists[i] = jobs
		return nil
	})
	if err != nil {
		return nil, err
	}

	var jobs []*failureJob
	for wi, list := range lists {
		for _, j := range list {
			if j.Succeeded() {
				continue
			}
			jobs = append(jobs, &failureJob{workflow: wi, job: j})
		}
	}
	return jobs, nil
}

// fetchJobDetails reads each job's detail and picks out its failed steps. A job
// the API has no detail for (404: a job that never ran) is left without one.
func fetchJobDetails(ctx context.Context, client *apiclient.Client, jobs []*failureJob) error {
	return bulkhead.Do(ctx, maxReportFetches, jobs, func(j *failureJob, _ int) error {
		detail, err := client.GetJobV3(ctx, j.job.ID)
		if err != nil {
			if httpcl.HasStatusCode(err, http.StatusNotFound) {
				return nil
			}
			return apiErr(err, j.job.ID.String())
		}
		j.detail = detail
		for _, exec := range detail.Executions {
			var steps []*failedStep
			for _, step := range exec.Steps {
				if stepFailed(step.Outcome) {
					steps = append(steps, &failedStep{step: step})
				}
			}
			if len(steps) > 0 {
				j.failed = append(j.failed, failedExec{exec: exec, steps: steps})
			}
		}
		return nil
	})
}

// fetchStepOutputs reads the output of every failed step of every job (see
// stepOutput), all of them at once rather than job by job: a parallel job whose
// executions all failed has one slow read per execution.
func fetchStepOutputs(ctx context.Context, client *apiclient.Client, jobs []*failureJob) error {
	type stepRead struct {
		jobID uuid.UUID
		exec  int
		step  *failedStep
	}
	var reads []stepRead
	for _, j := range jobs {
		for _, fe := range j.failed {
			for _, s := range fe.steps {
				reads = append(reads, stepRead{jobID: j.job.ID, exec: fe.exec.Index, step: s})
			}
		}
	}

	return bulkhead.Do(ctx, maxReportFetches, reads, func(rd stepRead, _ int) error {
		output, err := stepOutput(ctx, client, rd.jobID, rd.exec, rd.step.step)
		if err != nil {
			return apiErr(err, fmt.Sprintf("step %d of job %s", rd.step.step.Num, rd.jobID))
		}
		rd.step.output = output
		return nil
	})
}

// writeFailedJob writes a job's failed executions and steps, with their output.
func writeFailedJob(out *strings.Builder, j *failureJob) {
	totalExecs := len(j.detail.Executions)
	for _, fe := range j.failed {
		// Job header: include execution index and failure count only for
		// parallel jobs (more than one execution total).
		if totalExecs > 1 {
			fmt.Fprintf(out, "### job: %s (execution %d, %d of %d failed)\n\n",
				j.job.Name, fe.exec.Index, len(j.failed), totalExecs)
		} else {
			fmt.Fprintf(out, "### job: %s\n\n", j.job.Name)
		}

		for _, s := range fe.steps {
			fmt.Fprintf(out, "#### step %d: %s%s\n\n", s.step.Num, s.step.Name, stepHeaderSuffix(s.step))

			if len(bytes.TrimSpace(s.output)) == 0 {
				out.WriteString("(no output)\n\n")
				continue
			}
			out.Write(s.output)
			if !bytes.HasSuffix(s.output, []byte("\n")) {
				out.WriteString("\n")
			}
			out.WriteString("\n")
		}
	}
}

// stepFailed reports whether a step's outcome ended its job unsuccessfully, so
// the report should show the step. Plain "failed" is the exit-code case; the
// others end the step without an exit code. The platform spells a timed-out
// step "timed_out" (the 2026-11-24 fixture run in the AEX-171 notes) where
// WorkflowJobV3.Failed spells the job "timedout", so both are accepted. Steps
// that succeeded, were canceled or never ran are not failures to report.
func stepFailed(outcome string) bool {
	switch outcome {
	case "failed", "timed_out", "timedout", "infrastructure_fail", "errored":
		return true
	default:
		return false
	}
}

// fallbackTailLines caps how much of a step's full output the report shows when
// it has to fall back from the condensed endpoint: the end of the log is where
// the reason it stopped is, and a timed-out step can have been printing for a
// long time before it went quiet.
const fallbackTailLines = 40

// stepOutput reads the output the report shows for a failed step. The
// condensed endpoint is the first choice: it is filtered server-side to the
// error-relevant lines. It returns nothing for a step the platform ended rather
// than the command: for a timed-out step (observed 2026-11-24) the condensed
// stdout and the full stdout are both empty and the reason, "Too long with no
// output (exceeded 15s)", is on the step's stderr. So for any outcome other
// than a plain "failed", an empty condensed response falls back to the tail of
// the full stdout and stderr together, the same two streams "job output get"
// prints, rendered to plain text. A plain "failed" step keeps the condensed
// output alone, empty or not. A 404 from any endpoint counts as no output.
func stepOutput(ctx context.Context, client *apiclient.Client, jobID uuid.UUID, execution int, step apiclient.JobV3Step) ([]byte, error) {
	condensed, err := client.GetJobStdoutCondensed(ctx, jobID, execution, step.Num)
	if err != nil && !httpcl.HasStatusCode(err, http.StatusNotFound) {
		return nil, err
	}
	if len(bytes.TrimSpace(condensed)) > 0 || step.Outcome == "failed" {
		return condensed, nil
	}

	var full bytes.Buffer
	for _, read := range []func(context.Context, uuid.UUID, int, int) ([]byte, error){
		client.GetJobStdout, client.GetJobStderr,
	} {
		raw, err := read(ctx, jobID, execution, step.Num)
		if err != nil {
			if httpcl.HasStatusCode(err, http.StatusNotFound) {
				continue
			}
			return nil, err
		}
		// Plain text for the report: strip ANSI styling and collapse redraws.
		_ = termrender.Render(&full, bytes.NewReader(raw))
	}
	return fallbackTail(full.Bytes(), fallbackTailLines, jobID, step.Num), nil
}

// fallbackTail is the last limit lines of a step's full output, preceded by a
// note of how many lines were cut and the command that shows them all. Leading
// blank lines go (a timeout message arrives after one); output of limit or
// fewer lines is otherwise returned as it is.
func fallbackTail(full []byte, limit int, jobID uuid.UUID, stepNum int) []byte {
	s := strings.TrimLeft(string(full), "\r\n")
	if len(s) > 0 && !strings.HasSuffix(s, "\n") {
		s += "\n"
	}
	tail, omitted := job.TailLines(s, limit)
	if omitted == 0 {
		return []byte(tail)
	}
	return []byte(fmt.Sprintf("(%d earlier lines omitted; full output: circleci job output get %s --step-num %d)\n%s",
		omitted, jobID, stepNum, tail))
}

// stepHeaderSuffix is what follows the step name in its report header: the
// exit code when the step has one, and the outcome when it is anything other
// than a plain failure, so a step with no exit code still says why it ended
// (e.g. " [timed_out]").
func stepHeaderSuffix(step apiclient.JobV3Step) string {
	var b strings.Builder
	if step.ExitCode != nil {
		fmt.Fprintf(&b, " [exit: %d]", *step.ExitCode)
	}
	if step.Outcome != "failed" {
		fmt.Fprintf(&b, " [%s]", step.Outcome)
	}
	return b.String()
}

// writeRunNotices writes the run's own errors and warnings.
func writeRunNotices(out *strings.Builder, r *apiclient.RunV3) {
	// The run's own errors first: a config the platform would not compile has no
	// failed step to report, so without these the report for a dynamic-config run
	// whose continued config was rejected would be empty.
	if len(r.Errors) > 0 {
		out.WriteString("## run errors\n\n")
		for _, e := range r.Errors {
			fmt.Fprintf(out, "- %s: %s\n", e.Type, strings.TrimSpace(e.Message))
		}
		out.WriteString("\n")
	}

	if len(r.Warnings) > 0 {
		out.WriteString("## run warnings\n\n")
		for _, w := range r.Warnings {
			fmt.Fprintf(out, "- \u26a0 %s\n", strings.TrimSpace(w.Message))
			if w.Description != "" {
				fmt.Fprintf(out, "  %s\n", w.Description)
			}
			if w.URL != "" {
				fmt.Fprintf(out, "  \u2192 %s\n", w.URL)
			}
		}
		out.WriteString("\n")
	}
}

// addBlockedUpgradeLinks links each blocked job that a plan upgrade unblocks to
// the org's plan page. Every job in a run belongs to the run's project.
func addBlockedUpgradeLinks(ctx context.Context, client *apiclient.Client, r *apiclient.RunV3, blocked []blockedJob) {
	errs := make([][]apiclient.JobError, len(blocked))
	for i, b := range blocked {
		errs[i] = b.errors
	}
	cmdutil.AddUpgradeLinks(ctx, client, r.ProjectID, errs...)
}

// writeBlockedJobs writes the jobs that never started and say why.
func writeBlockedJobs(out *strings.Builder, blocked []blockedJob) {
	if len(blocked) == 0 {
		return
	}
	out.WriteString("## blocked jobs\n\n")
	for _, b := range blocked {
		for _, e := range b.errors {
			fmt.Fprintf(out, "- %s: %s\n  code: %s\n", b.name, strings.TrimSpace(e.Message), e.Type)
			if e.URL != "" {
				fmt.Fprintf(out, "  upgrade: %s\n", e.URL)
			}
		}
	}
	out.WriteString("\n")
}

// writeNextSteps closes a report that found failures (run errors or failed
// steps) with what to do about them. A report without any stays as it is, so
// a run with nothing wrong still prints nothing.
func writeNextSteps(ctx context.Context, client *apiclient.Client, out *strings.Builder,
	r *apiclient.RunV3, failedWorkflows []apiclient.WorkflowV3, failedJobs []reportJob) {
	if len(r.Errors) == 0 && len(failedJobs) == 0 {
		return
	}
	markFailedTests(ctx, client, failedJobs)
	out.WriteString(failureReportNextSteps(r, failedWorkflows, failedJobs))
}

// markFailedTests sets hasFailedTest on each job whose test results include a
// failure. The reads run concurrently under testReadBudget. A read that errors
// or runs out of time leaves the job unmarked, which only drops its hint: the
// report itself never fails because of it.
func markFailedTests(ctx context.Context, client *apiclient.Client, jobs []reportJob) {
	ctx, cancel := context.WithTimeout(ctx, testReadBudget)
	defer cancel()

	var g errgroup.Group
	g.SetLimit(maxTestFetches)
	for i := range jobs {
		g.Go(func() error {
			_ = client.StreamJobTests(ctx, jobs[i].id, func(tr apiclient.TestResult) {
				if tr.Result == "failure" {
					jobs[i].hasFailedTest = true
				}
			})
			return nil
		})
	}
	_ = g.Wait()
}

// failureReportNextSteps is the report's closing section: the commands to run
// about the failures above. Config errors get a validate line, failed jobs with
// failed tests a testresult line, failed workflows a transient-rerun line, and
// every report ends with how to push the fix and watch it.
func failureReportNextSteps(r *apiclient.RunV3, failedWorkflows []apiclient.WorkflowV3, failedJobs []reportJob) string {
	var lines []string
	for _, e := range r.Errors {
		if e.Type == "config" {
			lines = append(lines, "Validate the config locally: circleci config validate .circleci/config.yml")
			break
		}
	}
	var testJobs []reportJob
	for _, j := range failedJobs {
		if j.hasFailedTest {
			testJobs = append(testJobs, j)
		}
	}
	lines = append(lines, cappedLines(testJobs, "job with failed tests", "jobs with failed tests", r.ID, func(j reportJob) string {
		return fmt.Sprintf("Failed tests in job %q: circleci testresult list %s", j.name, j.id)
	})...)
	lines = append(lines, cappedLines(failedWorkflows, "failed workflow", "failed workflows", r.ID, func(wf apiclient.WorkflowV3) string {
		return fmt.Sprintf("If %q failed transiently (network timeout, lost executor), rerun its failed jobs: %s",
			wf.Name, rerunFromFailedCommand(wf.ID))
	})...)
	lines = append(lines, "Push the fix and watch it: "+pushAndWatchCommand)

	var b strings.Builder
	b.WriteString("## next steps\n\n")
	for _, l := range lines {
		fmt.Fprintf(&b, "- %s\n", l)
	}
	return b.String()
}

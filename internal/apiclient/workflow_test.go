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

package apiclient_test

import (
	"context"
	"net/http"
	"net/http/httptest"
	"net/url"
	"testing"

	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"
	"gotest.tools/v3/assert"
	is "gotest.tools/v3/assert/cmp"

	"github.com/CircleCI-Public/circleci-cli/clikit/iostream"
	"github.com/CircleCI-Public/circleci-cli/internal/apiclient"
)

// TestGetWorkflowJobsV3_QueuedJobPhase pins the correction applied to the jobs
// list endpoint's optimistic phase. The body below is a real response, trimmed to
// three jobs: every job in the workflow reads "started" the moment the workflow
// dispatches it, and the ones still waiting for an executor simply omit
// started_at — while GET /jobs/{id} for those same jobs returns phase "queued"
// with no parallel_executions.
//
// Reported verbatim, a queued job is indistinguishable from a running one: the
// interactive picker draws the blue running ●, the summary tables say
// "🔵 running", --json says "phase":"started" — and drilling in finds no steps.
// So a "started" job with no start time is reported as queued.
func TestGetWorkflowJobsV3_QueuedJobPhase(t *testing.T) {
	ctx := iostream.Testing(context.Background())
	workflowID := uuid.MustParse("a2d4f75d-f6f9-46dc-8e7b-1ea85c40d0ed")

	const body = `{"data":[
		{"id":"4405c050-a8b8-474f-aa70-79efcf25bc4a",
		 "attributes":{"number":47378,"name":"docs","type":"build","phase":"started"}},
		{"id":"1a8727c9-ccf2-40f5-814c-7c1cd56c5677",
		 "attributes":{"number":47379,"name":"test-macos","type":"build","phase":"started","started_at":"2026-08-07T12:09:59.650Z"}},
		{"id":"bc7361ba-9aa1-44da-822d-beb9e9dca672",
		 "attributes":{"number":47383,"name":"check","type":"build","phase":"ended","outcome":"succeeded","started_at":"2026-08-07T12:09:59.346Z","ended_at":"2026-08-07T12:12:01.000Z"}}
	]}`

	r := chi.NewMux()
	r.Get("/api/v3/jobs", func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(body))
	})
	srv := httptest.NewServer(r)
	t.Cleanup(srv.Close)

	c := apiclient.New(apiclient.Config{BaseURL: srv.URL, Token: "t", Version: "1.2.3"})
	jobs, err := c.GetWorkflowJobsV3(ctx, workflowID)
	assert.NilError(t, err)
	assert.Assert(t, is.Len(jobs, 3))

	// "started" with no start time is really queued — the state that used to read
	// as running and then had no steps to open.
	assert.Check(t, is.Equal(jobs[0].Name, "docs"))
	assert.Check(t, is.Equal(jobs[0].Phase, apiclient.PhaseQueued))
	assert.Check(t, is.Nil(jobs[0].StartedAt))
	assert.Check(t, is.Equal(jobs[0].Status(), "⌛ queued"))
	assert.Check(t, is.Equal(apiclient.PhaseOutcomeSymbol(jobs[0].Phase, jobs[0].Outcome, jobs[0].CurrentOutcome), "○"))

	// A job with a start time is left alone: it really is running.
	assert.Check(t, is.Equal(jobs[1].Name, "test-macos"))
	assert.Check(t, is.Equal(jobs[1].Phase, apiclient.PhaseStarted))
	assert.Check(t, is.Equal(apiclient.PhaseOutcomeSymbol(jobs[1].Phase, jobs[1].Outcome, jobs[1].CurrentOutcome), "●"))

	// So is a finished one — the correction only ever applies to "started".
	assert.Check(t, is.Equal(jobs[2].Name, "check"))
	assert.Check(t, is.Equal(jobs[2].Phase, apiclient.PhaseEnded))
	assert.Check(t, is.Equal(jobs[2].Status(), "✅ succeeded"))
}

// TestGetWorkflowJobsV3_HeldApprovalJob checks that a held approval job keeps
// its "held" phase through the decode path, with or without started_at.
func TestGetWorkflowJobsV3_HeldApprovalJob(t *testing.T) {
	ctx := iostream.Testing(context.Background())
	workflowID := uuid.MustParse("a2d4f75d-f6f9-46dc-8e7b-1ea85c40d0ed")

	const body = `{"data":[
		{"id":"4405c050-a8b8-474f-aa70-79efcf25bc4a",
		 "attributes":{"number":1,"name":"hold","type":"approval","phase":"held"}},
		{"id":"1a8727c9-ccf2-40f5-814c-7c1cd56c5677",
		 "attributes":{"number":2,"name":"hold-started","type":"approval","phase":"held","started_at":"2026-08-07T12:09:59.650Z"}}
	]}`

	r := chi.NewMux()
	r.Get("/api/v3/jobs", func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(body))
	})
	srv := httptest.NewServer(r)
	t.Cleanup(srv.Close)

	c := apiclient.New(apiclient.Config{BaseURL: srv.URL, Token: "t", Version: "1.2.3"})
	jobs, err := c.GetWorkflowJobsV3(ctx, workflowID)
	assert.NilError(t, err)
	assert.Assert(t, is.Len(jobs, 2))
	for _, j := range jobs {
		assert.Check(t, is.Equal(j.Type, apiclient.JobTypeApproval), j.Name)
		assert.Check(t, is.Equal(j.Phase, apiclient.PhaseHeld), j.Name)
		assert.Check(t, is.Equal(j.Status(), "⏸️ on hold"), j.Name)
	}
}

// TestGetRunWorkflowsV3_Pages checks that the workflows of a run are read past
// the first page: a run's outcome is worked out from this list, so a missing
// workflow can turn a failed run into a passed one.
func TestGetRunWorkflowsV3_Pages(t *testing.T) {
	ctx := iostream.Testing(context.Background())
	runID := uuid.MustParse("5034460f-c7c4-4c43-9457-de07e2029e7b")

	const firstPage = `{"data":[
		{"id":"4405c050-a8b8-474f-aa70-79efcf25bc4a",
		 "attributes":{"name":"build","phase":"ended","outcome":"succeeded"}}
	],"page":{"next":"page-2","prev":null}}`

	t.Run("every page is returned in order", func(t *testing.T) {
		c, queries := newPagedClient(t, "/api/v3/workflows", map[string]string{
			"": firstPage,
			"page-2": `{"data":[
				{"id":"1a8727c9-ccf2-40f5-814c-7c1cd56c5677",
				 "attributes":{"name":"deploy","phase":"ended","outcome":"failed"}}
			],"page":{"next":null,"prev":"page-1"}}`,
		})

		workflows, err := c.GetRunWorkflowsV3(ctx, runID)
		assert.NilError(t, err)
		assert.Assert(t, is.Len(workflows, 2))
		assert.Check(t, is.Equal(workflows[0].Name, "build"))
		assert.Check(t, is.Equal(workflows[1].Name, "deploy"))

		assert.Assert(t, is.Len(*queries, 2))
		assert.Check(t, !(*queries)[0].Has("page[cursor]"))
		assert.Check(t, is.Equal((*queries)[1].Get("page[cursor]"), "page-2"))
		for _, q := range *queries {
			assert.Check(t, is.Equal(q.Get("filter[run_id]"), runID.String()))
		}
	})

	t.Run("an error on a later page is returned", func(t *testing.T) {
		c, _ := newPagedClient(t, "/api/v3/workflows", map[string]string{"": firstPage})

		workflows, err := c.GetRunWorkflowsV3(ctx, runID)
		assert.Check(t, is.ErrorContains(err, "404"))
		assert.Check(t, is.Nil(workflows))
	})

	t.Run("no workflows is an empty list", func(t *testing.T) {
		c, queries := newPagedClient(t, "/api/v3/workflows", map[string]string{
			"": `{"data":[],"page":{"next":null,"prev":null}}`,
		})

		workflows, err := c.GetRunWorkflowsV3(ctx, runID)
		assert.NilError(t, err)
		assert.Check(t, is.DeepEqual(workflows, []apiclient.WorkflowV3{}))
		assert.Check(t, is.Len(*queries, 1))
	})
}

// TestGetWorkflowJobsV3_Pages checks that the jobs of a workflow are read past
// the first page.
func TestGetWorkflowJobsV3_Pages(t *testing.T) {
	ctx := iostream.Testing(context.Background())
	workflowID := uuid.MustParse("a2d4f75d-f6f9-46dc-8e7b-1ea85c40d0ed")

	const firstPage = `{"data":[
		{"id":"4405c050-a8b8-474f-aa70-79efcf25bc4a",
		 "attributes":{"number":1,"name":"test","type":"build","phase":"ended","outcome":"succeeded"}}
	],"page":{"next":"page-2","prev":null}}`

	t.Run("every page is returned in order", func(t *testing.T) {
		c, queries := newPagedClient(t, "/api/v3/jobs", map[string]string{
			"": firstPage,
			"page-2": `{"data":[
				{"id":"1a8727c9-ccf2-40f5-814c-7c1cd56c5677",
				 "attributes":{"number":2,"name":"lint","type":"build","phase":"ended","outcome":"failed"}}
			],"page":{"next":"","prev":"page-1"}}`,
		})

		jobs, err := c.GetWorkflowJobsV3(ctx, workflowID)
		assert.NilError(t, err)
		assert.Assert(t, is.Len(jobs, 2))
		assert.Check(t, is.Equal(jobs[0].Name, "test"))
		assert.Check(t, is.Equal(jobs[1].Name, "lint"))

		assert.Assert(t, is.Len(*queries, 2))
		assert.Check(t, !(*queries)[0].Has("page[cursor]"))
		assert.Check(t, is.Equal((*queries)[1].Get("page[cursor]"), "page-2"))
		for _, q := range *queries {
			assert.Check(t, is.Equal(q.Get("filter[workflow_id]"), workflowID.String()))
		}
	})

	t.Run("an error on a later page is returned", func(t *testing.T) {
		c, _ := newPagedClient(t, "/api/v3/jobs", map[string]string{"": firstPage})

		jobs, err := c.GetWorkflowJobsV3(ctx, workflowID)
		assert.Check(t, is.ErrorContains(err, "404"))
		assert.Check(t, is.Nil(jobs))
	})
}

// newPagedClient returns a client for a server that answers GET path with the
// body stored under the request's page[cursor], and with a 404 for any other
// cursor. The queries it received are recorded in order.
func newPagedClient(t *testing.T, path string, pages map[string]string) (*apiclient.Client, *[]url.Values) {
	t.Helper()
	queries := &[]url.Values{}

	r := chi.NewMux()
	r.Get(path, func(w http.ResponseWriter, r *http.Request) {
		*queries = append(*queries, r.URL.Query())
		body, ok := pages[r.URL.Query().Get("page[cursor]")]
		if !ok {
			w.WriteHeader(http.StatusNotFound)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(body))
	})
	srv := httptest.NewServer(r)
	t.Cleanup(srv.Close)

	return apiclient.New(apiclient.Config{BaseURL: srv.URL, Token: "t", Version: "1.2.3"}), queries
}

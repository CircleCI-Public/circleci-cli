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

package api

import (
	"testing"

	"gotest.tools/v3/assert"
	"gotest.tools/v3/assert/cmp"
)

func TestDedicatedCommandHint(t *testing.T) {
	tests := []struct {
		path        string
		wantCommand string // "" means no hint
	}{
		{"api/v2/me", "circleci auth me"},
		{"me", "circleci auth me"},
		{"api/v1.1/me", "circleci auth me"},
		{"api/v2/me/collaborations", "circleci org list"},
		{"api/v2/workflow/b9c14502-dae8-4e4e-8bfa-105b1340a286/job", "circleci workflow get"},
		{"api/v2/pipeline/b9c14502-dae8-4e4e-8bfa-105b1340a286/workflow", "circleci workflow list"},
		{"api/v2/project/gh/org/repo/pipeline?branch=main", "circleci run list"},
		{"api/v2/pipeline/b9c14502-dae8-4e4e-8bfa-105b1340a286", "circleci run get"},
		{"api/v1.1/projects", "circleci project list"},
		{"api/v2/context?owner-slug=gh/org", "circleci context list"},
		{"runs", "circleci run list"},
		{"api/v2/insights/gh/org/repo/flaky-tests", ""},
		{"api/v2/some-new-endpoint", ""},
	}
	for _, tc := range tests {
		t.Run(tc.path, func(t *testing.T) {
			got := dedicatedCommandHint(endpointTemplate(tc.path))
			if tc.wantCommand == "" {
				assert.Check(t, cmp.Equal(got, ""))
				return
			}
			assert.Check(t, cmp.Contains(got, tc.wantCommand))
		})
	}
}

func TestCheckPathSegments(t *testing.T) {
	ok := []string{
		"me",
		"api/v2/me",
		"/api/v2/me/",
		"api/v2/workflow/b9c14502-dae8-4e4e-8bfa-105b1340a286/job",
		"runs?filter[user_id]=me",
		"api/v2/context?owner-slug=gh//org",
		"projects/{project-id}/runs",
	}
	for _, p := range ok {
		t.Run("ok "+p, func(t *testing.T) {
			assert.Check(t, checkPathSegments(p))
		})
	}

	bad := []struct {
		path string
		want string
	}{
		{"api/v2/workflow//job", "Segment 4"},
		{"api/v2/workflow/null/job", `literal "null"`},
		{"api/v2/pipeline//workflow", "is empty"},
		{"api/v2/workflow/undefined/job", `literal "undefined"`},
		{"api//v2/me", "Segment 2"},
	}
	for _, tc := range bad {
		t.Run("bad "+tc.path, func(t *testing.T) {
			err := checkPathSegments(tc.path)
			assert.Check(t, cmp.ErrorContains(err, ""))
			if err != nil {
				assert.Check(t, cmp.Contains(err.Error(), tc.want))
			}
		})
	}
}

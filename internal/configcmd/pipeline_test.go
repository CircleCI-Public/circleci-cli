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

package configcmd

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"gotest.tools/v3/assert"
	"gotest.tools/v3/assert/cmp"
)

func TestParsePipelineParams(t *testing.T) {
	t.Run("empty input yields nil", func(t *testing.T) {
		params, err := ParsePipelineParams("")
		assert.NilError(t, err)
		assert.Check(t, cmp.Nil(params))
	})

	inline := []struct {
		name  string
		input string
		want  map[string]any
	}{
		{
			name:  "single key",
			input: "env: staging",
			want:  map[string]any{"env": "staging"},
		},
		{
			// More than one colon is an invalid path on Windows (ERROR_INVALID_NAME),
			// not a missing one, so this used to fail there. See issue #2042.
			name:  "multi-key flow map",
			input: "{env: staging, deploy: true}",
			want:  map[string]any{"env": "staging", "deploy": true},
		},
		{
			name:  "multi-key block map",
			input: "env: staging\ndeploy: true",
			want:  map[string]any{"env": "staging", "deploy": true},
		},
		{
			name:  "JSON object",
			input: `{"env":"staging","count":2}`,
			want:  map[string]any{"env": "staging", "count": 2},
		},
		{
			// A path component over 255 bytes fails with ENAMETOOLONG on Unix,
			// so this hits the same bug on every platform.
			name:  "map longer than a file name",
			input: longInlineMap(20),
			want:  longMap(20),
		},
	}
	for _, tc := range inline {
		t.Run("inline "+tc.name, func(t *testing.T) {
			params, err := ParsePipelineParams(tc.input)
			assert.NilError(t, err)
			assert.Check(t, cmp.DeepEqual(params, tc.want))
		})
	}

	t.Run("file path is read as YAML", func(t *testing.T) {
		path := filepath.Join(t.TempDir(), "params.yml")
		assert.NilError(t, os.WriteFile(path, []byte("env: staging\ndeploy: true\n"), 0o600))

		params, err := ParsePipelineParams(path)
		assert.NilError(t, err)
		assert.Check(t, cmp.DeepEqual(params, map[string]any{"env": "staging", "deploy": true}))
	})

	t.Run("file with invalid YAML is reported", func(t *testing.T) {
		path := filepath.Join(t.TempDir(), "params.yml")
		assert.NilError(t, os.WriteFile(path, []byte("env: [staging\n"), 0o600))

		_, err := ParsePipelineParams(path)
		assert.Check(t, cmp.ErrorContains(err, "parsing parameter file"))
	})

	t.Run("missing file falls back to inline and is not a map", func(t *testing.T) {
		_, err := ParsePipelineParams(filepath.Join(t.TempDir(), "missing.yml"))
		assert.Check(t, cmp.ErrorContains(err, "parsing inline parameters"))
	})

	t.Run("null inline value is not a map", func(t *testing.T) {
		_, err := ParsePipelineParams("null")
		assert.Check(t, cmp.Error(err, "parameters must be a YAML map"))
	})

	t.Run("unreadable path reports the read error", func(t *testing.T) {
		_, err := ParsePipelineParams(t.TempDir())
		assert.Check(t, cmp.ErrorContains(err, "reading parameter file"))
	})

	t.Run("invalid inline YAML reports the parse error", func(t *testing.T) {
		_, err := ParsePipelineParams("env: [staging")
		assert.Check(t, cmp.ErrorContains(err, "parsing inline parameters"))
	})
}

// longInlineMap renders n keys as one flow map, e.g. "{param_0: value_0, ...}".
func longInlineMap(n int) string {
	pairs := make([]string, n)
	for i := range n {
		pairs[i] = fmt.Sprintf("param_%d: value_%d", i, i)
	}
	return "{" + strings.Join(pairs, ", ") + "}"
}

func longMap(n int) map[string]any {
	m := make(map[string]any, n)
	for i := range n {
		m[fmt.Sprintf("param_%d", i)] = fmt.Sprintf("value_%d", i)
	}
	return m
}

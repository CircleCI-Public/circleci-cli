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

	"github.com/CircleCI-Public/expr/domains"
	"github.com/go-git/go-git/v6"
	"github.com/go-git/go-git/v6/config"
	"github.com/go-git/go-git/v6/plumbing"
	"github.com/go-git/go-git/v6/plumbing/object"
	"gopkg.in/yaml.v3"
	"gotest.tools/v3/assert"
	"gotest.tools/v3/assert/cmp"

	"github.com/CircleCI-Public/circleci-cli/internal/testing/gitconfig"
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

// registryFields parses the pipeline value registry from expr independently of
// registryDefaults, returning every entry, wildcards included.
func registryFields(t *testing.T) []registryField {
	t.Helper()
	var registry struct {
		Fields []registryField `yaml:"fields"`
	}
	assert.NilError(t, yaml.Unmarshal(domains.PipelineValues, &registry))
	return registry.Fields
}

func TestLocalPipelineValues(t *testing.T) {
	fields := registryFields(t)
	assert.Assert(t, len(fields) != 0, "registry should not be empty")

	t.Run("registry parses", func(t *testing.T) {
		assert.Check(t, len(registryDefaults()) != 0)
	})

	vals := LocalPipelineValues(map[string]any{"env": "staging"})

	t.Run("every registry key is present", func(t *testing.T) {
		for _, f := range fields {
			if strings.HasSuffix(f.Name, ".*") {
				continue
			}
			assert.Check(t, cmp.Contains(vals, f.Name), "registry key %q", f.Name)
		}
	})

	t.Run("every key is in the registry apart from parameters", func(t *testing.T) {
		known := make(map[string]bool, len(fields))
		for _, f := range fields {
			known[f.Name] = true
		}
		for k := range vals {
			if strings.HasPrefix(k, "pipeline.parameters.") {
				continue
			}
			assert.Check(t, known[k], "key %q is not in the registry", k)
		}
	})

	// The compile endpoint answers 500 to a null in pipeline_values.
	t.Run("no value is nil", func(t *testing.T) {
		for k, v := range vals {
			assert.Check(t, v != nil, "key %q is nil", k)
		}
	})

	// The defaults, not the merged values: a few placeholders predate the
	// registry's types (gitlab.is_fork_merge_request is untyped there, but false).
	t.Run("each default has the Go type of its registry type", func(t *testing.T) {
		defaults := registryDefaults()
		for _, f := range fields {
			v, ok := defaults[f.Name]
			if !ok {
				continue
			}
			switch f.Type {
			case "uint":
				_, isInt := v.(int)
				assert.Check(t, isInt, "key %q: got %T", f.Name, v)
			case "boolean":
				_, isBool := v.(bool)
				assert.Check(t, isBool, "key %q: got %T", f.Name, v)
			default:
				_, isString := v.(string)
				assert.Check(t, isString, "key %q: got %T", f.Name, v)
			}
		}
	})

	t.Run("stack values are zero", func(t *testing.T) {
		assert.Check(t, cmp.Equal(vals["pipeline.event.context.stack.position"], 0))
		assert.Check(t, cmp.Equal(vals["pipeline.event.context.stack.size"], 0))
		assert.Check(t, cmp.Equal(vals["pipeline.event.context.stack.base.ref"], ""))
		assert.Check(t, cmp.Equal(vals["pipeline.event.pull_request.base.ref"], ""))
	})

	t.Run("uuid values are UUIDs", func(t *testing.T) {
		assert.Check(t, cmp.Equal(vals["pipeline.schedule.id"], "00000000-0000-0000-0000-000000000000"))
	})

	t.Run("an unknown type is a string", func(t *testing.T) {
		assert.Check(t, cmp.Equal(zeroValue("no-such-type"), ""))
	})

	t.Run("parameters are merged", func(t *testing.T) {
		assert.Check(t, cmp.Equal(vals["pipeline.parameters.env"], "staging"))
	})

	t.Run("git values come from the checkout", func(t *testing.T) {
		gitconfig.Isolate(t)
		dir := t.TempDir()
		repo, err := git.PlainInit(dir, false)
		assert.NilError(t, err)
		_, err = repo.CreateRemote(&config.RemoteConfig{
			Name: "origin",
			URLs: []string{"https://github.com/myorg/my-repo.git"},
		})
		assert.NilError(t, err)
		wt, err := repo.Worktree()
		assert.NilError(t, err)
		commit, err := wt.Commit("init", &git.CommitOptions{
			AllowEmptyCommits: true,
			Author:            &object.Signature{Name: "test", Email: "test@test.com"},
		})
		assert.NilError(t, err)
		head, err := repo.Head()
		assert.NilError(t, err)
		branch := head.Name().Short()
		assert.NilError(t, repo.Storer.SetReference(
			plumbing.NewHashReference(plumbing.NewRemoteReferenceName("origin", branch), commit)))

		t.Chdir(dir)
		got := LocalPipelineValues(nil)
		assert.Check(t, cmp.Equal(got["pipeline.git.revision"], commit.String()))
		assert.Check(t, cmp.Equal(got["pipeline.git.branch"], branch))
		assert.Check(t, cmp.Equal(got["pipeline.project.git_url"], "https://github.com/myorg/my-repo"))
	})
}

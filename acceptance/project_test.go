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

package acceptance_test

import (
	"encoding/json"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/CircleCI-Public/circleci-cli/internal/httpcl"
	"gotest.tools/v3/assert"
	"gotest.tools/v3/assert/cmp"
	"gotest.tools/v3/golden"

	"github.com/CircleCI-Public/circleci-cli/internal/testing/binary"
	testenv "github.com/CircleCI-Public/circleci-cli/internal/testing/env"
	"github.com/CircleCI-Public/circleci-cli/internal/testing/fakes"
	"github.com/CircleCI-Public/circleci-cli/internal/testing/httprecorder"
)

func setupProjectFake(t *testing.T) (*fakes.CircleCI, *testenv.TestEnv) {
	t.Helper()
	fake := fakes.NewCircleCI(t)

	fake.SetCollaborations(
		fakes.Collaboration{ID: "a0000000-0000-4000-8000-0000000c0002", Name: "myorg", Slug: "gh/myorg", VCSType: "github"},
	)

	fake.AddFollowedProject(fakes.FollowedProject{
		Slug:     "gh/myorg/alpha",
		Username: "myorg",
		Reponame: "alpha",
		VCSType:  "github",
		Name:     "alpha",
	})
	fake.AddFollowedProject(fakes.FollowedProject{
		Slug:     "gh/myorg/beta",
		Username: "myorg",
		Reponame: "beta",
		VCSType:  "github",
		Name:     "beta",
	})
	fake.AddProjectInfo("gh/myorg/alpha", fakes.ProjectInfo{
		ID:               "a0000000-0000-4000-8000-0000000c0001",
		Slug:             "gh/myorg/alpha",
		Name:             "alpha",
		OrganizationName: "myorg",
		OrganizationSlug: "gh/myorg",
		OrganizationID:   "a0000000-0000-4000-8000-0000000c0002",
		VCSInfo: &fakes.VCSInfo{
			Provider:      "GitHub",
			DefaultBranch: "main",
			VCSURL:        "https://github.com/myorg/alpha",
		},
	})
	// v3 projects, backing `project list` and the slug → UUID resolution
	// `project trigger` does. gamma belongs to another org and is not followed,
	// so the org, slug and following filters each select something different.
	fake.AddProjectV3Listed(fakes.ProjectV3{
		Slug:      "gh/myorg/alpha",
		ID:        "a0000000-0000-4000-8000-0000000c0001",
		Name:      "alpha",
		OrgID:     "a0000000-0000-4000-8000-0000000c0002",
		OrgName:   "myorg",
		Following: true,
	})
	fake.AddProjectV3Listed(fakes.ProjectV3{
		Slug:      "gh/myorg/beta",
		ID:        "a0000000-0000-4000-8000-0000000c0003",
		Name:      "beta",
		OrgID:     "a0000000-0000-4000-8000-0000000c0002",
		OrgName:   "myorg",
		Following: true,
	})
	fake.AddProjectV3Listed(fakes.ProjectV3{
		Slug:    "gh/otherorg/gamma",
		ID:      "a0000000-0000-4000-8000-0000000c0004",
		Name:    "gamma",
		OrgID:   "a0000000-0000-4000-8000-0000000c0005",
		OrgName: "otherorg",
	})

	fake.AddEnvVar("gh/myorg/alpha", "DATABASE_URL", "xxxx", nil)
	fake.AddEnvVar("gh/myorg/alpha", "SECRET_KEY", "xxxx",
		new(time.Date(2020, 1, 1, 0, 0, 0, 0, time.UTC)),
	)

	env := testenv.New(t)
	env.Token = testToken
	env.CircleCIURL = fake.URL()
	return fake, env
}

// --- project list ---

func TestProjectList(t *testing.T) {
	fake, env := setupProjectFake(t)

	result := binary.RunCLI(t, binary.RunOpts{
		Binary:  binaryPath,
		Args:    []string{"project", "list"},
		Env:     env.Environ(),
		WorkDir: t.TempDir(),
	})

	assert.Equal(t, result.ExitCode, 0, "stderr: %s", result.Stderr)
	assert.Check(t, golden.String(result.Stdout, t.Name()+".txt"))

	t.Run("scopes to followed projects", func(t *testing.T) {
		q := fake.LastRequest().URL.Query()
		assert.Check(t, cmp.Equal(fake.LastRequest().URL.Path, "/api/v3/projects"))
		assert.Check(t, cmp.Equal(q.Get("filter[following]"), "true"))
		assert.Check(t, cmp.Equal(q.Get("filter[org_id]"), ""))
		assert.Check(t, cmp.Equal(q.Get("filter[name]"), ""))
		assert.Check(t, cmp.Equal(q.Get("filter[slug]"), ""))
	})
}

func TestProjectList_Filters(t *testing.T) {
	tests := []struct {
		name  string
		args  []string
		query map[string]string
		want  []string
	}{
		{
			name:  "following",
			args:  []string{"--following"},
			query: map[string]string{"filter[following]": "true"},
			want:  []string{"alpha", "beta"},
		},
		{
			name:  "org id",
			args:  []string{"--org-id", "a0000000-0000-4000-8000-0000000c0005"},
			query: map[string]string{"filter[org_id]": "a0000000-0000-4000-8000-0000000c0005", "filter[following]": ""},
			want:  []string{"gamma"},
		},
		{
			name:  "name",
			args:  []string{"--name", "beta"},
			query: map[string]string{"filter[name]": "beta", "filter[following]": "true"},
			want:  []string{"beta"},
		},
		{
			name:  "slug",
			args:  []string{"--slug", "gh/otherorg/gamma"},
			query: map[string]string{"filter[slug]": "gh/otherorg/gamma", "filter[following]": ""},
			want:  []string{"gamma"},
		},
		{
			name: "org id and name",
			args: []string{"--org-id", "a0000000-0000-4000-8000-0000000c0002", "--name", "ALPHA"},
			query: map[string]string{
				"filter[org_id]": "a0000000-0000-4000-8000-0000000c0002",
				"filter[name]":   "ALPHA",
			},
			want: []string{"alpha"},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			fake, env := setupProjectFake(t)

			result := binary.RunCLI(t, binary.RunOpts{
				Binary:  binaryPath,
				Args:    append([]string{"project", "list", "--json"}, tt.args...),
				Env:     env.Environ(),
				WorkDir: t.TempDir(),
			})

			assert.Equal(t, result.ExitCode, 0, "stderr: %s", result.Stderr)

			var out []map[string]any
			assert.NilError(t, json.Unmarshal([]byte(result.Stdout), &out))
			names := make([]string, len(out))
			for i, p := range out {
				names[i] = p["name"].(string)
			}
			assert.Check(t, cmp.DeepEqual(names, tt.want))

			q := fake.LastRequest().URL.Query()
			for param, want := range tt.query {
				assert.Check(t, cmp.Equal(q.Get(param), want), "query parameter %s", param)
			}
		})
	}
}

func TestProjectList_SlugIsExclusive(t *testing.T) {
	_, env := setupProjectFake(t)

	result := binary.RunCLI(t, binary.RunOpts{
		Binary:  binaryPath,
		Args:    []string{"project", "list", "--slug", "gh/myorg/alpha", "--following"},
		Env:     env.Environ(),
		WorkDir: t.TempDir(),
	})

	assert.Equal(t, result.ExitCode, 2, "stderr: %s", result.Stderr)
	assert.Check(t, golden.String(result.Stderr, t.Name()+".stderr.txt"))
}

func TestProjectList_InvalidOrgID(t *testing.T) {
	_, env := setupProjectFake(t)

	result := binary.RunCLI(t, binary.RunOpts{
		Binary:  binaryPath,
		Args:    []string{"project", "list", "--org-id", "gh/myorg"},
		Env:     env.Environ(),
		WorkDir: t.TempDir(),
	})

	assert.Equal(t, result.ExitCode, 2, "stderr: %s", result.Stderr)
	assert.Check(t, golden.String(result.Stderr, t.Name()+".stderr.txt"))
}

func TestProjectList_Color(t *testing.T) {
	_, env := setupProjectFake(t)

	result := binary.RunCLI(t, binary.RunOpts{
		Binary:  binaryPath,
		Args:    []string{"project", "list"},
		Env:     env.Environ(),
		WorkDir: t.TempDir(),
		TTY:     true,
	})

	assert.Equal(t, result.ExitCode, 0)
	assert.Check(t, golden.String(result.Stdout, t.Name()+".txt"))
}

func TestProjectList_JSON(t *testing.T) {
	_, env := setupProjectFake(t)

	result := binary.RunCLI(t, binary.RunOpts{
		Binary:  binaryPath,
		Args:    []string{"project", "list", "--json"},
		Env:     env.Environ(),
		WorkDir: t.TempDir(),
	})

	assert.Equal(t, result.ExitCode, 0, "stderr: %s", result.Stderr)

	var out []map[string]any
	err := json.Unmarshal([]byte(result.Stdout), &out)
	assert.NilError(t, err)
	assert.Check(t, cmp.Len(out, 2))
	assert.Check(t, cmp.DeepEqual(out[0], map[string]any{
		"id":       "a0000000-0000-4000-8000-0000000c0001",
		"name":     "alpha",
		"org_id":   "a0000000-0000-4000-8000-0000000c0002",
		"org_name": "myorg",
	}))

	assert.Check(t, golden.String(result.Stdout, t.Name()+".json"))
}

func TestProjectList_JQ(t *testing.T) {
	_, env := setupProjectFake(t)

	result := binary.RunCLI(t, binary.RunOpts{
		Binary:  binaryPath,
		Args:    []string{"project", "list", "--json", "--jq", ".[0].name"},
		Env:     env.Environ(),
		WorkDir: t.TempDir(),
	})

	assert.Equal(t, result.ExitCode, 0, "stderr: %s", result.Stderr)
	assert.Check(t, cmp.Equal(strings.TrimSpace(result.Stdout), "alpha"))
}

func TestProjectList_JSON_Color(t *testing.T) {
	_, env := setupProjectFake(t)

	result := binary.RunCLI(t, binary.RunOpts{
		Binary:  binaryPath,
		Args:    []string{"project", "list", "--json"},
		Env:     env.Environ(),
		WorkDir: t.TempDir(),
		TTY:     true,
	})

	assert.Equal(t, result.ExitCode, 0)
	assert.Check(t, golden.String(result.Stdout, t.Name()+".json"))
}

func TestProjectList_Empty(t *testing.T) {
	fake := fakes.NewCircleCI(t)
	env := testenv.New(t)
	env.Token = testToken
	env.CircleCIURL = fake.URL()

	result := binary.RunCLI(t, binary.RunOpts{
		Binary:  binaryPath,
		Args:    []string{"project", "list"},
		Env:     env.Environ(),
		WorkDir: t.TempDir(),
	})

	assert.Equal(t, result.ExitCode, 0, "stderr: %s", result.Stderr)
	assert.Check(t, golden.String(result.Stderr, t.Name()+".stderr.txt"))
}

func TestProjectList_NoToken(t *testing.T) {
	env := testenv.New(t)

	result := binary.RunCLI(t, binary.RunOpts{
		Binary:  binaryPath,
		Args:    []string{"project", "list"},
		Env:     env.Environ(),
		WorkDir: t.TempDir(),
	})

	assert.Equal(t, result.ExitCode, 3, "stderr: %s", result.Stderr)
	assert.Check(t, golden.String(result.Stderr, t.Name()+".stderr.txt"))
}

// --- project follow ---

func TestProjectFollow(t *testing.T) {
	fake, env := setupProjectFake(t)

	result := binary.RunCLI(t, binary.RunOpts{
		Binary:  binaryPath,
		Args:    []string{"project", "follow", "--project", "gh/myorg/newrepo"},
		Env:     env.Environ(),
		WorkDir: t.TempDir(),
	})

	assert.Equal(t, result.ExitCode, 0, "stderr: %s", result.Stderr)
	assert.Check(t, golden.String(result.Stdout, t.Name()+".txt"))

	t.Run("check request", func(t *testing.T) {
		assert.Check(t, cmp.DeepEqual(fake.LastRequest(), &httprecorder.Request{
			Method: http.MethodPost,
			URL:    url.URL{Path: "/api/v1.1/project/gh/myorg/newrepo/follow"},
			Header: http.Header{
				"Authorization": {"Bearer test-token"},
				"User-Agent":    {httpcl.UserAgent(runtime.GOOS, runtime.GOARCH, "dev", "")},
			},
			Body: new(""),
		}, ignoreCommonHeaders))
	})
}

func TestProjectFollow_Color(t *testing.T) {
	_, env := setupProjectFake(t)

	result := binary.RunCLI(t, binary.RunOpts{
		Binary:  binaryPath,
		Args:    []string{"project", "follow", "--project", "gh/myorg/newrepo"},
		Env:     env.Environ(),
		WorkDir: t.TempDir(),
		TTY:     true,
	})

	assert.Equal(t, result.ExitCode, 0)
	assert.Check(t, golden.String(result.Stdout, t.Name()+".txt"))
}

func TestProjectFollow_Idempotent(t *testing.T) {
	_, env := setupProjectFake(t)

	// Follow an already-followed project — should succeed.
	result := binary.RunCLI(t, binary.RunOpts{
		Binary:  binaryPath,
		Args:    []string{"project", "follow", "--project", "gh/myorg/alpha"},
		Env:     env.Environ(),
		WorkDir: t.TempDir(),
	})

	assert.Equal(t, result.ExitCode, 0, "stderr: %s", result.Stderr)
}

func TestProjectFollow_InvalidSlug(t *testing.T) {
	_, env := setupProjectFake(t)

	result := binary.RunCLI(t, binary.RunOpts{
		Binary:  binaryPath,
		Args:    []string{"project", "follow", "--project", "notaslug"},
		Env:     env.Environ(),
		WorkDir: t.TempDir(),
	})

	assert.Equal(t, result.ExitCode, 2, "stderr: %s", result.Stderr)
	assert.Check(t, golden.String(result.Stderr, t.Name()+".stderr.txt"))
}

// --- project unfollow ---

func TestProjectUnfollow(t *testing.T) {
	fake, env := setupProjectFake(t)

	result := binary.RunCLI(t, binary.RunOpts{
		Binary:  binaryPath,
		Args:    []string{"project", "unfollow", "--project", "gh/myorg/alpha"},
		Env:     env.Environ(),
		WorkDir: t.TempDir(),
	})

	assert.Equal(t, result.ExitCode, 0, "stderr: %s", result.Stderr)
	assert.Check(t, golden.String(result.Stdout, t.Name()+".txt"))

	t.Run("check request", func(t *testing.T) {
		assert.Check(t, cmp.DeepEqual(fake.LastRequest(), &httprecorder.Request{
			Method: http.MethodPost,
			URL:    url.URL{Path: "/api/v1.1/project/gh/myorg/alpha/unfollow"},
			Header: http.Header{
				"Authorization": {"Bearer test-token"},
				"User-Agent":    {httpcl.UserAgent(runtime.GOOS, runtime.GOARCH, "dev", "")},
			},
			Body: new(""),
		}, ignoreCommonHeaders))
	})
}

func TestProjectUnfollow_Color(t *testing.T) {
	_, env := setupProjectFake(t)

	result := binary.RunCLI(t, binary.RunOpts{
		Binary:  binaryPath,
		Args:    []string{"project", "unfollow", "--project", "gh/myorg/alpha"},
		Env:     env.Environ(),
		WorkDir: t.TempDir(),
		TTY:     true,
	})

	assert.Equal(t, result.ExitCode, 0)
	assert.Check(t, golden.String(result.Stdout, t.Name()+".txt"))
}

func TestProjectUnfollow_NotFollowed(t *testing.T) {
	_, env := setupProjectFake(t)

	// Unfollow a project that is not followed — should succeed.
	result := binary.RunCLI(t, binary.RunOpts{
		Binary:  binaryPath,
		Args:    []string{"project", "unfollow", "--project", "gh/myorg/newrepo"},
		Env:     env.Environ(),
		WorkDir: t.TempDir(),
	})

	assert.Equal(t, result.ExitCode, 0, "stderr: %s", result.Stderr)
}

func TestProjectUnfollow_InvalidSlug(t *testing.T) {
	_, env := setupProjectFake(t)

	result := binary.RunCLI(t, binary.RunOpts{
		Binary:  binaryPath,
		Args:    []string{"project", "unfollow", "--project", "notaslug"},
		Env:     env.Environ(),
		WorkDir: t.TempDir(),
	})

	assert.Equal(t, result.ExitCode, 2, "stderr: %s", result.Stderr)
	assert.Check(t, golden.String(result.Stderr, t.Name()+".stderr.txt"))
}

func TestProjectUnfollow_Forbidden(t *testing.T) {
	fake, env := setupProjectFake(t)
	fake.SetUnfollowProjectStatus(http.StatusForbidden)

	result := binary.RunCLI(t, binary.RunOpts{
		Binary:  binaryPath,
		Args:    []string{"project", "unfollow", "--project", "gh/myorg/alpha"},
		Env:     env.Environ(),
		WorkDir: t.TempDir(),
	})

	assert.Check(t, cmp.Equal(result.ExitCode, 4), "stderr: %s", result.Stderr)
	assert.Check(t, golden.String(result.Stderr, t.Name()+".stderr.txt"))
}

// --- env list (top-level alias) ---

func TestEnvList(t *testing.T) {
	_, env := setupProjectFake(t)

	result := binary.RunCLI(t, binary.RunOpts{
		Binary:  binaryPath,
		Args:    []string{"envvar", "list", "--project", "gh/myorg/alpha"},
		Env:     env.Environ(),
		WorkDir: t.TempDir(),
	})

	assert.Equal(t, result.ExitCode, 0, "stderr: %s", result.Stderr)
	assert.Check(t, golden.String(result.Stdout, t.Name()+".txt"))
}

func TestEnvList_Color(t *testing.T) {
	_, env := setupProjectFake(t)

	result := binary.RunCLI(t, binary.RunOpts{
		Binary:  binaryPath,
		Args:    []string{"envvar", "list", "--project", "gh/myorg/alpha"},
		Env:     env.Environ(),
		WorkDir: t.TempDir(),
		TTY:     true,
	})

	assert.Equal(t, result.ExitCode, 0)
	assert.Check(t, golden.String(result.Stdout, t.Name()+".txt"))
}

func TestEnvList_JSON(t *testing.T) {
	_, env := setupProjectFake(t)

	result := binary.RunCLI(t, binary.RunOpts{
		Binary:  binaryPath,
		Args:    []string{"envvar", "list", "--project", "gh/myorg/alpha", "--json"},
		Env:     env.Environ(),
		WorkDir: t.TempDir(),
	})

	assert.Equal(t, result.ExitCode, 0, "stderr: %s", result.Stderr)

	var out []map[string]any
	err := json.Unmarshal([]byte(result.Stdout), &out)
	assert.NilError(t, err)
	assert.Check(t, cmp.Len(out, 2))
	assert.Check(t, cmp.Equal(out[0]["name"], "DATABASE_URL"))

	assert.Check(t, golden.String(result.Stdout, t.Name()+".json"))
}

func TestEnvList_JSON_Color(t *testing.T) {
	_, env := setupProjectFake(t)

	result := binary.RunCLI(t, binary.RunOpts{
		Binary:  binaryPath,
		Args:    []string{"envvar", "list", "--project", "gh/myorg/alpha", "--json"},
		Env:     env.Environ(),
		WorkDir: t.TempDir(),
		TTY:     true,
	})

	assert.Equal(t, result.ExitCode, 0)
	assert.Check(t, golden.String(result.Stdout, t.Name()+".json"))
}

func TestEnvList_Empty(t *testing.T) {
	_, env := setupProjectFake(t)

	result := binary.RunCLI(t, binary.RunOpts{
		Binary:  binaryPath,
		Args:    []string{"envvar", "list", "--project", "gh/myorg/beta"},
		Env:     env.Environ(),
		WorkDir: t.TempDir(),
	})

	assert.Equal(t, result.ExitCode, 0, "stderr: %s", result.Stderr)
	assert.Check(t, golden.String(result.Stderr, t.Name()+".stderr.txt"))
}

// Also accessible via the deep path.
func TestProjectEnvList(t *testing.T) {
	_, env := setupProjectFake(t)

	result := binary.RunCLI(t, binary.RunOpts{
		Binary:  binaryPath,
		Args:    []string{"project", "envvar", "list", "--project", "gh/myorg/alpha"},
		Env:     env.Environ(),
		WorkDir: t.TempDir(),
	})

	assert.Equal(t, result.ExitCode, 0, "stderr: %s", result.Stderr)
	assert.Check(t, golden.String(result.Stdout, t.Name()+".txt"))
}

func TestProjectEnvList_Color(t *testing.T) {
	_, env := setupProjectFake(t)

	result := binary.RunCLI(t, binary.RunOpts{
		Binary:  binaryPath,
		Args:    []string{"project", "envvar", "list", "--project", "gh/myorg/alpha"},
		Env:     env.Environ(),
		WorkDir: t.TempDir(),
		TTY:     true,
	})

	assert.Equal(t, result.ExitCode, 0)
	assert.Check(t, golden.String(result.Stdout, t.Name()+".txt"))
}

// --- env set ---

func TestEnvSet(t *testing.T) {
	fake, env := setupProjectFake(t)

	result := binary.RunCLI(t, binary.RunOpts{
		Binary:  binaryPath,
		Args:    []string{"envvar", "set", "NEW_VAR", "newvalue", "--project", "gh/myorg/alpha"},
		Env:     env.Environ(),
		WorkDir: t.TempDir(),
	})

	assert.Equal(t, result.ExitCode, 0, "stderr: %s", result.Stderr)
	assert.Check(t, golden.String(result.Stdout, t.Name()+".txt"))

	t.Run("check request", func(t *testing.T) {
		assert.Check(t, cmp.DeepEqual(fake.LastRequest(), &httprecorder.Request{
			Method: http.MethodPost,
			URL:    url.URL{Path: "/api/v2/project/gh/myorg/alpha/envvar"},
			Header: http.Header{
				"Authorization": {"Bearer test-token"},
				"User-Agent":    {httpcl.UserAgent(runtime.GOOS, runtime.GOARCH, "dev", "")},
			},
			Body: new(`{"name":"NEW_VAR","value":"newvalue"}`),
		}, ignoreCommonHeaders))
	})
}

func TestEnvSet_Color(t *testing.T) {
	_, env := setupProjectFake(t)

	result := binary.RunCLI(t, binary.RunOpts{
		Binary:  binaryPath,
		Args:    []string{"envvar", "set", "NEW_VAR", "newvalue", "--project", "gh/myorg/alpha"},
		Env:     env.Environ(),
		WorkDir: t.TempDir(),
		TTY:     true,
	})

	assert.Equal(t, result.ExitCode, 0)
	assert.Check(t, golden.String(result.Stdout, t.Name()+".txt"))
}

func TestEnvSet_Overwrite(t *testing.T) {
	_, env := setupProjectFake(t)

	// Overwrite existing var.
	result := binary.RunCLI(t, binary.RunOpts{
		Binary:  binaryPath,
		Args:    []string{"envvar", "set", "DATABASE_URL", "postgres://new", "--project", "gh/myorg/alpha"},
		Env:     env.Environ(),
		WorkDir: t.TempDir(),
	})

	assert.Equal(t, result.ExitCode, 0, "stderr: %s", result.Stderr)
	assert.Check(t, golden.String(result.Stdout, t.Name()+".txt"))
}

func TestEnvSet_Overwrite_Color(t *testing.T) {
	_, env := setupProjectFake(t)

	result := binary.RunCLI(t, binary.RunOpts{
		Binary:  binaryPath,
		Args:    []string{"envvar", "set", "DATABASE_URL", "postgres://new", "--project", "gh/myorg/alpha"},
		Env:     env.Environ(),
		WorkDir: t.TempDir(),
		TTY:     true,
	})

	assert.Equal(t, result.ExitCode, 0)
	assert.Check(t, golden.String(result.Stdout, t.Name()+".txt"))
}

// --- env delete ---

func TestEnvDelete(t *testing.T) {
	fake, env := setupProjectFake(t)

	result := binary.RunCLI(t, binary.RunOpts{
		Binary:  binaryPath,
		Args:    []string{"envvar", "delete", "--force", "DATABASE_URL", "--project", "gh/myorg/alpha"},
		Env:     env.Environ(),
		WorkDir: t.TempDir(),
	})

	assert.Equal(t, result.ExitCode, 0, "stderr: %s", result.Stderr)
	assert.Check(t, golden.String(result.Stdout, t.Name()+".txt"))

	t.Run("check request", func(t *testing.T) {
		assert.Check(t, cmp.DeepEqual(fake.LastRequest(), &httprecorder.Request{
			Method: http.MethodDelete,
			URL:    url.URL{Path: "/api/v2/project/gh/myorg/alpha/envvar/DATABASE_URL"},
			Header: http.Header{
				"Authorization": {"Bearer test-token"},
				"User-Agent":    {httpcl.UserAgent(runtime.GOOS, runtime.GOARCH, "dev", "")},
			},
			Body: new(""),
		}, ignoreCommonHeaders))
	})
}

func TestEnvDelete_Color(t *testing.T) {
	_, env := setupProjectFake(t)

	result := binary.RunCLI(t, binary.RunOpts{
		Binary:  binaryPath,
		Args:    []string{"envvar", "delete", "--force", "DATABASE_URL", "--project", "gh/myorg/alpha"},
		Env:     env.Environ(),
		WorkDir: t.TempDir(),
		TTY:     true,
	})

	assert.Equal(t, result.ExitCode, 0)
	assert.Check(t, golden.String(result.Stdout, t.Name()+".txt"))
}

func TestEnvDelete_RequiresForce(t *testing.T) {
	// In non-interactive mode (no TTY), --force is required.
	_, env := setupProjectFake(t)

	result := binary.RunCLI(t, binary.RunOpts{
		Binary:  binaryPath,
		Args:    []string{"envvar", "delete", "DATABASE_URL", "--project", "gh/myorg/alpha"},
		Env:     env.Environ(),
		WorkDir: t.TempDir(),
	})

	assert.Equal(t, result.ExitCode, 6, "stderr: %s", result.Stderr) // ExitCancelled
	assert.Check(t, golden.String(result.Stderr, t.Name()+".stderr.txt"))
}

func TestEnvDelete_NotFound(t *testing.T) {
	_, env := setupProjectFake(t)

	result := binary.RunCLI(t, binary.RunOpts{
		Binary:  binaryPath,
		Args:    []string{"envvar", "delete", "--force", "DOES_NOT_EXIST", "--project", "gh/myorg/alpha"},
		Env:     env.Environ(),
		WorkDir: t.TempDir(),
	})

	assert.Equal(t, result.ExitCode, 5, "stderr: %s", result.Stderr)
	assert.Check(t, golden.String(result.Stderr, t.Name()+".stderr.txt"))
}

func TestEnvDelete_NoToken(t *testing.T) {
	env := testenv.New(t)

	result := binary.RunCLI(t, binary.RunOpts{
		Binary:  binaryPath,
		Args:    []string{"envvar", "delete", "--force", "FOO", "--project", "gh/myorg/alpha"},
		Env:     env.Environ(),
		WorkDir: t.TempDir(),
	})

	assert.Equal(t, result.ExitCode, 3, "stderr: %s", result.Stderr)
}

// --- project get ---

func TestProjectGet(t *testing.T) {
	_, env := setupProjectFake(t)

	result := binary.RunCLI(t, binary.RunOpts{
		Binary:  binaryPath,
		Args:    []string{"project", "get", "--project", "gh/myorg/alpha"},
		Env:     env.Environ(),
		WorkDir: t.TempDir(),
	})

	assert.Equal(t, result.ExitCode, 0, "stderr: %s", result.Stderr)
	assert.Check(t, golden.String(result.Stdout, t.Name()+".txt"))
}

func TestProjectGet_JSON(t *testing.T) {
	_, env := setupProjectFake(t)

	result := binary.RunCLI(t, binary.RunOpts{
		Binary:  binaryPath,
		Args:    []string{"project", "get", "--project", "gh/myorg/alpha", "--json"},
		Env:     env.Environ(),
		WorkDir: t.TempDir(),
	})

	assert.Equal(t, result.ExitCode, 0, "stderr: %s", result.Stderr)

	var out map[string]any
	err := json.Unmarshal([]byte(result.Stdout), &out)
	assert.NilError(t, err)
	assert.Check(t, cmp.Equal(out["id"], "a0000000-0000-4000-8000-0000000c0001"))
	assert.Check(t, cmp.Equal(out["organization_id"], "a0000000-0000-4000-8000-0000000c0002"))

	assert.Check(t, golden.String(result.Stdout, t.Name()+".json"))
}

func TestProjectGet_NotFound(t *testing.T) {
	_, env := setupProjectFake(t)

	result := binary.RunCLI(t, binary.RunOpts{
		Binary:  binaryPath,
		Args:    []string{"project", "get", "--project", "gh/myorg/nonexistent"},
		Env:     env.Environ(),
		WorkDir: t.TempDir(),
	})

	assert.Equal(t, result.ExitCode, 5, "stderr: %s", result.Stderr)
	assert.Check(t, golden.String(result.Stderr, t.Name()+".stderr.txt"))
}

// --- project trigger create ---

const (
	triggerProjectID     = "a0000000-0000-4000-8000-0000000c0001"
	triggerPipelineDefID = "pdef-uuid-5678"
	triggerRepoID        = "987654321"
	triggerID            = "trig-uuid-abcd"
	// Origin repository ids are opaque text rather than numeric.
	triggerOriginRepoID = "repo_01abc"
)

var triggerFixture = map[string]any{
	"id": triggerID,
	"attributes": map[string]any{
		"created_at":  "2026-01-01T00:00:00Z",
		"is_disabled": false,
		"event": map[string]any{
			"type": "vcs",
			"vcs": map[string]any{
				"provider":       "github_app",
				"repo_id":        triggerRepoID,
				"repo_full_name": "myorg/myrepo",
			},
			"filter": map[string]any{"preset": "all-pushes"},
		},
	},
	"references": map[string]any{
		"project":  map[string]any{"id": triggerProjectID},
		"pipeline": map[string]any{"id": triggerPipelineDefID},
	},
}

func setupTriggerFake(t *testing.T) (*fakes.CircleCI, *testenv.TestEnv) {
	t.Helper()
	fake, env := setupProjectFake(t)
	fake.SetCreateTriggerResponse(triggerProjectID, triggerPipelineDefID, triggerFixture)
	fake.AddTrigger(triggerProjectID, triggerPipelineDefID, triggerFixture)
	return fake, env
}

// --- project trigger list ---

func TestProjectTriggerList(t *testing.T) {
	_, env := setupTriggerFake(t)

	result := binary.RunCLI(t, binary.RunOpts{
		Binary: binaryPath,
		Args: []string{
			"project", "trigger", "list",
			"--project", "gh/myorg/alpha",
			"--pipeline-definition-id", triggerPipelineDefID,
		},
		Env:     env.Environ(),
		WorkDir: t.TempDir(),
	})

	assert.Equal(t, result.ExitCode, 0, "stderr: %s", result.Stderr)
	assert.Check(t, strings.Contains(result.Stdout, triggerID))
}

func TestProjectTriggerList_JSON(t *testing.T) {
	_, env := setupTriggerFake(t)

	result := binary.RunCLI(t, binary.RunOpts{
		Binary: binaryPath,
		Args: []string{
			"project", "trigger", "list",
			"--project", "gh/myorg/alpha",
			"--pipeline-definition-id", triggerPipelineDefID,
			"--json",
		},
		Env:     env.Environ(),
		WorkDir: t.TempDir(),
	})

	assert.Equal(t, result.ExitCode, 0, "stderr: %s", result.Stderr)

	var out []map[string]any
	err := json.Unmarshal([]byte(result.Stdout), &out)
	assert.NilError(t, err)
	assert.Check(t, cmp.Len(out, 1))
	assert.Check(t, cmp.Equal(out[0]["id"], triggerID))
	assert.Check(t, cmp.Equal(out[0]["event_preset"], "all-pushes"))
}

func TestProjectTriggerList_Empty(t *testing.T) {
	fake, env := setupProjectFake(t)
	// Register project but no triggers
	fake.AddProjectInfo("gh/myorg/beta", fakes.ProjectInfo{
		ID:   "proj-uuid-beta",
		Slug: "gh/myorg/beta",
		Name: "beta",
	})

	result := binary.RunCLI(t, binary.RunOpts{
		Binary: binaryPath,
		Args: []string{
			"project", "trigger", "list",
			"--project-id", "proj-uuid-beta",
			"--pipeline-definition-id", triggerPipelineDefID,
		},
		Env:     env.Environ(),
		WorkDir: t.TempDir(),
	})

	assert.Equal(t, result.ExitCode, 0, "stderr: %s", result.Stderr)
	assert.Check(t, strings.Contains(result.Stderr, "No triggers found."))
}

func TestProjectTriggerList_MissingPipelineDefinitionID(t *testing.T) {
	_, env := setupTriggerFake(t)

	result := binary.RunCLI(t, binary.RunOpts{
		Binary:  binaryPath,
		Args:    []string{"project", "trigger", "list", "--project", "gh/myorg/alpha"},
		Env:     env.Environ(),
		WorkDir: t.TempDir(),
	})

	assert.Equal(t, result.ExitCode, 2, "stderr: %s", result.Stderr)
	assert.Check(t, strings.Contains(result.Stderr, "--pipeline-definition-id"))
}

// --- project trigger create ---

func TestProjectTriggerCreate(t *testing.T) {
	fake, env := setupTriggerFake(t)

	result := binary.RunCLI(t, binary.RunOpts{
		Binary: binaryPath,
		Args: []string{
			"project", "trigger", "create",
			"--project", "gh/myorg/alpha",
			"--pipeline-definition-id", triggerPipelineDefID,
			"--repo-id", triggerRepoID,
		},
		Env:     env.Environ(),
		WorkDir: t.TempDir(),
	})

	assert.Equal(t, result.ExitCode, 0, "stderr: %s", result.Stderr)
	assert.Check(t, strings.Contains(result.Stdout, triggerID))

	t.Run("check request", func(t *testing.T) {
		assert.Check(t, cmp.DeepEqual(fake.LastRequest(), &httprecorder.Request{
			Method: http.MethodPost,
			URL:    url.URL{Path: "/api/v3/triggers", RawQuery: "filter%5Bproject_id%5D=" + triggerProjectID},
			Header: http.Header{
				"Authorization": {"Bearer test-token"},
				"User-Agent":    {httpcl.UserAgent(runtime.GOOS, runtime.GOARCH, "dev", "")},
			},
			Body: new(`{"data":{"attributes":{"is_disabled":false,"event":{"type":"vcs","vcs":{"provider":"github_app","repo_id":"987654321"}}},"references":{"pipeline":{"id":"` + triggerPipelineDefID + `"}}}}`),
		}, ignoreCommonHeaders))
	})
}

func TestProjectTriggerCreate_JSON(t *testing.T) {
	_, env := setupTriggerFake(t)

	result := binary.RunCLI(t, binary.RunOpts{
		Binary: binaryPath,
		Args: []string{
			"project", "trigger", "create",
			"--project", "gh/myorg/alpha",
			"--pipeline-definition-id", triggerPipelineDefID,
			"--repo-id", triggerRepoID,
			"--json",
		},
		Env:     env.Environ(),
		WorkDir: t.TempDir(),
	})

	assert.Equal(t, result.ExitCode, 0, "stderr: %s", result.Stderr)

	var out map[string]any
	err := json.Unmarshal([]byte(result.Stdout), &out)
	assert.NilError(t, err)
	assert.Check(t, cmp.Equal(out["id"], triggerID))
}

func TestProjectTriggerCreate_MissingPipelineDefinitionID(t *testing.T) {
	_, env := setupTriggerFake(t)

	result := binary.RunCLI(t, binary.RunOpts{
		Binary: binaryPath,
		Args: []string{
			"project", "trigger", "create",
			"--project", "gh/myorg/alpha",
			"--repo-id", triggerRepoID,
		},
		Env:     env.Environ(),
		WorkDir: t.TempDir(),
	})

	assert.Equal(t, result.ExitCode, 2, "stderr: %s", result.Stderr)
	assert.Check(t, strings.Contains(result.Stderr, "--pipeline-definition-id"))
}

func TestProjectTriggerCreate_MissingRepoID(t *testing.T) {
	_, env := setupTriggerFake(t)

	result := binary.RunCLI(t, binary.RunOpts{
		Binary: binaryPath,
		Args: []string{
			"project", "trigger", "create",
			"--project", "gh/myorg/alpha",
			"--pipeline-definition-id", triggerPipelineDefID,
		},
		Env:     env.Environ(),
		WorkDir: t.TempDir(),
	})

	assert.Equal(t, result.ExitCode, 2, "stderr: %s", result.Stderr)
	assert.Check(t, strings.Contains(result.Stderr, "--repo-id"))
}

// Origin resolves a repository by owner and name, so the trigger carries the full
// name alongside the opaque repo id.
func TestProjectTriggerCreate_Origin(t *testing.T) {
	fake, env := setupTriggerFake(t)

	result := binary.RunCLI(t, binary.RunOpts{
		Binary: binaryPath,
		Args: []string{
			"project", "trigger", "create",
			"--project", "gh/myorg/alpha",
			"--pipeline-definition-id", triggerPipelineDefID,
			"--provider", "origin",
			"--repo-id", triggerOriginRepoID,
			"--repo-full-name", "myorg/myrepo",
		},
		Env:     env.Environ(),
		WorkDir: t.TempDir(),
	})

	assert.Equal(t, result.ExitCode, 0, "stderr: %s", result.Stderr)
	assert.Check(t, strings.Contains(result.Stdout, triggerID))

	t.Run("check request", func(t *testing.T) {
		assert.Check(t, cmp.DeepEqual(fake.LastRequest(), &httprecorder.Request{
			Method: http.MethodPost,
			URL:    url.URL{Path: "/api/v3/triggers", RawQuery: "filter%5Bproject_id%5D=" + triggerProjectID},
			Header: http.Header{
				"Authorization": {"Bearer test-token"},
				"User-Agent":    {httpcl.UserAgent(runtime.GOOS, runtime.GOARCH, "dev", "")},
			},
			Body: new(`{"data":{"attributes":{"is_disabled":false,"event":{"type":"vcs","vcs":{"provider":"origin","repo_id":"` + triggerOriginRepoID + `","repo_full_name":"myorg/myrepo"}}},"references":{"pipeline":{"id":"` + triggerPipelineDefID + `"}}}}`),
		}, ignoreCommonHeaders))
	})
}

func TestProjectTriggerCreate_OriginMissingRepoFullName(t *testing.T) {
	_, env := setupTriggerFake(t)

	result := binary.RunCLI(t, binary.RunOpts{
		Binary: binaryPath,
		Args: []string{
			"project", "trigger", "create",
			"--project", "gh/myorg/alpha",
			"--pipeline-definition-id", triggerPipelineDefID,
			"--provider", "origin",
			"--repo-id", triggerOriginRepoID,
		},
		Env:     env.Environ(),
		WorkDir: t.TempDir(),
	})

	assert.Equal(t, result.ExitCode, 2, "stderr: %s", result.Stderr)
	assert.Check(t, strings.Contains(result.Stderr, "--repo-full-name"))
}

// Forgejo resolves a repository from its owner/name alone, so the trigger
// carries no repo id.
func TestProjectTriggerCreate_ForgejoByFullName(t *testing.T) {
	fake, env := setupTriggerFake(t)

	result := binary.RunCLI(t, binary.RunOpts{
		Binary: binaryPath,
		Args: []string{
			"project", "trigger", "create",
			"--project", "gh/myorg/alpha",
			"--pipeline-definition-id", triggerPipelineDefID,
			"--provider", "forgejo",
			"--repo-full-name", "myorg/myrepo",
		},
		Env:     env.Environ(),
		WorkDir: t.TempDir(),
	})

	assert.Equal(t, result.ExitCode, 0, "stderr: %s", result.Stderr)
	assert.Check(t, cmp.Contains(result.Stdout, triggerID))

	t.Run("check request", func(t *testing.T) {
		assert.Check(t, cmp.DeepEqual(fake.LastRequest(), &httprecorder.Request{
			Method: http.MethodPost,
			URL:    url.URL{Path: "/api/v3/triggers", RawQuery: "filter%5Bproject_id%5D=" + triggerProjectID},
			Header: http.Header{
				"Authorization": {"Bearer test-token"},
				"User-Agent":    {httpcl.UserAgent(runtime.GOOS, runtime.GOARCH, "dev", "")},
			},
			Body: new(`{"data":{"attributes":{"is_disabled":false,"event":{"type":"vcs","vcs":{"provider":"forgejo","repo_full_name":"myorg/myrepo"}}},"references":{"pipeline":{"id":"` + triggerPipelineDefID + `"}}}}`),
		}, ignoreCommonHeaders))
	})
}

func TestProjectTriggerCreate_Schedule(t *testing.T) {
	fake, env := setupTriggerFake(t)

	result := binary.RunCLI(t, binary.RunOpts{
		Binary: binaryPath,
		Args: []string{
			"project", "trigger", "create",
			"--project", "gh/myorg/alpha",
			"--pipeline-definition-id", triggerPipelineDefID,
			"--provider", "schedule",
			"--event-name", "weekly",
			"--cron", "0 8 * * 1",
			"--config-ref", "main",
			"--checkout-ref", "main",
			"--param", "deploy=true",
			"--param", "retries=3",
		},
		Env:     env.Environ(),
		WorkDir: t.TempDir(),
	})

	assert.Check(t, cmp.Equal(result.ExitCode, 0), "stderr: %s", result.Stderr)
	assert.Check(t, cmp.Contains(result.Stdout, triggerID))

	t.Run("check request", func(t *testing.T) {
		assert.Check(t, cmp.DeepEqual(fake.LastRequest(), &httprecorder.Request{
			Method: http.MethodPost,
			URL:    url.URL{Path: "/api/v3/triggers", RawQuery: "filter%5Bproject_id%5D=" + triggerProjectID},
			Header: http.Header{
				"Authorization": {"Bearer test-token"},
				"User-Agent":    {httpcl.UserAgent(runtime.GOOS, runtime.GOARCH, "dev", "")},
			},
			Body: new(`{"data":{"attributes":{"is_disabled":false,"event":{"type":"schedule","schedule":{"name":"weekly","cron_expression":"0 8 * * 1","attribution_actor":"current"}},"config":{"ref":"main"},"checkout":{"ref":"main"},"parameters":{"deploy":true,"retries":3}},"references":{"pipeline":{"id":"` + triggerPipelineDefID + `"}}}}`),
		}, ignoreCommonHeaders))
	})
}

func TestProjectTriggerCreate_ScheduleInvalidArgs(t *testing.T) {
	_, env := setupTriggerFake(t)
	schedule := []string{"project", "trigger", "create", "--project", "gh/myorg/alpha",
		"--pipeline-definition-id", triggerPipelineDefID, "--provider", "schedule"}

	tests := []struct {
		name string
		args []string
		want string
	}{
		{"missing cron", []string{"--event-name", "w", "--config-ref", "main", "--checkout-ref", "main"}, "--cron is required"},
		{"missing event name", []string{"--cron", "0 8 * * 1", "--config-ref", "main", "--checkout-ref", "main"}, "--event-name is required"},
		{"missing checkout ref", []string{"--event-name", "w", "--cron", "0 8 * * 1", "--config-ref", "main"}, "--checkout-ref is required"},
		{"bad cron", []string{"--event-name", "w", "--cron", "0 8 *", "--config-ref", "main", "--checkout-ref", "main"}, "exactly 5 fields"},
		{"cron month name", []string{"--event-name", "w", "--cron", "0 8 1 JAN *", "--config-ref", "main", "--checkout-ref", "main"}, "may use only numbers"},
		{"bad actor", []string{"--event-name", "w", "--cron", "0 8 * * 1", "--config-ref", "main", "--checkout-ref", "main", "--attribution-actor", "bob"}, "must be current or system"},
		{"bad param", []string{"--event-name", "w", "--cron", "0 8 * * 1", "--config-ref", "main", "--checkout-ref", "main", "--param", "oops"}, "expected key=value"},
		{"preset", []string{"--event-name", "w", "--cron", "0 8 * * 1", "--config-ref", "main", "--checkout-ref", "main", "--event-preset", "all-pushes"}, "does not apply"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			result := binary.RunCLI(t, binary.RunOpts{
				Binary:  binaryPath,
				Args:    append(append([]string{}, schedule...), tt.args...),
				Env:     env.Environ(),
				WorkDir: t.TempDir(),
			})
			assert.Check(t, cmp.Equal(result.ExitCode, 2), "stderr: %s", result.Stderr)
			assert.Check(t, cmp.Contains(result.Stderr, tt.want))
		})
	}
}

func TestProjectTriggerCreate_ScheduleFlagsNeedScheduleProvider(t *testing.T) {
	_, env := setupTriggerFake(t)

	result := binary.RunCLI(t, binary.RunOpts{
		Binary: binaryPath,
		Args: []string{
			"project", "trigger", "create", "--project", "gh/myorg/alpha",
			"--pipeline-definition-id", triggerPipelineDefID, "--repo-id", "123", "--cron", "0 8 * * 1",
		},
		Env:     env.Environ(),
		WorkDir: t.TempDir(),
	})

	assert.Check(t, cmp.Equal(result.ExitCode, 2), "stderr: %s", result.Stderr)
	assert.Check(t, cmp.Contains(result.Stderr, "--cron only applies to --provider schedule"))
}

// A Forgejo repository named by id alone needs no full name.
func TestProjectTriggerCreate_ForgejoByID(t *testing.T) {
	fake, env := setupTriggerFake(t)

	result := binary.RunCLI(t, binary.RunOpts{
		Binary: binaryPath,
		Args: []string{
			"project", "trigger", "create",
			"--project", "gh/myorg/alpha",
			"--pipeline-definition-id", triggerPipelineDefID,
			"--provider", "forgejo",
			"--repo-id", "42",
		},
		Env:     env.Environ(),
		WorkDir: t.TempDir(),
	})

	assert.Equal(t, result.ExitCode, 0, "stderr: %s", result.Stderr)

	t.Run("check request", func(t *testing.T) {
		assert.Check(t, cmp.DeepEqual(fake.LastRequest(), &httprecorder.Request{
			Method: http.MethodPost,
			URL:    url.URL{Path: "/api/v3/triggers", RawQuery: "filter%5Bproject_id%5D=" + triggerProjectID},
			Header: http.Header{
				"Authorization": {"Bearer test-token"},
				"User-Agent":    {httpcl.UserAgent(runtime.GOOS, runtime.GOARCH, "dev", "")},
			},
			Body: new(`{"data":{"attributes":{"is_disabled":false,"event":{"type":"vcs","vcs":{"provider":"forgejo","repo_id":"42"}}},"references":{"pipeline":{"id":"` + triggerPipelineDefID + `"}}}}`),
		}, ignoreCommonHeaders))
	})
}

// Both are forwarded when both are given; the API checks they name the same
// repository.
func TestProjectTriggerCreate_ForgejoByIDAndFullName(t *testing.T) {
	fake, env := setupTriggerFake(t)

	result := binary.RunCLI(t, binary.RunOpts{
		Binary: binaryPath,
		Args: []string{
			"project", "trigger", "create",
			"--project", "gh/myorg/alpha",
			"--pipeline-definition-id", triggerPipelineDefID,
			"--provider", "forgejo",
			"--repo-id", "42",
			"--repo-full-name", "myorg/myrepo",
		},
		Env:     env.Environ(),
		WorkDir: t.TempDir(),
	})

	assert.Equal(t, result.ExitCode, 0, "stderr: %s", result.Stderr)

	t.Run("check request", func(t *testing.T) {
		assert.Check(t, cmp.DeepEqual(fake.LastRequest(), &httprecorder.Request{
			Method: http.MethodPost,
			URL:    url.URL{Path: "/api/v3/triggers", RawQuery: "filter%5Bproject_id%5D=" + triggerProjectID},
			Header: http.Header{
				"Authorization": {"Bearer test-token"},
				"User-Agent":    {httpcl.UserAgent(runtime.GOOS, runtime.GOARCH, "dev", "")},
			},
			Body: new(`{"data":{"attributes":{"is_disabled":false,"event":{"type":"vcs","vcs":{"provider":"forgejo","repo_id":"42","repo_full_name":"myorg/myrepo"}}},"references":{"pipeline":{"id":"` + triggerPipelineDefID + `"}}}}`),
		}, ignoreCommonHeaders))
	})
}

// Interactively, Forgejo asks for the owner/name, which is what a user knows,
// rather than a numeric id.
func TestProjectTriggerCreate_Forgejo_InteractivePromptsFullName(t *testing.T) {
	fake, env := setupTriggerFake(t)

	console := binary.RunCLIInteractive(t, binary.RunOpts{
		Binary: binaryPath,
		Args: []string{
			"project", "trigger", "create",
			"--project", "gh/myorg/alpha",
			"--pipeline-definition-id", triggerPipelineDefID,
			"--provider", "forgejo",
		},
		Env:     env.Environ(),
		WorkDir: t.TempDir(),
	})

	assert.Assert(t, t.Run("prompts for owner/name", func(t *testing.T) {
		_, err := console.ExpectString("Repository owner/name")
		assert.NilError(t, err)
		_, err = console.Send("myorg/myrepo\r")
		assert.NilError(t, err)
	}))

	assert.Assert(t, t.Run("creates the trigger", func(t *testing.T) {
		_, err := console.ExpectString(triggerID)
		assert.NilError(t, err)
	}))

	t.Run("check request", func(t *testing.T) {
		assert.Check(t, cmp.DeepEqual(fake.LastRequest(), &httprecorder.Request{
			Method: http.MethodPost,
			URL:    url.URL{Path: "/api/v3/triggers", RawQuery: "filter%5Bproject_id%5D=" + triggerProjectID},
			Header: http.Header{
				"Authorization": {"Bearer test-token"},
				"User-Agent":    {httpcl.UserAgent(runtime.GOOS, runtime.GOARCH, "dev", "")},
			},
			Body: new(`{"data":{"attributes":{"is_disabled":false,"event":{"type":"vcs","vcs":{"provider":"forgejo","repo_full_name":"myorg/myrepo"}}},"references":{"pipeline":{"id":"` + triggerPipelineDefID + `"}}}}`),
		}, ignoreCommonHeaders))
	})
}

func TestProjectTriggerCreate_ForgejoMissingRepo(t *testing.T) {
	_, env := setupTriggerFake(t)

	result := binary.RunCLI(t, binary.RunOpts{
		Binary: binaryPath,
		Args: []string{
			"project", "trigger", "create",
			"--project", "gh/myorg/alpha",
			"--pipeline-definition-id", triggerPipelineDefID,
			"--provider", "forgejo",
		},
		Env:     env.Environ(),
		WorkDir: t.TempDir(),
	})

	assert.Check(t, cmp.Equal(result.ExitCode, 2))
	assert.Check(t, golden.String(result.Stderr, t.Name()+".stderr.txt"))
}

// --- project trigger update ---

func TestProjectTriggerUpdate(t *testing.T) {
	fake, env := setupTriggerFake(t)

	result := binary.RunCLI(t, binary.RunOpts{
		Binary:  binaryPath,
		Args:    []string{"project", "trigger", "update", triggerID, "--disable", "--event-preset", "only-tags"},
		Env:     env.Environ(),
		WorkDir: t.TempDir(),
	})

	assert.Check(t, cmp.Equal(result.ExitCode, 0), "stderr: %s", result.Stderr)
	assert.Check(t, golden.String(result.Stdout, t.Name()+".txt"))
	assert.Check(t, golden.String(result.Stderr, t.Name()+".stderr.txt"))

	t.Run("check request", func(t *testing.T) {
		assert.Check(t, cmp.DeepEqual(fake.LastRequest(), &httprecorder.Request{
			Method: http.MethodPost,
			URL:    url.URL{Path: "/api/v3/triggers/" + triggerID + "/update"},
			Header: http.Header{
				"Authorization": {"Bearer test-token"},
				"User-Agent":    {httpcl.UserAgent(runtime.GOOS, runtime.GOARCH, "dev", "")},
			},
			Body: new(`{"is_disabled":true,"event":{"filter":{"preset":"only-tags"}}}`),
		}, ignoreCommonHeaders))
	})
}

func TestProjectTriggerUpdate_Schedule(t *testing.T) {
	fake, env := setupTriggerFake(t)

	result := binary.RunCLI(t, binary.RunOpts{
		Binary:  binaryPath,
		Args:    []string{"project", "trigger", "update", triggerID, "--cron", "0 17 * * 5", "--param", "deploy=false"},
		Env:     env.Environ(),
		WorkDir: t.TempDir(),
	})

	assert.Check(t, cmp.Equal(result.ExitCode, 0), "stderr: %s", result.Stderr)

	t.Run("check request", func(t *testing.T) {
		assert.Check(t, cmp.DeepEqual(fake.LastRequest(), &httprecorder.Request{
			Method: http.MethodPost,
			URL:    url.URL{Path: "/api/v3/triggers/" + triggerID + "/update"},
			Header: http.Header{
				"Authorization": {"Bearer test-token"},
				"User-Agent":    {httpcl.UserAgent(runtime.GOOS, runtime.GOARCH, "dev", "")},
			},
			Body: new(`{"event":{"schedule":{"cron_expression":"0 17 * * 5"}},"parameters":{"deploy":false}}`),
		}, ignoreCommonHeaders))
	})
}

func TestProjectTriggerUpdate_ScheduleNameAndActor(t *testing.T) {
	fake, env := setupTriggerFake(t)

	result := binary.RunCLI(t, binary.RunOpts{
		Binary:  binaryPath,
		Args:    []string{"project", "trigger", "update", triggerID, "--event-name", "nightly", "--attribution-actor", "system"},
		Env:     env.Environ(),
		WorkDir: t.TempDir(),
	})

	assert.Check(t, cmp.Equal(result.ExitCode, 0), "stderr: %s", result.Stderr)

	t.Run("check request", func(t *testing.T) {
		assert.Check(t, cmp.DeepEqual(fake.LastRequest(), &httprecorder.Request{
			Method: http.MethodPost,
			URL:    url.URL{Path: "/api/v3/triggers/" + triggerID + "/update"},
			Header: http.Header{
				"Authorization": {"Bearer test-token"},
				"User-Agent":    {httpcl.UserAgent(runtime.GOOS, runtime.GOARCH, "dev", "")},
			},
			Body: new(`{"event":{"schedule":{"name":"nightly","attribution_actor":"system"}}}`),
		}, ignoreCommonHeaders))
	})
}

func TestProjectTriggerUpdate_InvalidSchedule(t *testing.T) {
	_, env := setupTriggerFake(t)

	tests := []struct {
		name string
		args []string
		want string
	}{
		{"cron field count", []string{"--cron", "daily"}, "exactly 5 fields"},
		{"cron day name", []string{"--cron", "0 8 * * MON"}, "may use only numbers"},
		{"empty event name", []string{"--event-name", ""}, "--event-name cannot be empty"},
		{"bad actor", []string{"--attribution-actor", "bob"}, "must be current or system"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			result := binary.RunCLI(t, binary.RunOpts{
				Binary:  binaryPath,
				Args:    append([]string{"project", "trigger", "update", triggerID}, tt.args...),
				Env:     env.Environ(),
				WorkDir: t.TempDir(),
			})
			assert.Check(t, cmp.Equal(result.ExitCode, 2), "stderr: %s", result.Stderr)
			assert.Check(t, cmp.Contains(result.Stderr, tt.want))
		})
	}
}

func TestProjectTriggerUpdate_Enable(t *testing.T) {
	fake, env := setupTriggerFake(t)

	result := binary.RunCLI(t, binary.RunOpts{
		Binary:  binaryPath,
		Args:    []string{"project", "trigger", "update", triggerID, "--enable"},
		Env:     env.Environ(),
		WorkDir: t.TempDir(),
	})

	assert.Check(t, cmp.Equal(result.ExitCode, 0), "stderr: %s", result.Stderr)
	req := fake.LastRequest()
	assert.Assert(t, req != nil)
	assert.Check(t, cmp.Equal(*req.Body, `{"is_disabled":false}`))
}

// A project's OAuth trigger has no stored row, so the lookup has to be scoped to
// the project for the API to resolve it.
func TestProjectTriggerUpdate_ScopedToProject(t *testing.T) {
	fake, env := setupTriggerFake(t)

	result := binary.RunCLI(t, binary.RunOpts{
		Binary:  binaryPath,
		Args:    []string{"project", "trigger", "update", triggerID, "--project", "gh/myorg/alpha", "--disable"},
		Env:     env.Environ(),
		WorkDir: t.TempDir(),
	})

	assert.Check(t, cmp.Equal(result.ExitCode, 0), "stderr: %s", result.Stderr)
	req := fake.LastRequest()
	assert.Assert(t, req != nil)
	assert.Check(t, cmp.Equal(req.URL.Path, "/api/v3/triggers/"+triggerID+"/update"))
	assert.Check(t, cmp.Equal(req.URL.RawQuery, "filter%5Bproject_id%5D="+triggerProjectID))
}

func TestProjectTriggerUpdate_JSON(t *testing.T) {
	_, env := setupTriggerFake(t)

	result := binary.RunCLI(t, binary.RunOpts{
		Binary:  binaryPath,
		Args:    []string{"project", "trigger", "update", triggerID, "--disable", "--json"},
		Env:     env.Environ(),
		WorkDir: t.TempDir(),
	})

	assert.Check(t, cmp.Equal(result.ExitCode, 0), "stderr: %s", result.Stderr)

	var out map[string]any
	assert.NilError(t, json.Unmarshal([]byte(result.Stdout), &out))
	assert.Check(t, cmp.DeepEqual(out, map[string]any{
		"id":           triggerID,
		"created_at":   "2026-01-01T00:00:00Z",
		"event_preset": "all-pushes",
		"disabled":     false,
	}))
}

func TestProjectTriggerUpdate_NothingToUpdate(t *testing.T) {
	_, env := setupTriggerFake(t)

	result := binary.RunCLI(t, binary.RunOpts{
		Binary:  binaryPath,
		Args:    []string{"project", "trigger", "update", triggerID},
		Env:     env.Environ(),
		WorkDir: t.TempDir(),
	})

	assert.Check(t, cmp.Equal(result.ExitCode, 2))
	assert.Check(t, golden.String(result.Stderr, t.Name()+".stderr.txt"))
}

func TestProjectTriggerUpdate_InvalidEventPreset(t *testing.T) {
	_, env := setupTriggerFake(t)

	result := binary.RunCLI(t, binary.RunOpts{
		Binary:  binaryPath,
		Args:    []string{"project", "trigger", "update", triggerID, "--event-preset", "bogus"},
		Env:     env.Environ(),
		WorkDir: t.TempDir(),
	})

	assert.Check(t, cmp.Equal(result.ExitCode, 2))
	assert.Check(t, cmp.Contains(result.Stderr, `"bogus" is not a valid event preset`))
}

func TestProjectTriggerUpdate_EnableAndDisable(t *testing.T) {
	_, env := setupTriggerFake(t)

	result := binary.RunCLI(t, binary.RunOpts{
		Binary:  binaryPath,
		Args:    []string{"project", "trigger", "update", triggerID, "--enable", "--disable"},
		Env:     env.Environ(),
		WorkDir: t.TempDir(),
	})

	assert.Check(t, cmp.Equal(result.ExitCode, 2))
	assert.Check(t, cmp.Contains(result.Stderr, "none of the others can be"))
}

func TestProjectTriggerUpdate_MissingID(t *testing.T) {
	_, env := setupTriggerFake(t)

	result := binary.RunCLI(t, binary.RunOpts{
		Binary:  binaryPath,
		Args:    []string{"project", "trigger", "update", "--disable"},
		Env:     env.Environ(),
		WorkDir: t.TempDir(),
	})

	assert.Check(t, cmp.Equal(result.ExitCode, 2))
	assert.Check(t, cmp.Contains(result.Stderr, "<trigger-id>"))
}

func TestProjectTriggerUpdate_NotFound(t *testing.T) {
	_, env := setupTriggerFake(t)

	result := binary.RunCLI(t, binary.RunOpts{
		Binary:  binaryPath,
		Args:    []string{"project", "trigger", "update", "no-such-trigger", "--disable"},
		Env:     env.Environ(),
		WorkDir: t.TempDir(),
	})

	assert.Check(t, cmp.Equal(result.ExitCode, 5)) // ExitNotFound
	assert.Check(t, golden.String(result.Stderr, t.Name()+".stderr.txt"))
}

// --- project trigger --rules ---

const (
	triggerRules     = `[{"event_type":"pull_request","event_ref":"pr_head_ref","rule":"event.action == \"labeled\""}]`
	triggerRegexRule = `[{"event_type":"push","event_ref":"push_ref","rule":"event.ref =~ \"^refs/heads/release-\\d+$\""}]`
	triggerEmptyRule = `[{"event_type":"push","event_ref":"push_ref","rule":""}]`
)

func setupRulesTriggerFake(t *testing.T) (*fakes.CircleCI, *testenv.TestEnv) {
	t.Helper()
	var rules []any
	err := json.Unmarshal([]byte(triggerRules), &rules)
	assert.NilError(t, err)
	fixture := map[string]any{
		"id": triggerID,
		"attributes": map[string]any{
			"created_at":  "2026-01-01T00:00:00Z",
			"is_disabled": false,
			"event": map[string]any{
				"type":   "vcs",
				"vcs":    map[string]any{"provider": "github_app", "repo_id": triggerRepoID},
				"filter": map[string]any{"rules": rules},
			},
		},
		"references": map[string]any{
			"project":  map[string]any{"id": triggerProjectID},
			"pipeline": map[string]any{"id": triggerPipelineDefID},
		},
	}
	fake, env := setupProjectFake(t)
	fake.SetCreateTriggerResponse(triggerProjectID, triggerPipelineDefID, fixture)
	fake.AddTrigger(triggerProjectID, triggerPipelineDefID, fixture)
	return fake, env
}

// emptyFakeEnv points the CLI at a fake holding no data, so a request made
// before a validation error fails the test with a not-found exit instead.
func emptyFakeEnv(t *testing.T) *testenv.TestEnv {
	t.Helper()
	env := testenv.New(t)
	env.Token = testToken
	env.CircleCIURL = fakes.NewCircleCI(t).URL()
	return env
}

func createTriggerBodyWithRules(rules string) string {
	return `{"data":{"attributes":{"is_disabled":false,"event":{"type":"vcs","vcs":{"provider":"github_app","repo_id":"` + triggerRepoID + `"},"filter":{"rules":` + rules + `}}},"references":{"pipeline":{"id":"` + triggerPipelineDefID + `"}}}}`
}

var wantRulesJSON = []any{map[string]any{
	"event_type": "pull_request",
	"event_ref":  "pr_head_ref",
	"rule":       `event.action == "labeled"`,
}}

func TestProjectTriggerCreate_Rules(t *testing.T) {
	fake, env := setupRulesTriggerFake(t)

	result := binary.RunCLI(t, binary.RunOpts{
		Binary: binaryPath,
		Args: []string{
			"project", "trigger", "create",
			"--project", "gh/myorg/alpha",
			"--pipeline-definition-id", triggerPipelineDefID,
			"--repo-id", triggerRepoID,
			"--rules", triggerRules,
			"--json",
		},
		Env:     env.Environ(),
		WorkDir: t.TempDir(),
	})

	assert.Assert(t, cmp.Equal(result.ExitCode, 0), "stderr: %s", result.Stderr)

	t.Run("sends the rules and no preset", func(t *testing.T) {
		req := fake.LastRequest()
		assert.Assert(t, req != nil)
		assert.Check(t, cmp.Equal(*req.Body, createTriggerBodyWithRules(triggerRules)))
	})

	t.Run("outputs the rules", func(t *testing.T) {
		var out map[string]any
		err := json.Unmarshal([]byte(result.Stdout), &out)
		assert.NilError(t, err)
		assert.Check(t, cmp.DeepEqual(out["rules"], wantRulesJSON))
	})
}

func TestProjectTriggerCreate_RulesFromFile(t *testing.T) {
	fake, env := setupRulesTriggerFake(t)
	path := filepath.Join(t.TempDir(), "rules.json")
	err := os.WriteFile(path, []byte(triggerRegexRule), 0o600)
	assert.NilError(t, err)

	result := binary.RunCLI(t, binary.RunOpts{
		Binary: binaryPath,
		Args: []string{
			"project", "trigger", "create",
			"--project", "gh/myorg/alpha",
			"--pipeline-definition-id", triggerPipelineDefID,
			"--repo-id", triggerRepoID,
			"--rules", "@" + path,
		},
		Env:     env.Environ(),
		WorkDir: t.TempDir(),
	})

	assert.Assert(t, cmp.Equal(result.ExitCode, 0), "stderr: %s", result.Stderr)
	req := fake.LastRequest()
	assert.Assert(t, req != nil)
	assert.Check(t, cmp.Equal(*req.Body, createTriggerBodyWithRules(triggerRegexRule)))
}

func TestProjectTriggerCreate_RulesFromStdin(t *testing.T) {
	fake, env := setupRulesTriggerFake(t)

	result := binary.RunCLI(t, binary.RunOpts{
		Binary: binaryPath,
		Args: []string{
			"project", "trigger", "create",
			"--project", "gh/myorg/alpha",
			"--pipeline-definition-id", triggerPipelineDefID,
			"--repo-id", triggerRepoID,
			"--rules", "@-",
		},
		Env:     env.Environ(),
		WorkDir: t.TempDir(),
		Stdin:   strings.NewReader("\n  " + triggerEmptyRule + "\n"),
	})

	assert.Assert(t, cmp.Equal(result.ExitCode, 0), "stderr: %s", result.Stderr)
	req := fake.LastRequest()
	assert.Assert(t, req != nil)
	assert.Check(t, cmp.Equal(*req.Body, createTriggerBodyWithRules(triggerEmptyRule)))
}

func TestProjectTriggerCreate_InvalidRules(t *testing.T) {
	tests := []struct {
		name  string
		extra []string
	}{
		{
			name:  "with event preset",
			extra: []string{"--rules", triggerRules, "--event-preset", "all-pushes"},
		},
		{
			name:  "invalid JSON",
			extra: []string{"--rules", `[{"event_type":`},
		},
		{
			name:  "not an array",
			extra: []string{"--rules", `{"rule":"true"}`},
		},
		{
			name:  "empty array",
			extra: []string{"--rules", `[]`},
		},
		{
			name:  "unknown field",
			extra: []string{"--rules", `[{"eventType":"push","rule":""}]`},
		},
		{
			name:  "missing file",
			extra: []string{"--rules", "@no-such-rules.json"},
		},
		{
			name:  "webhook provider",
			extra: []string{"--rules", triggerRules, "--provider", "webhook"},
		},
		{
			name:  "schedule provider",
			extra: []string{"--rules", triggerRules, "--provider", "schedule"},
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			env := emptyFakeEnv(t)

			args := []string{
				"project", "trigger", "create",
				"--project", "gh/myorg/alpha",
				"--pipeline-definition-id", triggerPipelineDefID,
				"--repo-id", triggerRepoID,
			}
			result := binary.RunCLI(t, binary.RunOpts{
				Binary:  binaryPath,
				Args:    append(args, tc.extra...),
				Env:     env.Environ(),
				WorkDir: t.TempDir(),
			})

			assert.Check(t, cmp.Equal(result.ExitCode, 2))
			assert.Check(t, golden.String(normalizeFileNotFound(result.Stderr), t.Name()+".stderr.txt"))
		})
	}
}

func TestProjectTriggerUpdate_Rules(t *testing.T) {
	fake, env := setupRulesTriggerFake(t)
	path := filepath.Join(t.TempDir(), "rules.json")
	err := os.WriteFile(path, []byte(triggerRules), 0o600)
	assert.NilError(t, err)

	result := binary.RunCLI(t, binary.RunOpts{
		Binary:  binaryPath,
		Args:    []string{"project", "trigger", "update", triggerID, "--rules", "@" + path, "--json"},
		Env:     env.Environ(),
		WorkDir: t.TempDir(),
	})

	assert.Assert(t, cmp.Equal(result.ExitCode, 0), "stderr: %s", result.Stderr)

	t.Run("sends only the rules", func(t *testing.T) {
		req := fake.LastRequest()
		assert.Assert(t, req != nil)
		assert.Check(t, cmp.Equal(*req.Body, `{"event":{"filter":{"rules":`+triggerRules+`}}}`))
	})

	t.Run("outputs the rules", func(t *testing.T) {
		var out map[string]any
		err := json.Unmarshal([]byte(result.Stdout), &out)
		assert.NilError(t, err)
		assert.Check(t, cmp.DeepEqual(out["rules"], wantRulesJSON))
	})
}

func TestProjectTriggerUpdate_RulesFromStdin(t *testing.T) {
	fake, env := setupRulesTriggerFake(t)

	result := binary.RunCLI(t, binary.RunOpts{
		Binary:  binaryPath,
		Args:    []string{"project", "trigger", "update", triggerID, "--rules", "@-"},
		Env:     env.Environ(),
		WorkDir: t.TempDir(),
		Stdin:   strings.NewReader(triggerRules),
	})

	assert.Assert(t, cmp.Equal(result.ExitCode, 0), "stderr: %s", result.Stderr)
	req := fake.LastRequest()
	assert.Assert(t, req != nil)
	assert.Check(t, cmp.Equal(*req.Body, `{"event":{"filter":{"rules":`+triggerRules+`}}}`))
}

func TestProjectTriggerUpdate_InvalidRules(t *testing.T) {
	tests := []struct {
		name     string
		rules    string
		wantCode string
	}{
		{
			name:     "empty array",
			rules:    `[]`,
			wantCode: "args.invalid_rules",
		},
		{
			name:     "missing file",
			rules:    "@no-such-rules.json",
			wantCode: "args.rules_read_failed",
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			env := emptyFakeEnv(t)

			result := binary.RunCLI(t, binary.RunOpts{
				Binary:  binaryPath,
				Args:    []string{"project", "trigger", "update", triggerID, "--rules", tc.rules, "--json"},
				Env:     env.Environ(),
				WorkDir: t.TempDir(),
			})

			assert.Check(t, cmp.Equal(result.ExitCode, 2))
			var errOut map[string]any
			err := json.Unmarshal([]byte(result.Stderr), &errOut)
			assert.NilError(t, err, "stderr: %s", result.Stderr)
			assert.Check(t, cmp.Equal(errOut["code"], tc.wantCode))
		})
	}
}

func TestProjectTriggerUpdate_RulesOnNonRepoTrigger(t *testing.T) {
	tests := []struct {
		name  string
		event map[string]any
	}{
		{
			name:  "webhook",
			event: map[string]any{"type": "webhook", "webhook": map[string]any{"name": "deploy", "source": "jira"}},
		},
		{
			name:  "schedule",
			event: map[string]any{"type": "schedule", "schedule": map[string]any{"name": "nightly", "cron_expression": "0 0 * * *"}},
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			fake, env := setupProjectFake(t)
			fake.AddTrigger(triggerProjectID, triggerPipelineDefID, map[string]any{
				"id": triggerID,
				"attributes": map[string]any{
					"created_at":  "2026-01-01T00:00:00Z",
					"is_disabled": false,
					"event":       tc.event,
				},
				"references": map[string]any{
					"project":  map[string]any{"id": triggerProjectID},
					"pipeline": map[string]any{"id": triggerPipelineDefID},
				},
			})

			result := binary.RunCLI(t, binary.RunOpts{
				Binary:  binaryPath,
				Args:    []string{"project", "trigger", "update", triggerID, "--rules", triggerRules, "--json"},
				Env:     env.Environ(),
				WorkDir: t.TempDir(),
			})

			assert.Check(t, cmp.Equal(result.ExitCode, 2))
			var errOut map[string]any
			err := json.Unmarshal([]byte(result.Stderr), &errOut)
			assert.NilError(t, err, "stderr: %s", result.Stderr)
			assert.Check(t, cmp.Equal(errOut["code"], "args.invalid_rules"))
		})
	}
}

func TestProjectTriggerUpdate_RulesOnProjectScopedTrigger(t *testing.T) {
	fake, env := setupRulesTriggerFake(t)
	fake.SetTriggerProjectScoped(triggerID, triggerProjectID)

	result := binary.RunCLI(t, binary.RunOpts{
		Binary:  binaryPath,
		Args:    []string{"project", "trigger", "update", triggerID, "--project", "gh/myorg/alpha", "--rules", triggerRules, "--json"},
		Env:     env.Environ(),
		WorkDir: t.TempDir(),
	})

	assert.Check(t, cmp.Equal(result.ExitCode, 0), "stderr: %s", result.Stderr)
	var out map[string]any
	err := json.Unmarshal([]byte(result.Stdout), &out)
	assert.NilError(t, err)
	assert.Check(t, cmp.DeepEqual(out["rules"], wantRulesJSON))
}

func TestProjectTriggerUpdate_RulesNotFound(t *testing.T) {
	_, env := setupRulesTriggerFake(t)

	result := binary.RunCLI(t, binary.RunOpts{
		Binary:  binaryPath,
		Args:    []string{"project", "trigger", "update", "no-such-trigger", "--rules", triggerRules, "--json"},
		Env:     env.Environ(),
		WorkDir: t.TempDir(),
	})

	assert.Check(t, cmp.Equal(result.ExitCode, 5)) // ExitNotFound
	var errOut map[string]any
	err := json.Unmarshal([]byte(result.Stderr), &errOut)
	assert.NilError(t, err, "stderr: %s", result.Stderr)
	assert.Check(t, cmp.Equal(errOut["code"], "trigger.not_found"))
}

func TestProjectTriggerUpdate_RulesWithEventPreset(t *testing.T) {
	env := emptyFakeEnv(t)

	result := binary.RunCLI(t, binary.RunOpts{
		Binary:  binaryPath,
		Args:    []string{"project", "trigger", "update", triggerID, "--rules", triggerRules, "--event-preset", "only-tags"},
		Env:     env.Environ(),
		WorkDir: t.TempDir(),
	})

	assert.Check(t, cmp.Equal(result.ExitCode, 2))
	assert.Check(t, cmp.Contains(result.Stderr, "none of the others can be"))
}

// --- project trigger delete ---

func TestProjectTriggerDelete(t *testing.T) {
	fake, env := setupTriggerFake(t)

	result := binary.RunCLI(t, binary.RunOpts{
		Binary:  binaryPath,
		Args:    []string{"project", "trigger", "delete", triggerID, "--force"},
		Env:     env.Environ(),
		WorkDir: t.TempDir(),
	})

	assert.Check(t, cmp.Equal(result.ExitCode, 0), "stderr: %s", result.Stderr)
	assert.Check(t, golden.String(result.Stdout, t.Name()+".txt"))
	assert.Check(t, golden.String(result.Stderr, t.Name()+".stderr.txt"))

	t.Run("check request", func(t *testing.T) {
		assert.Check(t, cmp.DeepEqual(fake.LastRequest(), &httprecorder.Request{
			Method: http.MethodDelete,
			URL:    url.URL{Path: "/api/v3/triggers/" + triggerID},
			Header: http.Header{
				"Authorization": {"Bearer test-token"},
				"User-Agent":    {httpcl.UserAgent(runtime.GOOS, runtime.GOARCH, "dev", "")},
			},
			Body: new(""),
		}, ignoreCommonHeaders))
	})
}

func TestProjectTriggerDelete_ScopedToProject(t *testing.T) {
	fake, env := setupTriggerFake(t)

	result := binary.RunCLI(t, binary.RunOpts{
		Binary:  binaryPath,
		Args:    []string{"project", "trigger", "delete", triggerID, "--project-id", triggerProjectID, "--force"},
		Env:     env.Environ(),
		WorkDir: t.TempDir(),
	})

	assert.Check(t, cmp.Equal(result.ExitCode, 0), "stderr: %s", result.Stderr)
	req := fake.LastRequest()
	assert.Assert(t, req != nil)
	assert.Check(t, cmp.Equal(req.Method, http.MethodDelete))
	assert.Check(t, cmp.Equal(req.URL.RawQuery, "filter%5Bproject_id%5D="+triggerProjectID))
}

func TestProjectTriggerDelete_RequiresForce(t *testing.T) {
	fake, env := setupTriggerFake(t)

	result := binary.RunCLI(t, binary.RunOpts{
		Binary:  binaryPath,
		Args:    []string{"project", "trigger", "delete", triggerID},
		Env:     env.Environ(),
		WorkDir: t.TempDir(),
	})

	assert.Check(t, cmp.Equal(result.ExitCode, 6)) // ExitCancelled
	assert.Check(t, golden.String(result.Stderr, t.Name()+".stderr.txt"))
	assert.Check(t, fake.LastRequest() == nil || fake.LastRequest().Method != http.MethodDelete,
		"nothing may be deleted without --force")
}

func TestProjectTriggerDelete_NotFound(t *testing.T) {
	_, env := setupTriggerFake(t)

	result := binary.RunCLI(t, binary.RunOpts{
		Binary:  binaryPath,
		Args:    []string{"project", "trigger", "delete", "no-such-trigger", "--force"},
		Env:     env.Environ(),
		WorkDir: t.TempDir(),
	})

	assert.Check(t, cmp.Equal(result.ExitCode, 5)) // ExitNotFound
	assert.Check(t, golden.String(result.Stderr, t.Name()+".stderr.txt"))
}

func TestProjectTriggerCreate_ProjectNotFound(t *testing.T) {
	_, env := setupTriggerFake(t)

	result := binary.RunCLI(t, binary.RunOpts{
		Binary: binaryPath,
		Args: []string{
			"project", "trigger", "create",
			"--project", "gh/myorg/nonexistent",
			"--pipeline-definition-id", triggerPipelineDefID,
			"--repo-id", triggerRepoID,
		},
		Env:     env.Environ(),
		WorkDir: t.TempDir(),
	})

	assert.Equal(t, result.ExitCode, 5, "stderr: %s", result.Stderr)
}

func TestProjectTriggerCreate_InvalidEventPreset(t *testing.T) {
	_, env := setupTriggerFake(t)

	result := binary.RunCLI(t, binary.RunOpts{
		Binary: binaryPath,
		Args: []string{
			"project", "trigger", "create",
			"--project", "gh/myorg/alpha",
			"--pipeline-definition-id", triggerPipelineDefID,
			"--repo-id", triggerRepoID,
			"--event-preset", "push-only",
		},
		Env:     env.Environ(),
		WorkDir: t.TempDir(),
	})

	assert.Equal(t, result.ExitCode, 2, "stderr: %s", result.Stderr)
	assert.Check(t, strings.Contains(result.Stderr, "push-only"))
}

func TestProjectTriggerCreate_InvalidProvider(t *testing.T) {
	_, env := setupTriggerFake(t)

	result := binary.RunCLI(t, binary.RunOpts{
		Binary: binaryPath,
		Args: []string{
			"project", "trigger", "create",
			"--project", "gh/myorg/alpha",
			"--pipeline-definition-id", triggerPipelineDefID,
			"--repo-id", triggerRepoID,
			"--provider", "bitbucket",
		},
		Env:     env.Environ(),
		WorkDir: t.TempDir(),
	})

	assert.Equal(t, result.ExitCode, 2, "stderr: %s", result.Stderr)
	assert.Check(t, strings.Contains(result.Stderr, "bitbucket"))
}

func TestProjectTriggerCreate_DirectProjectID(t *testing.T) {
	_, env := setupTriggerFake(t)

	result := binary.RunCLI(t, binary.RunOpts{
		Binary: binaryPath,
		Args: []string{
			"project", "trigger", "create",
			"--project-id", triggerProjectID,
			"--pipeline-definition-id", triggerPipelineDefID,
			"--repo-id", triggerRepoID,
		},
		Env:     env.Environ(),
		WorkDir: t.TempDir(),
	})

	assert.Equal(t, result.ExitCode, 0, "stderr: %s", result.Stderr)
	assert.Check(t, strings.Contains(result.Stdout, triggerID))
}

// --- project create ---

func setupCreateProjectFake(t *testing.T) (*fakes.CircleCI, *testenv.TestEnv) {
	t.Helper()
	fake, env := setupProjectFake(t)
	fake.SetCreateProjectResponse(map[string]any{
		"id":                "proj-new-uuid",
		"slug":              "gh/myorg/my-new-repo",
		"name":              "my-new-repo",
		"organization_name": "myorg",
		"organization_slug": "gh/myorg",
		"organization_id":   "a0000000-0000-4000-8000-0000000c0002",
		"vcs_info": map[string]any{
			"provider":       "GitHub",
			"default_branch": "main",
			"vcs_url":        "https://github.com/myorg/my-new-repo",
		},
	})
	fake.SetCollaborations(
		fakes.Collaboration{ID: "a0000000-0000-4000-8000-0000000c0002", Name: "myorg", Slug: "gh/myorg", VCSType: "github"},
		fakes.Collaboration{ID: "org-uuid-9999", Name: "other-org", Slug: "gh/other-org", VCSType: "github"},
	)
	return fake, env
}

func TestProjectCreate(t *testing.T) {
	fake, env := setupCreateProjectFake(t)

	result := binary.RunCLI(t, binary.RunOpts{
		Binary:  binaryPath,
		Args:    []string{"project", "create", "my-new-repo", "--org", "gh/myorg"},
		Env:     env.Environ(),
		WorkDir: t.TempDir(),
	})

	assert.Equal(t, result.ExitCode, 0, "stderr: %s", result.Stderr)
	assert.Check(t, strings.Contains(result.Stdout, "my-new-repo"))
	assert.Check(t, strings.Contains(result.Stdout, "Pipelines:"))
	assert.Check(t, strings.Contains(result.Stdout, "/pipelines/gh/myorg/my-new-repo"))
	assert.Check(t, !strings.Contains(result.Stderr, "no pipeline yet"), "a classic project builds without a pipeline definition")

	t.Run("check request", func(t *testing.T) {
		assert.Check(t, cmp.DeepEqual(fake.LastRequest(), &httprecorder.Request{
			Method: http.MethodPost,
			URL:    url.URL{Path: "/api/v2/organization/gh/myorg/project"},
			Header: http.Header{
				"Authorization": {"Bearer test-token"},
				"User-Agent":    {httpcl.UserAgent(runtime.GOOS, runtime.GOARCH, "dev", "")},
			},
			Body: new(`{"name":"my-new-repo"}`),
		}, ignoreCommonHeaders))
	})
}

func TestProjectCreate_Color(t *testing.T) {
	_, env := setupCreateProjectFake(t)

	result := binary.RunCLI(t, binary.RunOpts{
		Binary:  binaryPath,
		Args:    []string{"project", "create", "my-new-repo", "--org", "gh/myorg"},
		Env:     env.Environ(),
		WorkDir: t.TempDir(),
		TTY:     true,
	})

	assert.Equal(t, result.ExitCode, 0)
	assert.Check(t, strings.Contains(result.Stdout, "my-new-repo"))
	assert.Check(t, strings.Contains(result.Stdout, "Pipelines:"))
	assert.Check(t, strings.Contains(result.Stdout, "/pipelines/gh/myorg/my-new-repo"))
}

func TestProjectCreate_JSON(t *testing.T) {
	_, env := setupCreateProjectFake(t)

	result := binary.RunCLI(t, binary.RunOpts{
		Binary:  binaryPath,
		Args:    []string{"project", "create", "my-new-repo", "--org", "gh/myorg", "--json"},
		Env:     env.Environ(),
		WorkDir: t.TempDir(),
	})

	assert.Equal(t, result.ExitCode, 0, "stderr: %s", result.Stderr)

	var out map[string]any
	err := json.Unmarshal([]byte(result.Stdout), &out)
	assert.NilError(t, err)
	assert.Check(t, cmp.Equal(out["id"], "proj-new-uuid"))
	assert.Check(t, cmp.Equal(out["slug"], "gh/myorg/my-new-repo"))

	assert.Check(t, golden.String(result.Stdout, t.Name()+".json"))
}

func TestProjectCreate_MissingOrg(t *testing.T) {
	_, env := setupCreateProjectFake(t)

	result := binary.RunCLI(t, binary.RunOpts{
		Binary:  binaryPath,
		Args:    []string{"project", "create", "my-new-repo"},
		Env:     env.Environ(),
		WorkDir: t.TempDir(),
	})

	assert.Equal(t, result.ExitCode, 2, "stderr: %s", result.Stderr)
	assert.Check(t, strings.Contains(result.Stderr, "--org"))
}

func TestProjectCreate_InvalidOrg(t *testing.T) {
	_, env := setupCreateProjectFake(t)

	result := binary.RunCLI(t, binary.RunOpts{
		Binary:  binaryPath,
		Args:    []string{"project", "create", "my-new-repo", "--org", "notaslug"},
		Env:     env.Environ(),
		WorkDir: t.TempDir(),
	})

	assert.Equal(t, result.ExitCode, 2, "stderr: %s", result.Stderr)
	assert.Check(t, strings.Contains(result.Stderr, "notaslug"))
}

func TestProjectCreate_APIError(t *testing.T) {
	fake, env := setupProjectFake(t) // no SetCreateProjectResponse → fake returns 422
	_ = fake

	result := binary.RunCLI(t, binary.RunOpts{
		Binary:  binaryPath,
		Args:    []string{"project", "create", "my-new-repo", "--org", "gh/myorg"},
		Env:     env.Environ(),
		WorkDir: t.TempDir(),
	})

	assert.Equal(t, result.ExitCode, 4, "stderr: %s", result.Stderr)
	assert.Check(t, len(result.Stderr) > 0)
}

func TestProjectCreate_NoToken(t *testing.T) {
	env := testenv.New(t)

	result := binary.RunCLI(t, binary.RunOpts{
		Binary:  binaryPath,
		Args:    []string{"project", "create", "my-new-repo", "--org", "gh/myorg"},
		Env:     env.Environ(),
		WorkDir: t.TempDir(),
	})

	assert.Equal(t, result.ExitCode, 3, "stderr: %s", result.Stderr)
}

func TestProjectCreate_NoArgs_NoGitRepo(t *testing.T) {
	_, env := setupCreateProjectFake(t)

	result := binary.RunCLI(t, binary.RunOpts{
		Binary:  binaryPath,
		Args:    []string{"project", "create", "--org", "gh/myorg"},
		Env:     env.Environ(),
		WorkDir: t.TempDir(),
	})

	assert.Equal(t, result.ExitCode, 2, "stderr: %s", result.Stderr)
	assert.Check(t, strings.Contains(result.Stderr, "project name"))
}

func TestProjectCreate_NoOrgs(t *testing.T) {
	fake, env := setupCreateProjectFake(t)
	fake.SetCollaborations()

	result := binary.RunCLI(t, binary.RunOpts{
		Binary:  binaryPath,
		Args:    []string{"project", "create", "my-new-repo", "--org", "gh/myorg"},
		Env:     env.Environ(),
		WorkDir: t.TempDir(),
	})

	assert.Equal(t, result.ExitCode, 5, "stderr: %s", result.Stderr)
	assert.Check(t, strings.Contains(result.Stderr, "not a member of any CircleCI organizations"))
}

func TestProjectCreate_NoOrgs_NoOrgFlag(t *testing.T) {
	fake, env := setupCreateProjectFake(t)
	fake.SetCollaborations()

	result := binary.RunCLI(t, binary.RunOpts{
		Binary:  binaryPath,
		Args:    []string{"project", "create", "my-new-repo"},
		Env:     env.Environ(),
		WorkDir: t.TempDir(),
	})

	assert.Equal(t, result.ExitCode, 5, "stderr: %s", result.Stderr)
	assert.Check(t, strings.Contains(result.Stderr, "not a member of any CircleCI organizations"))
}

func TestProjectCreate_NoOrgs_Interactive_CreatesOrg(t *testing.T) {
	fake, env := setupCreateProjectFake(t)
	fake.SetCollaborations()
	fake.SetCreateOrgResponse(map[string]any{
		"id":       "org-new-uuid",
		"name":     "my-new-org",
		"slug":     "circleci/my-new-org",
		"vcs_type": "circleci",
	})

	console := binary.RunCLIInteractive(t, binary.RunOpts{
		Binary:  binaryPath,
		Args:    []string{"project", "create", "my-new-repo"},
		Env:     env.Environ(),
		WorkDir: t.TempDir(),
	})

	assert.Assert(t, t.Run("prompts for org name", func(t *testing.T) {
		_, err := console.ExpectString("New organization name")
		assert.NilError(t, err)
		_, err = console.Send("my-new-org\r")
		assert.NilError(t, err)
	}))

	assert.Assert(t, t.Run("creates org and project", func(t *testing.T) {
		_, err := console.ExpectString("Created organization")
		assert.NilError(t, err)
		_, err = console.ExpectString("my-new-repo")
		assert.NilError(t, err)
	}))
}

func TestProjectCreate_WrongOrg(t *testing.T) {
	_, env := setupCreateProjectFake(t)

	result := binary.RunCLI(t, binary.RunOpts{
		Binary:  binaryPath,
		Args:    []string{"project", "create", "my-new-repo", "--org", "gh/wrong-org"},
		Env:     env.Environ(),
		WorkDir: t.TempDir(),
	})

	assert.Equal(t, result.ExitCode, 2, "stderr: %s", result.Stderr)
	assert.Check(t, strings.Contains(result.Stderr, "not a member of organization"))
	assert.Check(t, strings.Contains(result.Stderr, "gh/wrong-org"))
}

// TestProjectCreate_CircleCINative_PointsToOnboard pins the hint a CircleCI-native
// project gets: it has no pipeline or trigger yet, so a push would build nothing.
func TestProjectCreate_CircleCINative_PointsToOnboard(t *testing.T) {
	fake, env := setupProjectFake(t)
	fake.SetCreateProjectResponse(map[string]any{
		"id":                "proj-new-uuid",
		"slug":              "circleci/LkwArLszcuhTqGrCN12C56/LkwArLszcuhTqGrCN12C57",
		"name":              "my-new-repo",
		"organization_name": "myorg",
		"organization_slug": "circleci/LkwArLszcuhTqGrCN12C56",
		"organization_id":   "a0000000-0000-4000-8000-0000000c0002",
	})
	fake.SetCollaborations(
		fakes.Collaboration{ID: "a0000000-0000-4000-8000-0000000c0002", Name: "myorg", Slug: "circleci/LkwArLszcuhTqGrCN12C56", VCSType: "circleci"},
	)

	result := binary.RunCLI(t, binary.RunOpts{
		Binary:  binaryPath,
		Args:    []string{"project", "create", "my-new-repo", "--org", "circleci/LkwArLszcuhTqGrCN12C56"},
		Env:     env.Environ(),
		WorkDir: t.TempDir(),
	})

	assert.Check(t, cmp.Equal(result.ExitCode, 0), "stderr: %s", result.Stderr)
	assert.Check(t, golden.String(result.Stderr, t.Name()+".stderr.txt"))
}

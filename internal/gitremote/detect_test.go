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

package gitremote

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/go-git/go-git/v6"
	"github.com/go-git/go-git/v6/config"
	"github.com/go-git/go-git/v6/plumbing"
	"github.com/go-git/go-git/v6/plumbing/object"
	"gotest.tools/v3/assert"
	"gotest.tools/v3/assert/cmp"

	"github.com/CircleCI-Public/circleci-cli/internal/projectref"
	"github.com/CircleCI-Public/circleci-cli/internal/testing/gitconfig"
)

func TestSlugFromRemote(t *testing.T) {
	type testCase struct {
		name      string
		url       string
		wantSlug  string
		wantError string
	}
	// Each group below exercises one of the three remote-URL regexes; run drives
	// a group's cases through SlugFromRemote and asserts the slug or the error.
	run := func(t *testing.T, cases []testCase) {
		t.Helper()
		for _, tc := range cases {
			t.Run(tc.name, func(t *testing.T) {
				slug, err := SlugFromRemote(tc.url)
				if tc.wantError != "" {
					assert.Check(t, cmp.ErrorContains(err, tc.wantError))
					return
				}
				assert.NilError(t, err)
				assert.Check(t, cmp.Equal(slug, tc.wantSlug))
			})
		}
	}

	t.Run("SCP-style SSH URLs (git@host:org/repo) map each host to its VCS prefix", func(t *testing.T) {
		run(t, []testCase{
			{name: "github with .git suffix", url: "git@github.com:myorg/myrepo.git", wantSlug: "gh/myorg/myrepo"},
			{name: "github without .git suffix", url: "git@github.com:myorg/myrepo", wantSlug: "gh/myorg/myrepo"},
			{name: "bitbucket", url: "git@bitbucket.org:myorg/myrepo.git", wantSlug: "bb/myorg/myrepo"},
		})
	})

	t.Run("protocol-style ssh:// URLs (ssh://git@host/org/repo)", func(t *testing.T) {
		run(t, []testCase{
			{name: "github with .git suffix", url: "ssh://git@github.com/myorg/myrepo.git", wantSlug: "gh/myorg/myrepo"},
			{name: "github without .git suffix", url: "ssh://git@github.com/myorg/myrepo", wantSlug: "gh/myorg/myrepo"},
		})
	})

	t.Run("HTTP(S) URLs (https://host/org/repo)", func(t *testing.T) {
		run(t, []testCase{
			{name: "https github with .git suffix", url: "https://github.com/myorg/myrepo.git", wantSlug: "gh/myorg/myrepo"},
			{name: "https github without .git suffix", url: "https://github.com/myorg/myrepo", wantSlug: "gh/myorg/myrepo"},
			{name: "plain http github", url: "http://github.com/myorg/myrepo.git", wantSlug: "gh/myorg/myrepo"},
			{name: "https bitbucket", url: "https://bitbucket.org/myorg/myrepo.git", wantSlug: "bb/myorg/myrepo"},
		})
	})

	t.Run("surrounding whitespace is trimmed before parsing", func(t *testing.T) {
		run(t, []testCase{
			{name: "trailing newline", url: "git@github.com:myorg/myrepo.git\n", wantSlug: "gh/myorg/myrepo"},
			{name: "leading and trailing spaces", url: "  https://github.com/myorg/myrepo.git  ", wantSlug: "gh/myorg/myrepo"},
		})
	})

	// GitLab belongs here rather than beside GitHub and Bitbucket: it is only
	// usable through standalone projects, whose slug is
	// "circleci/<base58 org id>/<base58 project id>" — nothing a remote URL can
	// be turned into. A "gl/org/repo" slug would parse and then 404.
	t.Run("unsupported hosts and unparseable URLs return an error", func(t *testing.T) {
		run(t, []testCase{
			{name: "unsupported host", url: "git@codeberg.org:myorg/myrepo.git", wantError: `unsupported VCS host "codeberg.org"`},
			{name: "gitlab", url: "git@gitlab.com:myorg/myrepo.git", wantError: `unsupported VCS host "gitlab.com"`},
			{name: "self-hosted gitlab", url: "git@gitlab.mycompany.com:myorg/myrepo.git", wantError: `unsupported VCS host "gitlab.mycompany.com"`},
			{name: "https gitlab", url: "https://gitlab.com/myorg/myrepo.git", wantError: `unsupported VCS host "gitlab.com"`},
			{name: "unrecognised format", url: "not-a-url", wantError: "unrecognised git remote URL format"},
			{name: "empty string", url: "", wantError: "unrecognised git remote URL format"},
		})
	})
}

// TestDetect_PrefersInfoYml verifies that an existing .circleci/info.yml takes
// priority over the git remote, and that a UUID-bearing record is normalised
// to the canonical "circleci/<orgID>/<projectID>" slug.
func TestDetect_PrefersInfoYml(t *testing.T) {
	tests := []struct {
		name      string
		info      projectref.Info
		wantSlug  string
		wantOrgID string
	}{
		{
			name: "circleci slug with uuids yields canonical slug",
			info: projectref.Info{
				Organization: projectref.Organization{ID: "c1e89d5c-d2e5-4db2-b2d7-a35cf73160ad"},
				Project: projectref.Project{
					Slug: "circleci/E6i3yYZeWZhcf8UNqcKfjN/13c8F7nusayivoSxC6GMsw",
					ID:   "3b524838-a95e-44eb-bc56-deb0af23ef19",
				},
			},
			wantSlug:  "circleci/c1e89d5c-d2e5-4db2-b2d7-a35cf73160ad/3b524838-a95e-44eb-bc56-deb0af23ef19",
			wantOrgID: "c1e89d5c-d2e5-4db2-b2d7-a35cf73160ad",
		},
		{
			// The ID form addresses CircleCI-native projects only — the API answers
			// 404 for a classic project addressed that way, even though
			// `circleci project link` records both IDs for one.
			name: "classic slug with uuids keeps its own slug",
			info: projectref.Info{
				Organization: projectref.Organization{ID: "c1e89d5c-d2e5-4db2-b2d7-a35cf73160ad"},
				Project: projectref.Project{
					Slug: "gh/myorg/myrepo",
					ID:   "52404b72-02fb-482e-9bd8-846bbc048eea",
				},
			},
			wantSlug:  "gh/myorg/myrepo",
			wantOrgID: "c1e89d5c-d2e5-4db2-b2d7-a35cf73160ad",
		},
		{
			name:     "slug-only falls through verbatim",
			info:     projectref.Info{Project: projectref.Project{Slug: "gh/myorg/legacy"}},
			wantSlug: "gh/myorg/legacy",
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			dir := t.TempDir()
			assert.NilError(t, projectref.Write(dir, &tc.info))

			cwd, err := os.Getwd()
			assert.NilError(t, err)
			t.Cleanup(func() { _ = os.Chdir(cwd) })
			assert.NilError(t, os.Chdir(dir))

			info, err := Detect()
			assert.NilError(t, err)
			assert.Check(t, cmp.Equal(info.Slug, tc.wantSlug))
			// The org ID recorded by `project link` is surfaced verbatim so
			// callers can use it without a project lookup.
			assert.Check(t, cmp.Equal(info.OrgID, tc.wantOrgID))
		})
	}
}

// TestDetect_SurfacesMalformedInfoYml verifies that a present-but-invalid
// info.yml is reported as an error rather than silently falling back to the git
// remote: a broken link is a real problem the user should hear about, not a
// reason to guess the project from elsewhere.
func TestDetect_SurfacesMalformedInfoYml(t *testing.T) {
	dir := t.TempDir()
	assert.NilError(t, os.MkdirAll(filepath.Join(dir, ".circleci"), 0o755))
	// Valid YAML, but missing the required project.slug field.
	assert.NilError(t, os.WriteFile(
		filepath.Join(dir, projectref.FilePath),
		[]byte("organization:\n  id: c1e89d5c-d2e5-4db2-b2d7-a35cf73160ad\n"), 0o644,
	))

	cwd, err := os.Getwd()
	assert.NilError(t, err)
	t.Cleanup(func() { _ = os.Chdir(cwd) })
	assert.NilError(t, os.Chdir(dir))

	_, err = Detect()
	assert.Check(t, err != nil, "expected Detect to surface a malformed info.yml rather than fall back")
}

// TestDetectRepoName_IgnoresInfoYml pins DetectRepoName to the git remote. A
// linked standalone project records "circleci/<orgID>/<projectID>" in info.yml,
// so resolving through Detect would hand callers an opaque project ID where they
// show the user a suggested project name (onboard, `project create`).
func TestDetectRepoName_IgnoresInfoYml(t *testing.T) {
	gitconfig.Isolate(t)
	dir := t.TempDir()
	repo, err := git.PlainInit(dir, false)
	assert.NilError(t, err)
	_, err = repo.CreateRemote(&config.RemoteConfig{
		Name: "origin",
		URLs: []string{"https://github.com/myorg/my-repo.git"},
	})
	assert.NilError(t, err)

	// Detection needs a resolvable HEAD and an origin/HEAD symref.
	wt, err := repo.Worktree()
	assert.NilError(t, err)
	commit, err := wt.Commit("init", &git.CommitOptions{
		AllowEmptyCommits: true,
		Author:            &object.Signature{Name: "test", Email: "test@test.com"},
	})
	assert.NilError(t, err)
	assert.NilError(t, repo.Storer.SetReference(
		plumbing.NewHashReference("refs/remotes/origin/main", commit)))
	assert.NilError(t, repo.Storer.SetReference(
		plumbing.NewSymbolicReference("refs/remotes/origin/HEAD", "refs/remotes/origin/main")))

	assert.NilError(t, projectref.Write(dir, &projectref.Info{
		Organization: projectref.Organization{ID: "3b524838-a95e-44eb-bc56-deb0af23ef19"},
		Project: projectref.Project{
			Slug: "circleci/8KsBMffqgArk2xVzYAC5ag/Y5nuJ5ZzavVEhGCEjV2rfA",
			ID:   "fbb68fb9-71c3-4b79-a9be-68721332e871",
			Name: "my-repo",
		},
	}))

	cwd, err := os.Getwd()
	assert.NilError(t, err)
	t.Cleanup(func() { _ = os.Chdir(cwd) })
	assert.NilError(t, os.Chdir(dir))

	assert.Check(t, cmp.Equal(DetectRepoName(), "my-repo"))
}

// TestDetectRepoName_FallsBackToLinkedName pins the fallback for a checkout whose
// remote cannot be read — no origin, no origin/HEAD, or a host the slug parser does
// not recognise. The name recorded by `circleci project link` is the only other
// readable name for the checkout, and without it callers would have no default at
// all: `project create` fails with a missing-name error and onboard abandons
// project setup.
func TestDetectRepoName_FallsBackToLinkedName(t *testing.T) {
	dir := t.TempDir() // no git repository at all, so the remote is unreadable
	writeErr := projectref.Write(dir, &projectref.Info{
		Organization: projectref.Organization{ID: "c1e89d5c-d2e5-4db2-b2d7-a35cf73160ad"},
		Project: projectref.Project{
			Slug: "gh/myorg/api",
			ID:   "3b524838-a95e-44eb-bc56-deb0af23ef19",
			Name: "api",
		},
	})
	assert.NilError(t, writeErr)

	cwd, err := os.Getwd()
	assert.NilError(t, err)
	t.Cleanup(func() { _ = os.Chdir(cwd) })
	chdirErr := os.Chdir(dir)
	assert.NilError(t, chdirErr)

	assert.Check(t, cmp.Equal(DetectRepoName(), "api"))
}

// Sanity check that DetectFromRemote does not consult info.yml — used by
// `project link` to avoid short-circuiting against an existing entry.
func TestDetectFromRemote_IgnoresInfoYml(t *testing.T) {
	dir := t.TempDir()
	assert.NilError(t, projectref.Write(dir, &projectref.Info{
		Organization: projectref.Organization{ID: "c1e89d5c-d2e5-4db2-b2d7-a35cf73160ad"},
		Project: projectref.Project{
			Slug: "gh/myorg/myrepo",
			ID:   "3b524838-a95e-44eb-bc56-deb0af23ef19",
		},
	}))

	cwd, err := os.Getwd()
	assert.NilError(t, err)
	t.Cleanup(func() { _ = os.Chdir(cwd) })
	assert.NilError(t, os.Chdir(dir))

	t.Run("detection bypasses info.yml and fails without a git remote", func(t *testing.T) {
		_, err := DetectFromRemote()
		assert.Check(t, err != nil, "expected git-remote detection to fail in a non-git temp dir")
	})

	t.Run("info.yml is left in place on disk", func(t *testing.T) {
		_, statErr := os.Stat(filepath.Join(dir, projectref.FilePath))
		assert.NilError(t, statErr)
	})
}

// TestDetectFromRemote_NoOriginHEAD verifies that a repo with an origin remote
// but no refs/remotes/origin/HEAD still resolves. Repos created locally (git
// init + remote add + push, rather than git clone) never get origin/HEAD set,
// so requiring it would turn a perfectly resolvable project into a "could not
// detect project" failure. The slug and current branch must still resolve; the
// default branch is simply left empty.
func TestDetectFromRemote_NoOriginHEAD(t *testing.T) {
	gitconfig.Isolate(t)
	dir := t.TempDir()

	repo, err := git.PlainInit(dir, false)
	assert.NilError(t, err)
	_, err = repo.CreateRemote(&config.RemoteConfig{
		Name: "origin",
		URLs: []string{"git@github.com:myorg/myrepo.git"},
	})
	assert.NilError(t, err)

	// A real commit on a named branch so repo.Head() resolves — but crucially no
	// refs/remotes/origin/HEAD is ever written, mirroring an init'd-not-cloned repo.
	wt, err := repo.Worktree()
	assert.NilError(t, err)
	assert.NilError(t, os.WriteFile(filepath.Join(dir, "README.md"), []byte("x\n"), 0o644))
	_, err = wt.Add("README.md")
	assert.NilError(t, err)
	_, err = wt.Commit("init", &git.CommitOptions{
		Author: &object.Signature{Name: "test", Email: "test@test.com"},
	})
	assert.NilError(t, err)

	cwd, err := os.Getwd()
	assert.NilError(t, err)
	t.Cleanup(func() { _ = os.Chdir(cwd) })
	assert.NilError(t, os.Chdir(dir))

	info, err := DetectFromRemote()
	assert.NilError(t, err)
	assert.Check(t, cmp.Equal(info.Slug, "gh/myorg/myrepo"))
	assert.Check(t, info.Branch != "", "expected a current branch to resolve")
	assert.Check(t, cmp.Equal(info.DefaultBranch, ""))
}

// TestDetect_CurrentBranch pins what Branch holds for each kind of checkout. A
// detached HEAD is on no branch, so Branch must be empty: a value of "HEAD" would
// be sent to the API as a branch name.
func TestDetect_CurrentBranch(t *testing.T) {
	for _, tc := range []struct {
		name     string
		checkout func(commit plumbing.Hash) *git.CheckoutOptions
		want     string
	}{
		{
			name: "detached HEAD",
			checkout: func(commit plumbing.Hash) *git.CheckoutOptions {
				return &git.CheckoutOptions{Hash: commit}
			},
			want: "",
		},
		{
			name: "branch with a slash",
			checkout: func(commit plumbing.Hash) *git.CheckoutOptions {
				return &git.CheckoutOptions{Hash: commit, Branch: "refs/heads/feature/one", Create: true}
			},
			want: "feature/one",
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			gitconfig.Isolate(t)
			dir := t.TempDir()

			repo, err := git.PlainInit(dir, false)
			assert.NilError(t, err)
			_, err = repo.CreateRemote(&config.RemoteConfig{
				Name: "origin",
				URLs: []string{"git@github.com:myorg/myrepo.git"},
			})
			assert.NilError(t, err)
			wt, err := repo.Worktree()
			assert.NilError(t, err)
			assert.NilError(t, os.WriteFile(filepath.Join(dir, "README.md"), []byte("x\n"), 0o644))
			_, err = wt.Add("README.md")
			assert.NilError(t, err)
			commit, err := wt.Commit("init", &git.CommitOptions{
				Author: &object.Signature{Name: "test", Email: "test@test.com"},
			})
			assert.NilError(t, err)
			assert.NilError(t, wt.Checkout(tc.checkout(commit)))

			cwd, err := os.Getwd()
			assert.NilError(t, err)
			t.Cleanup(func() { _ = os.Chdir(cwd) })
			assert.NilError(t, os.Chdir(dir))

			t.Run("from the remote", func(t *testing.T) {
				info, err := DetectFromRemote()
				assert.NilError(t, err)
				assert.Check(t, cmp.Equal(info.Slug, "gh/myorg/myrepo"))
				assert.Check(t, cmp.Equal(info.Branch, tc.want))
			})

			t.Run("from info.yml", func(t *testing.T) {
				assert.NilError(t, projectref.Write(dir, &projectref.Info{
					Project: projectref.Project{Slug: "gh/myorg/legacy"},
				}))
				info, err := Detect()
				assert.NilError(t, err)
				assert.Check(t, cmp.Equal(info.Slug, "gh/myorg/legacy"))
				assert.Check(t, cmp.Equal(info.Branch, tc.want))
			})
		})
	}
}

// TestDetectFromRemote_Worktree verifies detection works from inside a linked
// git worktree. In a worktree, .git is a file pointing at
// <main>/.git/worktrees/<name>/, which holds only per-worktree state (HEAD);
// the origin remote and origin/HEAD live in the shared common dir. Detection
// must follow the "commondir" pointer to read them — otherwise the origin URL
// and default branch are invisible and Detect fails.
func TestDetectFromRemote_Worktree(t *testing.T) {
	gitconfig.Isolate(t)
	mainDir := t.TempDir() // the shared repo the worktree links back to
	wtDir := t.TempDir()   // the linked worktree's working directory
	wtGitDir := filepath.Join(mainDir, ".git", "worktrees", "wt1")

	var repo *git.Repository

	// Every group below the final one builds one piece of the fixture and is
	// mandatory: assert.Assert(t, t.Run(...)) aborts the whole test if a step
	// fails, so detection never runs against a half-built fixture. go-git creates
	// normal repos but not worktrees, and the package must not depend on the OS
	// git binary, so the layout `git worktree add` produces is written by hand.
	assert.Assert(t, t.Run("the main repo has an origin remote", func(t *testing.T) {
		var err error
		repo, err = git.PlainInit(mainDir, false)
		assert.NilError(t, err)
		_, err = repo.CreateRemote(&config.RemoteConfig{
			Name: "origin",
			URLs: []string{"git@github.com:myorg/myrepo.git"},
		})
		assert.NilError(t, err)
	}))

	assert.Assert(t, t.Run("origin/HEAD names the default branch in the common dir", func(t *testing.T) {
		// gitDefaultBranch reads this symbolic ref, which lives in the common dir
		// alongside config — not in the worktree's private gitdir.
		assert.NilError(t, repo.Storer.SetReference(plumbing.NewSymbolicReference(
			"refs/remotes/origin/HEAD", "refs/remotes/origin/main",
		)))
	}))

	assert.Assert(t, t.Run("the worktree branch points at a real commit", func(t *testing.T) {
		// repo.Head() resolves the branch ref to a commit, so an unborn branch
		// would fail exactly as a real but empty worktree cannot exist.
		wt, err := repo.Worktree()
		assert.NilError(t, err)
		assert.NilError(t, os.WriteFile(filepath.Join(mainDir, "README.md"), []byte("x\n"), 0o644))
		_, err = wt.Add("README.md")
		assert.NilError(t, err)
		commit, err := wt.Commit("init", &git.CommitOptions{
			Author: &object.Signature{Name: "test", Email: "test@test.com"},
		})
		assert.NilError(t, err)
		assert.NilError(t, repo.Storer.SetReference(plumbing.NewHashReference(
			"refs/heads/feature", commit,
		)))
	}))

	assert.Assert(t, t.Run("the worktree's .git file points at its private gitdir", func(t *testing.T) {
		assert.NilError(t, os.MkdirAll(wtGitDir, 0o755))
		assert.NilError(t, os.WriteFile(
			filepath.Join(wtDir, ".git"),
			[]byte("gitdir: "+wtGitDir+"\n"), 0o644,
		))
	}))

	assert.Assert(t, t.Run("commondir points back to the shared .git", func(t *testing.T) {
		// The path is relative to the worktree gitdir: ../.. resolves to <main>/.git.
		assert.NilError(t, os.WriteFile(
			filepath.Join(wtGitDir, "commondir"), []byte("../..\n"), 0o644,
		))
	}))

	assert.Assert(t, t.Run("per-worktree HEAD is checked out on its own branch", func(t *testing.T) {
		assert.NilError(t, os.WriteFile(
			filepath.Join(wtGitDir, "HEAD"), []byte("ref: refs/heads/feature\n"), 0o644,
		))
	}))

	t.Run("detection from inside the worktree resolves slug, branch and default branch", func(t *testing.T) {
		cwd, err := os.Getwd()
		assert.NilError(t, err)
		t.Cleanup(func() { _ = os.Chdir(cwd) })
		assert.NilError(t, os.Chdir(wtDir))

		info, err := DetectFromRemote()
		assert.NilError(t, err)
		assert.Check(t, cmp.Equal(info.Slug, "gh/myorg/myrepo"))
		assert.Check(t, cmp.Equal(info.Branch, "feature"))
		assert.Check(t, cmp.Equal(info.DefaultBranch, "main"))
	})
}

// TestRefFromRemote pins the parse that resolves an integration from a remote.
// Unlike SlugFromRemote it must not reject a host CircleCI has no slug segment
// for: that is the normal case for an integration whose repositories are
// addressed by id.
func TestRefFromRemote(t *testing.T) {
	cases := []struct {
		name  string
		url   string
		want  RemoteRef
		isErr bool
	}{
		{
			name: "https",
			url:  "https://github.com/acme/web.git",
			want: RemoteRef{Host: "github.com", Owner: "acme", Repo: "web"},
		},
		{
			name: "scp-style ssh",
			url:  "git@github.com:acme/web.git",
			want: RemoteRef{Host: "github.com", Owner: "acme", Repo: "web"},
		},
		{
			name: "ssh protocol",
			url:  "ssh://git@github.com/acme/web.git",
			want: RemoteRef{Host: "github.com", Owner: "acme", Repo: "web"},
		},
		{
			name: "host with no slug form is still parsed",
			url:  "https://git.example.com/acme/web.git",
			want: RemoteRef{Host: "git.example.com", Owner: "acme", Repo: "web"},
		},
		{
			name: "without the .git suffix",
			url:  "https://git.example.com/acme/web",
			want: RemoteRef{Host: "git.example.com", Owner: "acme", Repo: "web"},
		},
		{name: "not a remote URL", url: "nonsense", isErr: true},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got, err := refFromRemote(tc.url)
			if tc.isErr {
				assert.Check(t, err != nil, "expected an error for %q", tc.url)
				return
			}
			assert.NilError(t, err)
			assert.Check(t, cmp.Equal(got, tc.want))
			assert.Check(t, cmp.Equal(got.FullName(), tc.want.Owner+"/"+tc.want.Repo))
		})
	}
}

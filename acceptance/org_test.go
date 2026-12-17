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
	"testing"

	"gotest.tools/v3/assert"
	"gotest.tools/v3/assert/cmp"
	"gotest.tools/v3/golden"

	clierrors "github.com/CircleCI-Public/circleci-cli/clikit/errors"
	"github.com/CircleCI-Public/circleci-cli/internal/testing/binary"
	testenv "github.com/CircleCI-Public/circleci-cli/internal/testing/env"
	"github.com/CircleCI-Public/circleci-cli/internal/testing/fakes"
)

// setupOrgFake registers the orgs served by GET /api/v3/orgs: a VCS-backed one
// and a standalone CircleCI org, which has no VCS provider.
//
// The same two orgs are registered as collaborations, because that is where
// their slugs come from: GET /api/v3/orgs carries none. A standalone org's slug
// is circleci/<short id>, which is not derivable from its UUID.
func setupOrgFake(t *testing.T) (*fakes.CircleCI, *testenv.TestEnv) {
	t.Helper()
	fake := fakes.NewCircleCI(t)
	fake.AddOrg("a0000000-0000-4000-8000-0000000c0002", "gh/myorg", "myorg", "github")
	fake.AddOrg("a0000000-0000-4000-8000-0000000c0003", "circleci/2V3EWrY7hKnRnfkk8cm4Ai", "standalone-org", "")
	fake.SetCollaborations(
		fakes.Collaboration{
			ID: "a0000000-0000-4000-8000-0000000c0002", Name: "myorg",
			Slug: "gh/myorg", VCSType: "github",
		},
		fakes.Collaboration{
			ID: "a0000000-0000-4000-8000-0000000c0003", Name: "standalone-org",
			Slug: "circleci/2V3EWrY7hKnRnfkk8cm4Ai", VCSType: "circleci",
		},
	)

	env := testenv.New(t)
	env.Token = testToken
	env.CircleCIURL = fake.URL()

	return fake, env
}

func TestOrgList(t *testing.T) {
	_, env := setupOrgFake(t)

	result := binary.RunCLI(t, binary.RunOpts{
		Binary:  binaryPath,
		Args:    []string{"org", "list"},
		Env:     env.Environ(),
		WorkDir: t.TempDir(),
	})

	assert.Equal(t, result.ExitCode, 0, "stderr: %s", result.Stderr)
	assert.Check(t, golden.String(result.Stdout, t.Name()+".txt"))
	assert.Check(t, golden.String(result.Stderr, t.Name()+".stderr.txt"))
}

func TestOrgList_JSON(t *testing.T) {
	_, env := setupOrgFake(t)

	result := binary.RunCLI(t, binary.RunOpts{
		Binary:  binaryPath,
		Args:    []string{"org", "list", "--json"},
		Env:     env.Environ(),
		WorkDir: t.TempDir(),
	})

	assert.Equal(t, result.ExitCode, 0, "stderr: %s", result.Stderr)

	var out []map[string]any
	assert.NilError(t, json.Unmarshal([]byte(result.Stdout), &out))
	assert.Check(t, cmp.DeepEqual(out, []map[string]any{
		{
			"id":       "a0000000-0000-4000-8000-0000000c0002",
			"name":     "myorg",
			"slug":     "gh/myorg",
			"vcs_type": "github",
		},
		{
			"id":       "a0000000-0000-4000-8000-0000000c0003",
			"name":     "standalone-org",
			"slug":     "circleci/2V3EWrY7hKnRnfkk8cm4Ai",
			"vcs_type": "",
		},
	}))
}

// TestOrgList_NoSlugsAvailable covers the org list whose supplementary slug
// lookup came back with nothing: the listing is still the answer, so it prints
// with the slug omitted rather than failing.
func TestOrgList_NoSlugsAvailable(t *testing.T) {
	fake := fakes.NewCircleCI(t)
	fake.AddOrg("a0000000-0000-4000-8000-0000000c0002", "gh/myorg", "myorg", "github")

	env := testenv.New(t)
	env.Token = testToken
	env.CircleCIURL = fake.URL()

	result := binary.RunCLI(t, binary.RunOpts{
		Binary:  binaryPath,
		Args:    []string{"org", "list", "--json"},
		Env:     env.Environ(),
		WorkDir: t.TempDir(),
	})

	assert.Equal(t, result.ExitCode, 0, "stderr: %s", result.Stderr)

	var out []map[string]any
	assert.NilError(t, json.Unmarshal([]byte(result.Stdout), &out))
	assert.Check(t, cmp.DeepEqual(out, []map[string]any{
		{
			"id":       "a0000000-0000-4000-8000-0000000c0002",
			"name":     "myorg",
			"vcs_type": "github",
		},
	}))
}

func TestOrgList_Empty(t *testing.T) {
	fake := fakes.NewCircleCI(t)

	env := testenv.New(t)
	env.Token = testToken
	env.CircleCIURL = fake.URL()

	result := binary.RunCLI(t, binary.RunOpts{
		Binary:  binaryPath,
		Args:    []string{"org", "list"},
		Env:     env.Environ(),
		WorkDir: t.TempDir(),
	})

	assert.Equal(t, result.ExitCode, 0, "stderr: %s", result.Stderr)
	assert.Check(t, cmp.Contains(result.Stderr, "No organizations found"))
}

func TestOrgCreate(t *testing.T) {
	fake := fakes.NewCircleCI(t)
	fake.SetCreateOrgResponse(map[string]any{
		"id":       "a0000000-0000-4000-8000-0000000c0009",
		"name":     "acme",
		"slug":     "circleci/9YytKzouJxzu4TjCRFqAoD",
		"vcs_type": "circleci",
	})

	env := testenv.New(t)
	env.Token = testToken
	env.CircleCIURL = fake.URL()

	result := binary.RunCLI(t, binary.RunOpts{
		Binary:  binaryPath,
		Args:    []string{"org", "create", "acme"},
		Env:     env.Environ(),
		WorkDir: t.TempDir(),
	})

	assert.Equal(t, result.ExitCode, 0, "stderr: %s", result.Stderr)
	assert.Check(t, golden.String(result.Stdout, t.Name()+".txt"))
	assert.Check(t, golden.String(result.Stderr, t.Name()+".stderr.txt"))
}

func TestOrgCreate_JSON(t *testing.T) {
	fake := fakes.NewCircleCI(t)
	fake.SetCreateOrgResponse(map[string]any{
		"id":       "a0000000-0000-4000-8000-0000000c0009",
		"name":     "acme",
		"slug":     "circleci/9YytKzouJxzu4TjCRFqAoD",
		"vcs_type": "circleci",
	})

	env := testenv.New(t)
	env.Token = testToken
	env.CircleCIURL = fake.URL()

	result := binary.RunCLI(t, binary.RunOpts{
		Binary:  binaryPath,
		Args:    []string{"org", "create", "acme", "--json"},
		Env:     env.Environ(),
		WorkDir: t.TempDir(),
	})

	assert.Equal(t, result.ExitCode, 0, "stderr: %s", result.Stderr)

	var out map[string]any
	assert.NilError(t, json.Unmarshal([]byte(result.Stdout), &out))
	assert.Check(t, cmp.DeepEqual(out, map[string]any{
		"id":       "a0000000-0000-4000-8000-0000000c0009",
		"name":     "acme",
		"slug":     "circleci/9YytKzouJxzu4TjCRFqAoD",
		"vcs_type": "circleci",
	}))
}

// TestOrgCreate_MissingName covers the argument check: a name cannot be guessed
// from anything, so the command says what is missing rather than calling the API.
func TestOrgCreate_MissingName(t *testing.T) {
	fake := fakes.NewCircleCI(t)

	env := testenv.New(t)
	env.Token = testToken
	env.CircleCIURL = fake.URL()

	result := binary.RunCLI(t, binary.RunOpts{
		Binary:  binaryPath,
		Args:    []string{"org", "create"},
		Env:     env.Environ(),
		WorkDir: t.TempDir(),
	})

	assert.Check(t, cmp.Equal(result.ExitCode, 2))
	assert.Check(t, cmp.Contains(result.Stderr, "Required argument missing: <name>"))
}

// TestOrgCreate_Rejected covers a create the API refuses, e.g. a name already
// taken. The command reports it rather than printing a half-finished success.
func TestOrgCreate_Rejected(t *testing.T) {
	fake := fakes.NewCircleCI(t)
	fake.SetCreateOrgResponse(nil)

	env := testenv.New(t)
	env.Token = testToken
	env.CircleCIURL = fake.URL()

	result := binary.RunCLI(t, binary.RunOpts{
		Binary:  binaryPath,
		Args:    []string{"org", "create", "acme"},
		Env:     env.Environ(),
		WorkDir: t.TempDir(),
	})

	assert.Check(t, cmp.Equal(result.ExitCode, 4))
	assert.Check(t, cmp.Contains(result.Stderr, "org creation not configured"))
	assert.Check(t, cmp.Contains(result.Stderr, "circleci org list"))
}

const orgGetID = "a0000000-0000-4000-8000-0000000c0002"

func runOrgGet(t *testing.T, env *testenv.TestEnv, args ...string) binary.CLIResult {
	t.Helper()
	return binary.RunCLI(t, binary.RunOpts{
		Binary:  binaryPath,
		Args:    append([]string{"org", "get"}, args...),
		Env:     env.Environ(),
		WorkDir: t.TempDir(),
	})
}

func TestOrgGet_Admin(t *testing.T) {
	fake, env := setupOrgFake(t)
	fake.SetOrgManageable(orgGetID)

	result := runOrgGet(t, env, "--org", "gh/myorg")

	assert.Equal(t, result.ExitCode, 0, "stderr: %s", result.Stderr)
	assert.Check(t, golden.String(result.Stdout, t.Name()+".txt"))
	assert.Check(t, golden.String(result.Stderr, t.Name()+".stderr.txt"))
}

func TestOrgGet_NotAdmin(t *testing.T) {
	_, env := setupOrgFake(t)

	result := runOrgGet(t, env, "--org", orgGetID)

	assert.Equal(t, result.ExitCode, 0, "stderr: %s", result.Stderr)
	assert.Check(t, golden.String(result.Stdout, t.Name()+".txt"))
	assert.Check(t, golden.String(result.Stderr, t.Name()+".stderr.txt"))
}

func TestOrgGet_JSON(t *testing.T) {
	fake, env := setupOrgFake(t)
	fake.SetOrgManageable(orgGetID)

	result := runOrgGet(t, env, "--org", "gh/myorg", "--json")

	assert.Equal(t, result.ExitCode, 0, "stderr: %s", result.Stderr)
	var out map[string]any
	assert.NilError(t, json.Unmarshal([]byte(result.Stdout), &out))
	assert.Check(t, cmp.DeepEqual(out, map[string]any{
		"id":       orgGetID,
		"name":     "myorg",
		"vcs_type": "github",
		"admin":    true,
	}))
}

func TestOrgGet_PermissionCheckFails(t *testing.T) {
	fake, env := setupOrgFake(t)
	fake.SetCanManageStatus(http.StatusBadRequest)

	t.Run("human output says unknown and warns", func(t *testing.T) {
		result := runOrgGet(t, env, "--org", "gh/myorg")

		assert.Equal(t, result.ExitCode, 0, "stderr: %s", result.Stderr)
		assert.Check(t, golden.String(result.Stdout, t.Name()+".txt"))
		assert.Check(t, golden.String(result.Stderr, t.Name()+".stderr.txt"))
	})

	t.Run("json reports admin as null", func(t *testing.T) {
		result := runOrgGet(t, env, "--org", "gh/myorg", "--json")

		assert.Equal(t, result.ExitCode, 0, "stderr: %s", result.Stderr)
		var out map[string]any
		assert.NilError(t, json.Unmarshal([]byte(result.Stdout), &out))
		assert.Check(t, cmp.Contains(out, "admin"))
		assert.Check(t, cmp.Nil(out["admin"]))
		assert.Check(t, cmp.Equal(result.Stderr, ""))
	})
}

// TestOrgGet_PermissionCheckServerError covers an admin check that fails for a
// reason other than an unsupported filter: the command must not report success
// with admin unknown.
func TestOrgGet_PermissionCheckServerError(t *testing.T) {
	fake, env := setupOrgFake(t)
	fake.SetCanManageStatus(http.StatusInternalServerError)

	result := runOrgGet(t, env, "--org", "gh/myorg")

	assert.Check(t, cmp.Equal(result.ExitCode, 4))
	assert.Check(t, cmp.Equal(result.Stdout, ""))
	assert.Check(t, cmp.Contains(result.Stderr, "API returned 500"))
}

func TestOrgGet_NotMember(t *testing.T) {
	_, env := setupOrgFake(t)

	result := runOrgGet(t, env, "--org", "a0000000-0000-4000-8000-0000000c0099")

	assert.Check(t, cmp.Equal(result.ExitCode, 5))
	assert.Check(t, cmp.Contains(result.Stderr, "You are not a member of an organization"))
}

// TestOrgGet_InfersOrgFromProject pins that --org is optional inside a
// checkout: the org is recovered from the git remote's project.
func TestOrgGet_InfersOrgFromProject(t *testing.T) {
	fake, env := setupOrgFake(t)
	fake.AddProjectBySlug("gh/myorg/myrepo", "00000000-0000-4000-8000-0000000000b1", "myrepo", orgGetID)

	dir := t.TempDir()
	initGitRepoWithRemote(t, dir, "https://github.com/myorg/myrepo")

	result := binary.RunCLI(t, binary.RunOpts{
		Binary:  binaryPath,
		Args:    []string{"org", "get", "--json"},
		Env:     env.Environ(),
		WorkDir: dir,
	})

	assert.Equal(t, result.ExitCode, 0, "stderr: %s", result.Stderr)
	var out map[string]any
	assert.NilError(t, json.Unmarshal([]byte(result.Stdout), &out))
	assert.Check(t, cmp.Equal(out["id"], orgGetID))
	assert.Check(t, cmp.Equal(out["name"], "myorg"))
}

func TestOrgList_EnvTokenRejected(t *testing.T) {
	_, env := setupOrgFake(t)
	env.Token = "expired-token"

	result := binary.RunCLI(t, binary.RunOpts{
		Binary:  binaryPath,
		Args:    []string{"org", "list"},
		Env:     env.Environ(),
		WorkDir: t.TempDir(),
	})

	assert.Check(t, cmp.Equal(result.ExitCode, clierrors.ExitAuthError))
	assert.Check(t, golden.String(result.Stderr, t.Name()+".stderr.txt"))
}

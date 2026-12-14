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

// Package onboarder orchestrates the local onboarding flow.
package onboarder

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"strings"

	tea "charm.land/bubbletea/v2"

	clierrors "github.com/CircleCI-Public/circleci-cli/clikit/errors"
	"github.com/CircleCI-Public/circleci-cli/clikit/iostream"
	"github.com/CircleCI-Public/circleci-cli/internal/apiclient"
	"github.com/CircleCI-Public/circleci-cli/internal/cmd/cmdauth"
	"github.com/CircleCI-Public/circleci-cli/internal/cmdutil"
	"github.com/CircleCI-Public/circleci-cli/internal/config"
	"github.com/CircleCI-Public/circleci-cli/internal/configgen"
	"github.com/CircleCI-Public/circleci-cli/internal/forgejoconn"
	"github.com/CircleCI-Public/circleci-cli/internal/gitremote"
	"github.com/CircleCI-Public/circleci-cli/internal/httpcl"
	"github.com/CircleCI-Public/circleci-cli/internal/org"
	"github.com/CircleCI-Public/circleci-cli/internal/projectref"
	"github.com/CircleCI-Public/circleci-cli/internal/provider"
	"github.com/CircleCI-Public/circleci-cli/internal/providerconn"
	"github.com/CircleCI-Public/circleci-cli/internal/ui"
)

type mode int

const (
	modeScan   mode = iota // generate config for a repo, then sign up
	modeSignup             // sign up only — no repo required
)

// allPushesPreset is the trigger event preset that starts a pipeline on every
// push, which is what onboard sets up.
const allPushesPreset = "all-pushes"

// defaultConfigFile is where onboard looks for, and writes, the pipeline config
// when --config-file is not given. Pipeline definitions record it relative to the
// repository root, always with forward slashes.
const defaultConfigFile = ".circleci/config.yml"

// Telemetry attributes recorded on the command_invocation event, one per step of
// the flow. Each step happens at most once per run, which is what makes them
// attributes of the invocation rather than events in their own right.
//
// One attribute per step rather than a single merged outcome: a query can
// collapse these, but a merged value could never be taken apart again.
const (
	propMode          = "onboard_mode"
	propOrgType       = "onboard_org_type"
	propSignup        = "onboard_signup_outcome"
	propProjectSetup  = "onboard_project_setup_outcome"
	propProjectFollow = "onboard_project_follow_outcome"
	// propForgejo is how a remote on a host no registry integration claims was
	// matched to Forgejo and connected. not_applicable when the run never has to
	// match a remote's host to a provider.
	propForgejo = "onboard_forgejo_outcome"
)

const (
	// notReached is the value every step attribute starts at. A single event per
	// invocation cannot express a sequence, so an absent attribute would be
	// ambiguous: it could mean the step never ran, or that it ran and said
	// nothing. Seeding every step with notReached removes the ambiguity — "the
	// flow stopped before here" reads differently from any outcome the step
	// itself reports.
	notReached = "not_reached"

	// notApplicable separates a step this organization has no equivalent of from
	// one the run stopped short of. Both would otherwise read as notReached,
	// which would make "the user dropped out" and "there was nothing to do"
	// indistinguishable — the ambiguity seeding exists to remove.
	notApplicable = "not_applicable"
)

// Options configures the onboarding flow.
type Options struct {
	ConfigPath    string
	NoBrowser     bool
	SecureStorage bool
	Scan          bool
	Signup        bool
	// Org is the organization to set the project up in, as a slug (gh/acme) or a
	// UUID. When empty the organization is auto-selected if the account has
	// exactly one, and prompted for otherwise; a session that cannot be prompted
	// is an error rather than a silent no-op, because there is nothing onboard
	// can do without one. See selectOrg.
	Org string
	// RepoID is the provider's repository ID used to wire up the first pipeline
	// definition and trigger. When empty it is resolved through the integration
	// that owns the checkout's remote; if that cannot resolve it, pipeline setup is
	// skipped with manual guidance. It is never prompted for — an opaque ID is not
	// something a user can be expected to know.
	RepoID string
	// Provider names the integration a remote on a host no registry entry claims
	// belongs to, e.g. "forgejo": one of the integrations connected in the
	// terminal.
	Provider string
	// Forgejo carries the connection values for a Forgejo remote, each prompted
	// for when empty and the session is interactive. Only read when the org has
	// no Forgejo connection yet.
	Forgejo forgejoconn.Options
	// ConfigFile is the pipeline config the first pipeline definition builds from,
	// relative to the repository root. Empty means defaultConfigFile, which is
	// generated when missing; any other path must already exist. Not to be
	// confused with ConfigPath, which is the CLI's own settings file.
	ConfigFile string
}

// configFile returns the pipeline config path the definition records, in the
// slash-separated, repository-relative form the API expects.
func (o Options) configFile() string {
	if o.ConfigFile == "" {
		return defaultConfigFile
	}
	return o.ConfigFile
}

// Run generates a starter config for a repository when it has none, and ensures
// the CLI has an authenticated CircleCI session.
func Run(ctx context.Context, dir string, opts Options) error {
	// Seed before the first thing that can fail, so even a run that resolves no
	// mode at all still reports a complete set of steps.
	for _, prop := range []string{propMode, propOrgType, propSignup, propProjectSetup, propProjectFollow, propForgejo} {
		cmdutil.SetTelemetryProp(ctx, prop, notReached)
	}

	m, err := resolveMode(ctx, opts)
	if err != nil {
		return err
	}

	cmdutil.SetTelemetryProp(ctx, propMode, modeString(m))

	if m == modeSignup {
		result, err := cmdauth.SignupIfNeeded(ctx, opts.NoBrowser, opts.SecureStorage, opts.ConfigPath)
		if err != nil {
			return err
		}
		cmdutil.SetTelemetryProp(ctx, propSignup, string(result.Outcome))
		// --signup may be run anywhere — it needs no repository — so the directory
		// has been through none of the validation below. repoDir yields "" unless it
		// really is a checkout, which keeps a run from a home directory out of
		// ~/.circleci/info.yml.
		return postSignupGuidance(ctx, repoDir(dir), opts)
	}

	dir, err = filepath.Abs(dir)
	if err != nil {
		return clierrors.New(
			"onboard.resolve_path",
			"Cannot resolve directory",
			fmt.Sprintf("Could not resolve %q to an absolute path: %s.", dir, err),
		).WithExitCode(clierrors.ExitGeneralError)
	}

	info, err := os.Stat(dir)
	if err != nil || !info.IsDir() {
		return clierrors.New(
			"onboard.path_not_found",
			"Path not found",
			fmt.Sprintf("No directory exists at %q.", dir),
		).WithSuggestions(
			"Check the path you passed and try again",
			"Omit the argument to scan the current directory",
		).WithExitCode(clierrors.ExitBadArguments)
	}

	if _, err := os.Stat(filepath.Join(dir, ".git")); err != nil {
		return clierrors.New(
			"onboard.not_a_git_repo",
			"Not a git repository",
			fmt.Sprintf("No git repository found at %q.", dir),
		).WithSuggestions(
			"Run 'git init' in the directory, then re-run 'circleci onboard'",
			"cd to a directory containing a git repository and re-run",
		).WithExitCode(clierrors.ExitBadArguments)
	}

	// Resolved before the preamble, so the preamble can say whether the config will
	// be used or written, and a bad --config-file fails before anything is asked.
	opts.ConfigFile, err = resolveConfigFile(dir, opts.ConfigFile)
	if err != nil {
		return err
	}
	configPath := filepath.Join(dir, filepath.FromSlash(opts.ConfigFile))
	_, statErr := os.Stat(configPath)
	configExists := statErr == nil

	if err := displayPreamble(ctx, dir, opts.ConfigFile, configExists); err != nil {
		return err
	}

	// A nil scan result yields the generic starter template. Onboard does not scan
	// the repository: the config only has to be valid enough for the first pipeline
	// to run, and `circleci config generate` is where stack detection belongs.
	if configExists {
		iostream.Printf(ctx, "%s Using existing config at %s\n",
			iostream.SymbolOK(ctx), configPath)
	} else if err := configgen.Generate(ctx, dir, nil); err != nil {
		return err
	}

	signupResult, err := cmdauth.SignupIfNeeded(ctx, opts.NoBrowser, opts.SecureStorage, opts.ConfigPath)
	if err != nil {
		return err
	}
	cmdutil.SetTelemetryProp(ctx, propSignup, string(signupResult.Outcome))

	return postSignupGuidance(ctx, dir, opts)
}

// resolveConfigFile turns --config-file into the repository-relative, slash-
// separated path a pipeline definition records. An empty value is the default
// location, which onboard generates a config at when it is missing. An explicit
// path is the user saying "I already have one", so it must exist and must be
// inside the repository: the pipeline reads it from the repository, not from disk.
func resolveConfigFile(dir, configFile string) (string, error) {
	if configFile == "" {
		return defaultConfigFile, nil
	}

	abs := configFile
	if !filepath.IsAbs(abs) {
		abs = filepath.Join(dir, filepath.FromSlash(configFile))
	}
	if info, err := os.Stat(abs); err != nil || info.IsDir() {
		return "", clierrors.New(
			"onboard.config_file_not_found",
			"Config file not found",
			fmt.Sprintf("No config file exists at %q.", configFile),
		).WithSuggestions(
			"Pass the path relative to the repository root",
			"Omit --config-file to use .circleci/config.yml, generating a starter config if it is missing",
		).WithExitCode(clierrors.ExitBadArguments)
	}

	// Compare real paths: the checkout and the file can be reached through
	// different symlinks (on macOS, /var is /private/var), and so can a file
	// that only appears to be inside the repository.
	rel, err := relInside(dir, abs)
	if err != nil {
		return "", clierrors.New(
			"onboard.config_file_outside_repo",
			"Config file outside the repository",
			fmt.Sprintf("%q is not a file inside the repository at %q.", configFile, dir),
		).WithSuggestions(
			"Pass a path relative to the repository root, e.g. --config-file ci/config.yml",
		).WithExitCode(clierrors.ExitBadArguments)
	}
	return filepath.ToSlash(rel), nil
}

// relInside returns path relative to dir after resolving symlinks in both, and
// an error when path is not inside dir.
func relInside(dir, path string) (string, error) {
	realDir, err := filepath.EvalSymlinks(dir)
	if err != nil {
		return "", err
	}
	realPath, err := filepath.EvalSymlinks(path)
	if err != nil {
		return "", err
	}
	rel, err := filepath.Rel(realDir, realPath)
	if err != nil {
		return "", err
	}
	if rel == "." || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
		return "", errors.New("path is outside the directory")
	}
	return rel, nil
}

// repoDir returns the root of the repository containing dir, and "" when dir is
// not inside one. A "" result disables everything that reads or writes repository
// state, which is the right behaviour when there is no repository to describe.
//
// Resolving to the root matters: run from a subdirectory, .circleci/info.yml
// belongs beside .circleci/config.yml at the top of the checkout, not wherever the
// command was invoked.
func repoDir(dir string) string {
	root, err := gitremote.RepoRootIn(dir)
	if err != nil {
		return ""
	}
	return root
}

// postSignupGuidance offers inline project creation and prints a follow-up
// message after the user has authenticated. For modern (CircleCI-native) orgs
// it continues past project creation to set up the first pipeline definition
// and trigger, so a subsequent push starts a build.
//
// dir is the checkout being onboarded, or "" when there is none. Every read of
// repository state — the git remote and .circleci/info.yml — is scoped to it, so
// that `circleci onboard <path>` describes the directory it was given rather than
// the one the process happens to be sitting in.
//
// Failures up to the point where the project exists fall through to manual
// guidance and succeed; a rejected pipeline request is a real error. See
// setupFirstPipeline.
func postSignupGuidance(ctx context.Context, dir string, opts Options) error {
	ctx = refreshConfig(ctx, opts)

	client, err := cmdutil.LoadClient(ctx)
	if err != nil {
		return stopOrFail(ctx, err)
	}

	orgs, err := org.Require(ctx, client)
	if err != nil {
		return stopOrFail(ctx, err)
	}
	selectedOrg, err := selectOrg(ctx, orgs, opts.Org)
	if err != nil {
		return err
	}
	if selectedOrg == nil {
		return stopWithGuidance(ctx)
	}

	// Which integration owns the organization decides which steps below exist at
	// all, so it is recorded as its own attribute rather than left to be inferred
	// from which step outcomes came back empty.
	cmdutil.SetTelemetryProp(ctx, propOrgType, selectedOrg.VCSType)

	appURL, _ := cmdutil.AppURL(ctx)

	// One read of the checkout's remote serves the suggested project name, the
	// integration that owns the repository, and the owner/repo its lookup needs.
	remote := detectRemote(dir)

	// Resolve a project this repository is already linked to before asking for a
	// name. On a re-run the answer would be discarded, and offering one is
	// actively misleading: the recorded slug of a standalone project carries
	// opaque IDs rather than a repository name.
	var proj *apiclient.ProjectInfo
	if selectedOrg.VCSType == "circleci" {
		proj = resolveLinkedProject(ctx, client, dir, selectedOrg.ID)
	}

	// A classic organization is never linked — resolveLinkedProject is only
	// consulted for CircleCI-native orgs — so it always lands here and shares the
	// name prompt and slug parse with the create path.
	if proj == nil {
		name := promptProjectName(ctx, remote.Repo)
		if name == "" {
			return stopWithGuidance(ctx)
		}
		vcs, orgName, err := org.ParseSlug(selectedOrg.Slug)
		if err != nil {
			return stopWithGuidance(ctx)
		}

		// A classic organization stops here: pipeline definitions and triggers are
		// CircleCI-native only, so the setup step does not exist on this path
		// rather than being one the run fell short of.
		if selectedOrg.VCSType != "circleci" {
			cmdutil.SetTelemetryProp(ctx, propProjectSetup, notApplicable)
			cmdutil.SetTelemetryProp(ctx, propForgejo, notApplicable)
			followClassicProject(ctx, client, appURL, vcs, orgName, name, opts.configFile())
			return nil
		}

		created, err := client.CreateProject(ctx, vcs, orgName, name)
		switch {
		case httpcl.HasStatusCode(err, http.StatusConflict):
			// The name is taken, which on a re-run is this checkout's own project from
			// an earlier attempt. Adopting it is what makes onboard resumable: the rest
			// of the flow skips whatever already exists, so continuing gets the user to
			// a working pipeline where stopping to fetch an ID by hand does not.
			proj = adoptExistingProject(ctx, client, dir, selectedOrg, name)
			if proj == nil {
				return nil
			}
		case err != nil:
			return stopOrFail(ctx, clierrors.New("onboard.project_create_failed",
				"Could not create the project",
				fmt.Sprintf("Creating project %q in %s failed: %s.", name, selectedOrg.Slug, err)).
				WithSuggestions(
					"Run 'circleci project create' to create it directly",
					"Check you have permission to create projects in this organization",
				).
				WithExitCode(clierrors.ExitAPIError))
		default:
			proj = created
			iostream.Printf(ctx, "%s Project created: %s\n", iostream.SymbolOK(ctx), proj.Name)
			writeProjectRef(ctx, dir, proj)
		}
	} else {
		iostream.Printf(ctx, "%s Using existing project: %s\n", iostream.SymbolOK(ctx), proj.Name)
	}

	pipelinesURL, _ := cmdutil.RunSlugURL(appURL, proj.Slug)
	iostream.Printf(ctx, "  Organization: %s\n", proj.OrganizationName)
	if pipelinesURL != "" {
		iostream.Printf(ctx, "  Pipelines: %s\n", pipelinesURL)
	}

	followProject(ctx, client, proj)

	return setupFirstPipeline(ctx, client, appURL, proj, remote, opts)
}

// selectOrg picks the organization to create the project in. A nil result with
// no error means the user was asked and declined, which callers fall back to
// manual guidance for.
//
// ref is an --org value: a slug or a UUID, matched against the organizations the
// account belongs to. An unmatched one is an error rather than a prompt — the
// user named an organization, so quietly setting up a different one is the worst
// available answer.
//
// With no ref and no way to prompt, this is an error too. The alternative is the
// behaviour this replaced: printing guidance and exiting 0, having created
// nothing, which is indistinguishable from success to every caller that is not a
// human reading stdout. onboard is exposed as an MCP tool, so that caller is
// routinely not a human.
func selectOrg(ctx context.Context, orgs []apiclient.Collaboration, ref string) (*apiclient.Collaboration, error) {
	if ref != "" {
		if match := matchOrg(orgs, ref); match != nil {
			iostream.Printf(ctx, "%s Using organization %s\n", iostream.SymbolOK(ctx), match.Slug)
			return match, nil
		}
		return nil, clierrors.New("onboard.org_not_found", "Organization not found",
			fmt.Sprintf("You are not a member of an organization matching %q.", ref)).
			WithSuggestions(orgSuggestions(orgs)...).
			WithExitCode(clierrors.ExitBadArguments)
	}

	if len(orgs) == 1 {
		iostream.Printf(ctx, "%s Using organization %s\n", iostream.SymbolOK(ctx), orgs[0].Slug)
		return &orgs[0], nil
	}
	if !iostream.IsInteractive(ctx) {
		return nil, clierrors.New("onboard.org_required", "Multiple organizations",
			"You belong to more than one organization, and this session cannot prompt for one.").
			WithSuggestions(append(
				[]string{"Pass the organization: circleci onboard --scan --org <slug>"},
				orgSuggestions(orgs)...)...).
			WithExitCode(clierrors.ExitBadArguments)
	}

	iostream.ErrPrintf(ctx, "\nLet's create your CircleCI project.\n\n")
	labels := make([]string, len(orgs))
	for i, c := range orgs {
		labels[i] = c.Slug
		if c.Name != "" && c.Name != c.Slug {
			labels[i] = fmt.Sprintf("%s (%s)", c.Slug, c.Name)
		}
	}
	idx, err := iostream.PromptSelect(ctx,
		"Which organization should this project belong to?", labels)
	if err != nil || idx < 0 {
		return nil, nil
	}
	return &orgs[idx], nil
}

// matchOrg resolves an --org value against the account's organizations. A slug
// is compared case-insensitively because a VCS slug carries the account's own
// casing (gh/CircleCI-Public), which nobody types reliably; a UUID is compared
// the same way for the same reason.
func matchOrg(orgs []apiclient.Collaboration, ref string) *apiclient.Collaboration {
	for i := range orgs {
		if strings.EqualFold(orgs[i].Slug, ref) || strings.EqualFold(orgs[i].ID, ref) {
			return &orgs[i]
		}
	}
	return nil
}

// orgSuggestions lists the account's organizations as error suggestions, capped
// so an account in dozens of them still produces a readable error.
func orgSuggestions(orgs []apiclient.Collaboration) []string {
	const maxListed = 10
	slugs := make([]string, 0, len(orgs))
	for _, o := range orgs {
		slugs = append(slugs, o.Slug)
	}
	if len(slugs) > maxListed {
		return []string{fmt.Sprintf("Your organizations: %s (and %d more — see circleci org list)",
			strings.Join(slugs[:maxListed], ", "), len(slugs)-maxListed)}
	}
	return []string{"Your organizations: " + strings.Join(slugs, ", ")}
}

// stopOrFail degrades to manual guidance for a human, and reports err to
// everyone else.
//
// Printing how to connect the repository by hand and exiting 0 is a fair answer
// for someone reading a terminal: the work is not done, but they can see that and
// they have the command that finishes it. It is the wrong answer for a program,
// which sees a zero exit and concludes onboarding succeeded. onboard is exposed
// as an MCP tool, so a program is a routine caller.
func stopOrFail(ctx context.Context, err error) error {
	if !iostream.IsInteractive(ctx) {
		return err
	}
	return stopWithGuidance(ctx)
}

// stopWithGuidance prints how to connect the repository by hand and ends the run
// successfully. Everything up to the point where the project exists is recoverable
// this way; once a request has been made and rejected, setupFirstPipeline returns a
// real error instead.
func stopWithGuidance(ctx context.Context) error {
	printManualGuidance(ctx)
	return nil
}

// promptProjectName asks for the project name, offering defaultName. It returns
// "" when no name could be determined, which callers treat as "fall back to
// manual guidance".
func promptProjectName(ctx context.Context, defaultName string) string {
	if !iostream.IsInteractive(ctx) {
		return defaultName
	}
	name, err := iostream.PromptText(ctx, "Project name", defaultName)
	if err != nil {
		return ""
	}
	if name == "" {
		return defaultName
	}
	return name
}

// detectRemote reads the origin remote of the checkout at dir. A failure yields
// the zero value rather than an error: onboard degrades to prompting for a name
// and to manual pipeline guidance.
//
// The host is what matters here rather than a project slug: the integration is
// resolved from it, and slugs exist only for the hosts CircleCI has a VCS segment
// for.
func detectRemote(dir string) gitremote.RemoteRef {
	if dir == "" {
		return gitremote.RemoteRef{}
	}
	ref, err := gitremote.DetectRemoteRefIn(dir)
	if err != nil {
		return gitremote.RemoteRef{}
	}
	return ref
}

// refreshConfig re-reads the config from disk when the cached copy carries no
// token.
//
// A fresh signup persists the token to the keyring (or the config file), but the
// *config.Config in ctx was loaded during root's bootstrap — before that write —
// so it still looks unauthenticated. Without this reload, LoadClient fails with
// auth.token_missing on the very run that just signed the user up, and the whole
// project setup degrades to manual guidance.
//
// A reload failure is not fatal: returning the unchanged ctx degrades exactly as
// it would have anyway.
func refreshConfig(ctx context.Context, opts Options) context.Context {
	if cmdutil.GetConfig(ctx).EffectiveToken() != "" {
		return ctx
	}
	cfg, err := config.Load(ctx, opts.ConfigPath, opts.SecureStorage)
	if err != nil {
		return ctx
	}
	return cmdutil.WithConfig(ctx, cfg)
}

// adoptExistingProject resolves the project that already holds name in the
// organization, records it for this checkout, and returns it so the flow can carry
// on into pipeline setup. A nil result means the caller should stop, with the
// reason already reported.
//
// The name is the only handle available: a CircleCI-native project's slug carries
// opaque IDs, so it cannot be built from what the user typed. Its UUIDs can be
// turned back into a slug though, which is what hydrates the rest of the record.
func adoptExistingProject(
	ctx context.Context,
	client *apiclient.Client,
	workDir string,
	selectedOrg *apiclient.Collaboration,
	name string,
) *apiclient.ProjectInfo {
	// Only a project this organization holds can be adopted. When it cannot be
	// resolved — the name belongs to an organization the caller cannot read, say —
	// the manual route is still the way through, so it is reported as before rather
	// than guessed at.
	existing, err := client.GetProjectByName(ctx, selectedOrg.ID, name)
	if err != nil {
		reportUnresolvedConflict(ctx, workDir, selectedOrg, name)
		return nil
	}

	proj, err := client.GetProjectInfo(ctx, existing.ID.String())
	if err != nil {
		reportUnresolvedConflict(ctx, workDir, selectedOrg, name)
		return nil
	}

	iostream.Printf(ctx, "%s Using existing project: %s\n", iostream.SymbolOK(ctx), proj.Name)
	writeProjectRef(ctx, workDir, proj)
	return proj
}

// reportUnresolvedConflict explains a name collision onboard could not resolve and
// points at the command that fixes it. The project exists but this checkout cannot
// be pointed at it without its ID.
func reportUnresolvedConflict(
	ctx context.Context, workDir string, selectedOrg *apiclient.Collaboration, name string,
) {
	iostream.ErrPrintf(ctx, "%s A project named %q already exists in %s.\n",
		iostream.SymbolWarn(ctx), name, selectedOrg.Slug)
	printLinkGuidance(ctx, workDir, selectedOrg.Slug)
}

// resolveLinkedProject returns the project recorded in .circleci/info.yml, or nil
// when this checkout has no link onboard can use.
//
// That local record is the only way to find an existing project: a CircleCI-native
// slug is "circleci/<orgID>/<projectID>" — opaque IDs, not the repository name —
// and no API maps a name to a project within an org. Resolving before creating
// keeps a re-run from attempting a create that could only conflict.
//
// A link only counts when its project belongs to orgID. A repository linked
// elsewhere — a classic VCS project being migrated to a CircleCI-native org, say —
// is ignored, so onboard sets up the organization the user actually chose. An
// unresolvable link is ignored the same way; the create path below handles
// everything a link cannot supply.
func resolveLinkedProject(ctx context.Context, client *apiclient.Client, workDir, orgID string) *apiclient.ProjectInfo {
	if workDir == "" {
		return nil
	}
	info, err := projectref.Read(workDir)
	if err != nil {
		// An absent file just means "not linked". Anything else is a file the user
		// can fix, and every other command reports it rather than proceeding as if
		// the checkout were unlinked.
		if !errors.Is(err, projectref.ErrNotFound) {
			iostream.ErrPrintf(ctx, "%s Ignoring %s: %s\n",
				iostream.SymbolWarn(ctx), projectref.FilePath, err)
		}
		return nil
	}
	// Compare the recorded org before spending a request: a link to another org is
	// rejected for free. Both IDs must be present — treating two empty strings as
	// a match would reuse a foreign project while appearing to have checked.
	if orgID == "" || (info.Organization.ID != "" && info.Organization.ID != orgID) {
		return nil
	}
	proj, err := client.GetProjectInfo(ctx, info.EffectiveSlug())
	if err != nil || proj.OrganizationID != orgID {
		return nil
	}
	return proj
}

// writeProjectRef records the new project in .circleci/info.yml so a re-run of
// onboard — and every other command in this repository — can resolve it without
// asking the user for an opaque project ID.
//
// An existing file is never overwritten. It may be committed, and it may record a
// project in another organization that this run has no mandate to replace —
// `circleci project link` itself demands --force for exactly that reason.
//
// Failure is not fatal: the project exists and setup continues using the ID
// already in hand. Only the next run loses the shortcut.
func writeProjectRef(ctx context.Context, workDir string, proj *apiclient.ProjectInfo) {
	if workDir == "" {
		return
	}
	if _, err := os.Stat(projectref.Path(workDir)); err == nil {
		iostream.ErrPrintf(ctx, "%s %s already records a different project; leaving it as it is.\n",
			iostream.SymbolWarn(ctx), projectref.FilePath)
		iostream.ErrPrintf(ctx, "  To point it at %s: circleci project link --force --project %s\n",
			proj.Name, proj.Slug)
		return
	}
	err := projectref.Write(workDir, &projectref.Info{
		Organization: projectref.Organization{ID: proj.OrganizationID, Name: proj.OrganizationName},
		Project:      projectref.Project{ID: proj.ID, Slug: proj.Slug, Name: proj.Name},
	})
	if err != nil {
		iostream.ErrPrintf(ctx, "%s Could not write %s: %s\n",
			iostream.SymbolWarn(ctx), projectref.FilePath, err)
		return
	}
	iostream.Printf(ctx, "%s Linked this repository to the project in %s\n",
		iostream.SymbolOK(ctx), projectref.FilePath)
}

// setupFirstPipeline wires up a pipeline definition and an all-pushes trigger
// for a freshly created project so the first push starts a build. It uses the
// same endpoints as `circleci pipeline create` and `circleci project trigger
// create`, with sensible zero-prompt defaults (config at .circleci/config.yml, the
// integration that owns the checkout's remote, and the repo's ID for both config
// and checkout sources).
//
// A missing prerequisite — the organization not connected to that integration, the
// repository not granted to it, a remote no integration claims — means nothing was
// attempted, so onboard prints the next step and succeeds. A request the API
// rejected is a real error: it leaves the project half-configured, and a definition
// with no trigger will never build.
func setupFirstPipeline(ctx context.Context, client *apiclient.Client, appURL string, proj *apiclient.ProjectInfo, remote gitremote.RemoteRef, opts Options) error {
	repoID, p, err := resolveRepoID(ctx, client, appURL, proj, remote, opts)
	if err != nil {
		cmdutil.SetTelemetryProp(ctx, propProjectSetup, "provider_connect_failed")
		return err
	}
	if repoID == "" {
		// No external ID, so there is nothing to attach a definition to.
		cmdutil.SetTelemetryProp(ctx, propProjectSetup, "skipped_no_repo_id")
		printManualPipelineGuidance(ctx, opts.configFile())
		return nil
	}

	def, err := ensurePipelineDefinition(ctx, client, p, proj.ID, proj.Name, repoID, remote.FullName(), opts.configFile())
	if err != nil {
		cmdutil.SetTelemetryProp(ctx, propProjectSetup, "pipeline_definition_failed")
		return clierrors.New("onboard.pipeline_definition_failed",
			"Could not set up the pipeline definition",
			fmt.Sprintf("The project was created, but its pipeline definition could not be set up: %s.", err)).
			WithSuggestions(
				"Run 'circleci pipeline create' to finish setting up the pipeline",
				"Then commit and push .circleci/ to start your first pipeline",
			).
			WithExitCode(clierrors.ExitAPIError)
	}

	if err := ensureTrigger(ctx, client, p, proj.ID, def.ID, repoID, remote.FullName()); err != nil {
		cmdutil.SetTelemetryProp(ctx, propProjectSetup, "trigger_failed")
		return clierrors.New("onboard.trigger_failed",
			"Could not set up the trigger",
			fmt.Sprintf("The pipeline definition was created, but its trigger could not be: %s.", err)).
			WithSuggestions(
				"Run 'circleci project trigger create' to finish setting up the trigger",
				"Until a trigger exists, pushing will not start a pipeline",
			).
			WithExitCode(clierrors.ExitAPIError)
	}

	cmdutil.SetTelemetryProp(ctx, propProjectSetup, "created")
	printPipelineReadyGuidance(ctx, opts.configFile())
	return nil
}

// ensurePipelineDefinition returns the pipeline definition already configured
// for the repo, or creates one. Reusing an existing definition keeps re-runs of
// onboard from creating duplicates.
func ensurePipelineDefinition(
	ctx context.Context,
	client *apiclient.Client,
	p provider.Provider,
	projectID, name, repoID, repoFullName, configFile string,
) (*apiclient.PipelineDefinition, error) {
	defs, err := client.ListPipelineDefinitions(ctx, projectID)
	if err != nil {
		// Creating blindly after a failed lookup risks a duplicate definition, so
		// report the lookup failure instead of guessing.
		return nil, err
	}
	for i := range defs {
		cs := defs[i].ConfigSource
		if cs != nil && cs.Repo != nil && cs.Repo.ExternalID == repoID {
			iostream.Printf(ctx, "%s Pipeline definition already exists: %s\n", iostream.SymbolOK(ctx), defs[i].Name)
			return &defs[i], nil
		}
	}

	def, err := client.CreatePipelineDefinition(ctx, projectID, apiclient.CreatePipelineDefinitionInput{
		Name:                 name,
		ConfigProvider:       p.Name,
		ConfigRepoID:         repoID,
		ConfigRepoFullName:   repoFullName,
		ConfigFilePath:       configFile,
		CheckoutProvider:     p.Name,
		CheckoutRepoID:       repoID,
		CheckoutRepoFullName: repoFullName,
	})
	if err != nil {
		return nil, err
	}
	iostream.Printf(ctx, "%s Pipeline definition created: %s\n", iostream.SymbolOK(ctx), def.Name)
	return def, nil
}

// ensureTrigger creates an all-pushes trigger for the pipeline definition unless
// one already exists, so re-runs of onboard don't add duplicate triggers.
//
// Only an all-pushes trigger counts. A definition carrying just a schedule or
// webhook trigger would otherwise be reported as ready, and the push onboard tells
// the user to make would build nothing.
func ensureTrigger(
	ctx context.Context,
	client *apiclient.Client,
	p provider.Provider,
	projectID, definitionID, repoID, repoFullName string,
) error {
	trigs, err := client.ListTriggers(ctx, projectID, definitionID)
	if err != nil {
		return err
	}
	for _, t := range trigs {
		if t.EventPreset == allPushesPreset {
			iostream.Printf(ctx, "%s Trigger already exists: %s\n", iostream.SymbolOK(ctx), t.EventPreset)
			return nil
		}
	}

	trig, err := client.CreateTrigger(ctx, apiclient.CreateTriggerInput{
		ProjectID:            projectID,
		PipelineDefinitionID: definitionID,
		Provider:             p.Name,
		RepoID:               repoID,
		RepoFullName:         repoFullName,
		EventPreset:          allPushesPreset,
	})
	if err != nil {
		return err
	}
	preset := trig.EventPreset
	if preset == "" {
		preset = allPushesPreset
	}
	iostream.Printf(ctx, "%s Trigger created: %s\n", iostream.SymbolOK(ctx), preset)
	return nil
}

// resolveRepoID determines the repo external ID for the pipeline definition and
// trigger, and returns it with the integration that owns the checkout's remote so
// the caller can write both without resolving it again. An explicit --repo-id wins. Otherwise it ensures the org is connected
// to the integration that owns the checkout's remote, then matches the remote
// against the repositories that connection can reach. Any failure returns "" so
// the caller degrades to manual guidance rather than prompting for an opaque ID.
//
// Only connecting a self-hosted integration returns an error: the user has been
// asked for values by then, and a rejected one has to reach them.
func resolveRepoID(
	ctx context.Context,
	client *apiclient.Client,
	appURL string,
	proj *apiclient.ProjectInfo,
	remote gitremote.RemoteRef,
	opts Options,
) (string, provider.Provider, error) {
	p, hasProvider := provider.ForHost(remote.Host)
	if hasProvider {
		cmdutil.SetTelemetryProp(ctx, propForgejo, notApplicable)
	}
	if opts.RepoID != "" {
		// Nothing is connected or looked up with an explicit ID.
		cmdutil.SetTelemetryProp(ctx, propForgejo, notApplicable)
		if !hasProvider && opts.Provider != "" {
			p, _ = provider.Lookup(opts.Provider, provider.ConfigSource)
		}
		return opts.RepoID, p, nil
	}
	if proj.OrganizationID == "" {
		return "", p, nil
	}
	fullName := remote.FullName()
	if fullName == "" {
		iostream.ErrPrintf(ctx, "%s Could not read this repository's git remote, so the pipeline was not set up.\n",
			iostream.SymbolWarn(ctx))
		return "", p, nil
	}
	// A host no integration claims may be a self-hosted instance the org connects
	// in the terminal. Anything else cannot be resolved: sending it through an
	// integration produces an install prompt that cannot help and a "grant access
	// to this repository" message that can never be satisfied.
	if !hasProvider {
		return resolveSelfHosted(ctx, client, proj.OrganizationID, remote, opts)
	}

	// Where the provider returns the browser after an install. Landing on the
	// project's own page reads as a finish line, in the browser, while the rest of
	// setup is still waiting back in the terminal, so each integration has a page
	// that says so.
	returnURL := cmdutil.InstalledURL(appURL, p.InstalledPath)

	installed, err := providerconn.EnsureConnected(ctx, client, p, proj.OrganizationID, returnURL, opts.NoBrowser)
	if err != nil {
		iostream.ErrPrintf(ctx, "%s Could not check the %s installation: %s\n", iostream.SymbolWarn(ctx), p.Short, err)
		return "", p, nil
	}
	if !installed {
		return "", p, nil
	}

	return findRepo(ctx, client, p, proj.OrganizationID, fullName), p, nil
}

// findRepo matches the remote against the repositories the org's connection to p
// can reach, returning "" with the reason reported when it cannot.
func findRepo(ctx context.Context, client *apiclient.Client, p provider.Provider, orgID, fullName string) string {
	id, err := providerconn.ResolveRepoID(ctx, client, p, orgID, fullName)
	if errors.Is(err, providerconn.ErrTooManyRepositories) {
		iostream.ErrPrintf(ctx, "%s This organization has too many repositories to find %s automatically.\n",
			iostream.SymbolWarn(ctx), fullName)
		iostream.ErrPrintf(ctx, "  Re-run with --repo-id <id> to set up the pipeline.\n")
		return ""
	}
	if err != nil {
		iostream.ErrPrintf(ctx, "%s Could not list %s repositories: %s\n", iostream.SymbolWarn(ctx), p.Short, err)
		return ""
	}
	if id == "" {
		iostream.ErrPrintf(ctx, "%s %s can't access %s yet. Grant it access to this repository, then re-run.\n",
			iostream.SymbolWarn(ctx), p.Short, fullName)
		return ""
	}

	iostream.Printf(ctx, "%s Found repository %s\n", iostream.SymbolOK(ctx), fullName)
	return id
}

// resolveSelfHosted resolves a remote on a host no registry integration claims.
// It is Forgejo when --provider says so, when the org's Forgejo connection is to
// the remote's host, or when an interactive user picks it; otherwise the user is
// told how to set the pipeline up by hand.
//
// With no Forgejo connection the user connects one here; with one to another
// instance it stops, since setup would refuse a second.
func resolveSelfHosted(
	ctx context.Context,
	client *apiclient.Client,
	orgID string,
	remote gitremote.RemoteRef,
	opts Options,
) (string, provider.Provider, error) {
	fullName := remote.FullName()
	forgejo, _ := provider.Lookup(forgejoconn.ProviderName, provider.ConfigSource)

	conns, err := client.ListProviderConnections(ctx, orgID)
	if err != nil {
		iostream.ErrPrintf(ctx, "%s Could not check this organization's connections: %s\n", iostream.SymbolWarn(ctx), err)
		cmdutil.SetTelemetryProp(ctx, propForgejo, "connections_check_failed")
		return "", provider.Provider{}, nil
	}
	conn, hasConn := forgejoconn.FindConnection(conns)
	onHost := hasConn && forgejoconn.ServesHost(conn.ProviderURL, remote.Host)

	if !onHost && opts.Provider != forgejo.Name {
		outcome, picked := "not_detected", false
		if iostream.IsInteractive(ctx) {
			outcome = "declined"
			if picked, err = pickSelfHosted(ctx, fullName); err != nil {
				return "", provider.Provider{}, err
			}
		}
		if !picked {
			cmdutil.SetTelemetryProp(ctx, propForgejo, outcome)
			printUnclaimedHost(ctx, fullName)
			return "", provider.Provider{}, nil
		}
	}

	switch {
	case onHost:
		iostream.Printf(ctx, "%s Using this organization's Forgejo connection to %s\n", iostream.SymbolOK(ctx), conn.ProviderURL)
		cmdutil.SetTelemetryProp(ctx, propForgejo, "existing")
	case hasConn:
		iostream.ErrPrintf(ctx, "%s This organization is already connected to the Forgejo instance at %s, and can connect only one.\n",
			iostream.SymbolWarn(ctx), conn.ProviderURL)
		iostream.ErrPrintf(ctx, "  %s is on %s, so the pipeline was not set up.\n", fullName, remote.Host)
		cmdutil.SetTelemetryProp(ctx, propForgejo, "other_instance")
		return "", forgejo, nil
	default:
		if _, err := forgejoconn.Connect(ctx, client, orgID, remote, opts.Forgejo); err != nil {
			cmdutil.SetTelemetryProp(ctx, propForgejo, "failed")
			return "", forgejo, err
		}
		cmdutil.SetTelemetryProp(ctx, propForgejo, "connected")
	}

	return findRepo(ctx, client, forgejo, orgID, fullName), forgejo, nil
}

// pickSelfHosted asks which self-hosted integration hosts the repository. The
// default is none of them, so a remote on some other host is one keypress from
// the manual route.
func pickSelfHosted(ctx context.Context, fullName string) (bool, error) {
	forgejo, _ := provider.Lookup(forgejoconn.ProviderName, provider.ConfigSource)
	idx, err := iostream.PromptSelectDefault(ctx,
		fmt.Sprintf("Which provider hosts %s?", fullName),
		[]string{forgejo.Short, "None of these"}, 1)
	if err != nil {
		return false, clierrors.New("onboard.provider_prompt_failed", "Provider selection failed", err.Error()).
			WithExitCode(clierrors.ExitGeneralError)
	}
	if idx < 0 {
		return false, clierrors.New("onboard.cancelled", "Onboarding cancelled", "No provider selected.").
			WithExitCode(clierrors.ExitCancelled)
	}
	return idx == 0, nil
}

// printUnclaimedHost explains that the repository's ID cannot be looked up, and
// how to set the pipeline up anyway.
func printUnclaimedHost(ctx context.Context, fullName string) {
	iostream.ErrPrintf(ctx, "%s %s is not on a provider CircleCI can look up, so its ID cannot be resolved automatically.\n",
		iostream.SymbolWarn(ctx), fullName)
	iostream.ErrPrintf(ctx, "  Re-run with --repo-id <id> to set up the pipeline.\n")
	for _, name := range provider.Names(provider.ConfigSource, provider.Provider.ConnectsInTerminal) {
		p, _ := provider.Lookup(name, provider.ConfigSource)
		iostream.ErrPrintf(ctx, "  If it is on %s, re-run with --provider %s.\n", p.Short, p.Name)
	}
}

// printPipelineReadyGuidance prints the happy-path next steps once the pipeline
// definition and trigger have been created. The pipelines URL is not repeated
// here; the caller has already printed it alongside the project details.
func printPipelineReadyGuidance(ctx context.Context, configFile string) {
	// Stage the whole directory rather than just config.yml: info.yml records the
	// project's ID, and that ID is not recoverable from its name — no API maps one
	// to the other. Committing it is what lets a fresh clone, a teammate, or a
	// later onboard run find this project instead of colliding with it.
	iostream.Printf(ctx, "\nYour project is ready! Next steps:\n")
	add := ".circleci/"
	if !strings.HasPrefix(configFile, add) {
		add += " " + configFile
	}
	iostream.Printf(ctx, "  1. git add %s\n", add)
	iostream.Printf(ctx, "  2. git commit -m \"Add CircleCI config\"\n")
	iostream.Printf(ctx, "  3. git push\n")
	iostream.Printf(ctx, "\nPushing will trigger your first pipeline.\n")
}

// printManualPipelineGuidance is the fallback when the pipeline definition or
// trigger could not be created. The project exists, so point the user at the
// commands that finish the job.
func printManualPipelineGuidance(ctx context.Context, configFile string) {
	iostream.Printf(ctx, "\nCommit %s. After your project is connected in CircleCI, pushing will start your first pipeline.\n", configFile)
	iostream.Printf(ctx, "To set up a trigger now, run 'circleci pipeline create' then 'circleci project trigger create'.\n")
}

// followProject follows the project on the CircleCI-native path, so the first
// pipeline the user is about to push reaches them: a follower is who the
// notifications for a run go to, and onboard's whole promise is that the next push
// builds. followClassicProject does the same for a classic organization, where the
// slug's segments are the org and repository names rather than opaque IDs.
//
// A failure is reported and the run continues. Following decides who hears about a
// pipeline, not whether the project has one, so it must not stand between the user
// and a working trigger. It is idempotent, which is what makes it safe on the
// re-run and adopt-existing paths, where the project may already be followed —
// possibly by a teammate who created it.
func followProject(ctx context.Context, client *apiclient.Client, proj *apiclient.ProjectInfo) {
	vcs, orgSegment, projectSegment, err := cmdutil.ParseSlug(proj.Slug)
	if err != nil {
		cmdutil.SetTelemetryProp(ctx, propProjectFollow, "skipped_bad_slug")
		return
	}

	if err := client.FollowProject(ctx, vcs, orgSegment, projectSegment); err != nil {
		iostream.ErrPrintf(ctx,
			"%s Could not follow the project, so you may not be notified about its pipelines: %s\n",
			iostream.SymbolWarn(ctx), err)
		cmdutil.SetTelemetryProp(ctx, propProjectFollow, "failed")
		return
	}

	iostream.Printf(ctx, "%s Following %s\n", iostream.SymbolOK(ctx), proj.Name)
	cmdutil.SetTelemetryProp(ctx, propProjectFollow, "followed")
}

// configFile only matters when it is not the default: onboard records a config
// path in a pipeline definition, and a classic organization has none, so a
// --config-file is reported as unused rather than silently dropped.
func followClassicProject(ctx context.Context, client *apiclient.Client, appURL, vcs, orgName, repoName, configFile string) {
	if configFile != defaultConfigFile {
		iostream.ErrPrintf(ctx, "%s onboard sets a config path only for CircleCI-native projects, so %s was not recorded.\n",
			iostream.SymbolWarn(ctx), configFile)
	}

	if err := client.FollowProject(ctx, vcs, orgName, repoName); err != nil {
		iostream.ErrPrintf(ctx, "%s Could not connect project: %s\n", iostream.SymbolWarn(ctx), err)
		cmdutil.SetTelemetryProp(ctx, propProjectFollow, "failed")
		printManualGuidance(ctx)
		return
	}

	cmdutil.SetTelemetryProp(ctx, propProjectFollow, "followed")

	slug := fmt.Sprintf("%s/%s/%s", vcs, orgName, repoName)
	iostream.Printf(ctx, "%s Project connected: %s\n", iostream.SymbolOK(ctx), repoName)
	iostream.Printf(ctx, "  Organization: %s\n", orgName)
	if pipelinesURL, err := cmdutil.RunSlugURL(appURL, slug); err == nil {
		iostream.Printf(ctx, "  Pipelines: %s\n", pipelinesURL)
	}
	iostream.Printf(ctx, "\nCommit and push .circleci/config.yml to start your first pipeline.\n")
}

func printManualGuidance(ctx context.Context) {
	iostream.Printf(ctx, "\nRun 'circleci project create' to connect this repo to CircleCI.\n")
}

// printLinkGuidance covers a project that exists in the organization but is not
// the one this checkout resolves to. No API maps a project name to its ID, so the
// ID has to come from the user — the same conclusion `circleci project link`
// reaches when it cannot resolve a slug on its own.
//
// The command is spelled out with the organization already filled in. --project is
// load-bearing: without it, link re-derives the slug from the git remote and a
// repository linked elsewhere lands straight back where it started. --force is
// added when .circleci/info.yml is present, since plain link refuses while it is.
func printLinkGuidance(ctx context.Context, workDir, orgSlug string) {
	args := "--project " + orgSlug + "/<projectID>"
	if _, err := os.Stat(projectref.Path(workDir)); err == nil {
		args = "--force " + args
	}
	iostream.Printf(ctx, "\nCopy that project's ID from its settings in CircleCI, then run:\n")
	iostream.Printf(ctx, "  circleci project link %s\n", args)
	iostream.Printf(ctx, "  circleci onboard\n")
}

func modeString(m mode) string {
	switch m {
	case modeScan:
		return "scan"
	case modeSignup:
		return "signup"
	default:
		return "unknown"
	}
}

func resolveMode(ctx context.Context, opts Options) (mode, error) {
	if opts.Scan {
		return modeScan, nil
	}
	if opts.Signup {
		return modeSignup, nil
	}

	if !iostream.IsInteractive(ctx) {
		return modeScan, nil
	}

	idx, err := iostream.PromptSelect(ctx, "What would you like to do?", []string{
		"Set up this repo on CircleCI",
		"Sign up for CircleCI",
	})
	if err != nil {
		return 0, clierrors.New(
			"onboard.mode_prompt_failed",
			"Mode selection failed",
			err.Error(),
		).WithExitCode(clierrors.ExitGeneralError)
	}
	if idx == -1 {
		return 0, clierrors.New(
			"onboard.cancelled",
			"Onboarding cancelled",
			"No mode selected.",
		).WithExitCode(clierrors.ExitCancelled)
	}

	if idx == 1 {
		return modeSignup, nil
	}
	return modeScan, nil
}

// displayPreamble shows a confirmation gate before any work begins. The prompt
// is skipped in non-interactive sessions (no TTY, CI=true, or
// CIRCLE_NO_INTERACTIVE set), in which case the caller continues without
// user input.
func displayPreamble(ctx context.Context, dir, configFile string, configExists bool) error {
	if !iostream.IsInteractive(ctx) {
		return nil
	}

	configStep := "Generate a starter " + configFile
	if configExists {
		configStep = "Use your existing " + configFile
	}

	model := ui.NewPreambleModel(
		"circleci onboard will:",
		dir,
		[]string{
			configStep,
			"Sign you up for CircleCI",
			"Create your project and connect your repository",
			"Set up your first pipeline trigger",
		},
	)
	p := tea.NewProgram(model,
		tea.WithContext(ctx),
		tea.WithInput(iostream.In(ctx)),
		tea.WithOutput(iostream.Err(ctx)),
	)
	final, err := p.Run()
	if err != nil {
		return clierrors.New(
			"onboard.preamble_failed",
			"Preamble prompt failed",
			err.Error(),
		).WithExitCode(clierrors.ExitGeneralError)
	}

	m := final.(ui.PreambleModel)
	if !m.Proceed() {
		return clierrors.New(
			"onboard.cancelled",
			"Onboarding cancelled",
			"Cancelled before setup started.",
		).WithExitCode(clierrors.ExitCancelled)
	}
	return nil
}

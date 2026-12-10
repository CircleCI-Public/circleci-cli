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

// Package update discovers whether a newer circleci release exists and, when so,
// hands the caller a notice to print after a successful command. It never blocks
// the command, corrupts piped output, or surfaces its own errors.
package update

import (
	"context"
	"fmt"
	"os"
	"regexp"
	"strconv"
	"strings"
	"time"

	goversion "github.com/hashicorp/go-version"

	"github.com/CircleCI-Public/circleci-cli/clikit/iostream"
	"github.com/CircleCI-Public/circleci-cli/internal/agent"
	"github.com/CircleCI-Public/circleci-cli/internal/config"
)

const (
	// ToolName is the value sent as filter[tool] and echoed back as the "tool"
	// attribute. It is the CLI's GitHub repository name and part of the server's
	// public contract, so it must never be derived from anything dynamic.
	ToolName = "circleci-cli"

	// releaseTagBaseURL is the GitHub release-page prefix the notice links to. The
	// tag carries a leading "v" that the endpoint's version string omits, so the
	// URL is built as releaseTagBaseURL + version. It is derived client-side from
	// the CLI's own repository rather than returned by the API, keeping the V3
	// payload free of link fields.
	releaseTagBaseURL = "https://github.com/CircleCI-Public/circleci-cli/releases/tag/v"

	// ForceEnv bypasses the TTY and dev-build gates and supplies the version to
	// treat as current. Internal test hook (double underscore); never user-set.
	ForceEnv = "__CIRCLE_UPDATE_FORCE"

	// notifyDelay is how long after publication a release stays quiet, giving the
	// package managers time to catch up. One value, every channel. Users far
	// enough behind skip it; see skipDelayBehind.
	//
	// Kept well under our (roughly daily) release cadence: a delay at or above
	// the cadence would leave the newest release perpetually inside the window,
	// so a user who is behind would never be nagged. Six hours comfortably clears
	// the observed bot-moderated propagation of the slow channels — homebrew-core
	// autobump and winget-pkgs both typically merge within ~1-6h of a release —
	// while still leaving most of each day as a nag window. A release that
	// propagates unusually slowly may be advertised a few hours early; that is
	// the accepted cost of not detecting channels (install.sh and direct-archive
	// users can fetch the latest immediately regardless).
	notifyDelay = 6 * time.Hour

	// skipDelayBehind is how far behind a user must be to skip notifyDelay: they
	// can upgrade to an older release their package manager already has, unless
	// three releases landed within notifyDelay, which hasn't happened since v1.1.0.
	skipDelayBehind = 3

	// farBehind is what versionsBehind reports across a major version bump.
	farBehind = 1000

	// CacheWindow is how often we are willing to hit the network. Matched to our
	// ~daily release cadence so the version we advertise never lags reality by
	// more than about a day: a longer window would keep pointing at a stale
	// "latest" (still a correct nag, just an out-of-date target) while a shorter
	// one would probe more often than a new release can appear.
	CacheWindow = 24 * time.Hour

	// latestTimeout bounds the fetch Latest makes when the cache is stale. Latest
	// runs in the foreground, so offline or behind a firewall it must give up fast
	// rather than hold the command; the background notifier has no such limit
	// because Finish cancels it instead.
	latestTimeout = 3 * time.Second

	// stateTimeout bounds each read or write of the local state file. Those run
	// on a context Finish cannot cancel, so a command that finishes before the
	// check reaches the cache still gets the notice; the bound stops a held lock
	// from stalling the command instead. An uncontended read takes well under a
	// millisecond; a contended one can time out and miss the notice.
	stateTimeout = 50 * time.Millisecond
)

// ReleaseInfo is the newest stable release the source reported.
type ReleaseInfo struct {
	Version     string    // semver, no leading "v" — matches main.version
	PublishedAt time.Time // zero when unknown; treated as "notify"
}

// Source returns the newest stable release, or nil if it cannot tell. proxySource
// (GET /api/v3/tool/releases) is the only implementation; see the package plan
// for the contingency it exists for.
type Source interface {
	Latest(ctx context.Context) (*ReleaseInfo, error)
}

// EffectiveVersion returns the version the check should treat as current: the
// ForceEnv override when set (test hook), otherwise version.
func EffectiveVersion(version string) string {
	if f := os.Getenv(ForceEnv); f != "" {
		return f
	}
	return version
}

// ShouldCheck reports whether this invocation may perform an update check.
//
// Agents and MCP cannot act on a prompt, and the notice must never corrupt a
// pipe — so a detected agent or a non-TTY stream silences it. No token is
// required: GET /api/v3/tool/releases serves anonymously, so unauthenticated
// users (fresh installs, config-validate-only) still get the notice. ForceEnv
// bypasses the TTY and dev-build gates for tests but not the agent/preference
// gates.
func ShouldCheck(ctx context.Context, cfg *config.Config, version string) bool {
	// CI always suppresses the notice — a CI job can't act on it. Checked before
	// the ForceEnv hook so it holds even in tests.
	if os.Getenv("CI") != "" {
		return false
	}
	if os.Getenv(ForceEnv) == "" {
		if version == "" || version == "dev" {
			return false
		}
		s := iostream.Get(ctx)
		if !s.IsTerminal() || !s.ErrIsTerminal() || !s.IsInteractive() {
			return false
		}
	}
	if !cfg.IsUpdateCheck() {
		return false
	}
	if agent.Detect() != "" {
		return false
	}
	return true
}

// ShouldFetchReference reports whether the registry may be queried for the
// command reference of an extension that is not installed. Unlike ShouldCheck
// it allows non-interactive callers, because the MCP server — never a terminal,
// always run by an agent — is the main one. It shares the update-check opt-out,
// since both are background calls to the same registry.
func ShouldFetchReference(cfg *config.Config) bool {
	return os.Getenv("CI") == "" && cfg.IsUpdateCheck()
}

// Check returns a release worth telling the user about, or nil. It refreshes
// from src at most once per CacheWindow, but evaluates notifyDelay against cached
// state on every call — so a notice suppressed by the delay appears the moment
// the delay elapses, without waiting for the next network fetch.
//
// Errors are best-effort: a contended lock or unreadable state returns nil, nil
// rather than surfacing, because an update check is the last thing that should
// ever print an error.
func Check(ctx context.Context, src Source, statePath, currentVersion string) (*ReleaseInfo, error) {
	release, ok := latestRelease(ctx, src, statePath)
	if !ok {
		return nil, nil
	}

	result := evaluate(release, currentVersion)
	iostream.DebugContext(ctx, "update check evaluated",
		"latest", release.Version,
		"current", currentVersion,
		"published_at", release.PublishedAt,
		"newer", IsNewer(release.Version, currentVersion),
		"behind", versionsBehind(release.Version, currentVersion),
		"within_delay", withinDelay(release),
		"notify", result != nil,
	)
	return result, nil
}

// Latest returns the newest stable release, or nil when none is known. It shares
// Check's cache, so it reaches the network at most once per CacheWindow, but it
// applies no notify delay: it answers "what is the newest release", not "is it
// time to tell the user". The fetch is bounded by latestTimeout so a caller that
// waits on it, unlike the background notifier, stays fast offline.
func Latest(ctx context.Context, src Source, statePath string) *ReleaseInfo {
	ctx, cancel := context.WithTimeout(ctx, latestTimeout)
	defer cancel()

	release, ok := latestRelease(ctx, src, statePath)
	if !ok {
		return nil
	}
	return &release
}

// latestRelease returns the newest release known, refreshing the cached copy from
// src when it is older than CacheWindow. ok is false when there is nothing to
// report. Failures are debug-logged and never returned.
func latestRelease(ctx context.Context, src Source, statePath string) (ReleaseInfo, bool) {
	// Locking, directory creation and (de)serialisation all live in config's
	// LoadState / SaveState now. A contended lock or unreadable state surfaces as
	// an error there; here it is best-effort — an update check is the last thing
	// that should ever block a command or print an error, so any failure is
	// debug-logged and swallowed (this is the deliberate divergence from config,
	// which returns the lock error to its caller).
	stateCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), stateTimeout)
	st, err := config.LoadState(stateCtx, statePath)
	cancel()
	if err != nil {
		iostream.DebugContext(ctx, "update check: could not load state", "err", err)
		return ReleaseInfo{}, false
	}

	stored := st.LatestRelease()
	release := ReleaseInfo{Version: stored.Version, PublishedAt: stored.PublishedAt}
	checkedAt := st.CheckedForUpdateAt()

	if checkedAt.IsZero() || time.Since(checkedAt) >= CacheWindow {
		info, ferr := src.Latest(ctx)
		if ferr != nil {
			// Transient/unexpected failure: don't write state, so the cache
			// window isn't burned and the next invocation retries.
			iostream.DebugContext(ctx, "update check: fetch failed", "err", ferr)
			return ReleaseInfo{}, false
		}

		stateCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), stateTimeout)
		defer cancel()
		werr := config.SaveState(stateCtx, statePath, func(s *config.State) error {
			s.SetCheckedForUpdateAt(time.Now())
			if info != nil {
				s.SetLatestRelease(config.Release{Version: info.Version, PublishedAt: info.PublishedAt})
			} else {
				// Recognised-but-unactionable response: clear any stale release so
				// the fresh timestamp doesn't leave us advertising an old target.
				s.SetLatestRelease(config.Release{})
			}
			return nil
		})
		if werr != nil {
			iostream.DebugContext(ctx, "update check: could not write state", "err", werr)
			return ReleaseInfo{}, false
		}
		if info == nil {
			// Recognised-but-unactionable (e.g. 400/401/403): state is written so
			// we back off for CacheWindow, but there is nothing to show.
			return ReleaseInfo{}, false
		}
		release = *info
	}

	return release, release.Version != ""
}

// evaluate decides whether release is worth a notice given the current version.
func evaluate(release ReleaseInfo, currentVersion string) *ReleaseInfo {
	if release.Version == "" {
		return nil
	}
	if !IsNewer(release.Version, currentVersion) {
		return nil
	}
	// Far enough behind, an older release is already in the package managers.
	if withinDelay(release) && versionsBehind(release.Version, currentVersion) < skipDelayBehind {
		return nil
	}
	r := release
	return &r
}

// withinDelay fails open on a zero PublishedAt, which only a malformed response produces.
func withinDelay(release ReleaseInfo) bool {
	return !release.PublishedAt.IsZero() && time.Since(release.PublishedAt) < notifyDelay
}

// versionsBehind counts from version numbers because the endpoint reports only
// the newest release. Releases are minor bumps by default, so an interleaved
// patch release can only make it undercount, which keeps the delay; an
// unparseable version reports 0 for the same reason.
func versionsBehind(latest, current string) int {
	lv, lerr := goversion.NewVersion(latest)
	cv, cerr := goversion.NewVersion(normalizeBuildVersion(current))
	if lerr != nil || cerr != nil || !lv.GreaterThan(cv) {
		return 0
	}
	l, c := lv.Segments(), cv.Segments()
	switch {
	case l[0] != c[0]:
		return farBehind
	case l[1] != c[1]:
		return l[1] - c[1]
	default:
		return l[2] - c[2]
	}
}

// gitDescribeRE matches a git-describe --long version like "1.2.3-14-gabcdef0":
// a base semver, the number of commits since that tag, the abbreviated commit
// hash, and an optional "-dirty" for uncommitted changes. task build stamps
// every source build this way; release builds never take this shape.
var gitDescribeRE = regexp.MustCompile(`^v?(\d+)\.(\d+)\.(\d+)-(\d+)-g[0-9a-f]+(?:-dirty)?$`)

// IsSourceBuild reports whether version is a git-describe version stamped by
// task build, as opposed to a release or an unstamped "dev" build.
func IsSourceBuild(version string) bool {
	return gitDescribeRE.MatchString(version)
}

// normalizeBuildVersion rewrites a git-describe version so a source build made
// after a tag sorts above that tag but below the next patch: "1.2.3-14-gabc"
// becomes "1.2.4-pre.0". This keeps builds that are already ahead of the last
// tagged release from being nagged. A build on the tag itself ("1.2.3-0-gabc")
// compares equal to it. Other version strings are returned as-is.
func normalizeBuildVersion(v string) string {
	m := gitDescribeRE.FindStringSubmatch(v)
	if m == nil {
		return v
	}
	if m[4] == "0" {
		return fmt.Sprintf("%s.%s.%s", m[1], m[2], m[3])
	}
	patch, err := strconv.Atoi(m[3])
	if err != nil {
		return v
	}
	return fmt.Sprintf("%s.%s.%d-pre.0", m[1], m[2], patch+1)
}

// IsNewer reports whether latest is a strictly greater semver than current,
// after normalising a git-describe current version.
func IsNewer(latest, current string) bool {
	current = normalizeBuildVersion(current)
	lv, lerr := goversion.NewVersion(latest)
	cv, cerr := goversion.NewVersion(current)
	if lerr != nil || cerr != nil {
		return false
	}
	return lv.GreaterThan(cv)
}

// Notifier carries a background update check. Create one with Start, then call
// Finish once the command has produced all its output.
type Notifier struct {
	cancel context.CancelFunc
	done   chan *ReleaseInfo
	forced bool
}

// Start launches an update check in the background against src. The check runs
// with a child of ctx so Finish can cancel any in-flight request.
func Start(ctx context.Context, src Source, statePath, currentVersion string) *Notifier {
	ctx, cancel := context.WithCancel(ctx)
	n := &Notifier{
		cancel: cancel,
		done:   make(chan *ReleaseInfo, 1),
		// Under the test hook the check runs to completion rather than being
		// cancelled when the (typically instant) command finishes, so the notice
		// is deterministic instead of racing the request.
		forced: os.Getenv(ForceEnv) != "",
	}
	go func() {
		info, _ := Check(ctx, src, statePath, currentVersion)
		n.done <- info
	}()
	return n
}

// Finish returns the release worth telling the user about, or nil. It cancels
// any in-flight request first (so a slow request never adds command latency) and
// then blocks until the background check settles — bounded, because the cancel
// aborts the request.
func (n *Notifier) Finish() *ReleaseInfo {
	if n == nil {
		return nil
	}
	if !n.forced {
		n.cancel()
	}
	rel := <-n.done
	n.cancel()
	return rel
}

// PrintReleaseNotice writes the update notice to stderr, blank-line padded and
// after all command output: the version transition, then the command that
// upgrades this install when upgradeCommand is known, then the new release's
// GitHub page. It is a no-op when rel is nil.
//
// The notice only prints when both Out and Err are TTYs (see ShouldCheck), so
// color is always safe here — there is no pipe to corrupt. The color helpers
// still fall back to plain text under NO_COLOR / TERM=dumb, so the message text
// is unchanged when color is disabled.
func PrintReleaseNotice(ctx context.Context, currentVersion string, rel *ReleaseInfo, upgradeCommand string) {
	if rel == nil {
		return
	}
	printNotice(ctx, "circleci", currentVersion, rel.Version)
	if upgradeCommand != "" {
		iostream.ErrPrintf(ctx, "To upgrade, please run: %s\n", upgradeCommand)
	}
	iostream.ErrPrintf(ctx, "%s\n\n", iostream.Muted(ctx, releaseURL(rel.Version)))
}

// PrintBinaryNotice writes the update notice to stderr for the given binary and version.
func PrintBinaryNotice(ctx context.Context, binaryName, installedVersion, latestVersion string) {
	printNotice(ctx, binaryName, installedVersion, latestVersion)
}

// printNotice writes the shared "a new version is available" line: a leading
// blank line to separate it from command output, then the name of the thing that
// is behind and the version transition.
func printNotice(ctx context.Context, name, currentVersion, latestVersion string) {
	iostream.ErrPrintf(ctx,
		"\n%s %s → %s\n",
		iostream.Warning(ctx, fmt.Sprintf("A new version of %s is available:", name)),
		iostream.Muted(ctx, currentVersion),
		iostream.Success(ctx, latestVersion))
}

// releaseURL returns the GitHub release page for version, tolerating a leading
// "v" that the endpoint normally strips.
func releaseURL(version string) string {
	return releaseTagBaseURL + strings.TrimPrefix(version, "v")
}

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

package root

import (
	"bytes"
	"context"
	"fmt"
	"strings"
	"unicode"

	"github.com/MakeNowJust/heredoc"
	"github.com/spf13/cobra"

	"github.com/CircleCI-Public/circleci-cli/clikit/iostream"
	"github.com/CircleCI-Public/circleci-cli/internal/update"
)

// HelpTopicAnnotation marks a command as a `circleci help <topic>` page rather
// than a real command. Topics are hidden from the command listing but are
// user-facing long-form documentation, so they are goldened like any other help
// output and exempted from the per-command help line budget. Exported because
// the golden walk in usage_test.go keys off it — a rename should break the build
// rather than silently stop covering the topics.
const HelpTopicAnnotation = "help:topic"

// agentsPointer sends AI coding agents to the agents topic. Root help prints it
// under the intro, inside the ~40 lines an agent captures, and getting-started
// repeats it. It stays out of the root command's Long, which `help reference`
// opens with, so the published reference carries it once.
const agentsPointer = "Using an AI coding agent? Run `circleci help agents` to install CircleCI's skills."

type helpTopic struct {
	name    string
	short   string
	long    string
	example string
}

var helpTopics = []helpTopic{
	{
		name:  "getting-started",
		short: "Install, authenticate, and start using circleci",
		long: heredoc.Docf(`
			%[1]scircleci%[1]s is a command-line interface to CircleCI for use in your terminal or your scripts.

			## Installation

			Pick the entry for your platform. Package managers that need their repository
			registered first list the setup command and the install command, in that order.

			macOS or Linux — Homebrew:
			%[1]s%[1]s%[1]sshell
			brew install circleci
			%[1]s%[1]s%[1]s

			Windows — WinGet:
			%[1]s%[1]s%[1]sshell
			winget install --id CircleCI.CLI
			%[1]s%[1]s%[1]s

			Linux — apt (Debian, Ubuntu, Mint, Raspberry Pi):
			%[1]s%[1]s%[1]sshell
			curl -1sLf 'https://packages.circleci.com/public/setup.deb.sh' | sudo -E bash
			sudo apt install circleci
			%[1]s%[1]s%[1]s

			Linux — rpm (Fedora, RHEL, SUSE, Amazon):
			%[1]s%[1]s%[1]sshell
			curl -1sLf 'https://packages.circleci.com/public/setup.rpm.sh' | sudo -E bash
			sudo dnf install circleci
			%[1]s%[1]s%[1]s

			Linux — Snap:
			%[1]s%[1]s%[1]sshell
			sudo snap install circleci
			sudo snap connect circleci:password-manager-service
			%[1]s%[1]s%[1]s

			Prebuilt binaries and Linux packages for every release are on the
			[releases page](https://github.com/CircleCI-Public/circleci-cli/releases), and the
			[README](https://github.com/CircleCI-Public/circleci-cli#readme) covers the
			less common cases.

			## Configuration

			Run %[1]scircleci auth login%[1]s to authenticate with your CircleCI account. You can also set the
			%[1]sCIRCLE_TOKEN%[1]s environment variable.

			## Get Running

			Run %[1]scircleci run get%[1]s to view the runs for the current project in an interactive terminal UI (TUI).

			## AI agents

			%[2]s

			## Model Context Protocol

			The CLI supports the MCP protocol. To enable it, run:

			Claude:
			%[1]s%[1]s%[1]sshell
			circleci mcp claude enable # Enable in Claude desktop
			claude mcp add-from-claude-desktop -s user # Add with current user scope
			%[1]s%[1]s%[1]s

			Cursor:
			%[1]s%[1]s%[1]sshell
			circleci mcp cursor enable
			%[1]s%[1]s%[1]s

			VS Code:
			%[1]s%[1]s%[1]sshell
			circleci mcp vscode enable
			%[1]s%[1]s%[1]s

			## Support

			Report bugs or search for existing feature requests in our
			[issue tracker](https://github.com/CircleCI-Public/circleci-cli/issues)
		`, "`", agentsPointer),
	},
	{
		name:  "agents",
		short: "Use circleci with AI coding agents: skills and MCP",
		long: heredoc.Docf(`
			CircleCI publishes skills that teach AI coding agents to use %[1]scircleci%[1]s: validate config,
			watch the run a push started, read failing logs and tests, rerun jobs and debug failed builds.
			Further skills cover config tuning, onboarding, deploys and Smarter Testing. The source is at
			<https://github.com/CircleCI-Public/skills>.

			## Claude Code

			%[1]s%[1]s%[1]sshell
			claude plugin marketplace add CircleCI-Public/skills
			claude plugin install circleci@circleci-public-skills
			%[1]s%[1]s%[1]s

			Or inside a session:

			%[1]s%[1]s%[1]stext
			/plugin marketplace add CircleCI-Public/skills
			/plugin install circleci@circleci-public-skills
			%[1]s%[1]s%[1]s

			## Codex

			%[1]s%[1]s%[1]sshell
			codex plugin marketplace add CircleCI-Public/skills
			codex plugin add circleci@circleci-skills
			%[1]s%[1]s%[1]s

			## Cursor and other agents

			The [skills](https://github.com/vercel-labs/skills) installer (Node 22.20 or later) supports
			Cursor and most other agents; %[1]s-a%[1]s names the agent. To install the CLI skill:

			%[1]s%[1]s%[1]sshell
			npx skills add CircleCI-Public/skills -a cursor --skill circleci-cli
			%[1]s%[1]s%[1]s

			%[1]s--skill%[1]s takes several names, and %[1]s--list%[1]s shows them all. Leaving %[1]s--skill%[1]s out installs
			every skill in the repository, the Chunk skills included, when an agent runs the command or
			%[1]s-y%[1]s is passed; in a terminal you pick from a list instead.

			Pass %[1]s-g%[1]s to install for your user rather than the current project. Without it, an agent
			gets the project, and a terminal asks which you want.

			Without Node, copy a skill's folder from %[1]splugins/circleci/skills/%[1]s in the repository to
			%[1]s~/.cursor/skills/<name>%[1]s, where %[1]s<name>%[1]s is the %[1]sname%[1]s in its %[1]sSKILL.md%[1]s, so
			%[1]sskills/cli%[1]s becomes %[1]scircleci-cli%[1]s.

			## MCP

			%[1]scircleci%[1]s also runs as an MCP server. Run %[1]scircleci mcp claude enable%[1]s (Claude Desktop),
			%[1]scircleci mcp cursor enable%[1]s or %[1]scircleci mcp vscode enable%[1]s. %[1]scircleci help getting-started%[1]s
			shows the extra step for Claude Code.

			## Docs for models

			- <https://cli.circleci.com/llms.txt>: install, authenticate, and links to the rest
			- <https://cli.circleci.com/llms-full.txt>: every command, flag and JSON field
		`, "`"),
	},
	{
		name:  "environment",
		short: "Environment variables that can be used with circleci",
		long: heredoc.Docf(`
			%[1]scircleci%[1]s reads the following environment variables to configure authentication, output, and
			behavior. Each takes precedence over the corresponding stored setting, so they are useful for
			scripting and CI where you want explicit, per-invocation control.

			%[1]sCIRCLE_TOKEN%[1]s: an authentication token that will be used for API requests. Setting this avoids
			being prompted to authenticate and takes precedence over previously stored credentials.

			%[1]sCIRCLE_HOST%[1]s: specify the CircleCI hostname.

			%[1]sNO_COLOR%[1]s: set to any value to avoid printing ANSI escape sequences for color output.
			The %[1]s--no-color%[1]s flag has the same effect.

			%[1]sCIRCLE_OUTPUT%[1]s: set to %[1]sjson%[1]s to request JSON data where %[1]s--json%[1]s is supported, and
			JSON errors on stderr. The default is %[1]stext%[1]s. An explicit %[1]s--output%[1]s overrides the
			environment, and an explicit %[1]s--json%[1]s or %[1]s--json=false%[1]s takes precedence over both.
			Commands that use %[1]s-o%[1]s or %[1]s--output%[1]s for a file or directory keep that meaning.

			%[1]sCIRCLE_NO_COLOR%[1]s: set to any value to disable ANSI color output, same as %[1]sNO_COLOR%[1]s.

			%[1]sCIRCLE_NO_INTERACTIVE%[1]s: set to any value to suppress all interactive prompts.

			%[1]sCI%[1]s: when set (as CI systems do), interactive prompts, the animated spinner, and update
			notifications are all disabled automatically.

			%[1]sCIRCLE_SPINNER_DISABLED%[1]s: set to any value to replace the animated spinner with plain text.

			%[1]sCIRCLE_NO_UPDATE_CHECK%[1]s: set to any value to disable checking for newer CLI and
			extension releases, and fetching the commands of official extensions that are not
			installed yet. Same effect as %[1]scircleci setting set update-check off%[1]s.

			%[1]sCIRCLE_NO_PAGER%[1]s: set to any value to print long output directly instead of through a pager.

			%[1]sPAGER%[1]s: names the pager program to send long output through (for example %[1]sless%[1]s or %[1]smore%[1]s).
			When unset, a built-in scrollable viewer is used. Set it to %[1]scat%[1]s or an empty value to disable
			paging entirely.

			%[1]sTZ%[1]s: the time zone timestamps are shown in (for example %[1]sEurope/London%[1]s). Unset, the
			system zone is used. JSON output is always in UTC.

			%[1]sCIRCLE_NO_TELEMETRY%[1]s: set to any value to disable telemetry.

			%[1]sNO_ANALYTICS%[1]s: set to any value to disable telemetry.

			%[1]sDO_NOT_TRACK%[1]s: set to any value to disable telemetry.

		`, "`"),
	},
	{
		name:  "telemetry",
		short: "Information about telemetry in circleci",
		long: heredoc.Doc(`
			circleci collects telemetry to help us understand how the CLI is being used and to improve it.

			To learn more about what data is collected, how it is used, and how to opt out, see:
			<https://circleci.com/docs/guides/toolkit/circleci-cli/#telemetry>
		`),
	},
	{
		name:  "extension-telemetry",
		short: "How extensions report telemetry attributes to the CLI",
		long: heredoc.Docf(`
			An extension can report a few attributes about its own run. The CLI adds them to the
			%[1]scommand_invocation%[1]s event it already sends for that run. This page is the contract for
			extension authors.

			## How it works

			When telemetry is on and the CLI has a registered schema for the extension, the CLI opens a
			Unix socket and puts its path in the %[1]sCIRCLE_TELEMETRY_SOCKET%[1]s environment variable. The
			extension connects to that socket, writes one JSON payload and closes the connection. The
			CLI reads the payload while the extension runs and adds the attributes it accepts to the
			event.

			When the variable is not set, the extension reports nothing and must still work. It is not
			set when telemetry is off, and when the extension has no registered schema. Never treat a
			missing variable, or a failed write, as an error.

			## Payload

			The payload is one JSON object:

			%[1]s%[1]s%[1]sjson
			{"version":1,"attributes":{"suggestions":0,"no_suggestion_reason":"saving_too_small"}}
			%[1]s%[1]s%[1]s

			* %[1]sversion%[1]s is the integer 1. Any other value rejects the whole payload.
			* %[1]sattributes%[1]s maps each short attribute name to its value.
			* A value is a whole number, a boolean, a UUID or one of the enum strings the schema lists for
			  that attribute. A UUID is 8-4-4-4-12 hex digits in either case, and the CLI records it in
			  lowercase. A number must not be negative and must be within the schema bounds.
			  A value that fails its check is dropped.

			## Limits

			* At most 20 attributes. This counts every attribute in the payload, including unknown names.
			* At most 8 KB for the whole payload.
			* An attribute name matches %[1]s^[a-z][a-z0-9_]{0,31}$%[1]s.
			* The CLI reads the payload while the extension runs, and waits at most 1 second after the
			  extension exits for the read to finish. An extension that keeps the connection open, or
			  sends nothing, does not hold up the CLI.
			* The CLI closes the connection when the payload passes 8 KB, so a later write fails.

			A payload over a limit is dropped as a whole. The CLI never changes its output or its exit
			code because of a payload.

			## Adding attributes

			The CLI decides which attributes it accepts, so the CLI changes first and the extension
			ships second.

			1. Send a change to the schema in %[1]sinternal/extschema/schema.go%[1]s in the circleci-cli
			   repository. Add an entry to the extension's %[1]sattrs%[1]s list with its short name, its
			   property name (it starts with %[1]sext_%[1]s), its kind (int, enum or bool) and the bounds or
			   the allowed values. Add the extension to %[1]sspecs%[1]s if it has no schema yet. Then
			   refresh %[1]sinternal/extschema/schema.json%[1]s with %[1]stask test -- ./internal/extschema/... -update%[1]s.
			2. Release the CLI.
			3. Ship the extension version that reports the attribute.

			An attribute that is not in the CLI's schema is dropped, so an extension that ships first
			loses its data until the CLI catches up.

			## Status

			Every extension run sets %[1]sextension_attributes_status%[1]s on the event, so you can see
			what became of the payload.

			| Status | Meaning |
			|---|---|
			| %[1]saccepted%[1]s | The payload was valid and every attribute in it was accepted. This includes an empty %[1]sattributes%[1]s object |
			| %[1]spartially_accepted%[1]s | Some attributes were accepted and some were dropped |
			| %[1]srejected%[1]s | The payload was read, but nothing was accepted: an unsupported %[1]sversion%[1]s, more than 20 attributes, or no valid attribute |
			| %[1]snot_supported%[1]s | The extension has no registered schema, or it never connected to the socket |
			| %[1]sno_payload%[1]s | The extension connected and closed without sending data |
			| %[1]sread_failed%[1]s | The payload could not be read: invalid JSON, over 8 KB, a broken connection, or no data within the wait |
			| %[1]ssetup_failed%[1]s | The CLI could not open the socket, so the extension ran without the variable |

			The event also carries %[1]sextension_version%[1]s, the installed version of the extension. The
			CLI sends it only when it is a valid semantic version with three numbers, such as %[1]s1.2.3%[1]s or
			%[1]s1.2.3-rc.1%[1]s, and omits it otherwise. The event carries %[1]sextension_help%[1]s set to true
			when the extension arguments contain %[1]s--help%[1]s or %[1]s-h%[1]s, or start with %[1]shelp%[1]s. A run that is
			not a help request does not set it.
		`, "`"),
	},
	{
		name:  "triggers",
		short: "Event source providers and event presets for project triggers",
		long: heredoc.Docf(`
			A trigger connects an event source to a pipeline definition, so that matching events
			automatically start a pipeline run. Create one with %[1]scircleci project trigger create%[1]s,
			change it with %[1]supdate%[1]s (including %[1]s--disable%[1]s to pause it) and remove it with %[1]sdelete%[1]s.

			## Providers

			The %[1]s--provider%[1]s flag names the event source. %[1]sgithub_app%[1]s is the default.

			| Provider | Event source |
			|---|---|
			| %[1]sgithub_app%[1]s | A repository in a GitHub org with the CircleCI GitHub App installed |
			| %[1]sgithub_server%[1]s | A repository on a self-hosted GitHub Enterprise Server |
			| %[1]sgithub_oauth%[1]s | A repository connected through the legacy GitHub OAuth integration |
			| %[1]sorigin%[1]s | A repository in Cursor, reached through the CircleCI Origin app |
			| %[1]sforgejo%[1]s | A repository on a Forgejo instance connected to the org |
			| %[1]swebhook%[1]s | An inbound HTTP webhook, for sources CircleCI does not integrate with directly |
			| %[1]sschedule%[1]s | A time-based schedule rather than a repository event |

			The GitHub providers and %[1]sorigin%[1]s need %[1]s--repo-id%[1]s, the repository's external ID
			as the provider knows it. %[1]swebhook%[1]s and %[1]sschedule%[1]s do not.

			%[1]sschedule%[1]s needs %[1]s--event-name%[1]s (its label), %[1]s--cron%[1]s (five fields, for example
			%[1]s"0 8 * * 1"%[1]s for Mondays at 08:00, with days and months as numbers) and both %[1]s--config-ref%[1]s and %[1]s--checkout-ref%[1]s (a branch
			or tag). %[1]s--param key=value%[1]s sets the pipeline parameters each run gets, and
			%[1]s--attribution-actor system%[1]s runs them as the CircleCI system user instead of you. The API
			takes no time zone. %[1]sproject trigger update%[1]s changes %[1]s--cron%[1]s, %[1]s--event-name%[1]s,
			%[1]s--attribution-actor%[1]s and %[1]s--param%[1]s later.

			%[1]sorigin%[1]s additionally needs %[1]s--repo-full-name%[1]s, the repository's %[1]sowner/repo%[1]s name.
			Origin addresses repositories by owner and name and offers no lookup by id, so the name
			is what resolves the repository; a name and an ID that disagree are rejected. The GitHub
			providers key repositories by ID alone and ignore the flag.

			%[1]sforgejo%[1]s takes either flag: %[1]s--repo-full-name%[1]s alone is enough, as is a numeric
			%[1]s--repo-id%[1]s. If you pass both, they must name the same repository.

			## Event presets

			The %[1]s--event-preset%[1]s flag filters which events actually start a run. Omit it to run on
			every event the provider sends.

			| Preset | Runs on |
			|---|---|
			| %[1]sall-pushes%[1]s | Every push to any branch |
			| %[1]sdefault-branch-pushes%[1]s | Pushes to the default branch only |
			| %[1]sonly-tags%[1]s | Tag pushes only |
			| %[1]sonly-branch-delete%[1]s | Branch deletions |
			| %[1]sonly-build-prs%[1]s | Pushes to branches that have an open pull request |
			| %[1]sonly-open-prs%[1]s | Pull requests being opened |
			| %[1]snon-draft-pr-opened%[1]s | Pull requests opened in a non-draft state |
			| %[1]sonly-build-pushes-to-non-draft-prs%[1]s | Pushes to non-draft pull requests |
			| %[1]sonly-ready-for-review-prs%[1]s | Pull requests marked ready for review |
			| %[1]sonly-labeled-prs%[1]s | Pull requests being labeled |
			| %[1]sonly-merged-prs%[1]s | Pull requests being merged |
			| %[1]sonly-merged-or-closed-prs%[1]s | Pull requests being merged or closed |
			| %[1]spr-comment-equals-run-ci%[1]s | A pull request comment of exactly "run-ci" |
			| %[1]spushes-to-merge-queues%[1]s | Pushes to a GitHub merge queue |

			## Custom rules

			For events no preset covers, %[1]s--rules%[1]s takes the API's rule array instead of
			%[1]s--event-preset%[1]s: inline JSON, %[1]s@file%[1]s, or %[1]s@-%[1]s for stdin. Each rule has an
			%[1]sevent_type%[1]s, an %[1]sevent_ref%[1]s and a %[1]srule%[1]s expression, for example
			%[1]s[{"event_type":"push","event_ref":"push_ref","rule":"event.branch starts-with \"release/\""}]%[1]s.
			On %[1]supdate%[1]s, %[1]s--rules%[1]s replaces every existing rule and any preset. The API
			checks the expressions and reports any it rejects.
		`, "`"),
		example: heredoc.Docf(`
			### Build every push to a GitHub App repository
			%[1]s$ circleci project trigger create --pipeline-definition-id <id> --repo-id 123456789 --event-preset all-pushes%[1]s
			### Build only tagged releases
			%[1]s$ circleci project trigger create --pipeline-definition-id <id> --repo-id 123456789 --event-preset only-tags%[1]s
			### List the triggers already attached to a pipeline definition
			%[1]s$ circleci project trigger list --pipeline-definition-id <id>%[1]s
		`, "`"),
	},
	{
		name:  "preflight-guide",
		short: "How preflight works, and its JSON event stream",
		long: heredoc.Docf(`
			%[1]scircleci preflight run%[1]s tests your working tree on CircleCI before you commit it.
			It is built for coding agents: change code, preflight it, read the failures, fix, repeat.

			## How it works

			1. The working tree — committed, staged, unstaged and untracked, minus ignored
			   files — is recorded as one commit whose parent is where HEAD forked from the
			   remote's default branch, so its diff shows everything you are changing. A
			   throwaway in-memory index is used, so HEAD, the index, the working tree and the stash
			   are never touched. When nothing differs from the fork point, that commit is
			   pushed as-is. If the default branch is unknown, the parent is HEAD.
			2. The commit is pushed to %[1]scci/preflight/<id>%[1]s on the remote (pre-push hooks are
			   not run). The push uses a built-in git client: SSH remotes authenticate through
			   ssh-agent, and git credential helpers are not used. The project's push trigger
			   starts a run for it; the project must build pushes to every branch.
			3. The run is watched. Each failed job is reported once, as soon as it is seen.
			4. At the first failed job the rest of the run is canceled; with %[1]s--no-failfast%[1]s
			   the whole run is awaited instead. Either way the branch is then deleted, unless
			   %[1]s--no-cleanup%[1]s or %[1]s--no-watch%[1]s is passed. %[1]scircleci preflight cleanup%[1]s
			   removes branches left behind.

			## Detecting a preflight in config

			Jobs see the branch name, so a step can skip work that should not run for
			uncommitted code — deploys, publishing, slow optional suites:

			%[1]s%[1]s%[1]sshell
			if [[ "$CIRCLE_BRANCH" == cci/preflight/* ]]; then echo "preflight: skipping deploy"; exit 0; fi
			%[1]s%[1]s%[1]s

			A workflow can be filtered out entirely with %[1]sbranches: { ignore: /^cci\/preflight\/.*/ }%[1]s.

			## Event stream

			With %[1]s--json%[1]s, stdout carries one JSON object per line and nothing else. Every
			object has a %[1]stype%[1]s:

			- %[1]sbranch_pushed%[1]s — %[1]spreflight_id%[1]s, %[1]sbranch%[1]s, %[1]scommit%[1]s, %[1]sbase%[1]s (the commit's parent),
			  %[1]sbase_branch%[1]s (empty when %[1]sbase%[1]s fell back to HEAD) and %[1]schanges%[1]s (false when
			  nothing differed from %[1]sbase%[1]s and %[1]scommit%[1]s is %[1]sbase%[1]s itself).
			- %[1]srun_started%[1]s — %[1]srun_id%[1]s, %[1]sproject%[1]s, %[1]sbranch%[1]s, %[1]scommit%[1]s, %[1]surl%[1]s.
			- %[1]sjob_failed%[1]s — %[1]sjob%[1]s: %[1]sid%[1]s, %[1]sname%[1]s, %[1]sworkflow_id%[1]s, %[1]sworkflow%[1]s, %[1]surl%[1]s,
			  %[1]sfailed_steps[]%[1]s (%[1]sexecution%[1]s, %[1]snum%[1]s, %[1]sname%[1]s, %[1]sexit_code%[1]s), %[1]sfailed_tests[]%[1]s
			  (%[1]sclassname%[1]s, %[1]sname%[1]s, %[1]smessage%[1]s; at most 25) and %[1]sfailed_test_count%[1]s.
			- %[1]srun_summary%[1]s — always last: %[1]srun_id%[1]s, %[1]soutcome%[1]s, %[1]sended%[1]s, %[1]sduration_ms%[1]s,
			  %[1]surl%[1]s, %[1]serrors[]%[1]s (%[1]stype%[1]s, %[1]smessage%[1]s), %[1]sfailed_jobs[]%[1]s (%[1]sid%[1]s, %[1]sname%[1]s, %[1]sworkflow%[1]s,
			  %[1]surl%[1]s), %[1]srun_canceled%[1]s, %[1]sbranch_deleted%[1]s and %[1]scleanup_error%[1]s.

			%[1]soutcome%[1]s is %[1]ssucceeded%[1]s, %[1]sfailed%[1]s or %[1]scanceled%[1]s once the run has ended; %[1]sfailing%[1]s when the
			preflight stopped at the first failed job; %[1]stimed_out%[1]s or %[1]sinterrupted%[1]s otherwise.
			Test results are read when the job fails, so a job whose results are still being
			processed may report no tests.

			Exit codes: 0 succeeded, 1 failed, 3 auth error, 4 API error, 5 no run started,
			6 canceled or interrupted, 7 config error, 8 timed out.

			## Acting on failures

			For each %[1]sjob_failed%[1]s event, start from %[1]sfailed_tests%[1]s when present, otherwise from the
			failed step's output: %[1]scircleci job output get <job.id> --step-num <num>%[1]s. Once the
			summary arrives, %[1]scircleci run get <run_id> --failure-report%[1]s prints every failed
			step's condensed output. Fix the code and run the preflight again.
		`, "`"),
		example: heredoc.Docf(`
			### Stream events and keep only failures
			%[1]s$ circleci preflight run --json | grep '"type":"job_failed"'%[1]s

			### Remove preflight branches left behind
			%[1]s$ circleci preflight cleanup --force%[1]s
		`, "`"),
	},
	{
		name:  "reference",
		short: "A comprehensive reference of all circleci commands",
	},
	{
		name:  "formatting",
		short: "Formatting options for JSON data exported from circleci",
		long: heredoc.Docf(`
			By default, the result of %[1]scircleci%[1]s commands are output in markdown text format.
			Some commands support passing the %[1]s--json%[1]s flag, which converts the output to JSON format.
			Once in JSON, the output can be further formatted according to a required formatting string by
			adding either the %[1]s--jq%[1]s or %[1]s--template%[1]s flag. This is useful for selecting a subset of data,
			creating new data structures, displaying the data in a different format, or as input to another
			command line script.

			The %[1]s--json%[1]s flag requires a comma separated list of fields to fetch. To view the possible JSON
			field names for a command omit the string argument to the %[1]s--json%[1]s flag when you run the command.
			Note that you must pass the %[1]s--json%[1]s flag and field names to use the %[1]s--jq%[1]s flag.

			The %[1]s--jq%[1]s flag requires a string argument in jq query syntax, and will only print
			those JSON values which match the query. jq queries can be used to select elements from an
			array, fields from an object, create a new array, and more. The %[1]sjq%[1]s utility does not need
			to be installed on the system to use this formatting directive. When connected to a terminal,
			the output is automatically pretty-printed. To learn about jq query syntax, see:
			<https://jqlang.github.io/jq/manual/>

		`, "`"),
		example: heredoc.Docf(`
			### Default output format
			%[1]scircleci auth me%[1]s
			%[1]s%[1]s%[1]stext
			# User
			- ID: %[1]sc257a143-1fde-4dfe-8cf9-2a85a955f1f7%[1]s
			- Name: Your Name
			- Login: username
			- Avatar URL: https://avatars.githubusercontent.com/u/9812739817239?v=4
			%[1]s%[1]s%[1]s

			### Adding the --json flag with a list of field names
			%[1]scircleci auth me --json%[1]s
			%[1]s%[1]s%[1]sjson
			{
			  "name": "Your Name",
			  "login": "username",
			  "id": "c257a143-1fde-4dfe-8cf9-2a85a955f1f7",
			  "avatar_url": "https://avatars.githubusercontent.com/u/9812739817239?v=4"
			}
			%[1]s%[1]s%[1]s

			### Adding the --jq flag and selecting a field
			%[1]scircleci auth me --json --jq '.login'%[1]s
			%[1]s%[1]s%[1]stext
			username
			%[1]s%[1]s%[1]s
		`, "`"),
	},
}

func newCmdHelpTopic(ht helpTopic, initConfig func(cmd *cobra.Command) (func(), error), notice *updateNotice) *cobra.Command {
	cmd := &cobra.Command{
		Use:         ht.name,
		Short:       ht.short,
		Long:        ht.long,
		Example:     ht.example,
		Hidden:      true,
		Annotations: map[string]string{HelpTopicAnnotation: "true"},
	}

	cmd.SetUsageFunc(func(c *cobra.Command) error {
		cleanup, err := initConfig(c)
		if err != nil {
			return err
		}
		cleanup()

		ctx := c.Context()
		return helpTopicUsageFunc(ctx, c)
	})

	cmd.SetHelpFunc(func(c *cobra.Command, _ []string) {
		var notifier *update.Notifier
		cleanup, err := initConfig(c)
		if err == nil {
			cleanup()
			notifier = notice.startForHelp(c)
		}
		ctx := c.Context()
		helpTopicHelpFunc(ctx, c)
		notice.finish(ctx, notifier, true)
	})

	return cmd
}

func helpTopicHelpFunc(ctx context.Context, command *cobra.Command) {
	var md bytes.Buffer
	_, _ = fmt.Fprintf(&md, "# %s\n", topicTitle(command.Name()))
	md.WriteString(command.Long)
	if command.Example != "" {
		_, _ = fmt.Fprintf(&md, "\n\n## Examples\n")
		_, _ = fmt.Fprint(&md, command.Example)
	}

	iostream.PrintMarkdown(ctx, md.String())
}

func helpTopicUsageFunc(ctx context.Context, command *cobra.Command) error {
	iostream.ErrPrintf(ctx, "Usage: circleci help %s", command.Use)
	return nil
}

// topicTitle turns a topic's command name into a display heading: hyphens
// become spaces and only the first letter is capitalized, so "getting-started"
// reads as "Getting started" (single-word topics are unaffected).
func topicTitle(name string) string {
	name = strings.ReplaceAll(name, "-", " ")
	if name == "" {
		return name
	}
	r := []rune(name)
	r[0] = unicode.ToUpper(r[0])
	return string(r)
}

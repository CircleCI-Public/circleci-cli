# CircleCI CLI v1

A new CircleCI CLI built from scratch in Go + Cobra, targeting exemplary CLI design.

> **Branch context:** `main` is the active v1 rewrite. `v0` is the legacy CLI that ships
> today. These are independent codebases — `main` does not import from `v0`. All new feature
> work happens on `main`; `v0` receives only critical fixes.

---

## Critical rules — read before writing any command

These are the eight design decisions that must not be violated. The first seven exist
because the current circleci CLI got them wrong, and this project exists to fix them; the
eighth exists because the rest of the guidance is worthless if nobody opens it.

**1. Every data-returning command gets `--json` with field enumeration in `--help`.**
No exceptions. Consistent JSON coverage is the #1 differentiator between a scripting
tool and an interactive-only tool. Use the output helper in `internal/output`.

**2. Use the structured error type in `clikit/errors`. Never `fmt.Errorf` in handlers.**
Every error must have: `code`, `title`, `message`, `suggestions[]`, `ref` (doc URL).
Exit code constants live in `clikit/errors/exitcodes.go` — always use those, never raw integers.

**3. Never import from the existing circleci-cli.**
This project is a clean rewrite. Importing from the old CLI would carry forward the design
debt we are explicitly replacing. If you need similar functionality, reimplement it here.

**4. `circleci config` = pipeline YAML. `circleci setting` = CLI tool config.**
This naming is non-negotiable. `circleci config validate` validates pipeline YAML.
`circleci setting set token <value>` manages the API token. Never mix these.

**5. Maximum 2 levels of command nesting. If you go to 3, add an alias.**
`circleci context secret set` = fine (2 levels under root).
`circleci job artifacts <n>` = 3 levels → `circleci artifacts` exists as the top-level alias.
The alias is the *primary* user-facing command; the deep path is a thin wrapper that calls into
the same business logic. The alias lives in `internal/cmd/<alias>/` as a full command, not a
Cobra alias string. Four levels must never occur — restructure or alias down to 2.

**6. Every command needs `Use`, `Short`, `Long` (heredoc), and `Example` (heredoc, 3+ examples).**
Examples are "by far the most-read section of help text." Use `github.com/MakeNowJust/heredoc`
for all multi-line strings. No blank `Long` descriptions.

**7. `--help` must fit 40 lines.** Agents capture only the first ~40 lines, so anything below
that is invisible. Usage, Arguments, the complete flag table and 3+ examples all go inside the
budget; `Long` is what yields. Enforced per command by `TestHelp` in
`internal/cmd/root/usage_test.go` — see [agents/03-help-and-documentation.md](agents/03-help-and-documentation.md)
for how to trim.

**8. Open the guideline file before writing the code it governs.**
The table below maps a kind of work to the file that governs it. It is not a reading list to
consult when something looks unclear — a row is a precondition: if you are about to do the
thing on the left, you read the file on the right *first*. Read the file, not its headings; the
rules are in the prose. Inferring a convention from neighbouring code instead is how the wrong
pattern spreads — several files in this tree predate a rule and are marked as such. Two rules
are enforced by tests rather than by review: `TestHelp` in `internal/cmd/root/usage_test.go`
(rule 7) and `internal/conventions` (the testing rules). A green build is not evidence you
followed the others.

---

## Domain terminology

**Runner resource classes are never "slugs".** A runner resource class such as
`my-namespace/my-resource-class` is a compound key (namespace + name), not a slug. In runner
commands, call it the **resource class** or the **fully qualified resource class** everywhere:
help text, flag descriptions, error messages, JSON field docs, code comments, identifiers and
tests. Org and project slugs (`gh/myorg`, `gh/myorg/myrepo`) are unaffected and stay "slug".

---

## Design guidelines

The normative design guidelines live in [`agents/`](agents/README.md). **Read the linked file
before you write the code it governs** — not after, and not only at review time. Each line below
is a trigger: if you are about to do the thing on the left, open the file on the right first
(rule 8 above). Every `agents/` file opens with its rules in short form, so its first screen is
enough to know what binds you; the rest of the file is the reasoning and the examples.

| If you are about to… | Read first |
|---|---|
| Open a PR / finish any command | [agents/checklist.md](agents/checklist.md) |
| Write any command at all | [agents/02-basics.md](agents/02-basics.md) — the non-negotiable basics: arg parsing, exit codes, stdout vs stderr |
| Name a command, or weigh a UX trade-off | [agents/01-philosophy.md](agents/01-philosophy.md) — the 9 core principles |
| Write `Short`, `Long`, or `Example` help text | [agents/03-help-and-documentation.md](agents/03-help-and-documentation.md) |
| Print to stdout/stderr, add `--json`, use color | [agents/04-output.md](agents/04-output.md) |
| Return an error or pick an exit code | [agents/05-errors.md](agents/05-errors.md) |
| Add a flag or positional argument | [agents/06-arguments-and-flags.md](agents/06-arguments-and-flags.md) |
| Add a prompt, spinner, or TUI flow | [agents/07-interactivity.md](agents/07-interactivity.md) |
| Add or restructure a subcommand | [agents/08-subcommands.md](agents/08-subcommands.md) |
| Write or change **any** test — including one test in a file of many | [agents/14-testing.md](agents/14-testing.md) |
| Write an implementation plan into `agents/` | [agents/plan-template.md](agents/plan-template.md) |

Consult when the topic comes up: [agents/09-robustness.md](agents/09-robustness.md) ·
[agents/10-configuration-and-env.md](agents/10-configuration-and-env.md) ·
[agents/11-naming-and-distribution.md](agents/11-naming-and-distribution.md) ·
[agents/12-analytics.md](agents/12-analytics.md) ·
[agents/13-extensibility.md](agents/13-extensibility.md)

---

## Package structure

### Repository layout

```
cmd/circleci/main.go      Entry point. Cobra bootstrap + top-level error handling.
                          (Lives under cmd/circleci/ so `go install .../cmd/circleci`
                          produces a binary named `circleci`, not `circleci-cli`.)
cmd/ci/                   Release-time helper programs run from the Taskfile's ci: tasks:
                          release (the release PR — see RELEASE.md), packagecloud,
                          cloudsmith, virustotal. Never shipped.
acceptance/               Acceptance tests — exec the compiled binary against fake servers.
                          acceptance/live is the exception: anonymous calls against the
                          real circleci.com, opt-in (task ci:live), run by CI on a schedule.
agents/                   Design guidelines (normative — see above).
clikit/                   Terminal I/O + presentation layer — its own Go module, published
                          for extension authors (below).
share/                    Shipped man pages + bash/zsh completions.
packaging/                Distribution packaging assets: deb copyright, Docker Hub overview.
Dockerfile{,.alpine}      The published container images (cimg/base and Alpine variants).
tools/                    Standalone build tooling — its own Go module.
docs/                     Hugo website, blog posts, terminal demo recordings.
internal/                 Everything else (below).
```

### `clikit/` — the published presentation layer

A **separate Go module** (`github.com/CircleCI-Public/circleci-cli/clikit`) holding what an
extension needs to look like the CLI: `iostream`, `errors`, `ui`, `ui/components`, `ui/theme`,
`mdtable`, `jq`, `jsoncolor`, `browser`, `closer`, `telemetry`. It is `go get`-able, so it cannot live under
`internal/` and must not import from it — the dependency only ever runs CLI → clikit.

The root `go.mod` carries `replace github.com/CircleCI-Public/circleci-cli/clikit => ./clikit`, so
the CLI **always** builds against the working copy, never a published version. Never remove that
replace; the `require` line's version is a placeholder it makes unreachable.

Three constraints when editing `clikit`:

- **Nothing in `clikit` may import `internal/`.** If a change needs CircleCI domain knowledge
  (API client, config, git remote), it belongs in `internal/`.
- **No CLI framework in `clikit`** — no cobra, kong, urfave/cli or `flag`, in the code or in
  `go.mod`; a depguard rule enforces it. `iostream.New` takes a plain `iostream.Options`, and
  `internal/iostreamcobra` is the only place cobra and `clikit` meet.
- **`clikit` must build against *upstream* charm libraries**, with no `replace` of its own — a
  dependency module's replaces are ignored, so anything fork-only breaks every consumer's `go get`.
  `glamour.WithTableFitContent()` is the live example: `iostream.Options.MarkdownOptions` carries
  it and `internal/cmd/root` passes it in. Inject fork-only behaviour from the CLI the same way.

`clikit` is not covered by `./...` from the repo root. `task test`, `task check` and `task fix`
already run both modules; by hand, name the module path
(`github.com/CircleCI-Public/circleci-cli/clikit/...`) or `cd clikit` first.

**Releasing.** A release is made by merging the release PR — see [RELEASE.md](RELEASE.md). Go resolves a module in a subdirectory only from a `clikit/vX.Y.Z` tag — the CLI's
own `vX.Y.Z` tag does nothing for it. `task ci:tag-clikit`, the last step of `ci:release`, pushes
that tag on every release, mirroring the CLI version, so `clikit/v1.0.123` is the clikit that
shipped in `v1.0.123`. It must stay **last**: with two tags on one commit
`git describe --tags --abbrev=0` returns the `clikit/…` one, and that is how goreleaser picks the
current tag — tagging any earlier would stamp `clikit/v1.0.123` into every download URL and
package template.

### `internal/cmd/` — one package per top-level command

Thin Cobra wrappers only. Parse flags, get `iostream.Streams` from the command, call into a
business logic package, return errors. **No business logic here.** No global state, no
`os.Stdout` writes in production code.

Some package names are prefixed to avoid colliding with a stdlib or domain package of the same
name (`internal/cmd/config` is `package cmdconfig`; likewise `cmdauth`, `cmdenv`, `cmdonboard`).

```
internal/cmd/
├── root/                 Root command, global flags, help topics, `help reference`, man pages.
├── api/                  circleci api <endpoint> — raw API escape hatch.
├── artifacts/            circleci artifacts — top-level alias, primary user-facing command.
├── certificate/          circleci certificate upload/list/delete — iOS code signing certs.
├── cmdauth/              circleci auth login/logout/me/id/signup.
├── completion/           circleci completion <shell>.
├── config/               circleci config validate/process/pack/generate.
├── context/              circleci context create/delete/get/list/open + secret + restriction.
├── deploy/               circleci deploy init/list/open.
├── dlc/                  circleci dlc purge — top-level alias for project dlc purge.
├── env/                  circleci env subst.
├── envvar/               circleci envvar list/set/delete — alias for project env.
├── extension/            circleci extension install/remove + dispatch to circleci-* binaries.
├── feedback/             circleci feedback — send feedback about the CLI to CircleCI.
├── job/                  circleci job get/open/output/artifacts/resource-usage (deep path
│                         for artifacts).
├── my/                   circleci my runs.
├── namespace/            circleci namespace create/delete/get/rename.
├── onboard/              circleci onboard — guided first-run project setup.
├── orb/                  circleci orb init/create/list/get/source/pack/process/validate/
│                         publish/diff/unlist/*-category.
├── org/                  circleci org list/setting.
├── pipeline/             circleci pipeline create/list/run.
├── policy/               circleci policy push/diff/fetch/decide/eval/logs/settings/test.
├── preflight/            circleci preflight run/cleanup — run the working tree through CI.
├── project/              circleci project create/get/list/follow/link/open + env/dlc/
│                         setting/trigger.
├── run/                  circleci run trigger/get/list/watch/cancel/open.
├── runner/               circleci runner resource-class/token/instance/fleet/config/open.
├── setting/              circleci setting list/set/unset — CLI tool config (see rule 4).
├── setup/                circleci setup — hidden, legacy v0 compatibility only.
├── signingconfig/        circleci signing-config create/list/delete.
├── step/                 circleci step halt.
├── testresult/           circleci testresult get/list.
├── version/              circleci version.
└── receivetelemetry/     Hidden. Background subprocess that forwards events to Segment.
```

`circleci mcp` is **not** in this tree — it is generated from the Cobra command tree by
`ophis` and wired up in `root.go`. Adding a command automatically exposes it as an MCP tool.

### `internal/<domain>/` — business logic

Non-trivial logic lives here, not in `internal/cmd/`. Commands import these packages; never
the reverse.

```
internal/
├── artifacts/            Listing and downloading job artifacts.
├── configcmd/            Backs circleci config validate/process/pack.
├── configgen/            Renders pipeline YAML from a reposcan.Result and writes it to disk.
├── deployinit/           Scans and patches .circleci/config.yml to add deploy marker steps.
├── extension/            Plugin mechanism — discovers circleci-* binaries on PATH.
├── extschema/            Schema for each extension's telemetry attributes: checks a payload,
│                         exports schema.json for the extension release gate.
├── extsocket/            Private Unix socket the CLI listens on before an extension starts,
│                         and reads one bounded JSON payload from after it exits.
├── githubapp/            CircleCI GitHub App install detection + browser install flow.
├── gitremote/            Resolves project slug + branch. Prefers .circleci/info.yml, then
│                         falls back to parsing the git remote URL.
├── iossigning/           Reads and base64-encodes certs / provisioning profiles.
├── jobssh/               Waits for a job rerun with SSH to print its ssh command and
│                         parses it (backs workflow rerun --ssh).
├── onboarder/            Orchestrates the local onboarding flow.
├── orbinit/              Scaffolds a new orb project from the Orb-Template repo.
├── org/                  Shared organization operations (slug/ID resolution).
├── pack/                 Merges a directory tree of YAML files into one document.
├── preflight/            Snapshots the working tree to a cci/preflight/<uuid> branch (go-git,
│                         never touching HEAD/index), watches the run the push
│                         starts, and emits the preflight event stream.
├── projectref/           Reads/writes .circleci/info.yml — the per-checkout project record
│                         that survives repository renames and standalone projects.
├── reposcan/             Detects language stack, container image, and setup commands.
│                         Used by `config generate`; `onboard` does not scan.
└── run/                  Run-level operations (watch, failure context).
```

### `internal/` — platform and shared infrastructure

```
internal/
├── cmdutil/              Shared command helpers: AddJSONFlag/WriteJSON, API client
│                         construction, project resolution, app URLs, GroupRunE, telemetry.
├── iostreamcobra/        Adapts a *cobra.Command to clikit/iostream.Options. The only
│                         place cobra and clikit meet — see the clikit section above.
├── config/               Read/write ~/.config/circleci/config.yml (XDG standard).
├── keyring/              OS keychain storage for the API token.
├── apiclient/            CircleCI REST API client. Injected via constructor; tests pass
│                         a custom http.RoundTripper to intercept requests.
│                         v3 endpoints type id fields (format: uuid in the spec) as
│                         uuid.UUID, not string — e.g. RunV3.ID, ProjectRef.ID/OrgID.
│                         Stringify with .String() at call sites that need a string.
├── httpcl/               Minimal HTTP client with JSON defaults and retries.
├── oauth/                Client side of the CircleCI OAuth 2.0 Authorization Code + PKCE
│                         flow, with Pushed Authorization Requests.
├── ui/                   The CircleCI-specific full-screen Bubble Tea flows: login, orb init,
│                         run get, run filter, onboarding preamble. The generic prompts and
│                         widgets they compose live in clikit/ui and clikit/ui/components.
├── termrender/           Replays captured terminal output for docs/demos.
├── telemetry/            Segment event sender + background delegate + receiver/.
├── agent/                Detect() — identifies the calling AI agent / MCP host so telemetry
│                         attributes tool-call subprocesses correctly.
├── installmethod/        Detect(): how the running binary was installed (homebrew, snap,
│                         winget, …), worked out from its path. Reported in telemetry.
│                         UpgradeCommand(): the matching upgrade command, shown in the
│                         update notice and `version --json`.
├── buildinfo/            AgeDays(): days since the commit the binary was built from.
├── bulkhead/             Runs a slice of work with bounded parallelism.
└── conventions/          Tests enforcing this repo's own house rules (currently the testing
                          rules from agents/14-testing.md), with allowlists naming the files
                          that predate them. No production code.
```

`iostream`, `errors`, `mdtable`, `jq`, `jsoncolor`, `browser`, `closer`, `ui/components` and
`ui/theme` used to live here; they are now in [`clikit/`](#clikit--the-published-presentation-layer).

### `internal/testing/` — test helpers

Not compiled into the production binary.

```
internal/testing/
├── binary/               BuildBinary() + RunCLI() for acceptance tests.
├── env/                  TestEnv: isolated home dir + environment for each test.
├── fakes/                Fake HTTP servers (Chi-based) for API endpoints.
├── fakesegment/          Fake Segment service for telemetry assertions.
├── httprecorder/         Records HTTP requests for later assertion.
│   ├── chirecorder/      Middleware wiring a recorder into Chi routers used in fakes.
│   └── httpnetrecorder/  Same, for plain net/http handlers.
└── logger/               Request-logging middleware for fake servers.
```

---

## Environment variables

**Run `circleci help environment` for the authoritative user-facing list.** That topic — defined
in `internal/cmd/root/help_topic.go` — is the source of truth, so adding a user-facing variable
means updating it, not just this table. Own variables use the `CIRCLE_` prefix; where a
cross-tool standard already exists (`NO_COLOR`, `DO_NOT_TRACK`, `PAGER`, XDG) we honour it.

Never read these with `os.Getenv` from a command. Auth/host/telemetry go through
`internal/config`; anything about the terminal (color, interactivity, spinner, pager) goes
through `iostream.Streams`.

**User-facing** — this table mirrors `circleci help environment`, in the same order:

| Variable | Purpose | Read in |
|---|---|---|
| `CIRCLE_TOKEN` | API token. Takes precedence over the stored token. (`CIRCLE_CLI_TOKEN` = legacy alias, checked second) | `config.EffectiveToken()` |
| `CIRCLE_HOST` | CircleCI host (default `https://circleci.com`). Takes precedence over the stored host | `config.EffectiveHost()` |
| `NO_COLOR` | no-color.org standard — always respected. Same effect as `--no-color` | `iostream` |
| `CIRCLE_NO_COLOR` | Disable ANSI color, same as `NO_COLOR` | `iostream` |
| `CIRCLE_NO_INTERACTIVE` | Suppress all interactive prompts | `iostream` |
| `CI` | Set by CI systems. Implies non-interactive (so: no prompts, no spinner) **and** disables telemetry | `iostream`, `config` |
| `CIRCLE_SPINNER_DISABLED` | Replace the animated spinner with plain text | `iostream` |
| `CIRCLE_NO_UPDATE_CHECK` | Disable checking for newer CLI and extension releases, and fetching the command reference of official extensions not yet installed. Same as `setting set update-check off` | `config.IsUpdateCheck()` |
| `CIRCLE_NO_PAGER` | Print long output inline instead of through a pager | `iostream` |
| `PAGER` | Pager program for long output. Unset → built-in scrollable viewer; `cat` or empty → paging off | `iostream` |
| `TZ` | Time zone for timestamps in human output. JSON is always UTC | Go runtime (`time.Local`), via `cmdutil.DisplayTime` |
| `CIRCLE_NO_TELEMETRY` | Disable telemetry | `config` |
| `NO_ANALYTICS` | Disable telemetry (cross-tool standard) | `config` |
| `DO_NOT_TRACK` | Disable telemetry (cross-tool standard) | `config` |

**Read from the environment but not documented in the help topic:**

| Variable | Purpose | Read in |
|---|---|---|
| `CIRCLECI` | Set inside a CircleCI job. Suppresses the `TERM=dumb` color opt-out, because CircleCI sets `TERM=dumb` on every job but its log viewer renders ANSI fine | `iostream` |
| `TERM` | `TERM=dumb` disables color — except inside CircleCI (see `CIRCLECI` above) | `iostream` |
| `XDG_CONFIG_HOME` | Config dir base (default `~/.config`) → `<base>/circleci/config.yml` | `config` |
| `XDG_DATA_HOME` | Data dir base (default `~/.local/share`) → `<base>/circleci/extensions` | `config` |
| `XDG_STATE_HOME` | State dir base → `<base>/circleci/state.yml` (update-check bookkeeping) and `<base>/circleci/extension-references/` (registry command references for official extensions not yet installed). When unset: `%LocalAppData%\circleci` on Windows, else `~/.local/state/circleci` — mirrors GitHub CLI's `config.StateDir` | `config` |

**Set by the CLI for child processes — read these, don't set them:**

| Variable | Purpose |
|---|---|
| `CIRCLE_MCP` | Set to `1` on the `mcp start`/`mcp stream` server so `agent.Detect()` reports `mcp/<agent>` in every tool-call subprocess. Scoped to the server commands so `mcp <editor> enable` isn't misattributed |
| `CIRCLE_TOKEN`, `CIRCLE_HOST`, `CIRCLE_TELEMETRY_ENABLED`, `CIRCLE_DEVICE_ID`, `CIRCLE_USER_ID`, `CIRCLE_VCS_TYPE`, `CIRCLE_PROJECT_USERNAME`, `CIRCLE_PROJECT_REPONAME`, `CIRCLE_PROJECT_ID`, `CIRCLE_BRANCH`, `CIRCLE_DEFAULT_BRANCH` | Passed to extension subprocesses (`internal/extension/manifest.go`). Project/branch values are best-effort — absent outside a linked checkout; `CIRCLE_USER_ID` is absent when logged out |
| `CIRCLE_TELEMETRY_SOCKET` | Path of the Unix socket where an extension with a registered attribute schema reports its telemetry attributes. Set only when telemetry is on and the extension has a schema; an inherited value is removed otherwise. Never logged (`internal/extension/telemetry.go`) |
| `__CIRCLE_TELEMETRY_WRITE_KEY`, `__CIRCLE_TELEMETRY_ENDPOINT` | Passed to the hidden `receive-telemetry` subprocess. Double-underscore = internal, never user-set |

**Development and test overrides — not documented to users:**

| Variable | Purpose |
|---|---|
| `CIRCLE_DEBUG` | `CIRCLE_DEBUG=1` logs HTTP requests to stderr (`internal/apiclient`) |
| `CIRCLE_TELEMETRY_ENDPOINT` | Redirect telemetry to a fake Segment server |
| `CIRCLE_EXTENSION_HOST` | Override the extension registry host |
| `CIRCLE_ORB_TEMPLATE_URL` | Override the Orb-Template source for `orb init` |
| `CIRCLE_LOGIN_TIMEOUT` | Duration string overriding the `auth login` browser-flow timeout |
| `CIRCLE_SHA_WAIT_MS` | Shortens how long `run watch` waits for a SHA to appear, and `preflight run` for its run to start |
| `CIRCLE_PREFLIGHT_ID` | Fixes the UUID `preflight run` uses for its branch, so tests can register its run in advance |
| `__CIRCLE_UPDATE_FORCE` | Bypasses the update notifier's TTY/dev-build gates and supplies the version to treat as current (`internal/update`). Double-underscore = internal, never user-set |
| `CIRCLE_LIVE_TESTS` | `CIRCLE_LIVE_TESTS=1` runs `acceptance/live`, which calls circleci.com with no token. Off by default; `task ci:live` sets it. Read by the test, not the CLI |
| `CIRCLE_LIVE_HOST` | Points `acceptance/live` at another host — staging, or a local server answering 401 to check the tests can fail. Read by the test, not the CLI |
| `__CIRCLE_INSTALL_METHOD` | Makes `installmethod` report the named install method (e.g. `homebrew`) instead of detecting it, so acceptance tests can check each upgrade command. Double-underscore = internal, never user-set |

---

## Exit codes

Defined in `clikit/errors/exitcodes.go`. Document new codes there before using them.

| Code | Constant | Meaning |
|---|---|---|
| 0 | `ExitSuccess` | Command succeeded |
| 1 | `ExitGeneralError` | Unclassified error |
| 2 | `ExitBadArguments` | Invalid arguments or flags |
| 3 | `ExitAuthError` | Missing or invalid API token |
| 4 | `ExitAPIError` | CircleCI API returned 4xx/5xx |
| 5 | `ExitNotFound` | Requested resource does not exist |
| 6 | `ExitCancelled` | Operation cancelled by user (Ctrl+C) |
| 7 | `ExitValidationFail` | Config or policy validation failed |
| 8 | `ExitTimeout` | Operation timed out |

---

## Committing

Write plain imperative subject lines. Do **not** use conventional commit prefixes (`feat:`, `fix:`, `chore:`, etc.).

Good: `Implement config validate/process/pack`
Bad: `feat(config): implement config validate/process/pack`

When addressing CI failures or PR feedback, squash / amend the previous commit so that branches / PRs only contain a single
commit.

---

## Common commands

`task <name>` runs a Taskfile target. Run `task --list-all` to see every target; the ones you
will use day to day:

```sh
task test        # all tests (unit + acceptance), root module + clikit, -race -count=1, gotestsum
task check       # all static checks: lint (both modules), license headers, mod-tidy, release-check
task fix         # auto-fix what `task check` flags: fmt, license, mod-tidy, lint --fix
task build       # build the circleci binary to dist/circleci
```

All three cover both Go modules. `clikit` is separate, so `./...` does not reach it — `task test`
names it by module path and `task lint:clikit` / `task fmt:clikit` run inside its directory.

`task test` passes `-count=1`, so results are never cached. This matters for acceptance tests:
they exec a freshly-built binary as a subprocess (`internal/testing/binary` runs `go build` at
test time), and `go test` only cache-keys on the acceptance package's direct Go imports — not on
everything that went into that binary — so without `-count=1` a change to a package the binary
uses but the test does not import could leave a stale green result. `task test` avoids that
for you; no need to add the flag yourself.

**Running a subset.** Everything after `--` is passed through to `go test` (the `CLI_ARGS`
var). Use this to target one package or one test instead of the whole tree:

```sh
task test -- ./internal/config/...             # one package
task test -- -run TestValidate ./...           # one test by name
task test -- ./acceptance/... -update          # regenerate golden files (never hand-write them)
task test -- ./internal/cmd/root/... -update   # refresh the help/usage goldens after changing any help text
task test -- github.com/CircleCI-Public/circleci-cli/clikit/iostream   # a clikit package
```

Note the last one: passing `CLI_ARGS` replaces the default patterns, so a relative path only ever
selects root-module packages. `clikit` packages must be named by module path — `./clikit/...` is
rejected as outside the main module.

That last one matters here: `internal/cmd/root/testdata/help/` holds a golden `--help` capture
for every command in the tree, so touching a `Short`/`Long`/`Example` or adding a flag updates
dozens of files. Run it with `-update` and commit the regenerated goldens alongside the change.

**Smoke tests** (compile-and-run without building a binary):

```sh
go run ./cmd/circleci --help             # basic smoke test
NO_COLOR=1 go run ./cmd/circleci --help  # verify color is disabled
CI=true go run ./cmd/circleci --help     # verify CI mode (non-interactive, no telemetry)
```

Dev tools (golangci-lint, gotestsum, gosimports) are pinned via the `tool` directive in
`go.mod` and invoked as `go tool <name>` — no separate install step needed.

---

## When adding a new command

1. If business logic is non-trivial, create `internal/<domain>/` first and put it there.
   Commands import business logic packages; never the reverse.
2. Create `internal/cmd/<group>/<verb>.go` — thin Cobra wrapper:
   - `Use`, `Short`, `Long` (heredoc), `Example` (heredoc, 3+ examples)
   - Get `iostream.Streams` via `iostream.FromCmd(cmd)`
   - Parse flags, call into the business logic package, return errors
3. If the command returns data: declare a typed output struct, enumerate JSON fields in
   `Long`. Wire `--json` using `encoding/json` directly for now.
4. If the command mutates state: add `--force` for destructive ops; `--dry-run` where
   preview is useful.
5. All errors via `clikit/errors` — never raw strings or `fmt.Errorf` in handlers.
6. Wire the command into `internal/cmd/<group>/<group>.go` and into `internal/cmd/root/root.go`.
7. If nesting would reach 3 levels, create a top-level alias command in `internal/cmd/<alias>/`
   that is the primary user-facing entry point. The deep path becomes a thin wrapper.
8. Add acceptance tests in `acceptance/<verb>_test.go`:
   - `TestMain` in `acceptance/acceptance_test.go` builds the binary once
   - Use `binary.RunCLI(t, args, env.Environ(), dir)` to invoke it
   - Use `fakes.NewCircleCI(t)` for a fake API server; set `env.CircleCIURL = fake.URL()`
   - Assert on `result.ExitCode`, `result.Stdout`, `result.Stderr`

## When adding a new command group

1. Create `internal/cmd/<group>/` with `<group>.go` (the group parent command).
2. Add individual verb files alongside it.
3. Register the group in `internal/cmd/root/root.go`.
4. Add `internal/<domain>/` for any shared business logic.
5. Set `RunE: cmdutil.GroupRunE` and `FParseErrWhitelist: cobra.FParseErrWhitelist{UnknownFlags: true}`
   on the group command. Without this, unknown subcommands silently show help and exit 0 (looks like
   success), and unknown flags after an unknown subcommand produce a misleading "unknown flag" error
   instead of "unknown command".

---

## Testing conventions

Acceptance tests live in `acceptance/` and run the real compiled binary against fake HTTP
servers. This catches integration issues that unit tests miss (flag wiring, exit codes,
output formatting).

**Structure of an acceptance test:**
```go
func TestXxx(t *testing.T) {
    fake := fakes.NewCircleCI(t)       // starts fake server, registers t.Cleanup
    fake.AddPipeline(id, payload)      // populate before any requests
    fake.AddStaticFile("/path", body)  // ditto for download tests

    env := testenv.New(t)              // isolated home dir
    env.Token = "testtoken"
    env.CircleCIURL = fake.URL()       // point CLI at fake

    result := binary.RunCLI(t, []string{"pipeline", "get", id}, env.Environ(), t.TempDir())

	// soft assertions for maximum discovery with assert.Check
    assert.Check(t, cmp.Equal(result.ExitCode, 0))
    assert.Check(t, golden.String(result.Stdout, t.Name()+".txt"))
    assert.Check(t, golden.String(result.Stderr, t.Name()+".stderr.txt"))
}
```

**Fake server rules:**
- All routes are registered in `NewCircleCI` before the server starts. Never add routes
  after the server is running — gin's router tree is not safe for concurrent modification.
- `AddStaticFile` populates an in-memory map served by a pre-registered wildcard route.
- All mutable fake state is protected by `sync.RWMutex` — reads in handlers use RLock,
  writes in Add* methods use Lock.
- `BuildBinary()` returns `(string, error)`; on error `TestMain` exits 0 (skip) not 1
  (fail), so a broken build doesn't mask unrelated test failures.

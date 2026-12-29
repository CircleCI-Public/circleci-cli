# circleci-cli

This is CircleCI's command-line application.

[Documentation](https://cli.circleci.com/reference/) |
[Code of Conduct](./CODE_OF_CONDUCT.md) |
[Contribution Guidelines](./CONTRIBUTING.md) |

[![CircleCI](https://circleci.com/gh/CircleCI-Public/circleci-cli.svg?style=shield)](https://circleci.com/gh/CircleCI-Public/circleci-cli)
[![GitHub release](https://img.shields.io/github/tag/CircleCI-Public/circleci-cli.svg?label=latest)](https://github.com/CircleCI-Public/circleci-cli/releases)
[![GoDoc](https://img.shields.io/badge/godoc-reference-blue.svg)](https://godoc.org/github.com/CircleCI-Public/circleci-cli)
[![License](https://img.shields.io/badge/license-MIT-red.svg)](./LICENSE)

`circleci` is CircleCI's official command line tool. It is an agent-friendly CLI that brings CI runs, jobs,
configuration, and other CircleCI features to the terminal right where you're already working.

<p align="center">
  <a href="./docs/demos/run-get.svg">
    <img alt="output of freeze command, Haskell code block" src="./docs/demos/run-get.svg" width="800" />
  </a>
</p>

The CLI is supported for users on [circleci.com](https://circleci.com) and CircleCI server; with support for macOS,
Windows, and Linux.

## Installation

Install the CLI via one of the following package managers:

#### Homebrew

```shell
brew install circleci
```

#### WinGet
```shell
winget install --id CircleCI.CLI
```

#### Snap

```shell
sudo snap install circleci
sudo snap connect circleci:password-manager-service
```

#### Debian

Debian packages are hosted at `packages.circleci.com` for various operating systems including:

- [Debian](https://www.debian.org/)
- [Raspberry Pi](https://www.raspberrypi.com/)
- [Ubuntu Linux](https://ubuntu.com/)

To install packages, you can quickly setup the repository automatically:

```shell
curl -1sLf 'https://packages.circleci.com/public/setup.deb.sh' | sudo -E bash
```

**or** you can manually configure it yourself before installing packages:
```shell
apt-get install -y debian-keyring  # debian only
apt-get install -y debian-archive-keyring  # debian only
apt-get install -y apt-transport-https
# For Debian Stretch, Ubuntu 16.04 and later
keyring_location=/usr/share/keyrings/circleci-deps-public-archive-keyring.gpg
# For Debian Jessie, Ubuntu 15.10 and earlier
keyring_location=/etc/apt/trusted.gpg.d/circleci-deps-public.gpg
curl -1sLf 'https://packages.circleci.com/public/gpg.B3F71F41836351D6.key' |  gpg --dearmor >> ${keyring_location}
curl -1sLf 'https://packages.circleci.com/public/config.deb.txt?distro=ubuntu&codename=xenial&component=main' > /etc/apt/sources.list.d/circleci-deps-public.list
sudo chmod 644 ${keyring_location}
sudo chmod 644 /etc/apt/sources.list.d/circleci-deps-public.list
apt-get update
```
*Note: Please replace ubuntu, xenial and main above with your actual operating system (distribution and distribution release/version) and components (based on what's in this repository).*

Then install:
```shell
sudo apt install circleci
```

#### RedHat

RPM packages are hosted at `packages.circleci.com` for various operating systems including:

- [Amazon Linux 2](https://aws.amazon.com/amazon-linux-2/)
- [CentOS](https://www.centos.org/)
- [Fedora](https://fedoraproject.org/)
- [Red Hat Enterprise Linux](https://www.redhat.com/en/technologies/linux-platforms/enterprise-linux)
- [openSUSE](https://www.opensuse.org/)
- [SUSE](https://www.suse.com/)


For most RPM based distributions (RHEL, CentOS, Fedora, SUSE), you can quickly setup the repository automatically:

```shell
curl -1sLf 'https://packages.circleci.com/public/setup.rpm.sh' | sudo -E bash
```

**or** manual Yum setup (RHEL, CentOS, Amazon Linux):
```shell
yum install yum-utils pygpgme

rpm --import 'https://packages.circleci.com/public/gpg.B3F71F41836351D6.key'
curl -1sLf 'https://packages.circleci.com/public/config.rpm.txt?distro=el&codename=7' > /tmp/circleci-deps-public.repo
yum-config-manager --add-repo '/tmp/circleci-deps-public.repo'
yum -q makecache -y --disablerepo='*' --enablerepo='circleci-deps-public'
```
*Note: Please replace el and 7 above with your actual distribution/version and use Wildcards when enabling multiple repos.*

**or** manual DNF setup (Fedora):
```shell
dnf install yum-utils pygpgme

rpm --import 'https://packages.circleci.com/public/gpg.B3F71F41836351D6.key'
curl -1sLf 'https://packages.circleci.com/public/config.rpm.txt?distro=fedora&codename=29&dnf_version=5' > /tmp/circleci-deps-public.repo
dnf config-manager addrepo --from-repofile='/tmp/circleci-deps-public.repo'
dnf -q makecache -y --disablerepo='*' --enablerepo='circleci-deps-public' --enablerepo='circleci-deps-public-source'
```

*Note: Please replace fedora and 29 above with your actual distribution/version.*

Then install:
```shell
dnf install circleci
```

or:
```shell
yum install circleci
```

## Setup

### Login
Run the following command to login to the CircleCI CLI:
```shell
circleci auth login
```

### AI agents (skills)
CircleCI publishes [skills](https://github.com/CircleCI-Public/skills) that teach AI coding agents
to use the CLI: validate config, watch a run, read failing logs and tests, and rerun jobs.
`circleci help agents` prints the same steps.

Claude Code:
```shell
claude plugin marketplace add CircleCI-Public/skills
claude plugin install circleci@circleci-public-skills
```

Or inside a session:
```text
/plugin marketplace add CircleCI-Public/skills
/plugin install circleci@circleci-public-skills
```

Codex:
```shell
codex plugin marketplace add CircleCI-Public/skills
codex plugin add circleci@circleci-skills
```

Cursor and other agents, with the [skills](https://github.com/vercel-labs/skills) installer
(Node 22.20 or later). `-a` names the agent. To install the CLI skill:
```shell
npx skills add CircleCI-Public/skills -a cursor --skill circleci-cli
```

`--skill` takes several names, and `--list` shows them all. Leaving `--skill` out installs every
skill in the repository, the Chunk skills included, when an agent runs the command or `-y` is
passed; in a terminal you pick from a list instead. Pass `-g` to install for your user rather
than the current project.

Without Node, copy a skill's folder from `plugins/circleci/skills/` in the skills repository to
`~/.cursor/skills/<name>`, where `<name>` is the `name` in its `SKILL.md`, so `skills/cli`
becomes `circleci-cli`.

### Model Context Protocol (MCP)
The CLI supports the MCP protocol. To enable it, run:

Claude:
```shell
circleci mcp claude enable # Enable in Claude desktop
claude mcp add-from-claude-desktop -s user # Add with current user scope
```

Cursor:
```shell
circleci mcp cursor enable
```

VS Code:
```shell
circleci mcp vscode enable
```

## Development

### Local

This repository makes use [Task](https://taskfile.dev/#/) which can be installed (on MacOS) with:

```
$ brew install go-task/tap/go-task
```

Most other tools referenced in the `Taskfile.yml` are managed by the go.mod tool section.

See the full list of available tasks by running `task -l`, or, see the [Taskfile.yml](./Taskfile.yml) script.

```sh
# Run all static checks
task check
# Auto-fix static checks
task fix
# Run all the tests
task test

# Run the quick tests
task test -- -short ./...
# Run the quick tests for one package
task test -- -short ./internal/...

# Format all the code
task fmt
# Apply license headers
task license
# Tidy go.mod
task mod-tidy
```

#### Build from source

Clone the repository, use the Go version required by [go.mod](./go.mod),
and run `task build` from the checkout root. The build task writes
`dist/circleci` by default.

`go install github.com/CircleCI-Public/circleci-cli/cmd/circleci@main`
is not supported by the current module layout: `go.mod` contains
`replace` directives, including the local `./clikit` module. Go's
[version-suffixed install rules](https://go.dev/ref/mod#go-install)
reject such replacements. Building from the checkout preserves them.

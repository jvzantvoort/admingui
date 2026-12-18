# admingui

[![CI](https://github.com/jvzantvoort/admingui/actions/workflows/ci.yml/badge.svg)](https://github.com/jvzantvoort/admingui/actions/workflows/ci.yml)
[![CodeQL](https://github.com/jvzantvoort/admingui/actions/workflows/codeql.yml/badge.svg)](https://github.com/jvzantvoort/admingui/actions/workflows/codeql.yml)
[![Release](https://img.shields.io/github/v/release/jvzantvoort/admingui?include_prereleases)](https://github.com/jvzantvoort/admingui/releases)

A desktop workbench for recurring DevOps tasks: group tasks into projects, run them in the
background, and follow their structured logging, stage status and history.

Status: early development. See [docs/DESIGN.md](docs/DESIGN.md) for the design.

## Using admingui

Start `admingui`. **Help > User guide** explains everything: projects, tasks,
parameters, runs, logs and history, the command line, and how to write tasks in bash or
Python. To try it quickly, run `admingui init-example` and choose **Projects > Reload**;
to make your own project, choose **Projects > New project**.

## Building

Requires Go (see `go.mod`) and the Fyne/GLFW build dependencies. On RHEL/Fedora:

```sh
make deps-check   # lists any missing packages and the dnf command to install them
make build        # build/admingui        (X11; also runs on Wayland through XWayland)
make build-wayland  # build/admingui-wayland (native Wayland)
make test
make install      # into ~/.local by default; override with PREFIX=
```

Run `make help` for all targets and `admingui help` for the subcommands.

## Installing a release

Releases ship an RPM and a tarball for x86_64 and aarch64, built and tested on
AlmaLinux 10 (RHEL 10). Both contain the X11 build (`admingui`) and the native Wayland
build (`admingui-wayland`).

```sh
sudo dnf install ./admingui-<version>-1.x86_64.rpm
sha256sum -c SHA256SUMS --ignore-missing                              # checksums
gh attestation verify admingui-<version>-1.x86_64.rpm -R jvzantvoort/admingui  # provenance
```

## Development

`make ci` runs what CI checks: `go.mod` tidiness, formatting, `go vet`, golangci-lint
(`.golangci.yml`), the tests with the race detector, and govulncheck.

GitHub Actions:

- **CI** (`ci.yml`): on every pull request and push to `main`, and weekly. Lint (also of
  the workflows, with actionlint), tests with the race detector and coverage on Ubuntu,
  build and test on AlmaLinux 10, and govulncheck.
- **CodeQL** (`codeql.yml`): security analysis of the Go code and the workflows.
- **Release** (`release.yml`): on a tag `vX.Y.Z` (or `vX.Y.Z-rc1` for a pre-release),
  builds and tests on AlmaLinux 10 for both architectures, then publishes the RPMs,
  tarballs, `SHA256SUMS` and a signed build provenance attestation as a GitHub release
  with generated notes. Running it by hand builds the packages without publishing.
- **Dependabot**: weekly updates for Go modules and the actions, which are pinned by
  commit.

To release: `git tag -a v0.1.0 -m "admingui 0.1.0" && git push origin v0.1.0`.

## For task authors

Everything a task author needs is built into the binary:

```sh
admingui init-example                  # install the example project "hello"
admingui init-task <project> <task>    # create a task from the template
admingui contract                      # the task contract: environment, files, exit status
admingui lib                           # the bash helper library (tasks get it as $ADMINGUI_LIB)
admingui schema [name]                 # JSON Schemas for every file format
admingui validate <project> [task]     # check a project or task
```

`make install` also installs the schemas, the helper library, the examples and
`TASK_CONTRACT.md` under `$PREFIX/share/admingui/`.

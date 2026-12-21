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
to make your own project, choose **Projects > New project**. With Copier installed in
`~/.cache/admingui/venv`, configure template sources in `config.yaml` and use
**Projects > Add task…** to create tasks from them.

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

The latest release is [v0.4.0](https://github.com/jvzantvoort/admingui/releases/tag/v0.4.0).
It needs RHEL 10 or a compatible distribution (built and tested on AlmaLinux 10), on x86_64
or aarch64, with an X11 or Wayland desktop.

Install the RPM straight from the release; `dnf` installs the libraries it needs:

```sh
sudo dnf install https://github.com/jvzantvoort/admingui/releases/download/v0.4.0/admingui-0.4.0-1.$(uname -m).rpm
```

This installs two builds, plus a desktop entry:

- `admingui`: X11, and also works on Wayland through XWayland;
- `admingui-wayland`: native Wayland.

Run `admingui init-example` to install an example project, then start `admingui`. To
upgrade later, install the newer RPM the same way. To uninstall, run
`sudo dnf remove admingui`.

### Verifying a download

Each release has a `SHA256SUMS` file and a signed build provenance attestation for every
file. The attestation shows that the file was built from the release's tag by this
repository's release workflow.

```sh
gh release download v0.4.0 -R jvzantvoort/admingui -p "admingui-0.4.0-1.$(uname -m).rpm" -p SHA256SUMS
sha256sum -c SHA256SUMS --ignore-missing
gh attestation verify "admingui-0.4.0-1.$(uname -m).rpm" -R jvzantvoort/admingui
sudo dnf install "./admingui-0.4.0-1.$(uname -m).rpm"
```

### Tarball

The tarballs (`admingui-v0.4.0-linux-amd64.tar.gz`, `-arm64`) contain the same files
under `usr/local`. Unlike the RPM, they don't pull in the runtime libraries, so install
those first:

```sh
sudo dnf install libX11 libXcursor libXi libXinerama libXrandr libXxf86vm libglvnd-glx \
  mesa-libGL libwayland-client libwayland-cursor libwayland-egl libxkbcommon
sudo tar -xzf admingui-v0.4.0-linux-amd64.tar.gz -C /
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

To release: `git tag -a vX.Y.Z -m "admingui X.Y.Z" && git push origin vX.Y.Z`.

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

`aglog`, installed next to `admingui`, writes a task's log records and status from any
language (tasks get its path as `$ADMINGUI_AGLOG`); the bash helper library is built on
it. Run `aglog help` for its commands.

The GUI task creator uses Copier sources from `~/.config/admingui/config.yaml`:

```yaml
sources:
  - name: bash
    url: gh:jvzantvoort/admingui-task-bash
```

Install Copier into `~/.cache/admingui/venv/bin/copier`. **Projects > Add task…** always
asks for `task_id`, `task_name` and `task_description`, fills in `project_name`, and asks
the other questions of the source's `copier.yml`.

`make install` installs `aglog` next to `admingui`, and the schemas, the helper library,
the examples and `TASK_CONTRACT.md` under `$PREFIX/share/admingui/`.

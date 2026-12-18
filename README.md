# admingui

A desktop workbench for recurring DevOps tasks: group tasks into projects, run them in the
background, and follow their structured logging, stage status and history.

Status: early development. See [docs/DESIGN.md](docs/DESIGN.md) for the design.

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

## For task authors

The JSON Schemas for every file format (task definition, settings, log record, status,
run metadata) are built into the binary:

```sh
admingui schema            # list them
admingui schema status     # print one
```

`make install` also installs them under `$PREFIX/share/admingui/schemas/`.

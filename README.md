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

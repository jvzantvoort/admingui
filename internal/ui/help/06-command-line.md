# Command line

Everything except the window itself also works from a terminal. `admingui` without a
command opens the GUI; `admingui help` lists the commands.

## Running and following tasks

```
admingui run [--wait] [-p KEY=VALUE]... <project> <task>
```

Starts a run in the background and prints its run folder. `-p` sets a parameter; repeat
it for more. With `--wait`, it follows the log and exits with the task's exit status (130
if the run was cancelled).

```
admingui run --wait -p WHO=Ada -p TIMES=2 hello greet
```

```
admingui logs [-f] [--attrs] <run folder>
```

Prints a run's log; `-f` follows it until the run ends; `--attrs` adds the attributes.

```
admingui cancel <run folder>
```

Stops a run, as **Stop** does.

```
admingui history [-n N] <project> <task>
```

Lists a task's runs, newest first (20 by default, `-n 0` for all): run ID, start time,
state, exit status, duration and parameters. A run's folder is
`PROJ_CACHE_DIR/<task>/<run ID>`, by default `~/.cache/admingui/<project>/<task>/<run ID>`;
`logs` and `cancel` take that folder.

## Housekeeping

```
admingui prune [--keep N] [--dry-run] [project [task]]
```

Deletes old run folders (logs and status), keeping the newest `N` finished runs per task
(default: `ui.history_keep`, 200). Artifacts are never deleted. Try `--dry-run` first.

```
admingui reindex
```

Rebuilds the run index from the run folders, for example after you moved or deleted run
folders by hand.

## Checking configuration

```
admingui validate [project [task]]
```

Checks all projects, one project or one task, and shows the folders and settings they
resolve to.

The GUI equivalent of `init-task` is **Projects > Add task…**. It uses the Copier
sources configured in `~/.config/admingui/config.yaml` and the Copier executable at
`~/.cache/admingui/venv/bin/copier`.

## For task authors

```
admingui init-example [name]   # install an example project (default: hello)
admingui init-task [--name NAME] <project> <task>
admingui contract              # the task contract
admingui lib                   # the bash helper library
admingui schema [name]         # the JSON Schemas of the file formats
admingui version
```

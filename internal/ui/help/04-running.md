# Running tasks

## Starting a run

Select a task, fill in its form and press **Run**. A field with an invalid value is
marked, and the run does not start until it is fixed.

Every run gets:

- its own supervisor process, which keeps it going when admingui is closed;
- its own bash, in a new process group, with the project's environment file sourced;
- a run folder in `PROJ_CACHE_DIR/<task>/` with its log, status and record;
- an artifacts folder in `PROJ_ARTIFACT_DIR/<task>/`, for files it produces.

A task with `concurrency: single` (the default) runs once at a time: **Run** is refused
while a run of it is active. With `concurrency: parallel`, every press starts a new run.

## Run states

| State | |
|---|---|
| QUEUED | starting |
| RUNNING | the task is running |
| SUCCESS | the task exited with status 0 |
| FAILED | the task exited with another status, or ran longer than its `timeout` |
| CANCELLED | you pressed **Stop** |
| LOST | the supervisor disappeared, for example because the computer was restarted |

The state comes from the exit status alone. A task that exits 0 succeeded, even if it
marked a stage FAILED.

## Stopping a run

**Stop** sends SIGTERM to the whole task, and SIGKILL 10 seconds later to whatever is
still running. A stopped run is CANCELLED. A `timeout` stops a run the same way, but the
run is FAILED.

When a task's main process ends, admingui also stops anything it left running in the
background, so no run outlives its record. A task that must start something lasting,
such as a service, should hand it to the service manager:

```
systemd-run --user --unit=my-service my-command
```

## Closing admingui

Runs do not depend on the window. If runs are active when you quit, admingui asks:

- **Leave running and quit** (the default): the runs continue in the background and
  show up again when you reopen admingui.
- **Stop them and quit**: every active run is stopped first.

When a run finishes while you look at another task, admingui shows a desktop
notification.

## Running from the command line

The same runs can be started from a terminal, for example from a script or a cron job:

```
admingui run --wait -p REPORT_MONTH=2026-11 billing invoice-report
```

The GUI shows runs started this way too. See **Command line**.

# Troubleshooting

## A project or task has a warning icon

It could not be loaded. Select it: the page shows the error, with the file and often the
line. For a project, press **Edit project** to fix its settings, or edit the files and
choose **Projects > Reload**. To check everything at once:

```
admingui validate
```

## "cannot be determined without running the file"

admingui reads the environment file without running it, to find `PROJDIR`,
`PROJ_ARTIFACT_DIR` and `PROJ_CACHE_DIR`. It understands plain assignments such as
`export PROJDIR="$HOME/work/billing"` and `${VAR:-default}`, but not commands
(`$(…)`), assignments inside `if` blocks or functions, or files included with `source`.
Set these three folders with plain assignments, or set `artifacts` and `cache` in the
project's settings instead. Other variables, such as credentials, may use anything bash
can do.

## My new task does not appear

Choose **Projects > Reload** after adding or changing files. A task needs a folder in
`PROJDIR/tasks/` with a `task.yaml`; the project's page shows `PROJDIR`.

## Run is refused: already running

The task has `concurrency: single` and a run of it is active. Wait for it, stop it, or
set `concurrency: parallel` in `task.yaml`.

## A run fails with exit status 125

The task could not be prepared, for example because the environment file could not be
read. The run's log shows the reason.

## Background processes disappear when the task ends

That is by design: when a task ends, admingui stops what it left running. Use
`systemd-run --user` for anything that must keep running.

## A run is LOST

Its supervisor process disappeared, for example because the computer restarted or the
process was killed. The run's log and status are kept as far as they got.

## The window does not open

admingui needs a graphical session (`DISPLAY` or `WAYLAND_DISPLAY`). On Wayland, try
`admingui-wayland` for the native Wayland build. All other commands work without a
display.

## More help

Report problems and ideas at https://github.com/jvzantvoort/admingui/issues.

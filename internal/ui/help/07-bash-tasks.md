# Writing tasks in bash

A task can be any program; the only hard rule is its exit status: 0 for success. To show
more than plain output, a task writes **log records** and a **status** to two files whose
paths admingui passes in environment variables. For bash scripts, the helper library
does this for you.

## A complete example

`task.yaml`:

```yaml
name: Database backup
command: ./run.sh
timeout: 1h
stages:
  - { id: dump,   name: Dump the database }
  - { id: upload, name: Upload }
parameters:
  - name: DATABASE
    label: Database
    type: choice
    choices: [billing, crm]
    default: billing
  - { name: DRY_RUN, label: Dry run, type: bool }
```

`run.sh` (make it executable with `chmod +x run.sh`):

```bash
#!/bin/bash
set -euo pipefail
# shellcheck source=/dev/null
. "${ADMINGUI_LIB:?run this task from admingui}"

stage_start dump
out="$ADMINGUI_ARTIFACT_DIR/$DATABASE.sql.gz"
log_info "Dumping $DATABASE" target="$out"
pg_dump "$DATABASE" | gzip > "$out"
log_info "Dump written" bytes="$(stat -c %s "$out")"
stage_end dump

if [[ $DRY_RUN == true ]]; then
  stage_skip upload "dry run"
else
  run_stage upload "Upload" aws s3 cp "$out" "s3://backups/$DATABASE/"
fi
set_message "Backed up $DATABASE"
```

## The helper library

Every run gets the library for its admingui version as `$ADMINGUI_LIB`:

| Function | |
|---|---|
| `log_info MESSAGE [KEY=VALUE]...` | a log record; also `log_trace`, `log_debug`, `log_warn`, `log_error`, `log_fatal`. Values that look like numbers or true/false are typed. |
| `stage_start ID [NAME]` | the stage is RUNNING; later log records belong to it |
| `stage_end ID [SUCCESS or FAILED or SKIPPED] [MESSAGE]` | default SUCCESS |
| `stage_skip ID [MESSAGE]` | the stage is SKIPPED |
| `stage_message ID MESSAGE`, `stage_progress ID 0.4` (or `40%`) | |
| `set_message MESSAGE`, `set_progress 0.4` (or `40%`) | the run's overall message and progress |
| `run_stage ID NAME COMMAND [ARG]...` | runs a command as a stage: SUCCESS or FAILED by its exit status |
| `die MESSAGE [STATUS]` | a FATAL record, fail the current stage, exit (default status 1) |

The functions run the `aglog` command, which admingui installs next to itself and
passes as `$ADMINGUI_AGLOG`. The status lives in `status.json`, so calls in a subshell,
such as `( … )` or one side of a pipeline, count like any other. The library is safe
under `set -euo pipefail`.

## Handling Stop

**Stop** sends SIGTERM. Bash runs a trap only when the current command finishes, so wait
for long commands in the background:

```bash
trap 'log_warn "Stopping"; cleanup; exit 143' TERM
long_command & wait $!
```

## Environment

Besides the parameters, the project's variables and the environment file, a task gets:

| Variable | |
|---|---|
| `PROJDIR`, `PROJ_ARTIFACT_DIR`, `PROJ_CACHE_DIR` | the project's folders |
| `ADMINGUI_PROJECT`, `ADMINGUI_TASK`, `ADMINGUI_RUN_ID` | which run this is |
| `ADMINGUI_TASK_DIR` | the task's folder |
| `ADMINGUI_ARTIFACT_DIR` | where to put files for the user |
| `ADMINGUI_LOG_FILE`, `ADMINGUI_STATUS_FILE` | where log records and the status go |
| `ADMINGUI_LIB` | the bash helper library |
| `ADMINGUI_AGLOG` | the `aglog` command, for logging and status from any language |
| `ADMINGUI_STAGES` | the stage IDs declared in task.yaml |

## Trying a script by hand

Outside admingui, the library prints log lines to the terminal and the status functions
do nothing:

```bash
admingui lib > /tmp/admingui.sh
export ADMINGUI_LIB=/tmp/admingui.sh ADMINGUI_ARTIFACT_DIR=/tmp
DATABASE=billing DRY_RUN=true ./run.sh
```

## Other languages

Any language works. Run `$ADMINGUI_AGLOG` for log records and status, for example
`"$ADMINGUI_AGLOG" info -- "Fetched invoices" count=1243` or
`"$ADMINGUI_AGLOG" stage start fetch "Fetch data"` (`aglog help` lists the commands). Or
write one JSON object per line to `$ADMINGUI_LOG_FILE`, and the whole status to
`$ADMINGUI_STATUS_FILE`; output from most JSON logging libraries is understood as it is.
**Help > Task contract** describes both formats.

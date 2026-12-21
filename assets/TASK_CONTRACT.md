# The admingui task contract

This is what admingui promises a task, and what a task can tell admingui. A task is any
command; the only hard rule is the exit status. Logging, status and artifacts are
optional, and the helper library (below) does the JSON for shell scripts.

Start a new task with `admingui init-task <project> <task>`, or look at the example
project: `admingui init-example` installs it as the project `hello`.

## 1. Where a task lives

```
<PROJDIR>/tasks/<task>/   the task ID is the directory name
├── task.yaml             the definition (admingui schema task)
├── status.schema         optional: JSON Schema for this task's status.json
└── run.sh …              anything else the task needs
```

A task ID is `[A-Za-z0-9][A-Za-z0-9._-]*`, case-sensitive.

`PROJDIR` is `~/.config/admingui/<project>` unless the project's environment file sets it.
`admingui validate <project> <task>` checks the definition, the status schema and the
latest run's `status.json`.

## 2. How a task is run

1. admingui creates a run directory and a per-run artifact directory, and starts a
   supervisor process that outlives the GUI.
2. The supervisor runs the launcher with `/bin/bash`, in a new process group, with stdin
   from `/dev/null` and stdout and stderr captured.
3. The launcher sources the project's environment file with `set -a`, so its variables
   are exported. A non-zero return is only a warning; an unreadable file fails the run
   with exit status 125.
4. The variables admingui sets (§3) are put back, so the environment file cannot change
   them by accident. Precedence, lowest first: inherited environment, admingui's
   defaults, environment file, `settings.cfg` `env`, `task.yaml` `env`, parameters,
   `ADMINGUI_*`.
5. In `workdir` (default: the task directory), the launcher runs `command`. With the
   default `shell: /bin/bash` the command is `eval`ed in the launcher's shell, so
   functions from the environment file can be used. With any other shell it is
   `exec <shell> -c <command>`, and only exported variables reach it.

A run with `concurrency: single` (the default) is refused while another run of the task
is active. With `timeout` set, a run that takes longer is stopped as for a cancel and
ends FAILED.

**A run ends when the task's main process exits.** Anything it started that is still
running then is stopped (SIGTERM, and SIGKILL after the grace period), including
processes that called `setsid` or were double-forked. This does not change the run's
state. To start something that must keep running, such as a service, hand it to the
service manager: `systemd-run --user --unit=my-service …`.

## 3. Environment

| Variable | Value |
|----------|-------|
| parameters | one variable per parameter, named exactly as the parameter |
| `PROJDIR`, `PROJ_ARTIFACT_DIR`, `PROJ_CACHE_DIR` | the project's directories |
| `ADMINGUI_PROJECT`, `ADMINGUI_TASK` | project name and task ID |
| `ADMINGUI_TASK_DIR` | the task directory |
| `ADMINGUI_RUN_ID` | the run's UUID (UUIDv7) |
| `ADMINGUI_RUN_DIR` | the run directory (admingui's files; do not write there) |
| `ADMINGUI_LOG_FILE` | where to write log records (§5) |
| `ADMINGUI_STATUS_FILE` | where to write the status (§6) |
| `ADMINGUI_ARTIFACT_DIR` | where to put files for the user (§7) |
| `ADMINGUI_LIB` | the helper library for this admingui version (§8) |
| `ADMINGUI_AGLOG` | the `aglog` command (§8); empty if admingui did not find it |
| `ADMINGUI_STAGES` | the stage IDs declared in task.yaml, space-separated |
| `TRACEPARENT` | W3C trace context; the trace ID is the run's UUID |
| `OTEL_SERVICE_NAME`, `OTEL_RESOURCE_ATTRIBUTES` | `<project>/<task>`, and the project, task and run ID |

A parameter is always set: a parameter without a value is the empty string, and a
`bool` is `true` or `false`. Secret parameters are passed only in the environment. They
are never written to disk, and `run.json` shows them as `(redacted)`.

## 4. Exit status

| Status | Meaning |
|--------|---------|
| 0 | the run is SUCCESS |
| 1–124, 126–255 | the run is FAILED |
| 125 | the launcher could not prepare the task (FAILED) |
| 128+n | the task was killed by signal n |

The run state comes from the exit status alone; a FAILED stage in `status.json` does not
fail a run that exits 0.

**Stop** (and a timeout) sends SIGTERM to the task's whole process group, and SIGKILL
after the grace period (10 seconds). A stopped run is CANCELLED. To clean up, trap TERM.
Bash runs a trap only when the current command finishes, so wait for long commands in
the background:

```bash
trap 'log_warn "Stopping"; cleanup; exit 143' TERM
long_command & wait $!
```

## 5. Logging

Write one JSON object per line to `$ADMINGUI_LOG_FILE`, appending:

```json
{"time":"2026-12-18T14:02:12.345678Z","severity_text":"INFO",
 "body":"Fetched 1243 invoices","stage":"fetch",
 "attributes":{"invoice.count":1243}}
```

(One line in the file; shown on three here.)

| Field | |
|-------|-|
| `body` | the message: a string, or any JSON value |
| `time` | RFC 3339, or Unix time in s, ms, µs or ns; default: when admingui read it |
| `severity_text` | TRACE, DEBUG, INFO, WARN, ERROR or FATAL (or `severity_number`, 1–24) |
| `stage` | links the line to a stage, for the stage filter |
| `attributes`, `resource` | free-form objects, shown in the line's details |
| `trace_id`, `span_id`, `parent_span_id` | hex; default trace ID: the run's |

The usual names of common JSON loggers work too: `msg`, `message`, `level`, `ts`,
`timestamp`, `@timestamp`, `levelname` and so on. Unknown top-level keys become
attributes. Logging libraries can write to the file directly.

stdout and stderr are captured as well, line by line. They appear in the log as console
output, with stderr shown as WARN; a JSON log line printed there is parsed like one in
the log file.

## 6. Status

Write the whole status to `$ADMINGUI_STATUS_FILE` on every change, atomically (write a
temporary file in the same directory, then rename it):

```json
{
  "schema_version": 1,
  "updated_at": "2026-12-18T14:02:30Z",
  "message": "Building report",
  "progress": 0.45,
  "stages": [
    {"id": "fetch", "name": "Fetch data", "state": "SUCCESS",
     "started_at": "2026-12-18T14:02:11Z", "ended_at": "2026-12-18T14:02:25Z"},
    {"id": "build", "state": "RUNNING", "started_at": "2026-12-18T14:02:25Z",
     "message": "page 12/30", "progress": 0.4},
    {"id": "upload", "state": "PENDING"}
  ]
}
```

- States: PENDING, RUNNING, SUCCESS, FAILED, SKIPPED, UNKNOWN. Progress is 0 to 1.
- Stage order is array order. Before the first status, the stages declared in
  `task.yaml` show as PENDING. Once the file lists stages, its list is the one shown, so
  include the declared stages that have not started yet.
- After the run ends, stages still RUNNING show as UNKNOWN and stages still PENDING as
  SKIPPED.
- The base schema is `admingui schema status`. A task's own `status.schema` must `$ref`
  it by its ID, `https://github.com/jvzantvoort/admingui/schemas/status.schema.json`,
  and may restrict it further, for example to the stage IDs it uses.

## 7. Artifacts

Files written to `$ADMINGUI_ARTIFACT_DIR` (`PROJ_ARTIFACT_DIR/<task>/<date>-<id>`) are
listed in the run's Artifacts tab and can be opened from there. The directory is removed
after the run if it is still empty. admingui never deletes artifacts; `admingui prune`
removes only old run directories.

## 8. aglog and the helper library

`aglog` writes log records and updates the status, so a task in any language can do
both without writing JSON. It is installed next to `admingui`; a run gets its path as
`$ADMINGUI_AGLOG`.

```
aglog trace|debug|info|warn|error|fatal [--stage ID] [--] MESSAGE [KEY=VALUE]...
aglog stage start [--] ID [NAME]
aglog stage end [--] ID [SUCCESS|FAILED|SKIPPED] [MESSAGE]
aglog stage skip [--] ID [MESSAGE]
aglog stage message [--] ID MESSAGE
aglog stage progress [--] ID 0.4|40%
aglog stage current          # prints the stage log records are tagged with
aglog message [--] MESSAGE
aglog progress [--] 0.4|40%
```

`status.json` is its only state: each status command locks the run directory, reads
the file, changes it and writes it back atomically. Commands from subshells,
background jobs and child processes therefore all add to the same status, and fields
`aglog` does not know are kept. When the file does not exist yet, it starts with the
declared stages (`$ADMINGUI_STAGES`) as PENDING. Log records are tagged with the stage
started last that is still RUNNING, unless `--stage` says otherwise. Values that look
like numbers or true/false are typed. Put `--` before an operand that starts with `-`.
Exit status: 0, 1 when a file cannot be read or written, 2 for a bad command line.

The bash helper library wraps `aglog` in functions:

```bash
set -euo pipefail
. "$ADMINGUI_LIB"
```

| Function | |
|----------|-|
| `log_trace`, `log_debug`, `log_info`, `log_warn`, `log_error`, `log_fatal MESSAGE [KEY=VALUE]...` | a log record; values that look like numbers or true/false are typed |
| `stage_start ID [NAME]` | the stage is RUNNING; later log records are tagged with it |
| `stage_end ID [SUCCESS\|FAILED\|SKIPPED] [MESSAGE]` | default SUCCESS |
| `stage_skip ID [MESSAGE]` | the stage is SKIPPED |
| `stage_message ID MESSAGE`, `stage_progress ID 0.4\|40%` | |
| `set_message MESSAGE`, `set_progress 0.4\|40%` | the run's overall message and progress |
| `run_stage ID NAME COMMAND [ARG]...` | runs a command as a stage; returns its status |
| `die MESSAGE [STATUS]` | log_fatal, fail the current stage, exit (default 1) |

Each call runs `aglog`, so calls in a subshell, such as `( … )` or one side of a
pipeline, change the status like any other. The library is safe under
`set -euo pipefail`, also in a TERM trap, but as with any command run in an `if`,
`set -e` does not apply inside a function run by `run_stage`.

Outside admingui (no `$ADMINGUI_LOG_FILE`), log lines go to stderr and the status
functions do nothing; there is no stage to tag lines with. The library finds `aglog` on
`PATH` when `$ADMINGUI_AGLOG` is not set; without it, log lines go to stderr with a
warning. To try a script by hand:

```bash
admingui lib > /tmp/admingui.sh
ADMINGUI_LIB=/tmp/admingui.sh ADMINGUI_ARTIFACT_DIR=/tmp WHO=me ./run.sh
```

### Python

Python tasks can use the `admingui` package from
[python-admingui](https://github.com/jvzantvoort/python-admingui) (standard library
only). Install it with
`pip install git+https://github.com/jvzantvoort/python-admingui@v0.1.0`, or copy its
`admingui/` folder next to your script, as the example task `hello/python-command`
(`admingui init-example`) does:

```python
import admingui as ag

log = ag.setup()                       # all logging goes to $ADMINGUI_LOG_FILE
with ag.stage("fetch", "Fetch data"):  # FAILED if the block raises
    log.info("Fetched %d invoices", n, extra={"invoice.count": n})
    ag.run_command(["df", "-h"])       # each output line is a log record
```

It has the same functions as the bash library, `ag.Stopped` for Stop, and logs uncaught
exceptions with their stack trace. It updates the status file under the same lock as
aglog, so a Python task and the shell scripts it runs can both change stages.

## 9. Files for editors

Every format has a JSON Schema (`admingui schema [name]`; installed in
`share/admingui/schemas`): `task`, `settings`, `status`, `log-record` and `run`. To have
an editor with YAML support complete and check `task.yaml`, point it at the installed
file, for example with a first line
`# yaml-language-server: $schema=/usr/local/share/admingui/schemas/task.schema.json`.

# admingui — Design

Status: **draft, reviewed 2026-12-18** · Source requirements: `INPUT.md`

This document turns the specification into a concrete design. Places where the spec was
silent or ambiguous are marked **Decision** and can be revisited.

---

## 1. Goals and non-goals

**Goals**

- Group recurring DevOps tasks (reports, job triggers, …) into *projects*.
- Start tasks with parameters, run them in the background, isolated in their own shell.
- Follow a running task live: colour-coded structured logging, stage status, history.
- Keep run output (logs, status, artifacts) in predictable, centralised locations.
- Publish a small, stable *task contract* (env vars, log format, status format) so tasks
  can be written in any language.

**Non-goals (v1)**

- Remote execution, scheduling/cron, multi-user operation.
- A full OTLP pipeline (no exporters/collectors). We borrow OTLP's *data model*, not its
  transport.
- Remote secret stores. Project secrets are stored in the desktop keyring and injected
  only into task processes (§4.3, §7.2).

---

## 2. Concepts

| Term        | Meaning |
|-------------|---------|
| Project     | Named group of tasks plus an environment and a configuration. |
| Task        | A command definition inside a project (`PROJDIR/tasks/<task>/`). |
| Run         | One execution of a task, identified by a UUID. |
| Stage       | An ordered step inside a run, reported by the task via `status.json`. |
| Run dir     | `PROJ_CACHE_DIR/<task>/<uuid>/` — everything a run produces except artifacts. |
| Artifact    | User-facing output (reports, exports) under `PROJ_ARTIFACT_DIR`. |

---

## 3. Filesystem layout

```
~/.config/admingui/
├── config.yaml                      # global config (optional, §4.1)
└── <project>/                       # default PROJDIR
    ├── settings.cfg                 # project configuration (YAML)
    ├── env                          # optional bash env file, if referenced as environment_file
    └── tasks/
        └── <task>/
            ├── task.yaml            # task definition (§5)
            ├── status.schema        # optional, JSON Schema for this task's status.json
            └── run.sh               # whatever the task executes

~/.cache/admingui/<project>/         # default PROJ_CACHE_DIR
└── <task>/
    └── <uuid>/                      # run dir
        ├── run.json                 # run metadata, written by admingui (§7.4)
        ├── logging.jsonl            # structured log, written by the task (§8)
        ├── console.jsonl            # captured stdout/stderr, written by admingui (§8.4)
        ├── status.json              # stage status, written by the task (§9)
        └── supervisor.log           # the supervisor's own errors, if any

~/Downloads/<project>/               # default PROJ_ARTIFACT_DIR
└── <task>/<YYYYmmdd-HHMMSS>-<short-uuid>/   # per-run artifact dir (§7.3)

~/.local/state/admingui/admingui.db  # SQLite run index (§10)
```

**Decision:** run dirs live under `PROJ_CACHE_DIR`, so overriding `cache` in
`settings.cfg` moves them too. With defaults this is exactly the spec's
`$HOME/.cache/admingui/<project>/<task>/<uuid>/`.

**Decision:** the SQLite DB lives in `$XDG_STATE_HOME` (default `~/.local/state`), not in the
cache, because history should survive a cache cleanup. The DB is only an *index*; the run
dirs are the source of truth and the index can be rebuilt (`admingui reindex`).

All `$HOME/.config`, `.cache`, `.local/state` paths honour the corresponding `XDG_*`
variables when set.

---

## 4. Projects

### 4.1 Discovery and global config

Projects are found in two ways, merged by name:

1. **Auto-discovery:** every directory `~/.config/admingui/<name>/` that contains a
   `settings.cfg` is a project with default settings.
2. **Explicit registration** in `~/.config/admingui/config.yaml`, for projects whose files
   live elsewhere:

```yaml
projects:
  - name: billing
    environment_file: ~/work/billing/admingui.env   # may be empty
    configuration_file: ""                          # empty => default location
sources:
  - name: bash
    url: gh:jvzantvoort/admingui-task-bash
  - name: python
    url: gh:jvzantvoort/admingui-task-python
ui:
  theme: system          # system | light | dark
  log_max_lines: 50000   # viewer ring buffer
  history_keep: 200      # finished runs kept per task (§10)
```

The GUI's **Projects > Add task…** action renders one of these Copier sources into the
selected project's task directory. Every source is asked for `task_id`, `task_name` and
`task_description` (all three required), and gets `project_name`. The rest of the form
is built from the source's own `copier.yml` (or `copier.yaml`, with document-level
`!include`): its questions in order, by type (text, bool, choice, multiselect, secret,
multiline). A Git source (including Copier's `gh:`/`gl:` shortcuts) is cloned to read it,
at its latest version tag like Copier; a local directory is read as it is. Jinja is not
evaluated: a question with a templated default is left to Copier when its field is
empty, and one with `when: false` is not shown. Copier is executed from
`$XDG_CACHE_HOME/admingui/venv/bin/copier` (normally `~/.cache/admingui/venv/bin/copier`)
with prompting disabled.

### 4.2 Environment file

The `environment_file` is a real **bash** file. It is used in two separate ways:

| Where | How | Purpose |
|-------|-----|---------|
| In the GUI | **parsed statically**, never executed | find `PROJDIR`, `PROJ_ARTIFACT_DIR` and `PROJ_CACHE_DIR` |
| At task execution | **sourced** by the task shell before the command runs (§7.2) | provide the full environment: credentials, functions, computed values, … |

So the file can do anything bash can, such as calling a password manager or defining
helper functions. The GUI still never runs it just to show a project, and never reads
secrets into its own memory, `run.json` or the database.

```sh
# typical environment file
export PROJDIR="$HOME/work/billing/admingui"
PROJ_ARTIFACT_DIR=${REPORT_ROOT:-$HOME/Reports}/billing
export VAULT_TOKEN="$(pass show work/vault-token)"   # runs only at task execution
aws_login() { aws sso login --profile billing; }
[ -f ~/.billing.local ] && source ~/.billing.local
```

#### Static parsing (GUI)

The parser goes through the file top to bottom. It starts with admingui's own process
environment, so `$HOME`, `$USER` and so on resolve, and it tracks every simple top-level
assignment, including ones that change `HOME`:

- **Recognised:** `NAME=value`, with an optional `export`, `declare -x` or `readonly`
  prefix, and several assignments on one line (`export A=1 B=2`).
- **Values:** unquoted, `'single'` and `"double"` quoting with backslash escapes;
  `$VAR`, `${VAR}`, `${VAR:-default}`, `${VAR-default}` and `${VAR:=default}`; a leading
  `~` or `~/`; and `#` comments.
- **Ignored:** everything else, such as functions, `if`/`case`/loop bodies, `{ … }`
  blocks, `source`/`.`, commands and `PATH` manipulation by commands. The parser tracks
  how deeply blocks are nested, so an assignment inside a block or function is not treated
  as top-level.
- **Bash semantics kept:**
  - `NAME=x cmd` only sets the environment of `cmd`, so it is not an assignment.
  - Assignments in a pipeline or after `&` run in a subshell and have no effect.
  - `${NAME:=word}` assigns even inside another command's arguments
    (`: ${PROJDIR:=…}`).
  - `export A=1 B=$A` expands all its arguments first, so `B` gets the old `A`.
  - Readonly variables cannot be reassigned.
  - Here-document bodies are skipped.
  - An unconditional top-level `return` or `exit` ends the file. A conditional one
    (`[ … ] || return`) makes everything after it conditional.
- **Warnings:** `source`/`.` and `eval` are not followed. Each produces a warning, as do
  CRLF line endings.
- **Unresolvable:** if a variable is assigned a value the parser cannot evaluate (`$(…)`,
  backticks, `$((…))`, arrays), or assigned inside a conditional or block, it is marked
  *unresolved*. A value that references an unresolved variable is unresolved too.

Only the three `PROJ*` variables are taken from the result. If one of them ends up
unresolved, the project is shown with a configuration error that names the line, and its
tasks cannot be started. Other variables may freely be unresolvable; that is expected for
credentials.

### 4.3 Keyring secrets

Projects may declare secrets without putting their values in `settings.cfg`:

```yaml
secrets:
  - API_TOKEN
  - DB_PASSWORD=production-db-password
```

The left side is the environment variable exposed to every task. The right side is the
keyring key and defaults to the environment variable name. Values are stored in GNOME
Keyring through Secret Service (via `github.com/zalando/go-keyring`) and are read only
when a task starts. The GUI provides **Projects > Set secret…**, **Delete secret…** and
**Manage secrets…**, which shows registered names, keyring keys and storage status;
missing or unreadable keyring entries fail the run before the task starts. Secret values
are never written to project files or run metadata.

#### Resolution order (later wins)

1. admingui's process environment (inherited, per spec).
2. Defaults:
   - `PROJDIR=$HOME/.config/admingui/<project>`
   - `PROJ_ARTIFACT_DIR=$HOME/Downloads/<project>`
   - `PROJ_CACHE_DIR=$HOME/.cache/admingui/<project>`
3. `environment_file` (static result for the GUI; sourced at execution).
4. `settings.cfg` overrides: `artifacts` → `PROJ_ARTIFACT_DIR`, `cache` → `PROJ_CACHE_DIR`,
   plus any `env:` entries.

The resolved `PROJ*` values are fixed when a run starts, because they decide where the run
dir is. The launcher re-asserts them after sourcing (§7.2), so the task always sees the same
directories as the GUI.

### 4.3 settings.cfg

**Decision:** despite the `.cfg` extension the file is YAML (read by Viper with
`SetConfigType("yaml")`).

```yaml
display_name: Billing             # optional, defaults to project name
description: Monthly billing jobs
artifacts: ~/Reports/billing      # overrides PROJ_ARTIFACT_DIR
cache: /var/tmp/admingui/billing  # overrides PROJ_CACHE_DIR
env:                              # extra variables for every task in the project
  - REGION=eu-west-1
```

In `artifacts` and `cache`, `~` and `${VAR}` are expanded against the environment produced
by the environment file. Using a variable the parser cannot resolve is a configuration
error. `env` values are passed literally.

**Decision:** `env` is a list of `NAME=value` strings, not a map, because Viper lowercases
map keys (`REGION` would become `region`). The list form also keeps the order.

If `settings.cfg` sets `artifacts` or `cache`, the environment file's value for that
directory is not used. It may then be unresolvable without causing an error, because the
launcher re-asserts the settings value after sourcing.

---

## 5. Task definition

A task is a directory `PROJDIR/tasks/<task>/` containing `task.yaml`. The directory name is
the task ID (`[A-Za-z0-9][A-Za-z0-9._-]*`, the same rule as for project names). IDs are
case-sensitive, like the directory names: `Backup` and `backup` are two tasks.

```yaml
name: Monthly invoice report
description: Builds the invoice report for a given month.
shell: /bin/bash                 # default /bin/bash
command: ./run.sh "$REPORT_MONTH"  # run as: <shell> -c '<command>'
workdir: .                       # relative to the task dir; default task dir
timeout: 30m                     # optional; Go duration
concurrency: single              # single (default) | parallel
env:                             # task-level static env, NAME=value (see §4.3)
  - FORMAT=pdf
stages:                          # optional: pre-declared stages, shown as PENDING at start
  - { id: fetch,  name: Fetch data }
  - { id: build,  name: Build report }
  - { id: upload, name: Upload }
parameters:
  - name: REPORT_MONTH           # becomes the env var name: [A-Z_][A-Z0-9_]*
    label: Month
    type: string                 # string | int | bool | choice | path | secret (§6)
    default: "2026-11"
    required: true
    pattern: '^\d{4}-\d{2}$'
    description: Month to report on (YYYY-MM)
  - name: ENVIRONMENT
    type: choice
    choices: [test, acceptance, production]
    default: test
```

A JSON Schema for `task.yaml` ships with the build (§11) for editor completion and
validation.

---

## 6. Parameters (extension point)

The spec asks for parameters as environment variables, with room to extend. The design
separates **definition**, **UI input**, and **resolution**:

```go
// internal/params
type Definition struct {          // parsed from task.yaml; unknown keys kept in Extra
    Name, Label, Type, Description string
    Default    string             // values are strings: they end up in environment variables
    HasDefault bool
    Required   bool
    Pattern    string
    Choices    []string
    Extra      map[string]any
}

type Type interface {             // registered with params.Register
    ID() string                                   // "string", "choice", ...
    CheckDefinition(d Definition) error           // type-specific definition checks
    Validate(d Definition, value string) error    // one non-empty value
}

type Sensitive interface{ Sensitive() bool }      // optional: values are redacted

func Resolve(defs []Definition, supplied map[string]string) ([]Value, error)
```

Built-in types are `string`, `int`, `bool`, `choice`, `path` and `secret`. New types, such
as a keyring-backed secret, `multichoice` or `date`, are added with `Register`, without
touching the runner.

**Decision:** types carry no UI code. The UI maps a type ID to an input widget (`path`
gets a file chooser, `secret` a password entry, unknown IDs a plain entry), so `params`
does not depend on Fyne. `Resolve` is the single point where future resolvers (secret
stores, file contents) can hook in.

**Rules:**
- A parameter name must match `[A-Z_][A-Z0-9_]*` and may not be reserved. Reserved are the
  `PROJ*` directories, `ADMINGUI_*`, `__AG_*`, `TRACEPARENT`, `OTEL_SERVICE_NAME`,
  `OTEL_RESOURCE_ATTRIBUTES`, `HOME`, `PATH`, `SHELL`, `PWD`, `OLDPWD`, `IFS`, `BASH_ENV`
  and `ENV`. The same list applies to task `env:` entries.
- A `pattern` is a Go regular expression, unanchored unless written with `^…$`.
- A `bool` without a default is `false`.
- An empty value is valid unless the parameter is `required`.

The values used are stored in `run.json`, with secrets redacted, so a past run can be
re-run with the same parameters.

---

## 7. Execution

### 7.1 Supervisor process

**Decision:** the GUI does not run task shells directly. It starts a detached supervisor —
the same binary, `admingui supervise --run-dir <dir>` — in a new session (`setsid`). The
supervisor:

1. writes `run.json` (state `RUNNING`, pid, start time),
2. starts the launcher (§7.2) in its own process group, with stdin set to `/dev/null`. The
   launcher sources the environment file and then runs the task command,
3. captures stdout/stderr line by line into `console.jsonl`,
4. enforces `timeout`, and forwards SIGTERM to the process group,
5. on exit writes the final state, exit code and end time to `run.json`.

Why: runs survive a GUI crash or restart, and the GUI only *observes files*. That keeps it
simple and gives a CLI for free: `admingui run <project> <task> -p KEY=VAL`. On startup the
GUI checks `RUNNING` runs; if the supervisor pid is gone (checked through `/proc/<pid>` and the
process start time), the run is marked `LOST`. So is a run that stays QUEUED for a minute
without a supervisor recording itself.

### 7.2 Launcher and task environment

The supervisor starts a fixed launcher script, embedded in the binary, with `/bin/bash`. It
receives the environment from the table below plus the inherited one, and then:

```bash
# 1. Source the project environment file; set -a exports plain NAME=value assignments too.
if [ -n "$ADMINGUI_ENV_FILE" ]; then
  [ -r "$ADMINGUI_ENV_FILE" ] || { echo "admingui: cannot read $ADMINGUI_ENV_FILE" >&2; exit 125; }
  set -a; . "$ADMINGUI_ENV_FILE"; rc=$?; set +a
  [ $rc -eq 0 ] || echo "admingui: environment file returned $rc" >&2   # warning only
fi
# 2. Re-assert values that must win over the env file. Values travel as __AG_<NAME>, so
#    no quoting is involved and nothing is written to disk.
for n in $ADMINGUI_REASSERT; do v="__AG_$n"; export "$n=${!v}"; unset "$v"; done
# 3. Run the task command.
cd "$ADMINGUI_WORKDIR" || exit 125
if [ "$ADMINGUI_SHELL" = /bin/bash ]; then eval "$ADMINGUI_COMMAND"   # functions from env file usable
else exec "$ADMINGUI_SHELL" -c "$ADMINGUI_COMMAND"; fi                # exported vars only
```

- `ADMINGUI_REASSERT` lists the resolved `PROJ*` values, the `settings.cfg` `env:` entries,
  the task `env:` entries, the parameters and the `ADMINGUI_*` variables. Together with
  sourcing, this gives the runtime precedence: inherited < defaults < env file <
  settings.cfg < task env < parameters < `ADMINGUI_*`.
- If sourcing changed a `PROJ*` value, the launcher writes a warning to stderr before
  re-asserting it, so a dynamic definition the static parser missed is noticed.
- A non-zero return from sourcing is only a warning, because files that end in
  `[ -f x ] && source x` legitimately return 1. An unreadable file fails the run with
  exit code 125.
- Prompts from the env file (for example a password manager asking for a passphrase)
  cannot be answered: stdin is `/dev/null`. Graphical pinentry and agents still work,
  because the display and agent sockets are inherited.

The variables admingui provides:

| Variable                     | Value |
|------------------------------|-------|
| `PROJDIR`, `PROJ_ARTIFACT_DIR`, `PROJ_CACHE_DIR` | as resolved |
| `ADMINGUI_PROJECT`           | project name |
| `ADMINGUI_TASK`              | task ID |
| `ADMINGUI_TASK_DIR`          | `PROJDIR/tasks/<task>` |
| `ADMINGUI_ENV_FILE`          | project environment file (empty if none) |
| `ADMINGUI_SHELL`, `ADMINGUI_COMMAND`, `ADMINGUI_WORKDIR` | from `task.yaml` |
| `ADMINGUI_RUN_ID`            | run UUID |
| `ADMINGUI_RUN_DIR`           | run dir |
| `ADMINGUI_LOG_FILE`          | `<run dir>/logging.jsonl` |
| `ADMINGUI_STATUS_FILE`       | `<run dir>/status.json` |
| `ADMINGUI_ARTIFACT_DIR`      | per-run artifact dir (§7.3) |
| `ADMINGUI_LIB`               | `<run dir>/admingui.sh`: the helper library (§8.3) |
| `ADMINGUI_AGLOG`             | the `aglog` command (§8.3), found next to `admingui` or on `PATH`; empty if none |
| `ADMINGUI_STAGES`            | the stage IDs declared in `task.yaml`, space-separated |
| `TRACEPARENT`                | W3C trace context: `00-<run uuid hex>-<root span>-01` |
| `OTEL_SERVICE_NAME`          | `<project>/<task>` |
| `OTEL_RESOURCE_ATTRIBUTES`   | `admingui.project=…,admingui.task=…,admingui.run_id=…` |
| task `env:` and parameters   | as defined |

Using the run UUID (32 hex digits) as the **trace ID** lets OTel-aware tools and
sub-processes join the run's trace with no extra configuration.

### 7.3 Artifacts

`ADMINGUI_ARTIFACT_DIR = PROJ_ARTIFACT_DIR/<task>/<YYYYmmdd-HHMMSS>-<uuid[:8]>` is created
before the run starts and removed after it if still empty. Tasks that prefer a flat layout
can write to `PROJ_ARTIFACT_DIR` directly. The run panel lists the files in the per-run dir
and offers "Open" / "Open folder" (`xdg-open`).

### 7.4 Run lifecycle

```
QUEUED ──► RUNNING ──► SUCCESS     (exit 0)
                  ├──► FAILED      (exit ≠ 0, or timeout)
                  ├──► CANCELLED   (user stop)
                  └──► LOST        (supervisor disappeared)
```

`run.json` (schema: `run.schema.json`):

```json
{
  "schema_version": 1,
  "run_id": "01a289f0-dfae-74df-ab39-385d9a3007cf",
  "project": "billing",
  "task": "invoice-report",
  "state": "SUCCESS",
  "exit_code": 0,
  "created_at": "2026-12-18T16:16:34.120Z",
  "started_at": "2026-12-18T16:16:34.131Z",
  "ended_at": "2026-12-18T16:16:34.136Z",
  "parameters": { "REPORT_MONTH": "2026-11", "API_TOKEN": "(redacted)" },
  "artifact_dir": "/home/u/Reports/billing/invoice-report/20261218-171634-01a289f0",
  "shell": "/bin/bash",
  "command": "./run.sh \"$REPORT_MONTH\"",
  "workdir": "/home/u/work/billing/admingui/tasks/invoice-report",
  "timeout_ms": 1800000,
  "grace_ms": 10000,
  "supervisor": { "pid": 41213, "start_ticks": 9312774 },
  "task_pgid": 41215
}
```

**Writers:** `Start` writes the QUEUED version, then the supervisor alone writes it
(RUNNING, final state). The only exception is an observer marking a run LOST once its
supervisor is gone. Every write is atomic (temporary file, then rename).

**Secrets:** the task environment, secrets included, travels only through the
supervisor's process environment, which only the same user can read. It is never written
to disk.

**Exit codes:** `exit_code` is the shell-style status, with 128+signal for a task that
was killed. 125 means the launcher could not prepare the task (for example, an unreadable
environment file). `admingui run --wait` exits with the task's status, or 130 for a
cancelled run.

**Leftover processes:** when the task's main process exits, the supervisor stops
everything the task left running, so no run outlives its record. The supervisor is a
child subreaper (`prctl(PR_SET_CHILD_SUBREAPER)`), so orphaned descendants are
re-parented to it rather than to init, including processes that called `setsid` or
double-forked. It finds them by walking `/proc` from its own PID, adds any remaining
members of the task's process group, sends them SIGTERM, and sends SIGKILL to whatever
is left after the grace period. It then reaps them. The stopped processes are listed in
`console.jsonl`; the run's state and exit code are unchanged. A task that must leave
something running should hand it to the service manager (`systemd-run --user …`), which
starts it outside the task's tree. Output is still read for 2 more seconds after this,
for such processes that inherited stdout/stderr.

The overall run state comes from the **exit code**. If the task exits 0 but `status.json`
has a `FAILED` stage, the run is shown as SUCCESS with a warning badge.

**Cancel:** SIGTERM to the process group, then SIGKILL after a 10 s grace period
(configurable).

**Concurrency:** `single` refuses a new run (or offers to queue it) while one is active.

**Run IDs:** UUIDv7, so run dirs sort by time. They are generated with `crypto/rand`; no
dependency is needed.

---

## 8. Logging format (task → admingui)

Tasks append JSON objects, one per line, to `$ADMINGUI_LOG_FILE`. The field names follow the
OTLP log data model, flattened.

### 8.1 Record

```json
{
  "time": "2026-12-18T14:02:12.345678Z",
  "severity_text": "INFO",
  "severity_number": 9,
  "body": "Fetched 1243 invoices",
  "trace_id": "0193f2a85c1e7b3a9f002d1e8a7c4b10",
  "span_id": "a1b2c3d4e5f60718",
  "parent_span_id": "",
  "stage": "fetch",
  "attributes": { "invoice.count": 1243, "http.status_code": 200 },
  "resource": { "host.name": "ws01" }
}
```

| Field | Required | Notes |
|-------|----------|-------|
| `time` | recommended | RFC 3339; if missing, admingui uses the time it read the line |
| `body` | **yes** | string, or any JSON value (rendered compactly) |
| `severity_text` / `severity_number` | recommended | OTLP: TRACE=1, DEBUG=5, INFO=9, WARN=13, ERROR=17, FATAL=21 |
| `trace_id`, `span_id`, `parent_span_id` | optional | hex; `trace_id` defaults to the run's trace |
| `stage` | optional | links the line to a status stage (filtering, grouping) |
| `attributes`, `resource` | optional | free-form maps |

### 8.2 Best-effort parsing

The reader accepts common aliases so that existing loggers work unchanged. The parser is
tested against lines from slog, logrus, zap, pino, bunyan, Python's JSON logger, Elastic
ECS and OTLP JSON.

- time: `time`, `timestamp`, `ts`, `@timestamp`, `timeUnixNano`, `asctime`. Accepted forms
  are RFC 3339 and similar layouts (a missing zone means local time) and Unix times in
  seconds, ms, µs or ns. Integers are converted exactly, so nanoseconds survive.
- severity: `severity_text`, `level`, `lvl`, `severity`, `levelname`, `log.level`
  (case-insensitive names, including syslog names), or `severity_number`. A numeric
  `level` is read as pino/bunyan (10…60), or otherwise as an OTLP number (1…24).
- body: `body`, `msg`, `message`. A non-string body is shown as compact JSON, except an
  OTLP `{"stringValue": …}`, which is unwrapped.
- IDs: `trace_id`/`traceId`/`trace.id`, `span_id`/`spanId`. They are lower-cased; invalid
  or all-zero IDs are dropped, and records without a trace ID get the run's.
- Any other top-level keys are moved into `attributes`, unless `attributes` already has
  that key.

A line that is not a single JSON object becomes `{severity: UNSPECIFIED, body: <line>}`.
A partial last line is held back until its newline arrives, or until the run ends.

Records from the two files are merged by time within each poll. A record that arrives
late with an early time is not moved back into earlier output.

### 8.3 Helpers

The build ships the `aglog` command and `lib/admingui.sh` (§11). `aglog` writes log
records and updates `status.json` for a task in any language; the library wraps it as
`log_trace` … `log_fatal MESSAGE [KEY=VALUE]...`, `stage_start`, `stage_end`,
`stage_skip`, `stage_message`, `stage_progress`, `set_message`, `set_progress`,
`run_stage` and `die`, so that shell tasks never hand-craft JSON. The reference is in
`TASK_CONTRACT.md` §8.

**Decision:** every run gets the library of the admingui that started it, written to
`<run dir>/admingui.sh` (about 8 KB) and passed as `$ADMINGUI_LIB`. Tasks then never
depend on an installed copy or its version, and a binary run from the build directory
works the same as an installed one. The installed copy is for trying scripts by hand.

**Decision:** `status.json` is the only status state. Each `aglog` status command takes
an `flock` on the run directory, reads the file, changes it, writes a temporary file and
renames it into place. Unlike state in shell variables, this lets subshells, background
jobs and helper processes of one task all update the same status, and fields a task's
own schema adds survive. A new file starts with the stages in `$ADMINGUI_STAGES` as
PENDING, so that the file's stage list, which is authoritative once it exists, still
shows the stages that have not started. Log records are tagged with the stage started
last that is still RUNNING. The cost is one short process per call (a few
milliseconds), acceptable for task scripts. `aglog` is built without cgo, so it starts
fast and has no library dependencies.

The runner looks for `aglog` next to its own executable (where `make install` and the
packages put it), then on `PATH`, and passes it as `$ADMINGUI_AGLOG`. Without it the
library prints log lines to stderr, which still reach the run's log as console output,
and keeps no status. Outside admingui the log functions print to stderr and the status
functions do nothing.

### 8.4 Console capture

stdout/stderr are captured by the supervisor into `console.jsonl` as
`{"time":…, "stream":"stdout|stderr|admingui", "body":…}`. The `admingui` stream carries the
supervisor's own notes, such as timeouts, cancel requests and kills. stderr is shown as WARN unless the line
parses as a log record. Keeping it in a separate file avoids interleaved writes with the
task's own `logging.jsonl`. The logging tab merges both streams by time, with a toggle to
hide console output.

---

## 9. Status format

Tasks write `$ADMINGUI_STATUS_FILE` **atomically** (write `status.json.tmp`, then
`rename`), which the shell helper does for them.

```json
{
  "schema_version": 1,
  "updated_at": "2026-12-18T14:02:30Z",
  "message": "Building report",
  "progress": 0.45,
  "stages": [
    { "id": "fetch",  "name": "Fetch data",   "state": "SUCCESS",
      "started_at": "2026-12-18T14:02:11Z", "ended_at": "2026-12-18T14:02:25Z" },
    { "id": "build",  "name": "Build report", "state": "RUNNING",
      "started_at": "2026-12-18T14:02:25Z", "message": "page 12/30", "progress": 0.4 },
    { "id": "upload", "name": "Upload",       "state": "PENDING" }
  ]
}
```

`state` ∈ `PENDING | RUNNING | FAILED | SUCCESS | UNKNOWN | SKIPPED`. Stage order is array
order. Once `status.json` has stages, its list is authoritative. A stage without a `name`
takes the name declared in `task.yaml`, or else its ID.

**Schema handling:** the build ships a base `status.schema.json` (JSON Schema 2020-12). A
task's `PROJDIR/tasks/<task>/status.schema` is optional. It refers to the base schema by
its `$id`, which resolves to the embedded copy with no network access, and may constrain
stage IDs or add fields:

```json
{
  "$schema": "https://json-schema.org/draft/2020-12/schema",
  "$ref": "https://github.com/jvzantvoort/admingui/schemas/status.schema.json",
  "properties": { "stages": { "items": { "properties": { "id": { "enum": ["fetch", "build"] } } } } }
}
```

**Decision:** admingui validates `status.json` against the built-in *structural* rules in
Go, with no extra dependency. Full JSON Schema validation of per-task schemas runs only on
demand: `admingui validate <project> <task>` compiles the task schema and checks the
latest run's `status.json` against it. Invalid or unreadable status never breaks the UI: the tab shows the last good
state and a warning.

Before the first `status.json` appears, the Status tab shows the `stages:` from `task.yaml`
as PENDING. When the run ends, stages still RUNNING or PENDING are shown as UNKNOWN or
SKIPPED respectively (display only; the file is not rewritten).

---

## 10. Persistence (SQLite)

SQLite is an index, used for fast history and filtering. It is rebuildable from the
`run.json` files.

```sql
CREATE TABLE runs (
  run_id       TEXT PRIMARY KEY,   -- UUIDv7: sorts by creation time
  project      TEXT NOT NULL,
  task         TEXT NOT NULL,
  state        TEXT NOT NULL,
  exit_code    INTEGER,
  error        TEXT NOT NULL DEFAULT '',
  created_at   TEXT NOT NULL,      -- fixed-width RFC 3339 UTC, sortable as text
  started_at   TEXT,
  ended_at     TEXT,
  duration_ms  INTEGER,
  run_dir      TEXT NOT NULL,
  artifact_dir TEXT NOT NULL DEFAULT '',
  parameters   TEXT NOT NULL DEFAULT '{}'  -- JSON, secrets redacted
);
CREATE INDEX runs_task ON runs(project, task, run_id DESC);
CREATE INDEX runs_active ON runs(state) WHERE state IN ('QUEUED', 'RUNNING');
```

**Migrations:** numbered SQL files (`internal/store/migrations/0001_runs.sql`, …), embedded
with `go:embed`, are applied at startup. **Decision:** the schema version lives in
`PRAGMA user_version`, not in a `meta` table, because it is transactional together with
the migration. A database written by a newer admingui is refused instead of being
downgraded.

**Writers:** the GUI and the CLI (`admingui run` indexes a run when it starts and, with
`--wait`, when it ends). The database uses WAL mode with a busy timeout, so both can write
at the same time. Supervisors write only files.

**Keeping it current:** before showing a task's history, `SyncTask` brings the rows in
line with the run directories. It adds new runs, updates states (marking lost runs on the
way) and drops rows whose directory is gone. `admingui reindex` rebuilds the whole index.

**Retention:** `ui.history_keep` (default 200) finished runs per task are kept.
`admingui prune [--keep N] [--dry-run]` (and later the GUI) deletes the run directories
of older finished runs, plus their rows. Active runs are never pruned. **Artifact
directories are never deleted**, because the reports are the point of a run.

CLI: `admingui history [-n N] <project> <task>` lists a task's runs.

---

## 11. Deliverables for task authors ("definitions … part of the build")

Embedded in the binary with `go:embed`, and installed by `make install` to
`$(PREFIX)/share/admingui/`:

```
share/admingui/
├── schemas/
│   ├── task.schema.json          # task.yaml
│   ├── settings.schema.json      # settings.cfg
│   ├── log-record.schema.json    # one logging.jsonl line
│   ├── status.schema.json        # status.json (base, $ref target)
│   └── run.schema.json           # run.json (read-only for tasks)
├── lib/
│   └── admingui.sh               # bash helpers: log_*, stage_*, set_progress (wrap aglog)
├── examples/
│   └── hello/                    # sample project: greet (stages, artifacts), countdown
└── TASK_CONTRACT.md              # env vars, file formats, exit-code semantics
```

The binary carries all of it:

- `admingui schema [name]` lists or prints the schemas;
- `admingui lib` prints the helper library;
- `admingui contract` prints `TASK_CONTRACT.md`;
- `admingui init-example [name]` writes an example project to `~/.config/admingui/<name>`
  and prints the `config.yaml` entry that would also use its environment file
  (auto-discovered projects have none);
- `admingui init-task [--name NAME] <project> <task>` writes `task.yaml` and an
  executable `run.sh` from `assets/templates/task`, then loads the task to check it.
- The GUI's **Projects > Add task…** renders a configured external Copier source into
  the project's `tasks/` directory, then loads the generated task to check it.

Neither init command overwrites anything. The examples and the template are tested end
to end: they are run by the real runner, and their output is checked against the
schemas. The library is checked with shellcheck when that is installed.

---

## 12. Architecture

### 12.1 Packages

```
cmd/admingui/            main: GUI (default) and subcommands
                         run | cancel | logs | history | reindex | prune | supervise |
                         validate | schema | init-task | init-example | lib | contract
cmd/aglog/               main: the aglog command for tasks (no cgo)
internal/aglog/          aglog: log records and locked read-modify-write of status.json
internal/xdg/            XDG path resolution
internal/config/         global config.yaml + project discovery (Viper); edits entries
internal/copier/             runs the configured Copier executable and standardized answers
internal/yamledit/       edit YAML files in place, keeping comments and unknown keys
internal/projectadmin/   add, change and remove projects (settings.cfg, config.yaml)
internal/bashenv/        static evaluation of bash environment files (§4.2)
internal/project/        Project model, env resolution
internal/task/           task.yaml loading and validation
internal/params/         parameter types, registry, resolvers (extension point)
internal/runner/         launch supervisor, embedded bash launcher, supervise loop, cancel,
                         reattach, UUIDv7
internal/runlog/         log record model, lenient parser, file tailer
internal/status/         status model, reader, structural validation
internal/store/          SQLite index, migrations
internal/watch/          polling file watcher (offset tailing, mtime/size checks)
internal/workspace/      loads config, all projects and tasks; keeps load errors per entry
internal/ui/             Fyne app: windows, widgets, view models, menu, help (help/*.md)
assets/                  embedded schemas, shell lib, examples (go:embed)
```

Dependencies flow downwards. `ui` depends on everything; nothing depends on `ui`. The
`runner`, `runlog`, `status` and `store` packages have no Fyne import and are fully
unit-testable.

### 12.2 Data flow

```
 GUI ──launch──► admingui supervise ──exec──► <shell> -c <command>
  ▲                    │ run.json, console.jsonl        │ logging.jsonl, status.json
  │                    ▼                                ▼
  └──── watch (poll 250 ms) ◄──── run dir (files are the source of truth)
  │
  └──── store (SQLite index) ◄── run.json changes
```

**Decision:** file watching uses stdlib polling (250 ms while a run is visible, 2 s for
background runs) instead of fsnotify. It is simpler, works on network homes, and needs one
dependency less. Logs are tailed by byte offset, so each poll reads only new data.

### 12.3 UI

```
┌───────────────────────────────────────────────────────────────────────────┐
│ admingui                                          [search]  [⟳] [⚙]      │
├───────────────────┬───────────────────────────────────────────────────────┤
│ ▾ billing         │ Monthly invoice report                    [▶ Run]     │
│   ● invoice-report│ Builds the invoice report for a given month.          │
│   ○ dunning       │ Month [2026-11   ]  Environment [test ▾]              │
│ ▾ infra           │ ───────────────────────────────────────────────────── │
│   ◐ backup-check  │ Run 0193f2a8 · RUNNING · 00:01:29        [■ Stop]     │
│                   │ ┌ Logging ┬ Status ┬ History ┬ Artifacts ┐           │
│                   │ │ 14:02:12 INFO  fetch  Fetched 1243 invoices        │
│                   │ │ 14:02:25 WARN  build  Missing VAT for 3 customers  │
│                   │ │ 14:02:30 ERROR build  …                            │
│                   │ │ [severity ▾] [stage ▾] [filter…]  [✓ follow]       │
│                   │ └──────────────────────────────────────────────┘     │
├───────────────────┴───────────────────────────────────────────────────────┤
│ 2 running · last: backup-check SUCCESS 3 m ago                            │
└───────────────────────────────────────────────────────────────────────────┘
```

- **Left:** a project/task tree with a state icon from each task's latest run (running ◐,
  success ●, failed ✕).
- **Top right:** the task description and a parameter form generated from the definitions.
- **Run panel tabs:**
  - **Logging:** a virtualised `widget.List` (handles large logs) with a ring buffer of
    `log_max_lines` lines. Each line is coloured by severity (TRACE/DEBUG grey, INFO
    default, WARN amber, ERROR/FATAL red). It has stage and severity filters and a text
    filter. A row expands to show its attributes, trace ID and span ID. When **follow** is
    on, the list auto-scrolls; scrolling up turns it off.
  - **Status:** an ordered stage list with a state icon, duration, message and progress
    bar. It is hidden when the task declares no stages and never wrote a status.
  - **History:** a table of past runs for the task with start time, state, duration, exit
    code and parameters. Selecting a row opens that run in the panel; there is also a
    "Re-run with these parameters" action.
  - **Artifacts:** files in the per-run artifact dir. (This tab is an addition to the
    spec, which lists Logging, Status and History.)
- **Following the active run:** when a task is selected and a run of it starts (from this
  GUI or the CLI), the panel switches to that run, unless the user has pinned an older run.
- **Threading:** a ticker goroutine schedules a tick on the Fyne thread with
  `fyne.DoAndWait`; the tick polls the visible run (every 250 ms) and the index's
  active runs (every 2 s). The tick does the file I/O itself: stats, and the bytes
  appended since the last poll, capped at 4 MiB per file per tick so that opening a
  large log does not freeze the window. Run starts, which wait for the supervisor,
  happen on a goroutine and report back through `fyne.Do`.
- **Notifications:** a desktop notification (`fyne.App.SendNotification`) when a
  background run finishes.
- **Broken configuration** is shown, not hidden: a project or task that fails to load
  appears in the tree with a warning icon, and selecting it shows the error.

**As built (v1):** differences from the sketch above:

- The log line details (attributes, resource, trace and span IDs) appear in a pane under
  the list for the selected line, rather than in an expanding row.
- **Follow** is a checkbox. Fyne 2.8's `List` has no scroll callback, so scrolling up
  does not turn it off.
- History's action is **Use these parameters**: it fills the form (secrets excepted,
  as they are not stored) and the user presses Run. It does not start a run by itself.
- The Status tab is always present; for a task without stages it says so.
- The run line has **Show latest run** when an older run is pinned from History.
- No settings dialog yet: the theme and limits come from `config.yaml`, and the reload
  button re-reads the configuration.
- **Main menu.** *Projects*: New project (Ctrl+N), Add task, Edit project (Ctrl+E),
  Remove project, secret management, Reload (Ctrl+R) and Quit (Ctrl+Q, which asks about
  active runs like closing the window). *Help*: User guide, Task contract and About.
  Add task renders a configured Copier source into the selected project's `tasks/`
  directory; the project page has Edit and Remove buttons too. The shortcuts are added
  to the window's canvas, because Fyne's Linux menu bar only displays them.
- **Project dialogs** write `settings.cfg` and the project's `config.yaml` entry through
  `projectadmin`, which edits the YAML in place: comments, key order and settings
  admingui does not know are kept. A project that fails to load can still be edited, as
  the dialog reads the files rather than the loaded project. A project cannot be
  renamed: its name is its folder, and its run history is indexed under it.
- **Removing a project deletes nothing.** It removes the `config.yaml` entry and renames
  `<config dir>/<name>/settings.cfg` to `settings.cfg.removed` (`.removed.2`, … if that
  exists), so discovery no longer finds it. Tasks, the environment file, run history and
  artifacts stay; renaming the file back restores the project.
- **Help** is a separate window with a topic list: the user guide in
  `internal/ui/help/*.md` (embedded, ordered by file name) and the task contract from
  `assets/TASK_CONTRACT.md`, rendered with Fyne's Markdown support. A test keeps every
  "Projects > …" and "Help > …" reference pointing at a real menu item, and code lines
  within 80 characters, as code blocks do not wrap.

---

## 13. Build, platform, dependencies

- **Go:** latest stable release, with the `go` and `toolchain` lines pinned in `go.mod`.
- **Dependencies (pinned):**
  - `fyne.io/fyne/v2` (latest stable 2.x)
  - `github.com/spf13/viper` (latest stable 1.x)
  - `github.com/mattn/go-sqlite3` (SQLite, cgo)
  - `github.com/santhosh-tekuri/jsonschema/v6` (only for `admingui validate`)
  - Everything else uses the stdlib: `log/slog`, `encoding/json`, `os/exec`, `crypto/rand`,
    `embed`, `flag`.
- **X11 / Wayland:** Fyne selects the backend at build time. `make build` produces the
  default build, which runs on X11 and on Wayland through XWayland. `make build-wayland`
  adds `-tags wayland` for a native Wayland binary.
- **RHEL 10 build deps:** `gcc`, `libX11-devel`, `libXcursor-devel`, `libXrandr-devel`,
  `libXinerama-devel`, `libXi-devel`, `libXxf86vm-devel`, `mesa-libGL-devel`,
  `wayland-devel`, `libxkbcommon-devel`. These are documented, and `make deps-check`
  verifies them.
- **Makefile targets:** `build`, `build-wayland`, `test`, `test-race`, `lint` (`go vet`,
  `gofmt`), `install` (`PREFIX=~/.local`, also installs a `.desktop` file and icon),
  `dist` (tarball), `clean`.
- **Testing:**
  - Unit tests cover the bash env-file parser (assignments, quoting, expansion, nesting, unresolved values), env resolution precedence, task and param
    validation, the lenient log parser (a table of real-world logger outputs), status
    validation, UUIDv7 ordering and store migrations.
  - Integration tests run `admingui supervise` against small shell tasks in `t.TempDir()`:
    sourcing the env file, the re-assert order, exit code 125 for an unreadable env file,
    exit codes, timeout, cancel and process-group kill, and the LOST case.
  - The UI view models are tested without a display; widget tests use
    `fyne.io/fyne/v2/test`.

---

## 14. Decisions taken (review of 2026-12-18)

1. **SQLite driver:** `github.com/mattn/go-sqlite3` (cgo is required by Fyne anyway).
2. **Per-task JSON Schema validation:** `github.com/santhosh-tekuri/jsonschema/v6`, used
   only by `admingui validate`.
3. **Closing the GUI with active runs:** ask, with "leave running" as the default.
4. **`concurrency: single`:** a second run is refused in v1; no queue.
5. **Artifacts:** one subdir per run, `PROJ_ARTIFACT_DIR/<task>/<timestamp>-<short-uuid>/`.
6. **Parameter env names:** exact parameter name, no prefix. Parameters are re-asserted
   after the env file is sourced, so they win over it.
7. **Environment file:** a real bash file. The GUI parses it statically to find the `PROJ*`
   directories; the launcher sources it before every task (§4.2, §7.2).
8. **Leftover background processes:** stopped when the task ends (§7.4), with SIGTERM,
   then SIGKILL after the grace period. Decided 2026-12-18.
9. **Task IDs:** upper case is allowed, `[A-Za-z0-9][A-Za-z0-9._-]*` as for project
   names; IDs are case-sensitive (§5). Decided 2026-12-18.

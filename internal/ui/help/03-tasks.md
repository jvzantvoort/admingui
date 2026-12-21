# Tasks

A task is a folder `PROJDIR/tasks/<task>/` with a `task.yaml`. The folder name is the
task's ID: letters, digits, `.`, `_` and `-`. IDs are case-sensitive.

Create one from a configured Copier source with **Projects > Add task…**. The same
operation is available from the command line:

```
admingui init-task <project> <task>
```

Task sources are configured in `~/.config/admingui/config.yaml`:

```yaml
sources:
  - name: bash
    url: gh:jvzantvoort/admingui-task-bash
  - name: python
    url: gh:jvzantvoort/admingui-task-python
```

The form always asks for the task ID, name and description (`task_id`, `task_name`,
`task_description`) and fills in `project_name`. Below them are the other questions of
the source's `copier.yml`, with their help and defaults; leave a field with a computed
default empty to let the template fill it in. Copier is
run from `~/.cache/admingui/venv/bin/copier`; install it there before adding a task.
Then edit `task.yaml` (and `run.sh` or `run.py`) as needed.

## task.yaml

```yaml
name: Monthly invoice report
description: Builds the invoice report for a given month.
command: ./run.sh "$REPORT_MONTH"
shell: /bin/bash      # default: /bin/bash
workdir: .            # relative to the task folder (the default)
timeout: 30m          # optional: stop the run after 30s, 10m, 2h, ...
concurrency: single   # single (default): one run at a time; or parallel
env:                  # variables for this task
  - FORMAT=pdf
stages:               # optional: the steps the task reports progress on
  - { id: fetch, name: Fetch data }
  - { id: build, name: Build report }
parameters:
  - name: REPORT_MONTH
    label: Month
    type: string
    default: "2026-11"
    required: true
    pattern: '^\d{4}-\d{2}$'
    description: The month to report on (YYYY-MM).
```

Only `command` is required. With the default shell, the command runs in the same bash
that sourced the project's environment file, so it can call the functions defined
there.

## Parameters

Each parameter becomes a field in the task's form and an environment variable for the
task, named exactly as the parameter (`[A-Z_][A-Z0-9_]*`).

| Type | Field | Value |
|---|---|---|
| `string` | text field | the text |
| `int` | text field | a whole number |
| `bool` | check box | `true` or `false` |
| `choice` | drop-down list of `choices` | one of the choices |
| `path` | text field with **Browse…** | a file path |
| `secret` | hidden text field | the text; never written to disk |

- `required: true` refuses an empty value. A `bool` without a default is `false`.
- `pattern` is a regular expression the value must match; write `^…$` to match the
  whole value.
- **Defaults** in the form puts the default values back.
- Secret values are passed only in the task's environment. The run's record shows them
  as `(redacted)`, and **Use these parameters** on the History tab leaves them empty.

## Stages

Stages are the steps a task reports on. Declared stages are shown as PENDING when a run
starts; the task then marks them RUNNING, SUCCESS, FAILED or SKIPPED as it goes (see
**Writing tasks in bash** and **Writing tasks in Python**). A task may also report
stages it did not declare.

## Checking a task

```
admingui validate <project> <task>
```

shows how admingui reads the task, and reports mistakes in `task.yaml`. A task that fails
to load is shown in the list with a warning icon; select it to see the error.

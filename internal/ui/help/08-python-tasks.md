# Writing tasks in Python

Python tasks use the `admingui` package from **python-admingui**
(github.com/jvzantvoort/python-admingui). It connects Python's standard `logging`
module to admingui and keeps the run's stages, message and progress. It needs only the
standard library and Python 3.9 or later.

## Getting the package

Install it:

```
pip install git+https://github.com/jvzantvoort/python-admingui@v0.1.0
```

or copy its `admingui` folder into your task's folder: the task's folder is its working
directory, so `import admingui` finds it there. The example task **Run a command
(Python)** does that: install the example project (`admingui init-example`) and copy
`~/.config/admingui/hello/tasks/python-command/admingui/`. It is also installed with
admingui, in `share/admingui/examples/hello/tasks/python-command/`.

## A complete example

`task.yaml`:

```yaml
name: Disk usage report
command: exec python3 report.py
env:
  - PYTHONDONTWRITEBYTECODE=1   # no __pycache__ in the task folder
stages:
  - { id: scan,  name: Scan }
  - { id: write, name: Write the report }
parameters:
  - { name: TARGET, label: Folder, type: path, default: /usr/share/doc }
```

`report.py`:

```python
import os
import admingui as ag

log = ag.setup()  # from now on, every logger writes to admingui's log
target = os.environ["TARGET"]
artifacts = os.environ.get("ADMINGUI_ARTIFACT_DIR", ".")

with ag.stage("scan", "Scan"):
    # Each line du prints becomes a log line.
    result = ag.run_command(["du", "-sh", target])
    if result.returncode != 0:
        ag.die(f"du failed: exit status {result.returncode}", result.returncode)

with ag.stage("write"):
    path = os.path.join(artifacts, "report.txt")
    with open(path, "w") as f:
        f.write("done\n")
    log.info("Report written", extra={"path": path})

ag.set_message("Report ready")
ag.set_progress(1)
```

## What the package offers

| | |
|---|---|
| `log = ag.setup()` | sends all logging to admingui and returns a logger named after the task |
| `log.info("…", extra={"key": value})` | a log record; `extra` keys become its attributes |
| `log.exception("…")` | an ERROR record with the exception's type, message and stack trace |
| `with ag.stage(id, name):` | a stage: SUCCESS when the block ends, FAILED if it raises |
| `ag.stage_start`, `ag.stage_end`, `ag.stage_skip`, `ag.stage_message`, `ag.stage_progress` | as in the bash library |
| `ag.current_stage()` | the stage log records are tagged with |
| `ag.set_message`, `ag.set_progress` | the run's overall message and progress (0 to 1, or "40%") |
| `ag.run_command(argv, …)` | runs a command and logs each line: stdout as INFO, stderr as WARN |
| `ag.die(message, status)` | a FATAL record, fail the current stage, exit |

Levels map to admingui's severities: DEBUG, INFO, WARNING (WARN), ERROR and CRITICAL
(FATAL), plus `ag.TRACE` below DEBUG. Loggers of the libraries your task uses write to
admingui's log too. Uncaught exceptions are logged with their stack trace and fail the
current stage. A shell script the task runs can change stages with the bash library:
both update the status file under the same lock.

`run_command` does not use a shell: pass `["sh", "-c", "…"]` for pipes or redirection.
With `output="file.log"` it also writes the lines to a file.

## Handling Stop

**Stop** raises `ag.Stopped` in the main thread, so `with ag.stage(...)` blocks end
FAILED, `finally` clauses run, and the task exits with status 143. A Stop that arrives
while a log line or the status is being written waits until the write is done.

## Trying a script by hand

Outside admingui, log lines are printed to the terminal and the status is kept in
memory:

```
TARGET=/tmp python3 report.py
```

# Logs, status, history and artifacts

The lower half of a task's page shows one run: by default the latest, and a new run as
soon as it starts. The line above the tabs shows the run's ID, state and duration, with
**Stop** while it runs.

## Logging

Every log line has a time, a severity, the stage it belongs to, and a message.
Severities are coloured: DEBUG and TRACE grey, INFO normal, WARN amber, ERROR and FATAL
red.

- **Level:** show all lines, or only Debug, Info, Warnings or Errors and up.
- **Stage:** show only the lines of one stage.
- **Filter text:** show only lines that contain the text.
- **Console output:** also show what the task printed on stdout and stderr. Lines on
  stderr count as warnings.
- **Follow:** keep the newest line in view.

Select a line to see its details below the list: its attributes, such as a count or a
customer number, and its trace ID.

The log keeps the newest 50,000 lines in view (`ui.log_max_lines` in `config.yaml`). The
whole log stays in the run folder; `admingui logs <run folder>` prints it.

## Status

The stages of the run, in order, with their state, duration, message and progress bar,
and the run's overall message and progress. After a run ends, a stage still RUNNING is
shown as UNKNOWN, and a stage still PENDING as SKIPPED.

## History

The task's past runs, newest first, with start time, state, duration, exit status and
parameters. Select a run to show it in the panel; **Show latest run** goes back to the
newest. **Use these parameters** fills the form with that run's values (secrets
excepted), so you can run it again.

The History tab shows up to 200 runs per task (`ui.history_keep`). Old run folders stay on
disk until you remove them with `admingui prune`.

## Artifacts

The files the run wrote to its artifacts folder, with their sizes. **Open** opens the
selected file in its usual application; **Open folder** opens the folder. A run that
wrote nothing has no artifacts folder.

Artifacts are yours: admingui never deletes them, not even with `admingui prune`.

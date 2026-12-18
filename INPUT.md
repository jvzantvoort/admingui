# Project Specification — DevOps Task Workbench

In daily life I often am asked to execute common tasks like create reports,
trigger jobs, etc.. I do this from a Linux Desktop (RHEL10).

To speed this up I want a interface that allows my to group common tasks in
projects, select and execute tasks from these, have artifacts (like reports)
and logging in their own, though centralized place.

A project is defined by a set of configurations:

- environment_file, defines where to read the projects environment from.
- configuration_file, defines where to get the configuration for the project.

The environment_file can be empty. If empty:
* the PROJDIR environment variable is defined as
  ``$HOME/.config/admingui/<projectname>``.
* the PROJ_ARTIFACT_DIR environment variable is defined as
  ``$HOME/Downloads/<projectname>``.
* the PROJ_CACHE_DIR environment variable is defined as
  ``$HOME/.cache/admingui/<projectname>``.

The configuration_file is expected as
  ``$HOME/.config/admingui/<projectname>/settings.cfg``.

The configuration_file will be able to override PROJ_ARTIFACT_DIR and
PROJ_CACHE_DIR (``artifacts`` and ``cache`` respectively).

Tasks are isolated into their own shell. The shell inherits settings from the
hosting application.

It is expected that tasks are executed in the background. The UI follows the
active task if the active task is selected.

Tasks are started with a UUID to track its execution. The UUID marks its
location in the cache.

Tasks are executed separately and are expected to write progress in logging
folders determined by the admingui application.

The format of the logging must be specified for providers. I should support
where possible structured logging, trace correlation, metadata and more much
like expected from OTLP. Given that this is often difficult it is expected to
be on a best-effort basis. The location of logging is set to
``$HOME/.cache/admingui/<projectname>/<task>/<uuid>/logging.jsonl``

Status info can be maintained in
``$HOME/.cache/admingui/<projectname>/<task>/<uuid>/status.json``
The schema for this can be found in ``PROJDIR/tasks/<task>/status.schema``
It contains an ordered list of stages. The state of these stages are:

- PENDING
- RUNNING
- FAILED
- SUCCESS
- UNKNOWN
- SKIPPED

Each task run has a panel with multiple tabs:
- logging, this displays the formatted logging
- status, when provided 
- history, list of previous executions, their status and duration.

In the GUI the logging is traced and color coded where possible.

Parameters can be defined and provided as environment variables. This mechanism
is mean to be extended later so keep the layout flexible.

Definitions needed for other solution to create tasks must be provided as part
of the build.



## Technology Stack

| Component                | Technology                     |
|--------------------------|--------------------------------|
| Programming language     | Go                             |
| GUI framework            | Fyne v2                        |
| Configuration management | Viper                          |
| Persistent metadata      | SQLite                         |
| Configuration format     | YAML                           |
| Testing                  | Go testing framework           |
| Target platform          | Linux                          |
| Build automation         | Makefile                       |
| Version control          | Git                            |

Prefer the Go standard library over additional dependencies wherever practical.

Use stable dependency versions and pin them in `go.mod`.

Support both X11 and Wayland environments where supported by Fyne.

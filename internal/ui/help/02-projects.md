# Projects

A project groups related tasks and gives them a shared environment: the folders their
runs use, variables, and optionally a bash **environment file** for credentials and
helper functions.

## Creating a project

Choose **Projects > New project** (Ctrl+N). Only the name is required:

| Field | |
|---|---|
| Name | Letters, digits, `.`, `_` and `-`. It names the project's folder and cannot be changed later. |
| Display name | The name shown in the list. Default: the name. |
| Description | Shown on the project's page. |
| Environment file | An optional bash file that is sourced before every task. See below. |
| Artifacts folder | Where runs put files for you. Default: `~/Downloads/<project>`. |
| Cache folder | Where run logs and status are kept. Default: `~/.cache/admingui/<project>`. |
| Variables | `NAME=value` lines, passed to every task of the project. |

admingui creates `~/.config/admingui/<name>/settings.cfg` and an empty `tasks` folder.
Paths may start with `~` or use `$VAR`.

## Changing a project

Select the project, or one of its tasks, and choose **Projects > Edit project**
(Ctrl+E), or press **Edit project** on the project's page. This also works for a project
that fails to load, so you can fix a bad setting from here.

admingui changes only the settings you edit. Comments and other text you wrote in
`settings.cfg` and `config.yaml` stay.

### Keyring secrets

Add secret registrations to the project's **Secret registrations** field, one per line.
The left side becomes the environment variable for every task; use
`ENV_NAME=keyring-key` when the keyring entry has a different name. Then use
**Projects > Manage secrets…** to see the environment variable, keyring key, and whether
the value is stored. Set and remove values through **Set value…** or the corresponding
menu actions. The table never reveals values. Values are kept in GNOME Keyring and are
not written to `settings.cfg` or run history.

## Removing a project

**Projects > Remove project** makes admingui stop showing a project. **It deletes
nothing.** It:

- removes the project's entry from `config.yaml`, if it has one, and
- renames its `settings.cfg` to `settings.cfg.removed`, so admingui no longer finds it.

The tasks, the environment file, the run history and the artifacts stay where they are.
To bring the project back, rename `settings.cfg.removed` back to `settings.cfg`, choose
**Projects > Reload**, and set the environment file again if the project had one.

## settings.cfg

The project's settings are a YAML file, which you can also edit by hand:

```yaml
display_name: Billing             # optional; default: the project name
description: Monthly billing jobs
artifacts: ~/Reports/billing      # PROJ_ARTIFACT_DIR
cache: /var/tmp/admingui/billing  # PROJ_CACHE_DIR
env:                              # extra variables for every task
  - REGION=eu-west-1
secrets:                          # keyring entries for every task
  - API_TOKEN
```

`env` is a list of `NAME=value` strings, not a map, so that the names keep their case.

## The environment file

An environment file is an ordinary bash file. admingui **sources** it before every task
of the project, so it can do anything bash can:

```sh
export PROJDIR="$HOME/work/billing/admingui"
PROJ_ARTIFACT_DIR=${REPORT_ROOT:-$HOME/Reports}/billing
# This command runs only when a task starts:
export VAULT_TOKEN="$(pass show work/vault-token)"
# A function tasks can call:
aws_login() { aws sso login --profile billing; }
```

The GUI itself never runs the file. To find the project's folders, it reads the simple
assignments (`NAME=value`, `export NAME=value`) without executing anything. A command
like `$(pass show …)` therefore runs only when a task starts, and secrets never reach
admingui's own memory, its files or its database.

The environment file is registered in `~/.config/admingui/config.yaml`:

```yaml
projects:
  - name: billing
    environment_file: ~/work/billing/admingui.env
```

## The project folders

| Variable | Default | |
|---|---|---|
| `PROJDIR` | `~/.config/admingui/<project>` | the project's own folder; tasks are in `PROJDIR/tasks` |
| `PROJ_ARTIFACT_DIR` | `~/Downloads/<project>` | files runs produce for you |
| `PROJ_CACHE_DIR` | `~/.cache/admingui/<project>` | run logs, status and run records |

The environment file can change all three, for example to keep a project's tasks in a
git repository. `artifacts` and `cache` in `settings.cfg` win over the environment file.
The project's page shows the folders admingui resolved.

## Projects in other places

admingui finds every folder `~/.config/admingui/<name>/` that contains a `settings.cfg`.
A project can also live elsewhere: list it in `config.yaml` with an environment file that
sets `PROJDIR`, or with a `configuration_file` that points to its `settings.cfg`.

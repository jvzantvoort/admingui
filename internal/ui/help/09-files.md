# Files and configuration

admingui follows the XDG conventions; `XDG_CONFIG_HOME`, `XDG_CACHE_HOME` and
`XDG_STATE_HOME` move these folders. **Help > About admingui** shows the folders it uses.

| Path | |
|---|---|
| `~/.config/admingui/` | projects: `<project>/settings.cfg` and `<project>/tasks/` |
| `~/.config/admingui/config.yaml` | global settings and registered projects (optional) |
| `~/.cache/admingui/<project>/<task>/<run ID>/` | one run: `run.json`, `logging.jsonl`, `console.jsonl`, `status.json` |
| `~/Downloads/<project>/<task>/<date>-<id>/` | one run's artifacts |
| `~/.local/state/admingui/admingui.db` | the run index, rebuilt with `admingui reindex` |

## config.yaml

```yaml
projects:                    # projects with an environment file or elsewhere
  - name: billing
    environment_file: ~/work/billing/admingui.env
    configuration_file: ""   # optional: settings.cfg in another place
sources:                     # Copier sources used by Projects > Add task…
  - name: bash
    url: gh:jvzantvoort/admingui-task-bash
ui:
  theme: system              # system, light or dark
  log_max_lines: 50000       # log lines kept in view
  history_keep: 200          # runs shown per task, and kept by "prune"
```

The file is optional. **Projects > New project** and **Edit project** add and change
`projects` entries for you, and keep the rest of the file as it is. After editing the
file by hand, choose **Projects > Reload**.

## Run folders

Each run's folder holds:

| File | |
|---|---|
| `run.json` | the run's record: state, exit status, times, parameters (secrets redacted), command |
| `logging.jsonl` | the log records the task wrote |
| `console.jsonl` | what the task printed on stdout and stderr, and admingui's own notes |
| `status.json` | the task's last status: stages, message and progress |

These files are the truth; the run index is only a cache of them. Use `admingui prune`
to remove old run folders.

## JSON Schemas

Every file format has a JSON Schema, for editors that check YAML and JSON:
`admingui schema` lists them, and they are installed in `share/admingui/schemas/`. To
have an editor check a `task.yaml`, add a first line such as:

```yaml
# yaml-language-server: $schema=/usr/share/admingui/schemas/task.schema.json
```

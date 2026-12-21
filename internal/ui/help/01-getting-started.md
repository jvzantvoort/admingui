# Getting started

admingui is a workbench for tasks you run again and again: reports, checks, job
triggers, clean-ups. You group tasks into **projects**, start them with a few
**parameters**, and follow them while they run in the background: their log, their
progress through **stages**, the files they produce, and their history.

## The window

- **Left:** your projects and their tasks. The icon next to a task shows how its latest
  run went: running, succeeded or failed. A warning icon marks a project or task that
  cannot be loaded; select it to see why. Type in the search box to filter.
- **Right:** the selected task, with a form for its parameters and a **Run** button, and
  below it the current run with the tabs **Logging**, **Status**, **History** and
  **Artifacts**. Select a project to see its settings and folders.
- **Bottom:** how many runs are active and how the last one ended.

## Your first project in five minutes

1. Install the example project. In a terminal, run:

   ```
   admingui init-example
   ```

   Then choose **Projects > Reload** (Ctrl+R). The project **Hello** appears, with three
   tasks.
2. Select **Greet someone**, type a name and press **Run**. Watch the log fill in, the
   stages turn green on the **Status** tab, and the greeting appear on the **Artifacts**
   tab.
3. Select **Countdown** and run it. Press **Stop** before it ends: the run is
   CANCELLED. Run it again and close admingui while it runs: the run continues, and
   shows up again when you reopen admingui.
4. Select **Run a command (Python)**, enter a command such as `ls -l /etc`, and run it:
   every line the command prints becomes a log line.

## Your own project

1. Choose **Projects > New project** (Ctrl+N), enter a name, and press **Create**.
2. Configure a Copier source in `~/.config/admingui/config.yaml`, install Copier at
   `~/.cache/admingui/venv/bin/copier`, and choose **Projects > Add task…**:

   ```yaml
   sources:
     - name: bash
       url: gh:jvzantvoort/admingui-task-bash
   ```

   The form asks for the task ID, name and description plus the source's own
   questions, and creates the task in the project's `tasks/` directory. You can also create a task in a terminal:

   ```
   admingui init-task myproject my-task
   ```

   This creates `~/.config/admingui/myproject/tasks/my-task/` with a `task.yaml` and a
   `run.sh` you can change.
3. Choose **Projects > Reload**, select the task and run it.

The next topics explain projects, tasks and the run panel in detail. **Writing tasks in
bash** and **Writing tasks in Python** show how a task reports its progress.

## Menus and shortcuts

| Menu item | Shortcut | |
|---|---|---|
| Projects > New project | Ctrl+N | create a project |
| Projects > Add task | | create a task from a configured Copier source |
| Projects > Edit project | Ctrl+E | change the selected project |
| Projects > Remove project | | stop admingui from showing the selected project |
| Projects > Reload | Ctrl+R | read projects and tasks again after you changed files |
| Projects > Quit | Ctrl+Q | quit; asks what to do with active runs |
| Help > User guide | | this guide |
| Help > Task contract | | the reference for task authors |

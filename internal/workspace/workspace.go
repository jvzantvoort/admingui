// Package workspace loads everything a user has configured: the global configuration,
// every project and every task. The GUI shows broken projects and tasks next to the
// working ones, so a load error is kept with its entry instead of aborting the load.
package workspace

import (
	"errors"

	"github.com/jvzantvoort/admingui/internal/config"
	"github.com/jvzantvoort/admingui/internal/project"
	"github.com/jvzantvoort/admingui/internal/task"
	"github.com/jvzantvoort/admingui/internal/xdg"
)

// Project is a project with its tasks, or the reason it could not be loaded.
type Project struct {
	Ref     config.ProjectRef
	Project *project.Project // nil when Err is set
	Err     error

	Tasks    []*task.Task           // loaded tasks, sorted by ID
	TaskErrs map[string]*task.Error // broken tasks, by task ID
}

// Name is the project name.
func (p *Project) Name() string { return p.Ref.Name }

// DisplayName is the name to show.
func (p *Project) DisplayName() string {
	if p.Project != nil {
		return p.Project.DisplayName
	}
	return p.Ref.Name
}

// Task returns a loaded task by ID.
func (p *Project) Task(id string) (*task.Task, bool) {
	for _, t := range p.Tasks {
		if t.ID == id {
			return t, true
		}
	}
	return nil, false
}

// Workspace is the loaded configuration.
type Workspace struct {
	Dirs     xdg.Dirs
	Config   *config.Config
	Projects []*Project // sorted by name
}

// Load reads the configuration and loads every project and task. environ is the
// process environment as a map; getenv expands variables in config.yaml. Only an
// unreadable global configuration is an error.
func Load(dirs xdg.Dirs, environ map[string]string, getenv func(string) string) (*Workspace, error) {
	cfg, err := config.Load(dirs, getenv)
	if err != nil {
		return nil, err
	}
	w := &Workspace{Dirs: dirs, Config: cfg}
	for _, ref := range cfg.Projects {
		entry := &Project{Ref: ref, TaskErrs: map[string]*task.Error{}}
		entry.Project, entry.Err = project.Load(ref, dirs, environ)
		if entry.Err == nil {
			tasks, errs := task.LoadAll(entry.Project)
			entry.Tasks = tasks
			for _, err := range errs {
				var te *task.Error
				if errors.As(err, &te) {
					entry.TaskErrs[te.Task] = te
				}
			}
		}
		w.Projects = append(w.Projects, entry)
	}
	return w, nil
}

// Project returns a project by name.
func (w *Workspace) Project(name string) (*Project, bool) {
	for _, p := range w.Projects {
		if p.Name() == name {
			return p, true
		}
	}
	return nil, false
}

// Loaded returns the projects that loaded without error.
func (w *Workspace) Loaded() []*project.Project {
	var out []*project.Project
	for _, p := range w.Projects {
		if p.Project != nil {
			out = append(out, p.Project)
		}
	}
	return out
}

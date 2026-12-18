// Package task loads and validates task definitions: PROJDIR/tasks/<task>/task.yaml
// (docs/DESIGN.md section 5).
package task

import (
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/spf13/viper"

	"github.com/jvzantvoort/admingui/internal/bashenv"
	"github.com/jvzantvoort/admingui/internal/params"
	"github.com/jvzantvoort/admingui/internal/project"
)

// File names inside a task directory.
const (
	DefinitionFile   = "task.yaml"
	StatusSchemaFile = "status.schema"
)

// Defaults.
const (
	DefaultShell = "/bin/bash"

	ConcurrencySingle   = "single"
	ConcurrencyParallel = "parallel"
)

var (
	idRE      = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._-]*$`) // as project names
	stageIDRE = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._-]*$`)
)

// ValidID reports whether id can name a task directory.
func ValidID(id string) bool { return idRE.MatchString(id) }

// Stage is a stage declared in task.yaml, shown as PENDING before the task reports status.
type Stage struct {
	ID, Name string
}

// Task is a loaded and validated task definition.
type Task struct {
	ID          string // directory name
	Dir         string // absolute task directory
	Name        string // defaults to ID
	Description string
	Shell       string
	Command     string
	Workdir     string        // absolute
	Timeout     time.Duration // 0: none
	Concurrency string        // ConcurrencySingle or ConcurrencyParallel
	Env         []project.EnvVar
	Stages      []Stage
	Parameters  []params.Definition
	// StatusSchema is the path of the task's status.schema, or empty if there is none.
	StatusSchema string
	Warnings     []string
}

// Error reports an invalid task definition.
type Error struct {
	Task  string
	File  string
	Field string // e.g. "parameters[1] (MONTH)"; empty for the whole file
	Msg   string
}

func (e *Error) Error() string {
	field := ""
	if e.Field != "" {
		field = e.Field + ": "
	}
	return fmt.Sprintf("task %s: %s: %s%s", e.Task, e.File, field, e.Msg)
}

// LoadAll loads every task in the project's tasks directory, sorted by ID. Directories
// without a task.yaml are skipped. Tasks that fail to load are returned as errors (each
// an *Error) next to the tasks that did load.
func LoadAll(p *project.Project) ([]*Task, []error) {
	entries, err := os.ReadDir(p.TasksDir())
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, []error{err}
	}
	var tasks []*Task
	var errs []error
	for _, e := range entries { // os.ReadDir sorts by name
		if !e.IsDir() {
			continue
		}
		if _, err := os.Stat(filepath.Join(p.TaskDir(e.Name()), DefinitionFile)); err != nil {
			continue
		}
		t, err := Load(p, e.Name())
		if err != nil {
			errs = append(errs, err)
			continue
		}
		tasks = append(tasks, t)
	}
	return tasks, errs
}

var knownKeys = []string{"name", "description", "shell", "command", "workdir", "timeout", "concurrency", "env", "stages", "parameters"}

// Load loads one task of the project.
func Load(p *project.Project, id string) (*Task, error) {
	dir := p.TaskDir(id)
	file := filepath.Join(dir, DefinitionFile)
	fail := func(field, format string, args ...any) error {
		return &Error{Task: id, File: file, Field: field, Msg: fmt.Sprintf(format, args...)}
	}
	if !ValidID(id) {
		return nil, fail("", "invalid task directory name %q: use letters, digits, '.', '_' and '-', starting with a letter or digit", id)
	}

	v := viper.New()
	v.SetConfigFile(file)
	v.SetConfigType("yaml")
	if err := v.ReadInConfig(); err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			return nil, fail("", "task definition does not exist")
		}
		return nil, fail("", "%v", err)
	}

	t := &Task{
		ID:          id,
		Dir:         dir,
		Name:        id,
		Shell:       DefaultShell,
		Workdir:     dir,
		Concurrency: ConcurrencySingle,
	}
	for _, k := range v.AllKeys() {
		if !slices.Contains(knownKeys, strings.SplitN(k, ".", 2)[0]) {
			t.Warnings = append(t.Warnings, fmt.Sprintf("%s: unknown setting %q", file, k))
		}
	}

	str := func(key string) (string, error) {
		raw := v.Get(key)
		if raw == nil {
			return "", nil
		}
		s, ok := scalarString(raw)
		if !ok {
			return "", fail(key, "must be a string, not %T", raw)
		}
		return s, nil
	}

	var err error
	if t.Command, err = str("command"); err != nil {
		return nil, err
	}
	if strings.TrimSpace(t.Command) == "" {
		return nil, fail("command", "is required")
	}
	if s, err := str("name"); err != nil {
		return nil, err
	} else if s != "" {
		t.Name = s
	}
	if t.Description, err = str("description"); err != nil {
		return nil, err
	}

	if s, err := str("shell"); err != nil {
		return nil, err
	} else if s != "" {
		t.Shell = s
	}
	if !filepath.IsAbs(t.Shell) {
		return nil, fail("shell", "must be an absolute path, not %q", t.Shell)
	}
	if fi, err := os.Stat(t.Shell); err != nil || fi.IsDir() || fi.Mode().Perm()&0o111 == 0 {
		return nil, fail("shell", "%s is not an executable file", t.Shell)
	}

	if s, err := str("workdir"); err != nil {
		return nil, err
	} else if s != "" {
		t.Workdir = expandWorkdir(s, dir, p)
	}
	if fi, err := os.Stat(t.Workdir); err != nil || !fi.IsDir() {
		return nil, fail("workdir", "%s is not a directory", t.Workdir)
	}

	if s, err := str("timeout"); err != nil {
		return nil, err
	} else if s != "" {
		d, err := time.ParseDuration(s)
		if err != nil || d <= 0 {
			return nil, fail("timeout", "%q is not a positive duration such as 30m or 1h30m", s)
		}
		t.Timeout = d
	}

	if s, err := str("concurrency"); err != nil {
		return nil, err
	} else if s != "" {
		if s != ConcurrencySingle && s != ConcurrencyParallel {
			return nil, fail("concurrency", "must be %s or %s, not %q", ConcurrencySingle, ConcurrencyParallel, s)
		}
		t.Concurrency = s
	}

	if t.Env, err = parseEnv(v.Get("env"), fail); err != nil {
		return nil, err
	}
	if t.Stages, err = parseStages(v.Get("stages"), fail); err != nil {
		return nil, err
	}
	if t.Parameters, err = parseParameters(v.Get("parameters"), fail); err != nil {
		return nil, err
	}

	if err := t.checkStatusSchema(); err != nil {
		return nil, &Error{Task: id, File: filepath.Join(dir, StatusSchemaFile), Msg: err.Error()}
	}
	return t, nil
}

// expandWorkdir expands ~ and ${PROJDIR}-style references to the project directories,
// and makes the path absolute relative to the task directory.
func expandWorkdir(s, taskDir string, p *project.Project) string {
	dirs := map[string]string{}
	for _, e := range p.DirEnv() {
		dirs[e.Name] = e.Value
	}
	if home, err := os.UserHomeDir(); err == nil {
		dirs["HOME"] = home
		if s == "~" || strings.HasPrefix(s, "~/") {
			s = home + s[1:]
		}
	}
	s = os.Expand(s, func(name string) string {
		if v, ok := dirs[name]; ok {
			return v
		}
		return "${" + name + "}" // leave unknown references visible in the error
	})
	if !filepath.IsAbs(s) {
		s = filepath.Join(taskDir, s)
	}
	return filepath.Clean(s)
}

type failFunc func(field, format string, args ...any) error

func parseEnv(raw any, fail failFunc) ([]project.EnvVar, error) {
	if raw == nil {
		return nil, nil
	}
	list, ok := raw.([]any)
	if !ok {
		return nil, fail("env", "must be a list of NAME=value strings (a YAML map would lose the case of the names)")
	}
	var out []project.EnvVar
	for i, item := range list {
		field := fmt.Sprintf("env[%d]", i)
		s, ok := item.(string)
		name, value, found := strings.Cut(s, "=")
		if !ok || !found || !bashenv.IsName(name) {
			return nil, fail(field, "want NAME=value, got %v", item)
		}
		if why := params.ReservedName(name); why != "" {
			return nil, fail(field, "%s cannot be set: %s", name, why)
		}
		out = append(out, project.EnvVar{Name: name, Value: value})
	}
	return out, nil
}

func parseStages(raw any, fail failFunc) ([]Stage, error) {
	if raw == nil {
		return nil, nil
	}
	list, ok := raw.([]any)
	if !ok {
		return nil, fail("stages", "must be a list")
	}
	seen := map[string]bool{}
	var out []Stage
	for i, item := range list {
		field := fmt.Sprintf("stages[%d]", i)
		m, ok := item.(map[string]any)
		if !ok {
			return nil, fail(field, "must be a mapping with id and name")
		}
		id, _ := scalarString(m["id"])
		name, _ := scalarString(m["name"])
		if !stageIDRE.MatchString(id) {
			return nil, fail(field, "invalid stage id %q", id)
		}
		if seen[id] {
			return nil, fail(field, "stage id %q is used twice", id)
		}
		seen[id] = true
		if name == "" {
			name = id
		}
		out = append(out, Stage{ID: id, Name: name})
	}
	return out, nil
}

var knownParamKeys = []string{"name", "label", "type", "description", "default", "required", "pattern", "choices"}

func parseParameters(raw any, fail failFunc) ([]params.Definition, error) {
	if raw == nil {
		return nil, nil
	}
	list, ok := raw.([]any)
	if !ok {
		return nil, fail("parameters", "must be a list")
	}
	seen := map[string]bool{}
	var out []params.Definition
	for i, item := range list {
		field := fmt.Sprintf("parameters[%d]", i)
		m, ok := item.(map[string]any)
		if !ok {
			return nil, fail(field, "must be a mapping")
		}
		d := params.Definition{Type: params.TypeString, Extra: map[string]any{}}
		var err error
		get := func(key string) string {
			if err != nil || m[key] == nil {
				return ""
			}
			s, ok := scalarString(m[key])
			if !ok {
				err = fail(field, "%s must be a single value, not %T", key, m[key])
			}
			return s
		}
		d.Name = get("name")
		if d.Name != "" {
			field = fmt.Sprintf("parameters[%d] (%s)", i, d.Name)
		}
		d.Label = get("label")
		if s := get("type"); s != "" {
			d.Type = s
		}
		d.Description = get("description")
		d.Pattern = get("pattern")
		if _, d.HasDefault = m["default"]; d.HasDefault {
			d.Default = get("default")
		}
		if s := get("required"); s != "" {
			b, perr := strconv.ParseBool(s)
			if perr != nil && err == nil {
				err = fail(field, "required must be true or false")
			}
			d.Required = b
		}
		if err != nil {
			return nil, err
		}
		if c, ok := m["choices"]; ok {
			cl, ok := c.([]any)
			if !ok {
				return nil, fail(field, "choices must be a list")
			}
			for _, x := range cl {
				s, ok := scalarString(x)
				if !ok {
					return nil, fail(field, "choices must be single values")
				}
				d.Choices = append(d.Choices, s)
			}
		}
		for k, val := range m {
			if !slices.Contains(knownParamKeys, k) {
				d.Extra[k] = val // kept for parameter-type extensions
			}
		}
		if d.Label == "" {
			d.Label = d.Name
		}
		// A bool without a default is false, so the variable always has a usable value.
		if d.Type == params.TypeBool && !d.HasDefault {
			d.Default, d.HasDefault = "false", true
		}
		if err := params.Check(d); err != nil {
			return nil, fail(field, "%v", err)
		}
		if seen[d.Name] {
			return nil, fail(field, "parameter %s is defined twice", d.Name)
		}
		seen[d.Name] = true
		out = append(out, d)
	}
	return out, nil
}

// scalarString converts a YAML scalar to its string form.
func scalarString(v any) (string, bool) {
	switch x := v.(type) {
	case string:
		return x, true
	case bool:
		return strconv.FormatBool(x), true
	case int:
		return strconv.Itoa(x), true
	case int64:
		return strconv.FormatInt(x, 10), true
	case uint64:
		return strconv.FormatUint(x, 10), true
	case float64:
		return strconv.FormatFloat(x, 'f', -1, 64), true
	case time.Time:
		if x.Equal(x.Truncate(24 * time.Hour)) {
			return x.Format(time.DateOnly), true
		}
		return x.Format(time.RFC3339), true
	}
	return "", false
}

// checkStatusSchema records the task's status.schema and checks that it is JSON. Full
// JSON Schema validation is done by admingui validate.
func (t *Task) checkStatusSchema() error {
	path := filepath.Join(t.Dir, StatusSchemaFile)
	b, err := os.ReadFile(path)
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	var doc map[string]any
	if err := json.Unmarshal(b, &doc); err != nil {
		return fmt.Errorf("not a JSON object: %w", err)
	}
	t.StatusSchema = path
	return nil
}

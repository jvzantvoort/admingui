package runner

import (
	"crypto/rand"
	"encoding/hex"
	"fmt"
	"slices"
	"strings"

	"github.com/jvzantvoort/admingui/internal/params"
	"github.com/jvzantvoort/admingui/internal/project"
	"github.com/jvzantvoort/admingui/internal/secrets"
	"github.com/jvzantvoort/admingui/internal/task"
)

// envBuilder keeps the final value per name, with later sets winning, in first-set order.
type envBuilder struct {
	names  []string
	values map[string]string
}

func (b *envBuilder) set(name, value string) {
	if b.values == nil {
		b.values = map[string]string{}
	}
	if _, ok := b.values[name]; !ok {
		b.names = append(b.names, name)
	}
	b.values[name] = value
}

// runEnv is everything the supervisor's environment needs for one run.
type runEnv struct {
	run     RunID
	dir     string // run dir
	artDir  string
	proj    *project.Project
	task    *task.Task
	params  []params.Value
	secrets secrets.Store
	aglog   string // the aglog executable, or ""
}

// traceParent builds a W3C traceparent with the run ID as trace ID and a random root span.
func traceParent(id RunID) (string, error) {
	var span [8]byte
	if _, err := rand.Read(span[:]); err != nil {
		return "", err
	}
	return fmt.Sprintf("00-%s-%s-01", id.TraceID(), hex.EncodeToString(span[:])), nil
}

// environ returns the supervisor's environment: base (normally os.Environ()) plus the
// run's variables, in the order of precedence of docs/DESIGN.md section 7.2.
// Inherited values are overridden directly. The launcher re-asserts every admingui value
// after sourcing the environment file, using the __AG_<NAME> copies.
func (r runEnv) environ(base []string) ([]string, error) {
	tp, err := traceParent(r.run)
	if err != nil {
		return nil, err
	}

	var b envBuilder
	for _, e := range r.proj.DirEnv() {
		b.set(e.Name, e.Value)
	}
	for _, e := range r.proj.Env {
		b.set(e.Name, e.Value)
	}
	for _, secret := range r.proj.Secrets {
		if r.secrets == nil {
			return nil, fmt.Errorf("project secret %s: no keyring store configured", secret.Name)
		}
		value, err := r.secrets.Get(r.proj.Name, secret.Key)
		if err != nil {
			return nil, fmt.Errorf("project secret %s: %w", secret.Name, err)
		}
		b.set(secret.Name, value)
	}
	for _, e := range r.task.Env {
		b.set(e.Name, e.Value)
	}
	for _, v := range r.params {
		b.set(v.Name, v.Value)
	}
	for _, kv := range [][2]string{
		{"ADMINGUI_PROJECT", r.proj.Name},
		{"ADMINGUI_TASK", r.task.ID},
		{"ADMINGUI_TASK_DIR", r.task.Dir},
		{"ADMINGUI_RUN_ID", r.run.String()},
		{"ADMINGUI_RUN_DIR", r.dir},
		{"ADMINGUI_LOG_FILE", r.dir + "/" + LogFile},
		{"ADMINGUI_STATUS_FILE", r.dir + "/" + StatusFile},
		{"ADMINGUI_ARTIFACT_DIR", r.artDir},
		{"ADMINGUI_LIB", r.dir + "/" + LibFile},
		{"ADMINGUI_AGLOG", r.aglog},
		{"ADMINGUI_STAGES", stageIDs(r.task)},
		{"TRACEPARENT", tp},
		{"OTEL_SERVICE_NAME", r.proj.Name + "/" + r.task.ID},
		{"OTEL_RESOURCE_ATTRIBUTES", fmt.Sprintf("admingui.project=%s,admingui.task=%s,admingui.run_id=%s",
			r.proj.Name, r.task.ID, r.run)},
	} {
		b.set(kv[0], kv[1])
	}

	// Variables only the launcher reads; they are not re-asserted.
	launcher := map[string]string{
		"ADMINGUI_ENV_FILE":     r.proj.EnvironmentFile,
		"ADMINGUI_SHELL":        r.task.Shell,
		"ADMINGUI_COMMAND":      r.task.Command,
		"ADMINGUI_WORKDIR":      r.task.Workdir,
		"ADMINGUI_REASSERT":     strings.Join(b.names, " "),
		"ADMINGUI_WARN_CHANGED": strings.Join(project.DirVars, " "),
	}

	override := map[string]bool{}
	for _, n := range b.names {
		override[n] = true
		override["__AG_"+n] = true
	}
	for n := range launcher {
		override[n] = true
	}
	out := make([]string, 0, len(base)+2*len(b.names)+len(launcher))
	for _, kv := range base {
		name, _, _ := strings.Cut(kv, "=")
		// Drop overridden names and stale __AG_ copies from an outer admingui run.
		if !override[name] && !strings.HasPrefix(name, "__AG_") {
			out = append(out, kv)
		}
	}
	for _, n := range b.names {
		out = append(out, n+"="+b.values[n], "__AG_"+n+"="+b.values[n])
	}
	launcherNames := make([]string, 0, len(launcher))
	for n := range launcher {
		launcherNames = append(launcherNames, n)
	}
	slices.Sort(launcherNames)
	for _, n := range launcherNames {
		out = append(out, n+"="+launcher[n])
	}
	return out, nil
}

// stageIDs lists the task's declared stage IDs, space-separated, for the helper library.
func stageIDs(t *task.Task) string {
	ids := make([]string, len(t.Stages))
	for i, st := range t.Stages {
		ids[i] = st.ID
	}
	return strings.Join(ids, " ")
}

package copier

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"testing"
)

func writeFile(t *testing.T, path, content string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
}

func TestReadQuestions(t *testing.T) {
	dir := t.TempDir()
	writeFile(t, filepath.Join(dir, "copier.yaml"), `_min_copier_version: "9.0.0"
_secret_questions: [token]
task_id:
  type: str
  help: Directory name
  default: bash-task
default_command:
  type: str
  default: df -h
enabled: true
retries: 3
level:
  type: str
  choices: {Debug: debug, Info: {value: info}}
  default: info
langs:
  type: str
  multiselect: true
  choices: [go, sh]
  default: [go]
derived:
  type: str
  default: "{{ task_id }}-x"
token: ""
hidden: {type: str, default: x, when: false}
maybe: {type: str, when: "{{ enabled }}"}
settings:
  type: yaml
  multiline: true
  default: {a: 1}
---
!include extra/*.yml
`)
	writeFile(t, filepath.Join(dir, "extra", "more.yml"), "retries: {type: int, default: 5}\nextra: added\n")
	qs, err := ReadQuestions(dir)
	if err != nil {
		t.Fatal(err)
	}
	byName := map[string]Question{}
	var names []string
	for _, q := range qs {
		byName[q.Name] = q
		names = append(names, q.Name)
	}
	want := []string{"task_id", "default_command", "enabled", "retries", "level", "langs", "derived", "token", "maybe", "settings", "extra"}
	if !slices.Equal(names, want) {
		t.Errorf("questions = %v, want %v", names, want)
	}
	check := func(name string, ok bool) {
		t.Helper()
		if !ok {
			t.Errorf("%s: %+v", name, byName[name])
		}
	}
	q := byName["task_id"]
	check("task_id", q.Help == "Directory name" && q.Default == "bash-task" && q.Type == "str")
	q = byName["enabled"]
	check("enabled", q.Type == "bool" && q.Default == "true")
	q = byName["retries"]
	check("retries", q.Type == "int" && q.Default == "5") // the include replaces it
	q = byName["level"]
	check("level", len(q.Choices) == 2 && q.Choices[0] == Choice{"Debug", "debug"} && q.Choices[1] == Choice{"Info", "info"} && q.Default == "info")
	q = byName["langs"]
	check("langs", q.Multiselect && slices.Equal(q.DefaultList, []string{"go"}))
	q = byName["derived"]
	check("derived", q.DefaultTemplated && q.Default == "" && !q.HasLiteralDefault())
	check("token", byName["token"].Secret)
	check("maybe", byName["maybe"].Conditional)
	q = byName["settings"]
	check("settings", q.Multiline && q.Type == "yaml" && q.Default == "{a: 1}")
}

func TestReadQuestionsNeedsConfig(t *testing.T) {
	if _, err := ReadQuestions(t.TempDir()); err == nil {
		t.Fatal("no error for a directory without copier.yml")
	}
}

func TestGitURL(t *testing.T) {
	for in, want := range map[string]string{
		"gh:owner/repo":                   "https://github.com/owner/repo.git",
		"gl:group/repo.git":               "https://gitlab.com/group/repo.git",
		"git+https://example.com/x":       "https://example.com/x",
		"git@github.com:owner/repo.git":   "git@github.com:owner/repo.git",
		"https://example.com/owner/r.git": "https://example.com/owner/r.git",
	} {
		if got := gitURL(in); got != want {
			t.Errorf("gitURL(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestQuestionsFromGitUsesLatestTag(t *testing.T) {
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git is not installed")
	}
	repo := t.TempDir()
	git := func(args ...string) {
		t.Helper()
		cmd := exec.Command("git", append([]string{"-C", repo, "-c", "user.name=t", "-c", "user.email=t@example.com"}, args...)...)
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v\n%s", args, err, out)
		}
	}
	git("init", "--quiet")
	writeFile(t, filepath.Join(repo, "copier.yml"), "old: 1\n")
	git("add", ".")
	git("commit", "--quiet", "-m", "one")
	git("tag", "v1.2.0")
	writeFile(t, filepath.Join(repo, "copier.yml"), "released: 1\n")
	git("commit", "--quiet", "-am", "two")
	git("tag", "v1.10.0")
	writeFile(t, filepath.Join(repo, "copier.yml"), "unreleased: 1\n")
	git("commit", "--quiet", "-am", "three")

	qs, err := (&Runner{}).Questions(context.Background(), "file://"+repo)
	if err != nil {
		t.Fatal(err)
	}
	if len(qs) != 1 || qs[0].Name != "released" {
		t.Errorf("questions = %+v, want those of tag v1.10.0", qs)
	}
	// A local directory is read as it is.
	qs, err = (&Runner{}).Questions(context.Background(), repo)
	if err != nil {
		t.Fatal(err)
	}
	if len(qs) != 1 || qs[0].Name != "unreleased" {
		t.Errorf("questions = %+v, want the working tree's", qs)
	}
}

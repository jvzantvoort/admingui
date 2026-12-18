package yamledit

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"gopkg.in/yaml.v3"
)

func save(t *testing.T, d *Doc) string {
	t.Helper()
	if err := d.Save(); err != nil {
		t.Fatal(err)
	}
	b, err := os.ReadFile(d.Path)
	if err != nil {
		t.Fatal(err)
	}
	var v any
	if err := yaml.Unmarshal(b, &v); err != nil {
		t.Fatalf("invalid YAML written: %v\n%s", err, b)
	}
	return string(b)
}

func reload(t *testing.T, path string) *Doc {
	t.Helper()
	d, err := Load(path)
	if err != nil {
		t.Fatal(err)
	}
	return d
}

// A new file's header comment survives adding and removing every key, repeatedly.
func TestHeaderSurvivesEdits(t *testing.T) {
	path := filepath.Join(t.TempDir(), "sub", "settings.cfg")
	d := reload(t, path)
	d.SetHeadComment("Header line one.\n\nexample: value")
	got := save(t, d)
	want := "# Header line one.\n#\n# example: value\n"
	if got != want {
		t.Fatalf("new file:\n%q\nwant\n%q", got, want)
	}
	for round := 0; round < 3; round++ {
		d = reload(t, path)
		SetString(d.Map(), "display_name", "X")
		Set(d.Map(), "env", Strings([]string{"A=1"}))
		got = save(t, d)
		if !strings.Contains(got, "# Header line one.") || !strings.Contains(got, "display_name: X\n") ||
			!strings.Contains(got, "env:\n  - A=1\n") || strings.Contains(got, "{") {
			t.Fatalf("round %d, keys set:\n%s", round, got)
		}
		d = reload(t, path)
		SetString(d.Map(), "display_name", "")
		Delete(d.Map(), "env")
		got = save(t, d)
		if !strings.Contains(got, "# Header line one.") || !strings.Contains(got, "# example: value") ||
			strings.Contains(got, "display_name") || strings.Contains(got, "{") {
			t.Fatalf("round %d, keys removed:\n%s", round, got)
		}
	}
}

func TestKeepsCommentsAndOrder(t *testing.T) {
	path := filepath.Join(t.TempDir(), "c.yaml")
	orig := "# top\na: 1 # one\n\n# about b\nb:\n  - x\nc: three\n"
	if err := os.WriteFile(path, []byte(orig), 0o600); err != nil {
		t.Fatal(err)
	}
	d := reload(t, path)
	SetString(d.Map(), "a", "2")
	SetString(d.Map(), "c", "")
	SetString(d.Map(), "d", "new")
	got := save(t, d)
	for _, want := range []string{"# top", "a: \"2\" # one", "# about b", "b:\n  - x", "d: new"} {
		if !strings.Contains(got, want) {
			t.Errorf("lacks %q:\n%s", want, got)
		}
	}
	if strings.Index(got, "a:") > strings.Index(got, "b:") || strings.Contains(got, "three") {
		t.Errorf("order or deletion wrong:\n%s", got)
	}
	if fi, _ := os.Stat(path); fi.Mode().Perm() != 0o600 {
		t.Errorf("mode %v, want 0600", fi.Mode().Perm())
	}
	if Get(d.Map(), "b").Kind != yaml.SequenceNode || Get(d.Map(), "zz") != nil {
		t.Error("Get")
	}
}

func TestRejectsNonMapping(t *testing.T) {
	path := filepath.Join(t.TempDir(), "l.yaml")
	if err := os.WriteFile(path, []byte("- a\n- b\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := Load(path); err == nil {
		t.Error("a list at the top level was accepted")
	}
}

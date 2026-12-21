// Package assets embeds the files shipped for task authors (docs/DESIGN.md section 11):
// JSON Schemas for every file format, the bash helper library, the example projects,
// the init-task template and the task contract.
package assets

import (
	"bytes"
	"embed"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"sort"
	"strings"
	"text/template"
)

// The Python package's __init__.py is named, as a directory pattern leaves out files
// that start with "_" or ".".
//
//go:embed schemas/*.schema.json lib/admingui.sh examples templates TASK_CONTRACT.md
//go:embed examples/hello/tasks/python-command/admingui/__init__.py
var files embed.FS

// FS returns the embedded files, rooted at this directory (schemas/…, lib/…).
func FS() fs.FS { return files }

// SchemaNames lists the schema names, e.g. "status" for schemas/status.schema.json.
func SchemaNames() []string {
	entries, _ := files.ReadDir("schemas")
	names := make([]string, 0, len(entries))
	for _, e := range entries {
		names = append(names, strings.TrimSuffix(e.Name(), ".schema.json"))
	}
	sort.Strings(names)
	return names
}

// Schema returns the schema with the given name.
func Schema(name string) ([]byte, error) {
	return files.ReadFile("schemas/" + name + ".schema.json")
}

// Lib returns the bash helper library, lib/admingui.sh.
func Lib() []byte {
	b, err := files.ReadFile("lib/admingui.sh")
	if err != nil {
		panic(err) // embedded: cannot happen
	}
	return b
}

// TaskContract returns TASK_CONTRACT.md.
func TaskContract() []byte {
	b, _ := files.ReadFile("TASK_CONTRACT.md")
	return b
}

// ExampleNames lists the example projects.
func ExampleNames() []string {
	entries, _ := files.ReadDir("examples")
	var names []string
	for _, e := range entries {
		names = append(names, e.Name())
	}
	return names
}

// ErrExists is returned when a file to be written already exists.
var ErrExists = errors.New("already exists")

// WriteExample writes an example project to dir, which must not exist yet.
func WriteExample(name, dir string) error {
	sub, err := fs.Sub(files, "examples/"+name)
	if err != nil {
		return err
	}
	if _, err := fs.Stat(sub, "."); err != nil {
		return fmt.Errorf("no example %q (have: %s)", name, strings.Join(ExampleNames(), ", "))
	}
	return writeTree(sub, dir, nil)
}

// TaskData fills in the task template.
type TaskData struct {
	Project string
	ID      string
	Name    string
}

// WriteTaskTemplate writes a new task, from templates/task, to dir, which must not
// exist yet.
func WriteTaskTemplate(dir string, data TaskData) error {
	sub, err := fs.Sub(files, "templates/task")
	if err != nil {
		return err
	}
	return writeTree(sub, dir, func(name string, b []byte) ([]byte, error) {
		t, err := template.New(name).Option("missingkey=error").Parse(string(b))
		if err != nil {
			return nil, err
		}
		var out bytes.Buffer
		err = t.Execute(&out, data)
		return out.Bytes(), err
	})
}

// writeTree copies src to a new directory dst. Shell scripts are made executable.
func writeTree(src fs.FS, dst string, transform func(name string, b []byte) ([]byte, error)) error {
	if _, err := os.Lstat(dst); err == nil {
		return fmt.Errorf("%s %w", dst, ErrExists)
	}
	// Build everything first, so that a failure leaves nothing behind.
	type file struct {
		path string
		data []byte
		mode os.FileMode
	}
	var out []file
	err := fs.WalkDir(src, ".", func(p string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		b, err := fs.ReadFile(src, p)
		if err != nil {
			return err
		}
		if transform != nil {
			if b, err = transform(p, b); err != nil {
				return err
			}
		}
		mode := os.FileMode(0o644)
		if path.Ext(p) == ".sh" {
			mode = 0o755
		}
		out = append(out, file{filepath.Join(dst, filepath.FromSlash(p)), b, mode})
		return nil
	})
	if err != nil {
		return err
	}
	for _, f := range out {
		if err := os.MkdirAll(filepath.Dir(f.path), 0o755); err != nil {
			return err
		}
		if err := os.WriteFile(f.path, f.data, f.mode); err != nil {
			return err
		}
	}
	return nil
}

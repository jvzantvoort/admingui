// Package assets embeds the files shipped for task authors: JSON Schemas for every file
// format (docs/DESIGN.md section 11). Later: the bash helper library and examples.
package assets

import (
	"embed"
	"io/fs"
	"sort"
	"strings"
)

//go:embed schemas/*.schema.json
var files embed.FS

// FS returns the embedded files, rooted at this directory (schemas/…).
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

package assets

import (
	"encoding/json"
	"slices"
	"testing"
)

func TestSchemasAreValidJSON(t *testing.T) {
	names := SchemaNames()
	for _, want := range []string{"log-record", "run", "settings", "status", "task"} {
		if !slices.Contains(names, want) {
			t.Errorf("schema %q missing; have %v", want, names)
		}
	}
	for _, n := range names {
		b, err := Schema(n)
		if err != nil {
			t.Fatal(err)
		}
		var v map[string]any
		if err := json.Unmarshal(b, &v); err != nil {
			t.Errorf("%s: %v", n, err)
		}
		if v["$schema"] == nil {
			t.Errorf("%s: missing $schema", n)
		}
	}
}

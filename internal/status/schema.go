package status

import (
	"bytes"
	"fmt"
	"net/url"
	"path/filepath"

	"github.com/santhosh-tekuri/jsonschema/v6"

	"github.com/jvzantvoort/admingui/assets"
)

// BaseSchemaID is the $id of the shipped status schema. A task's status.schema refers to
// it with {"$ref": BaseSchemaID}; it resolves to the embedded copy, without network access.
const BaseSchemaID = "https://github.com/jvzantvoort/admingui/schemas/status.schema.json"

// compiler returns a JSON Schema compiler that knows the embedded base schema. It loads
// other references from local files only.
func compiler() (*jsonschema.Compiler, error) {
	b, err := assets.Schema("status")
	if err != nil {
		return nil, err
	}
	doc, err := jsonschema.UnmarshalJSON(bytes.NewReader(b))
	if err != nil {
		return nil, err
	}
	c := jsonschema.NewCompiler()
	if err := c.AddResource(BaseSchemaID, doc); err != nil {
		return nil, err
	}
	return c, nil
}

// CompileSchema compiles a status schema: the task's status.schema at path, or the base
// schema when path is empty.
func CompileSchema(path string) (*jsonschema.Schema, error) {
	c, err := compiler()
	if err != nil {
		return nil, err
	}
	loc := BaseSchemaID
	if path != "" {
		abs, err := filepath.Abs(path)
		if err != nil {
			return nil, err
		}
		loc = (&url.URL{Scheme: "file", Path: abs}).String()
	}
	s, err := c.Compile(loc)
	if err != nil {
		return nil, fmt.Errorf("status schema %s: %w", displayPath(path), err)
	}
	return s, nil
}

// ValidateAgainstSchema checks status.json content against a status schema (see
// CompileSchema for path). The error lists every violation.
func ValidateAgainstSchema(statusJSON []byte, schemaPath string) error {
	s, err := CompileSchema(schemaPath)
	if err != nil {
		return err
	}
	inst, err := jsonschema.UnmarshalJSON(bytes.NewReader(statusJSON))
	if err != nil {
		return fmt.Errorf("status: %w", err)
	}
	if err := s.Validate(inst); err != nil {
		return fmt.Errorf("status does not match %s: %w", displayPath(schemaPath), err)
	}
	return nil
}

func displayPath(path string) string {
	if path == "" {
		return "the base status schema"
	}
	return path
}

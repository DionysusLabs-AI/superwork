package schemautil

import (
	"fmt"

	"github.com/santhosh-tekuri/jsonschema/v6"
)

// Validate validates data against a JSON Schema 2020-12 document given as a map.
// Returns nil when schema is empty/nil.
func Validate(schema map[string]any, data any) error {
	if len(schema) == 0 {
		return nil
	}
	c := jsonschema.NewCompiler()
	const url = "mem://schema.json"
	if err := c.AddResource(url, schema); err != nil {
		return fmt.Errorf("schema invalid: %w", err)
	}
	sch, err := c.Compile(url)
	if err != nil {
		return fmt.Errorf("schema compile: %w", err)
	}
	if err := sch.Validate(data); err != nil {
		return fmt.Errorf("schema validate: %w", err)
	}
	return nil
}

// Normalize converts a decoded JSON value (map[string]any) into a schema-friendly map.
func Normalize(v any) map[string]any {
	if m, ok := v.(map[string]any); ok {
		return m
	}
	return nil
}

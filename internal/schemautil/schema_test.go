package schemautil

import "testing"

func TestValidate(t *testing.T) {
	schema := map[string]any{
		"type": "object",
		"properties": map[string]any{
			"order_id": map[string]any{"type": "string"},
			"amount":   map[string]any{"type": "number"},
		},
		"required": []any{"order_id"},
	}
	if err := Validate(schema, map[string]any{"order_id": "SO-1", "amount": 12.5}); err != nil {
		t.Fatalf("expected valid, got %v", err)
	}
	if err := Validate(schema, map[string]any{"amount": 1}); err == nil {
		t.Fatalf("expected required violation")
	}
	if err := Validate(schema, map[string]any{"order_id": 123}); err == nil {
		t.Fatalf("expected type violation")
	}
	if err := Validate(nil, map[string]any{}); err != nil {
		t.Fatalf("empty schema must pass: %v", err)
	}
}

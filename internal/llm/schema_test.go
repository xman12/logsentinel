package llm

import (
	"encoding/json"
	"testing"
)

func TestSanitizeToolSchemaFixesPHPEmptyArrays(t *testing.T) {
	// Typical PHP Symfony MCP output where json_encode([]) turns empty objects into [].
	rawJSON := `{
		"type": "object",
		"properties": [],
		"required": [],
		"$defs": [],
		"additionalProperties": []
	}`
	var parsed map[string]any
	if err := json.Unmarshal([]byte(rawJSON), &parsed); err != nil {
		t.Fatal(err)
	}

	clean := SanitizeToolSchema(parsed)
	props, ok := clean["properties"].(map[string]any)
	if !ok {
		t.Fatalf("expected properties to be object map, got %T (%#v)", clean["properties"], clean["properties"])
	}
	if len(props) != 0 {
		t.Fatalf("expected empty properties object, got %#v", props)
	}
	if _, exists := clean["$defs"]; exists {
		t.Fatalf("expected invalid $defs array to be removed, got %#v", clean["$defs"])
	}
	if _, exists := clean["additionalProperties"]; exists {
		t.Fatalf("expected invalid additionalProperties array to be removed, got %#v", clean["additionalProperties"])
	}
	if _, exists := clean["required"]; exists {
		t.Fatalf("expected empty required array to be removed, got %#v", clean["required"])
	}

	// Verify marshaled JSON has `"properties":{}` and not `"properties":[]`.
	b, err := json.Marshal(clean)
	if err != nil {
		t.Fatal(err)
	}
	if string(b) != `{"properties":{},"type":"object"}` {
		t.Fatalf("unexpected marshaled schema: %s", string(b))
	}
}

func TestSanitizeToolSchemaRecursesIntoNestedObjectsAndArrays(t *testing.T) {
	rawJSON := `{
		"type": "object",
		"properties": {
			"filter": {
				"type": "object",
				"properties": []
			},
			"items_list": {
				"type": "array",
				"items": {
					"type": "object",
					"properties": []
				}
			},
			"bad_prop": [],
			"union": {
				"anyOf": [
					{"type": "object", "properties": []},
					{"type": "string"}
				]
			}
		},
		"required": ["filter"]
	}`
	var parsed map[string]any
	if err := json.Unmarshal([]byte(rawJSON), &parsed); err != nil {
		t.Fatal(err)
	}

	clean := SanitizeToolSchema(parsed)
	props := clean["properties"].(map[string]any)

	filter := props["filter"].(map[string]any)
	if _, ok := filter["properties"].(map[string]any); !ok {
		t.Fatalf("nested filter.properties must be map, got %T", filter["properties"])
	}

	itemsList := props["items_list"].(map[string]any)
	itemObj := itemsList["items"].(map[string]any)
	if _, ok := itemObj["properties"].(map[string]any); !ok {
		t.Fatalf("nested items.properties must be map, got %T", itemObj["properties"])
	}

	if _, ok := props["bad_prop"].(map[string]any); !ok {
		t.Fatalf("bad_prop must be converted to object map, got %T", props["bad_prop"])
	}

	union := props["union"].(map[string]any)
	anyOf := union["anyOf"].([]any)
	firstBranch := anyOf[0].(map[string]any)
	if _, ok := firstBranch["properties"].(map[string]any); !ok {
		t.Fatalf("anyOf[0].properties must be map, got %T", firstBranch["properties"])
	}

	req := clean["required"].([]string)
	if len(req) != 1 || req[0] != "filter" {
		t.Fatalf("expected required=[filter], got %#v", req)
	}
}

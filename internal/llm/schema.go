package llm

// SanitizeToolSchema recursively normalizes a JSON Schema object for LLM tool calling.
// In particular, PHP/Python servers frequently emit empty JSON arrays (`[]`) where
// JSON Schema requires objects (`{}`), e.g. `"properties": []` or `"$defs": []`,
// which strict validators such as llama-server (llama.cpp), OpenAI, and Anthropic reject.
func SanitizeToolSchema(schema map[string]any) map[string]any {
	if len(schema) == 0 {
		return map[string]any{
			"type":       "object",
			"properties": map[string]any{},
		}
	}
	out := sanitizeSchemaNode(schema)
	if _, ok := out["type"].(string); !ok {
		out["type"] = "object"
	}
	if out["type"] == "object" {
		if _, ok := out["properties"].(map[string]any); !ok {
			out["properties"] = map[string]any{}
		}
	}
	return out
}

func sanitizeSchemaNode(node map[string]any) map[string]any {
	out := make(map[string]any, len(node)+1)
	for k, v := range node {
		out[k] = v
	}

	if rawProps, exists := out["properties"]; exists {
		if props, ok := rawProps.(map[string]any); ok {
			cleanProps := make(map[string]any, len(props))
			for pk, pv := range props {
				if sub, ok := pv.(map[string]any); ok {
					cleanProps[pk] = sanitizeSchemaNode(sub)
				} else {
					cleanProps[pk] = map[string]any{}
				}
			}
			out["properties"] = cleanProps
		} else {
			// e.g. PHP json_encode([]) -> [] instead of {}
			out["properties"] = map[string]any{}
		}
	} else if out["type"] == "object" {
		out["properties"] = map[string]any{}
	}

	for _, mapKey := range []string{"$defs", "definitions", "patternProperties", "dependentSchemas"} {
		raw, exists := out[mapKey]
		if !exists {
			continue
		}
		m, ok := raw.(map[string]any)
		if !ok || len(m) == 0 {
			delete(out, mapKey)
			continue
		}
		clean := make(map[string]any, len(m))
		for dk, dv := range m {
			if sub, ok := dv.(map[string]any); ok {
				clean[dk] = sanitizeSchemaNode(sub)
			}
		}
		if len(clean) == 0 {
			delete(out, mapKey)
		} else {
			out[mapKey] = clean
		}
	}

	if rawItems, exists := out["items"]; exists {
		switch it := rawItems.(type) {
		case map[string]any:
			out["items"] = sanitizeSchemaNode(it)
		case []any:
			clean := make([]any, 0, len(it))
			for _, elem := range it {
				if sub, ok := elem.(map[string]any); ok {
					clean = append(clean, sanitizeSchemaNode(sub))
				}
			}
			if len(clean) == 0 {
				delete(out, "items")
			} else {
				out["items"] = clean
			}
		default:
			delete(out, "items")
		}
	}

	if rawAdd, exists := out["additionalProperties"]; exists {
		switch ap := rawAdd.(type) {
		case bool:
			// valid boolean schema
		case map[string]any:
			out["additionalProperties"] = sanitizeSchemaNode(ap)
		default:
			delete(out, "additionalProperties")
		}
	}

	for _, combKey := range []string{"anyOf", "oneOf", "allOf"} {
		raw, exists := out[combKey]
		if !exists {
			continue
		}
		arr, ok := raw.([]any)
		if !ok || len(arr) == 0 {
			delete(out, combKey)
			continue
		}
		clean := make([]any, 0, len(arr))
		for _, elem := range arr {
			if sub, ok := elem.(map[string]any); ok {
				clean = append(clean, sanitizeSchemaNode(sub))
			}
		}
		if len(clean) == 0 {
			delete(out, combKey)
		} else {
			out[combKey] = clean
		}
	}

	if rawReq, exists := out["required"]; exists {
		var reqList []string
		switch rq := rawReq.(type) {
		case []string:
			for _, s := range rq {
				if s != "" {
					reqList = append(reqList, s)
				}
			}
		case []any:
			for _, elem := range rq {
				if s, ok := elem.(string); ok && s != "" {
					reqList = append(reqList, s)
				}
			}
		}
		if len(reqList) == 0 {
			delete(out, "required")
		} else {
			out["required"] = reqList
		}
	}

	return out
}

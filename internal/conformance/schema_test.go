package conformance_test

import (
	"encoding/json"
	"fmt"
	"slices"
	"testing"
)

var bannedKeywords = []string{"$ref", "$defs", "oneOf", "anyOf", "allOf", "const", "not"}

// schemaProblems lists what some clients, such as Gemini, reject in a tool input schema.
func schemaProblems(path string, node any) []string {
	m, ok := node.(map[string]any)
	if !ok {
		return nil
	}
	var out []string
	for _, k := range bannedKeywords {
		if _, has := m[k]; has {
			out = append(out, fmt.Sprintf("%s uses %s", path, k))
		}
	}
	if _, isList := m["type"].([]any); isList {
		out = append(out, path+" has a type array")
	}
	switch m["type"] {
	case "array":
		if m["items"] == nil {
			out = append(out, path+" is an array without items")
		}
	case "object":
		if m["properties"] == nil {
			out = append(out, path+" is an object without properties")
		}
		if ap, has := m["additionalProperties"]; !has || ap != false {
			out = append(out, path+" does not set additionalProperties to false")
		}
	}
	if items := m["items"]; items != nil {
		out = append(out, schemaProblems(path+"[]", items)...)
	}
	props, _ := m["properties"].(map[string]any)
	for _, name := range sortedKeys(props) {
		out = append(out, schemaProblems(path+"."+name, props[name])...)
	}
	return out
}

func sortedKeys(m map[string]any) []string {
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	slices.Sort(keys)
	return keys
}

func TestEveryToolInputSchemaUsesOnlyWhatStrictClientsAccept(t *testing.T) {
	for _, b := range servers(t, "write") {
		for _, tool := range b.client.Tools() {
			raw, err := json.Marshal(tool.InputSchema)
			if err != nil {
				t.Fatal(err)
			}
			var schema any
			if err := json.Unmarshal(raw, &schema); err != nil {
				t.Fatal(err)
			}
			for _, p := range schemaProblems(tool.Name, schema) {
				t.Errorf("%s: %s", b.name, p)
			}
		}
	}
}

func TestTheSchemaCheckFindsEachRejectedConstruct(t *testing.T) {
	bad := map[string]string{
		"ref":        `{"type":"object","properties":{"a":{"$ref":"#/x"}},"additionalProperties":false}`,
		"anyOf":      `{"type":"object","properties":{"a":{"anyOf":[{"type":"string"}]}},"additionalProperties":false}`,
		"type array": `{"type":"object","properties":{"a":{"type":["string","null"]}},"additionalProperties":false}`,
		"no items":   `{"type":"object","properties":{"a":{"type":"array"}},"additionalProperties":false}`,
		"open":       `{"type":"object","properties":{"a":{"type":"string"}}}`,
		"no props":   `{"type":"object","additionalProperties":false}`,
	}
	for name, doc := range bad {
		var schema any
		if err := json.Unmarshal([]byte(doc), &schema); err != nil {
			t.Fatal(err)
		}
		if len(schemaProblems("t", schema)) == 0 {
			t.Errorf("%s: the check missed it", name)
		}
	}
}

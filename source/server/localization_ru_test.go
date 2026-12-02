package server

import (
	"crypto/sha256"
	"encoding/hex"
	"reflect"
	"testing"
)

func TestRussianDefaultsPreserveCustomTextAndSchemaContracts(t *testing.T) {
	const old = "Встроенное описание до локализации"
	const translated = "Русское описание"
	hash := sha256.Sum256([]byte(old))
	defaults := map[string]string{hex.EncodeToString(hash[:]): translated}
	if got := translateRussianDefault(old, defaults); got != translated {
		t.Fatalf("default not localized: %q", got)
	}
	custom := old + " — пользовательское изменение"
	if got := translateRussianDefault(custom, defaults); got != custom {
		t.Fatalf("custom text changed: %q", got)
	}
	schema := map[string]any{
		"description": old,
		"properties": map[string]any{
			"tool_name": map[string]any{"title": old, "description": custom, "enum": []any{old, "Bash"}},
		},
		"required": []any{"tool_name"},
	}
	translateRussianSchema(schema, defaults)
	property := schema["properties"].(map[string]any)["tool_name"].(map[string]any)
	if schema["description"] != translated || property["title"] != translated || property["description"] != custom {
		t.Fatalf("incorrect human text: %+v", schema)
	}
	if !reflect.DeepEqual(property["enum"], []any{old, "Bash"}) || !reflect.DeepEqual(schema["required"], []any{"tool_name"}) {
		t.Fatal("wire contracts changed")
	}
}

func TestRussianDefaultCatalogLoads(t *testing.T) {
	defaults, err := russianDefaults()
	if err != nil || len(defaults) == 0 {
		t.Fatalf("catalog: %d entries, %v", len(defaults), err)
	}
	for hash, text := range defaults {
		if _, err := hex.DecodeString(hash); err != nil || len(hash) != 64 || text == "" {
			t.Fatalf("invalid catalog entry %q", hash)
		}
	}
}

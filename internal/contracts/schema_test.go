package contracts

import (
	"encoding/json"
	"os"
	"reflect"
	"sort"
	"strings"
	"testing"
)

// The published JSON Schema and the Go types describe the same fields, with
// the same required set, so neither can drift from the other.
func TestJSONSchemaMatchesManifestType(t *testing.T) {
	b, err := os.ReadFile("schema/service-manifest.v1.json")
	if err != nil {
		t.Fatal(err)
	}
	var schema map[string]any
	if err := json.Unmarshal(b, &schema); err != nil {
		t.Fatal(err)
	}
	compareSchema(t, schema, "manifest", schema, reflect.TypeFor[Manifest]())
}

func compareSchema(t *testing.T, root map[string]any, path string, schema map[string]any, typ reflect.Type) {
	t.Helper()
	if ref, ok := schema["$ref"].(string); ok {
		defs, _ := root["$defs"].(map[string]any)
		schema, _ = defs[strings.TrimPrefix(ref, "#/$defs/")].(map[string]any)
		if schema == nil {
			t.Fatalf("%s: unresolved $ref %s", path, ref)
		}
	}
	if typ.Kind() == reflect.Map {
		if _, ok := schema["additionalProperties"].(map[string]any); !ok {
			t.Errorf("%s: a map field needs additionalProperties in the schema", path)
		}
		return
	}
	if typ.Kind() != reflect.Struct {
		return
	}
	if schema["additionalProperties"] != false {
		t.Errorf("%s: schema must set additionalProperties: false", path)
	}
	props, _ := schema["properties"].(map[string]any)
	var goFields, goRequired []string
	for i := range typ.NumField() {
		f := typ.Field(i)
		name, opts, _ := strings.Cut(f.Tag.Get("yaml"), ",")
		goFields = append(goFields, name)
		if opts != "omitempty" {
			goRequired = append(goRequired, name)
		}
		sub, ok := props[name].(map[string]any)
		if !ok {
			t.Errorf("%s.%s: missing from the schema", path, name)
			continue
		}
		compareSchema(t, root, path+"."+name, sub, f.Type)
	}
	var schemaFields, schemaRequired []string
	for name := range props {
		schemaFields = append(schemaFields, name)
	}
	for _, r := range schema["required"].([]any) {
		schemaRequired = append(schemaRequired, r.(string))
	}
	for _, pair := range [][2][]string{{goFields, schemaFields}, {goRequired, schemaRequired}} {
		sort.Strings(pair[0])
		sort.Strings(pair[1])
	}
	if !reflect.DeepEqual(goFields, schemaFields) {
		t.Errorf("%s: Go fields %v, schema properties %v", path, goFields, schemaFields)
	}
	if !reflect.DeepEqual(goRequired, schemaRequired) {
		t.Errorf("%s: Go required %v, schema required %v", path, goRequired, schemaRequired)
	}
}

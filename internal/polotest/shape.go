package polotest

import (
	"encoding/json"
	"flag"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"testing"
)

var updateShapes = flag.Bool("update-shapes", false, "rewrite the golden JSON shapes instead of comparing them")

// Shape describes the structure of a JSON document, without its values:
// object keys (sorted) with the shape of their values, the shape of array
// elements, and "string", "number", "bool" or "null" for the rest.
// Two responses with the same fields and types have the same shape.
func Shape(data []byte) (string, error) {
	var v interface{}
	if err := json.Unmarshal(data, &v); err != nil {
		return "", err
	}
	var b strings.Builder
	writeShape(&b, v, "")
	return b.String(), nil
}

func writeShape(b *strings.Builder, v interface{}, indent string) {
	switch value := v.(type) {
	case map[string]interface{}:
		if len(value) == 0 {
			b.WriteString("{}")
			return
		}
		keys := make([]string, 0, len(value))
		for k := range value {
			keys = append(keys, k)
		}
		sort.Strings(keys)
		b.WriteString("{\n")
		for _, k := range keys {
			b.WriteString(indent + "  " + fmt.Sprintf("%q", k) + ": ")
			writeShape(b, value[k], indent+"  ")
			b.WriteString("\n")
		}
		b.WriteString(indent + "}")
	case []interface{}:
		if len(value) == 0 {
			b.WriteString("[]")
			return
		}
		// Elements are expected to share one shape: the first one stands for all
		b.WriteString("[")
		writeShape(b, value[0], indent)
		b.WriteString("]")
	case string:
		b.WriteString("string")
	case float64:
		b.WriteString("number")
	case bool:
		b.WriteString("bool")
	case nil:
		b.WriteString("null")
	}
}

// MapShape is like Shape, but objects whose keys are data (branch names, tags)
// rather than field names are described by the shape of one of their values
func MapShape(data []byte, dataKeyedPaths ...string) (string, error) {
	var v interface{}
	if err := json.Unmarshal(data, &v); err != nil {
		return "", err
	}
	for _, path := range dataKeyedPaths {
		collapse(v, strings.Split(path, "."))
	}
	normalized, _ := json.Marshal(v)
	return Shape(normalized)
}

func collapse(v interface{}, path []string) {
	if len(path) == 0 {
		return
	}
	switch value := v.(type) {
	case map[string]interface{}:
		if path[0] == "*" {
			for _, child := range value {
				collapse(child, path[1:])
			}
			return
		}
		child, ok := value[path[0]]
		if !ok {
			return
		}
		if len(path) == 1 {
			if m, ok := child.(map[string]interface{}); ok {
				var one interface{}
				keys := make([]string, 0, len(m))
				for k := range m {
					keys = append(keys, k)
				}
				sort.Strings(keys)
				if len(keys) > 0 {
					one = m[keys[0]]
				}
				value[path[0]] = map[string]interface{}{"<key>": one}
			}
			return
		}
		collapse(child, path[1:])
	case []interface{}:
		for _, child := range value {
			collapse(child, path)
		}
	}
}

// AssertShape compares shape with the golden file testdata/<name>.shape,
// or writes it when the tests run with -update-shapes
func AssertShape(t testing.TB, name string, shape string) {
	t.Helper()
	path := filepath.Join("testdata", name+".shape")
	if *updateShapes {
		os.MkdirAll(filepath.Dir(path), 0755)
		if err := os.WriteFile(path, []byte(shape+"\n"), 0644); err != nil {
			t.Fatal(err)
		}
		return
	}
	golden, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("golden shape %s missing (run with -update-shapes to create it): %v", path, err)
	}
	if strings.TrimSpace(string(golden)) != strings.TrimSpace(shape) {
		t.Fatalf("the JSON shape of %s changed: the HTTP interface is not backward compatible.\n--- golden %s\n%s\n--- got\n%s", name, path, golden, shape)
	}
}

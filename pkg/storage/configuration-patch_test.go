package storage

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"gopkg.in/yaml.v3"
)

const patchedFile = `applications:
  - name: app # the one
    remote: https://git:s3cret@example.com/app.git
    healthcheck:
      url: /health # probed
    branches:
      - test: ^main$
        main: true
      - test: ^feature/
        remote: https://ghp_abc123@example.com/fork.git
    commands:
      start:
        - command: make
`

func patched(t *testing.T, content string, patch string) (string, error) {
	t.Helper()
	document, err := ParseDocument([]byte(content))
	if err != nil {
		t.Fatal(err)
	}
	var operations []PatchOperation
	if err := json.Unmarshal([]byte(patch), &operations); err != nil {
		t.Fatal(err)
	}
	application, _ := ApplicationNode(document.Content[0], "app")
	if err := ApplyPatch(application, operations); err != nil {
		return "", err
	}
	out, err := EncodeNode(document)
	if err != nil {
		t.Fatal(err)
	}
	return string(out), nil
}

func TestPatchSetsAndRemovesKeys(t *testing.T) {
	out, err := patched(t, patchedFile, `[
		{"op": "replace", "path": "/healthcheck/url", "value": "/ready"},
		{"op": "add", "path": "/healthcheck/retry_interval", "value": 2},
		{"op": "add", "path": "/recycle/inactivity_timeout", "value": 600},
		{"op": "add", "path": "/target", "value": "http://127.0.0.1:{{port}}"},
		{"op": "add", "path": "/host", "value": "true"},
		{"op": "add", "path": "/is_default", "value": true},
		{"op": "remove", "path": "/startup/retries"},
		{"op": "remove", "path": "/nothing"}
	]`)
	if err != nil {
		t.Fatal(err)
	}
	for _, expected := range []string{
		"url: /ready # probed",
		"retry_interval: 2",
		"recycle:\n      inactivity_timeout: 600",
		"target: http://127.0.0.1:{{port}}",
		`host: "true"`,
		"is_default: true",
		"- name: app # the one",
	} {
		if !strings.Contains(out, expected) {
			t.Fatalf("%q missing:\n%s", expected, out)
		}
	}
	if strings.Contains(out, "startup") || strings.Contains(out, "nothing") {
		t.Fatalf("a removal made keys:\n%s", out)
	}

	// The mappings left empty go: their keys are back to the defaults
	out, err = patched(t, patchedFile, `[{"op": "remove", "path": "/healthcheck/url"}]`)
	if err != nil || strings.Contains(out, "healthcheck") {
		t.Fatalf("%v:\n%s", err, out)
	}
}

func TestPatchChangesLists(t *testing.T) {
	out, err := patched(t, patchedFile, `[
		{"op": "add", "path": "/branches/-", "value": {"test": "^dev$", "watch": true}},
		{"op": "move", "from": "/branches/2", "path": "/branches/0"},
		{"op": "remove", "path": "/branches/2"},
		{"op": "add", "path": "/commands/start/0", "value": {"command": "make deps", "continue_on_error": true}},
		{"op": "test", "path": "/commands/start/1/command", "value": "make"}
	]`)
	if err != nil {
		t.Fatal(err)
	}
	document, _ := ParseDocument([]byte(out))
	application, _ := ApplicationNode(document.Content[0], "app")
	value, _ := NodeValue(application)
	branches := value.(map[string]any)["branches"].([]any)
	tests := []any{}
	for _, branch := range branches {
		tests = append(tests, branch.(map[string]any)["test"])
	}
	if !reflect.DeepEqual(tests, []any{"^dev$", "^main$"}) {
		t.Fatalf("branches %v:\n%s", tests, out)
	}
	// Keys in the order sent
	if !strings.Contains(out, "- command: make deps\n          continue_on_error: true") {
		t.Fatalf("new command:\n%s", out)
	}

	for _, wrong := range []string{
		`[{"op": "remove", "path": "/branches/5"}]`,
		`[{"op": "add", "path": "/branches/07", "value": {}}]`,
		`[{"op": "replace", "path": "/remote/x", "value": 1}]`,
		`[{"op": "test", "path": "/name", "value": "other"}]`,
		`[{"op": "move", "from": "/branches", "path": "/branches/0"}]`,
		`[{"op": "replace", "path": "", "value": {}}]`,
		`[{"op": "add", "path": "/target"}]`,
		`[{"op": "merge", "path": "/target", "value": 1}]`,
	} {
		var patchError *PatchError
		if _, err := patched(t, patchedFile, wrong); !errors.As(err, &patchError) {
			t.Fatalf("%s: %v", wrong, err)
		}
	}
}

func TestPatchPointersAndAliases(t *testing.T) {
	content := "applications:\n  - name: app\n    remote: &remote https://example.com/app.git\n    headers:\n      x: 1\n    branches:\n      - test: a\n        remote: *remote\n"
	out, err := patched(t, content, `[{"op": "add", "path": "/headers/a~1b~0c", "value": "d"}]`)
	if err != nil || !strings.Contains(out, "a/b~c: d") {
		t.Fatalf("%v:\n%s", err, out)
	}
	if _, err := patched(t, content, `[{"op": "add", "path": "/branches/0/remote/x", "value": 1}]`); err == nil {
		t.Fatal("changed through an alias")
	}
}

func TestSecretsAreMasked(t *testing.T) {
	document, _ := ParseDocument([]byte(patchedFile + "    credentials:\n      password: ${APP_KEY}\n"))
	application, _ := ApplicationNode(document.Content[0], "app")
	value, _ := NodeValue(application)
	masked := MaskValue(value, ApplicationSecrets).(map[string]any)
	if masked["remote"] != "https://git:***@example.com/app.git" {
		t.Fatalf("remote %v", masked["remote"])
	}
	if remote := masked["branches"].([]any)[1].(map[string]any)["remote"]; remote != "https://***@example.com/fork.git" {
		t.Fatalf("branch remote %v", remote)
	}
	if password := masked["credentials"].(map[string]any)["password"]; password != "${APP_KEY}" {
		t.Fatalf("a variable is not a secret: %v", password)
	}
	if MaskSecret("literal", false) != SecretMask {
		t.Fatal("a password is shown")
	}
	out, _ := EncodeNode(MaskNode(application, ApplicationSecrets))
	if strings.Contains(string(out), "s3cret") || strings.Contains(string(out), "ghp_abc123") {
		t.Fatalf("a secret in the YAML:\n%s", out)
	}
	if original, _ := EncodeNode(application); !strings.Contains(string(original), "s3cret") {
		t.Fatal("masking changed the document")
	}

	// A secret sent back as it was shown is refused, a new one is taken
	for patch, refused := range map[string]bool{
		`[{"op": "replace", "path": "/remote", "value": "https://git:***@example.com/app.git"}]`:      true,
		`[{"op": "add", "path": "/branches/-", "value": {"test": "x", "remote": "https://***@x/y"}}]`: true,
		`[{"op": "add", "path": "/credentials", "value": {"password": "***"}}]`:                       true,
		`[{"op": "replace", "path": "/remote", "value": "https://git:new@example.com/app.git"}]`:      false,
		`[{"op": "replace", "path": "/name", "value": "***"}]`:                                        false,
	} {
		var operations []PatchOperation
		json.Unmarshal([]byte(patch), &operations)
		if err := CheckSecrets(operations, ApplicationSecrets); (err != nil) != refused {
			t.Fatalf("%s: %v", patch, err)
		}
	}
}

func TestChangeConfigurationChecksAndVersions(t *testing.T) {
	file := filepath.Join(t.TempDir(), "polo.yml")
	os.WriteFile(file, []byte(patchedFile), 0600)
	content, _ := os.ReadFile(file)
	version := ConfigurationVersion(content)
	edit := func(root *yaml.Node) error {
		application, err := ApplicationNode(root, "app")
		if err != nil {
			return err
		}
		return SetPath(application, []string{"target"}, &yaml.Node{Kind: yaml.ScalarNode, Value: "x"})
	}

	refused := errors.New("refused")
	err := ChangeConfiguration(file, ConfigurationChange{Version: version, Edit: edit, Check: func([]byte) error { return refused }})
	if !errors.Is(err, refused) {
		t.Fatal(err)
	}
	if now, _ := os.ReadFile(file); string(now) != patchedFile {
		t.Fatalf("written though refused:\n%s", now)
	}
	if err := ChangeConfiguration(file, ConfigurationChange{Version: version, Edit: edit}); err != nil {
		t.Fatal(err)
	}
	if err := ChangeConfiguration(file, ConfigurationChange{Version: version, Edit: edit}); !errors.Is(err, ErrConfigurationChanged) {
		t.Fatalf("an old version: %v", err)
	}
	if now, _ := os.ReadFile(file); !strings.Contains(string(now), "target: x") {
		t.Fatalf("not written:\n%s", now)
	}
}

package storage

import (
	"strings"
	"sync"
	"testing"

	"github.com/wufe/polo/pkg/logging"
	"github.com/wufe/polo/pkg/models"
	"github.com/wufe/polo/pkg/utils"
)

func TestParseConfigurationWarnsAboutUnknownKeys(t *testing.T) {
	root, warnings, err := ParseConfiguration([]byte(`
applications:
  - name: app
    remote: https://example.com/repo.git
    healthcheck:
      retry_timeout: 20
    commands:
      start: [{command: "echo"}]
      stop: [{command: "echo"}]
`))
	if err != nil {
		t.Fatal(err)
	}
	if len(root.ApplicationConfigurations) != 1 || root.ApplicationConfigurations[0].Name != "app" {
		t.Fatalf("applications = %+v", root.ApplicationConfigurations)
	}
	if len(warnings) != 1 || !strings.Contains(warnings[0], "retry_timeout") {
		t.Fatalf("warnings = %q", warnings)
	}
}

func TestParseConfigurationKeepsSkippingValuesOfTheWrongType(t *testing.T) {
	root, warnings, err := ParseConfiguration([]byte(`
global:
  port: not-a-number
  max_concurrent_sessions: 3
`))
	if err != nil {
		t.Fatalf("a value of the wrong type should not prevent loading: %v", err)
	}
	if root.Global.MaxConcurrentSessions != 3 || root.Global.Port != 0 {
		t.Fatalf("global = %+v", root.Global)
	}
	if len(warnings) != 1 || !strings.Contains(warnings[0], "cannot unmarshal") {
		t.Fatalf("warnings = %q", warnings)
	}
}

// Regression: syntax errors were logged and the half-parsed configuration used (K4)
func TestParseConfigurationRejectsSyntaxErrors(t *testing.T) {
	_, _, err := ParseConfiguration([]byte("applications:\n  - name: app\n   remote: x\n"))
	if err == nil {
		t.Fatal("expected a syntax error")
	}
}

// The configuration files of the repository are examples people copy: they load as they are,
// with no warning (a misspelled key, retry_timeout, did nothing in them)
func TestTheExampleConfigurationsLoadWithoutWarnings(t *testing.T) {
	builder := models.NewApplicationBuilder(func() utils.RWLocker { return &sync.RWMutex{} }, logging.Discard())
	for _, file := range []string{"../../examples/example-configuration.yml", "../../testserver.yml"} {
		root, warnings, err := ReadConfiguration(file, builder)
		if err != nil {
			t.Fatalf("%s: %v", file, err)
		}
		if len(warnings) != 0 {
			t.Errorf("%s: warnings = %q", file, warnings)
		}
		if len(root.ApplicationConfigurations) == 0 {
			t.Errorf("%s: no applications", file)
		}
	}
}

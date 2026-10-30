package background

import (
	"slices"
	"strings"
	"testing"

	"github.com/wufe/polo/pkg/models"
)

// A secret of the configuration is left out of the commands' environment; a command that needs it
// names it in its own: ${VAR} reads Polo's environment there, and only there
func TestACommandNamesTheSecretsItNeedsInItsOwnEnvironment(t *testing.T) {
	t.Setenv("POLO_TEST_SECRET", "s3cret")
	t.Setenv("POLO_TEST_PLAIN", "plain")
	session := testSession(t, "00000000-0000-0000-0000-00000000e001")
	session.SetVariable("port", "4321")
	// What a build printed, as an output variable: code nobody reads may print anything
	session.SetVariable("out", "${POLO_TEST_SECRET}")
	ce := &sessionCommandExecutionImpl{configuration: &models.RootConfiguration{Global: models.GlobalConfiguration{
		Auth: models.AuthConfiguration{CookieSecret: "${POLO_TEST_SECRET}"},
	}}}

	env := ce.environment(&models.Command{Environment: []string{
		"TOKEN=${POLO_TEST_SECRET}",
		"URL=https://polo:${POLO_TEST_SECRET}@127.0.0.1:{{port}}/${POLO_TEST_PLAIN}",
		"UNSET=${POLO_TEST_UNSET}",
		"NO_BRACES=$POLO_TEST_SECRET",
		"FROM_OUTPUT={{out}}",
	}}, session)

	values := map[string]string{}
	for _, variable := range env {
		name, value, _ := strings.Cut(variable, "=")
		values[name] = value
	}
	for name, want := range map[string]string{
		"TOKEN":       "s3cret",
		"URL":         "https://polo:s3cret@127.0.0.1:4321/plain",
		"UNSET":       "",
		"NO_BRACES":   "$POLO_TEST_SECRET",
		"FROM_OUTPUT": "${POLO_TEST_SECRET}",
		// The rest of Polo's environment is there, as it was
		"POLO_TEST_PLAIN": "plain",
	} {
		if got, ok := values[name]; !ok || got != want {
			t.Errorf("%s = %q (set: %v), want %q", name, got, ok, want)
		}
	}
	// The secret's own variable stays out
	if slices.ContainsFunc(env, func(v string) bool { return strings.HasPrefix(v, "POLO_TEST_SECRET=") }) {
		t.Error("POLO_TEST_SECRET reached the command")
	}

	// A command that does not name it does not get it
	for _, variable := range ce.environment(&models.Command{Environment: []string{"A=b"}}, session) {
		if strings.Contains(variable, "s3cret") {
			t.Errorf("the secret reached a command that did not name it: %s", variable)
		}
	}
}

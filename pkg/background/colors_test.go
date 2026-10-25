package background

import (
	"context"
	"os"
	"testing"

	"github.com/wufe/polo/pkg/models"
)

// What a command sees, run as Polo runs it: Go's exec keeps the last of two variables with the
// same name, so the forced colours give way to Polo's environment and to the command's
func TestForceColorsTurnsTheColoursOnUnlessNoColorIsSet(t *testing.T) {
	for _, name := range []string{"FORCE_COLOR", "CLICOLOR_FORCE", "NO_COLOR"} {
		t.Setenv(name, "")
		os.Unsetenv(name)
	}
	cases := []struct {
		name    string
		force   bool
		env     []string
		noColor string
		want    string
	}{
		{"off by default", false, nil, "", " "},
		{"on", true, nil, "", "1 1"},
		{"the command sets one otherwise", true, []string{"FORCE_COLOR=0"}, "", "0 1"},
		{"NO_COLOR of the command", true, []string{"NO_COLOR=1"}, "", " "},
		{"NO_COLOR of Polo", true, nil, "1", " "},
		{"an empty NO_COLOR counts for nothing", true, []string{"NO_COLOR="}, "", "1 1"},
	}
	session := testSession(t, "00000000-0000-0000-0000-00000000c010")
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			if c.noColor != "" {
				t.Setenv("NO_COLOR", c.noColor)
			}
			ce := &sessionCommandExecutionImpl{configuration: &models.RootConfiguration{Global: models.GlobalConfiguration{ForceColors: c.force}}}
			cmd := ParseCommandContext(context.Background(), `printf '%s %s' "$FORCE_COLOR" "$CLICOLOR_FORCE"`)
			cmd.Env = ce.environment(&models.Command{Environment: c.env}, session)
			out, err := cmd.Output()
			if err != nil {
				t.Fatal(err)
			}
			if string(out) != c.want {
				t.Errorf("FORCE_COLOR, CLICOLOR_FORCE = %q, want %q", out, c.want)
			}
		})
	}
}

func TestVariablesAreReadWithoutTheColoursOfTheOutput(t *testing.T) {
	session := testSession(t, "00000000-0000-0000-0000-00000000c011")
	parseSessionCommandOuput(session, &models.Command{OutputVariable: "out"}, "\x1b[32mpolo[\x1b[1mKEY\x1b[0m=value]\x1b[0m")
	if got, _ := session.GetVariable("KEY"); got != "value" {
		t.Errorf("KEY = %q, want value", got)
	}
	if got, _ := session.GetVariable("out"); got != "polo[KEY=value]" {
		t.Errorf("out = %q, want polo[KEY=value]", got)
	}
}

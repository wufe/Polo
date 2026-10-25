package background

import (
	"fmt"
	"path/filepath"
	"regexp"
	"strings"

	"github.com/wufe/polo/pkg/integrations"
	"github.com/wufe/polo/pkg/logging"
	"github.com/wufe/polo/pkg/models"
)

var declaredOutputVariableRegex = regexp.MustCompile(`polo\[([^\]]+?)=([^\]]+?)\]`)

func getWorkingDir(baseDir string, commandWorkingDir string) string {
	if commandWorkingDir == "" {
		return baseDir
	}
	if strings.HasPrefix(commandWorkingDir, "./") || !strings.HasPrefix(commandWorkingDir, "/") {
		return filepath.Join(baseDir, commandWorkingDir)
	}
	return commandWorkingDir
}

func parseSessionCommandOuput(session *models.Session, command *models.Command, output string) {
	// The values are read without the colours of the line (global.force_colors, or a tool that
	// colours anyway): the logs keep them
	output = logging.StripANSI(output)
	session.SetVariable("last_output", output)

	// Looking for declared variables in the output
	outputVariableRegexMatches := declaredOutputVariableRegex.FindAllStringSubmatch(output, -1)
	for _, variable := range outputVariableRegexMatches {
		key := variable[1]
		value := variable[2]
		session.SetVariable(key, value)
		session.LogWarn([]byte(fmt.Sprintf("Setting variable %s=%s", key, value)))
	}

	session.Integrations = integrations.ParseSessionCommandOutput(session.Integrations, output)

	if command.OutputVariable != "" {
		session.SetVariable(command.OutputVariable, output)
	}
}

package background

import (
	"fmt"
	"path/filepath"
	"regexp"
	"strings"

	"github.com/wufe/polo/pkg/integrations"
	"github.com/wufe/polo/pkg/logging"
	"github.com/wufe/polo/pkg/models"
	"github.com/wufe/polo/pkg/utils"
	"github.com/wufe/polo/pkg/versioning"
)

// gitCredentials are what Polo's git commands sign in to the application's remote with:
// none without credentials, or when the variable of the password is not set
func gitCredentials(conf models.ApplicationConfiguration) *versioning.Credentials {
	if conf.Credentials == nil {
		return nil
	}
	password := utils.SecretValue(conf.Credentials.Password)
	if password == "" {
		return nil
	}
	return &versioning.Credentials{Remote: conf.Remote, Username: conf.Credentials.Username, Password: password}
}

// partialClone tells whether the clones of the application leave out the contents of the
// files outside its paths (git ignores --filter for a remote that is a local folder)
func partialClone(conf models.ApplicationConfiguration) bool {
	return len(conf.Paths) > 0 && !versioning.IsLocalRemote(conf.Remote)
}

// withGitHint is the message of a failed git command, with what git does not say about it
func withGitHint(err error, conf models.ApplicationConfiguration) string {
	message := err.Error()
	hint := ""
	signIn := strings.Contains(message, "returned error: 401") || strings.Contains(message, "Authentication failed") ||
		strings.Contains(message, "could not read Username") || strings.Contains(message, "could not read Password")
	switch {
	case conf.Credentials != nil && utils.SecretValue(conf.Credentials.Password) == "":
		// Only a ${VARIABLE} can be empty here: the configuration refuses an empty password
		hint = fmt.Sprintf("credentials.password (%s) is empty: the variable is not set in Polo's environment.", conf.Credentials.Password)
	case strings.Contains(message, "returned error: 503"):
		hint = "The server answered 503 (Service Unavailable). Besides a server that is down, ibis answers so on purpose for an API key it does not know, or whose vault is locked " +
			"(a 401 would make git forget a saved password): check the key in credentials.password, and that its vault is unlocked."
	case signIn && conf.Credentials == nil:
		hint = "The remote asks to sign in: put the password or token in credentials.password, from Polo's environment (password: ${GIT_PASSWORD})."
	case signIn:
		hint = "The remote refused the username and password of credentials."
	case strings.Contains(message, "returned error: 403"):
		hint = "The remote refused access to this repository: the credentials may not be allowed to read it."
	}
	if hint == "" {
		return message
	}
	return message + "\n\n" + hint
}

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

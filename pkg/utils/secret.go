package utils

import (
	"os"
	"regexp"
	"strings"
)

var envReference = regexp.MustCompile(`^\$\{([A-Za-z_][A-Za-z0-9_]*)\}$`)

// SecretValue reads a secret of the configuration: ${ENV_VAR} comes from the environment
func SecretValue(value string) string {
	if match := envReference.FindStringSubmatch(strings.TrimSpace(value)); match != nil {
		return os.Getenv(match[1])
	}
	return value
}

package utils

import (
	"os"
	"regexp"
	"strings"
)

var envReference = regexp.MustCompile(`^\$\{([A-Za-z_][A-Za-z0-9_]*)\}$`)

// envReferences are the ${ENV_VAR} anywhere in a text
var envReferences = regexp.MustCompile(`\$\{([A-Za-z_][A-Za-z0-9_]*)\}`)

// SecretValue reads a secret of the configuration: ${ENV_VAR} comes from the environment
func SecretValue(value string) string {
	if name, ok := SecretVariable(value); ok {
		return os.Getenv(name)
	}
	return value
}

// SecretVariable is the variable a secret of the configuration reads (${ENV_VAR}), if it reads one
func SecretVariable(value string) (string, bool) {
	if match := envReference.FindStringSubmatch(strings.TrimSpace(value)); match != nil {
		return match[1], true
	}
	return "", false
}

// ExpandVariables replaces each ${ENV_VAR} of value with that variable of Polo's environment
// (empty when it is not set). $ENV_VAR, without braces, stays as it is.
func ExpandVariables(value string) string {
	return envReferences.ReplaceAllStringFunc(value, func(reference string) string {
		return os.Getenv(reference[2 : len(reference)-1])
	})
}

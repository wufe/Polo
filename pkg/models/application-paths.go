package models

import (
	"fmt"
	"net/url"
	"path"
	"sort"
	"strings"

	"github.com/wufe/polo/pkg/utils"
)

// NormalizePaths validates an application's paths: folders relative to the root of the
// repository, without .., globs or escapes (the patterns of a cone-mode sparse checkout are
// built from them), trailing slashes trimmed, sorted. A folder inside another listed one is
// dropped, as git does: its checkout holds it already. The invalid ones are skipped, each
// with a warning; none left means the whole repository.
func NormalizePaths(paths []string) ([]string, []string) {
	warnings := []string{}
	valid := []string{}
	seen := map[string]bool{}
	for _, raw := range paths {
		p := strings.TrimSpace(raw)
		p = strings.TrimRight(p, "/")
		p = strings.TrimPrefix(p, "./")
		switch {
		case p == "" || p == ".":
			warnings = append(warnings, fmt.Sprintf("%q is the whole repository: leave paths out instead (skipped)", raw))
			continue
		case strings.HasPrefix(p, "/"):
			warnings = append(warnings, fmt.Sprintf("%q: write it relative to the root of the repository, like apps/web (skipped)", raw))
			continue
		case strings.ContainsAny(p, `*?[]\!`):
			warnings = append(warnings, fmt.Sprintf("%q: a folder, not a pattern (no *, ?, [ ], \\ or !) (skipped)", raw))
			continue
		}
		parent := false
		for _, segment := range strings.Split(p, "/") {
			if segment == ".." {
				parent = true
			}
		}
		if parent {
			warnings = append(warnings, fmt.Sprintf("%q: .. leaves the folder (skipped)", raw))
			continue
		}
		p = path.Clean(p)
		if !seen[p] {
			seen[p] = true
			valid = append(valid, p)
		}
	}
	sort.Strings(valid)
	result := []string{}
	for _, p := range valid {
		inside := false
		for _, other := range valid {
			if other != p && strings.HasPrefix(p, other+"/") {
				inside = true
			}
		}
		if inside {
			warnings = append(warnings, fmt.Sprintf("%q is inside another of the paths (dropped)", p))
			continue
		}
		result = append(result, p)
	}
	if len(result) == 0 {
		return nil, warnings
	}
	return result, warnings
}

// FirstPath is the first of paths as written that NormalizePaths keeps as a folder (cleaned,
// trailing slashes trimmed), "" when none is: the application's folder, whose polo.yaml the
// sessions take. NormalizePaths sorts them; the first written is the one the person put first.
func FirstPath(paths []string) string {
	for _, p := range paths {
		if valid, _ := NormalizePaths([]string{p}); len(valid) == 1 {
			return valid[0]
		}
	}
	return ""
}

// Credentials of an application's remote (credentials in its configuration). The password
// is read when used, ${ENV} from the environment (utils.SecretValue): Polo's configuration
// then never holds the key.
type Credentials struct {
	// Username defaults to git: ibis, for one, ignores it
	Username string `yaml:"username"`
	Password string `yaml:"password"`
}

// SecretVariables are the environment variables the secrets of the application read: the
// password of its credentials
func (a ApplicationConfiguration) SecretVariables() []string {
	if a.Credentials == nil {
		return nil
	}
	return secretVariables(a.Credentials.Password)
}

// secretInRemote explains what a secret left in a remote's URL costs, and what to do instead
// (see TD-006)
const secretInRemote = "Polo masks it (***) where it shows the remote, but git keeps it in .git/config of every clone, which the builds can read. Put the password in credentials.password instead, from the environment: password: ${GIT_PASSWORD}"

func (a *ApplicationConfiguration) normalizeCredentials(warn func(string, ...interface{})) error {
	if utils.HasSecret(a.Remote) {
		warn("application.remote has a password or token in its URL: %s", secretInRemote)
	}
	credentials := a.Credentials
	if credentials == nil {
		return nil
	}
	if remote, err := url.Parse(a.Remote); err != nil || (remote.Scheme != "http" && remote.Scheme != "https") {
		warn("application.credentials are for an http(s) remote: %s is not one (ignored)", utils.RedactSecrets(a.Remote))
		a.Credentials = nil
		return nil
	}
	if strings.TrimSpace(credentials.Password) == "" {
		warn("application.credentials.password is empty (ignored)")
		a.Credentials = nil
		return nil
	}
	if strings.ContainsAny(credentials.Username+credentials.Password, "\n\r\x00") {
		return fmt.Errorf("application.credentials: the username and the password cannot hold line breaks")
	}
	if credentials.Username == "" {
		credentials.Username = "git"
	}
	return nil
}

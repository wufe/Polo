package models

import (
	"fmt"
	"path"
	"strings"
)

// NormalizeWatchIgnore checks an application's watch_ignore: patterns as a .gitignore at the root
// of the repository writes them (see versioning.IgnoredFiles). Empty entries and comments (#) are
// left out, as git does; a pattern whose glob is invalid (an unclosed [) is skipped with a warning.
// None left: nil, every change builds.
func NormalizeWatchIgnore(patterns []string) ([]string, []string) {
	warnings := []string{}
	valid := []string{}
	for _, raw := range patterns {
		if strings.TrimSpace(raw) == "" || strings.HasPrefix(raw, "#") {
			continue
		}
		if err := checkIgnorePattern(raw); err != nil {
			warnings = append(warnings, fmt.Sprintf("%q: %s (skipped)", raw, err))
			continue
		}
		valid = append(valid, raw)
	}
	if len(valid) == 0 {
		return nil, warnings
	}
	return valid, warnings
}

// checkIgnorePattern tells whether each part of a pattern (between its slashes) is a glob
func checkIgnorePattern(p string) error {
	// Trailing spaces don't count, unless the last one is escaped (\ )
	if !strings.HasSuffix(p, "\\ ") {
		p = strings.TrimRight(p, " ")
	}
	p = strings.TrimPrefix(p, "!")
	p = strings.TrimSuffix(p, "/")
	if p == "" || strings.Trim(p, "/") == "" {
		return fmt.Errorf("names no file")
	}
	for _, segment := range strings.Split(p, "/") {
		if _, err := path.Match(segment, ""); err != nil {
			return fmt.Errorf("not a valid pattern")
		}
	}
	return nil
}

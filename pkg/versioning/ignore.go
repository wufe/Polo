package versioning

import (
	"strings"

	"github.com/go-git/go-git/v5/plumbing/format/gitignore"
)

// IgnoredFiles are the files of the repository whose changes don't build a watched branch again
// (an application's watch_ignore): patterns as a .gitignore at the root of the repository writes
// them, read by go-git's matcher. *.md is a file anywhere, /CHANGELOG.md the one at the root,
// docs/ a folder anywhere and what it holds, !docs/api.md takes a file back. Each changed file is
// matched by its path, and the last pattern it matches decides: unlike git, which never looks into
// a folder it ignores, ! takes back a file of an ignored folder too.
type IgnoredFiles struct {
	matcher gitignore.Matcher
	// keep are files never ignored, whatever the patterns say
	keep map[string]bool
}

// NewIgnoredFiles reads the patterns (as models.NormalizeWatchIgnore leaves them); none ignores
// nothing. The files of keep (paths from the root: the repository's polo.yaml, see
// models.RepositoryManifests) are never ignored.
func NewIgnoredFiles(patterns []string, keep ...string) IgnoredFiles {
	if len(patterns) == 0 {
		return IgnoredFiles{}
	}
	parsed := make([]gitignore.Pattern, 0, len(patterns))
	for _, p := range patterns {
		parsed = append(parsed, gitignore.ParsePattern(p, nil))
	}
	ignored := IgnoredFiles{matcher: gitignore.NewMatcher(parsed), keep: map[string]bool{}}
	for _, file := range keep {
		ignored.keep[file] = true
	}
	return ignored
}

// WatchIgnore is what a ref's watch leaves: the patterns of watch_ignore, and the files it never
// ignores (Keep)
type WatchIgnore struct {
	Patterns []string
	Keep     []string
}

// Files reads them
func (w WatchIgnore) Files() IgnoredFiles {
	return NewIgnoredFiles(w.Patterns, w.Keep...)
}

// Key tells two apart
func (w WatchIgnore) Key() string {
	return strings.Join(w.Patterns, "\x00") + "\x01" + strings.Join(w.Keep, "\x00")
}

// Any tells whether there are patterns at all
func (i IgnoredFiles) Any() bool {
	return i.matcher != nil
}

// Ignores tells whether a file of the repository (a path from its root) is one of them
func (i IgnoredFiles) Ignores(file string) bool {
	if i.matcher == nil || i.keep[file] {
		return false
	}
	return i.matcher.Match(strings.Split(file, "/"), false)
}

// ChangesToBuild tells whether the changed files build a watched branch again: one of them is in
// the checkout of paths (any, without paths) and not ignored. With neither paths nor ignored files,
// any change does, and no change too (an empty commit builds, as it always has).
func ChangesToBuild(changed []string, paths []string, ignored IgnoredFiles) bool {
	if len(paths) == 0 && !ignored.Any() {
		return true
	}
	for _, file := range changed {
		if len(paths) > 0 && !InSparseCheckout(file, paths) {
			continue
		}
		if ignored.Ignores(file) {
			continue
		}
		return true
	}
	return false
}

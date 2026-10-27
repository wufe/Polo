package versioning

import (
	"os"
	"path"
	"path/filepath"
	"sort"
	"strings"
)

// An application's paths are the folders of its repository the sessions get. The checkout
// holds them with the files at the root of the repository and those directly in each folder
// above them (apps/README.md for apps/web): git's sparse checkout in cone mode, which
// monorepo builds need (package.json, lockfiles, pnpm-workspace.yaml).
//
// Polo writes the configuration and the patterns itself rather than running
// `git sparse-checkout set`: that command turns extensions.worktreeConfig on, and go-git
// then refuses to open the repository (`unknown extension: worktreeconfig`), _base included.

// ConePatterns is the content of .git/info/sparse-checkout for paths (normalized, as
// models.NormalizePaths leaves them), "" for none: the patterns `git sparse-checkout set`
// writes in cone mode.
func ConePatterns(paths []string) string {
	if len(paths) == 0 {
		return ""
	}
	parents := map[string]bool{}
	for _, p := range paths {
		for dir := path.Dir(p); dir != "."; dir = path.Dir(dir) {
			parents[dir] = true
		}
	}
	sortedParents := make([]string, 0, len(parents))
	for dir := range parents {
		sortedParents = append(sortedParents, dir)
	}
	sort.Strings(sortedParents)
	sortedPaths := append([]string{}, paths...)
	sort.Strings(sortedPaths)

	lines := []string{"/*", "!/*/"}
	for _, dir := range sortedParents {
		lines = append(lines, "/"+dir+"/", "!/"+dir+"/*/")
	}
	for _, p := range sortedPaths {
		lines = append(lines, "/"+p+"/")
	}
	return strings.Join(lines, "\n") + "\n"
}

// SparsePatterns is what .git/info/sparse-checkout of a repository holds, "" without one:
// the paths Polo checked it out with, as ConePatterns wrote them.
func SparsePatterns(repoFolder string) string {
	content, err := os.ReadFile(sparseCheckoutFile(repoFolder))
	if err != nil {
		return ""
	}
	return string(content)
}

func sparseCheckoutFile(repoFolder string) string {
	return filepath.Join(repoFolder, ".git", "info", "sparse-checkout")
}

// InSparseCheckout tells whether a file of the repository (a path from its root) is in the
// checkout of paths: at the root, under one of them, or directly in a folder above one.
func InSparseCheckout(file string, paths []string) bool {
	dir := path.Dir(file)
	if dir == "." {
		return true
	}
	for _, p := range paths {
		if strings.HasPrefix(file, p+"/") {
			return true
		}
		// dir is a folder above p
		if strings.HasPrefix(p, dir+"/") {
			return true
		}
	}
	return false
}

// ChangesUnderPaths tells whether any of the changed files is in the checkout of paths
func ChangesUnderPaths(changed []string, paths []string) bool {
	for _, file := range changed {
		if InSparseCheckout(file, paths) {
			return true
		}
	}
	return false
}

// IsLocalRemote tells whether a remote is a folder of this machine (/srv/repo, ../repo)
// rather than a URL (https://…, file://…) or an scp-like address (git@host:repo). git
// clones a folder with hard links and ignores --filter there, so its clones are never partial.
func IsLocalRemote(remote string) bool {
	if strings.Contains(remote, "://") {
		return false
	}
	colon := strings.Index(remote, ":")
	if colon < 0 {
		return true
	}
	// C:\repo, C:/repo
	if colon == 1 && len(remote) > 2 && (remote[2] == '\\' || remote[2] == '/') {
		return true
	}
	// host:repo, unless a slash comes first (./a:b)
	slash := strings.IndexAny(remote, `/\`)
	return slash >= 0 && slash < colon
}

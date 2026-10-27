package versioning

import "testing"

func TestConePatterns(t *testing.T) {
	if got := ConePatterns(nil); got != "" {
		t.Errorf("no paths: %q", got)
	}
	// What `git sparse-checkout set --cone apps/web packages/ui` writes
	want := "/*\n!/*/\n/apps/\n!/apps/*/\n/packages/\n!/packages/*/\n/apps/web/\n/packages/ui/\n"
	if got := ConePatterns([]string{"packages/ui", "apps/web"}); got != want {
		t.Errorf("ConePatterns:\n%s\nwant\n%s", got, want)
	}
	// Each folder above a path once, deepest ones included
	want = "/*\n!/*/\n/a/\n!/a/*/\n/a/b/\n!/a/b/*/\n/a/b/c/\n/a/x/\n/top/\n"
	if got := ConePatterns([]string{"a/b/c", "a/x", "top"}); got != want {
		t.Errorf("ConePatterns:\n%s\nwant\n%s", got, want)
	}
}

func TestInSparseCheckout(t *testing.T) {
	paths := []string{"apps/web", "packages/ui"}
	in := []string{
		"package.json", "pnpm-lock.yaml", ".gitmodules", // the root
		"apps/web/src/main.ts", "packages/ui/button.tsx", // under a path
		"apps/README.md", "packages/tsconfig.json", // directly in a folder above one
	}
	out := []string{
		"apps/api/main.go", "apps/website/index.html", "packages/other/x.ts", "docs/README.md",
		"apps/web", // a file named like the folder: in apps/, so in (see below)
	}
	for _, file := range in {
		if !InSparseCheckout(file, paths) {
			t.Errorf("%s should be in the checkout of %v", file, paths)
		}
	}
	for _, file := range out[:4] {
		if InSparseCheckout(file, paths) {
			t.Errorf("%s should not be in the checkout of %v", file, paths)
		}
	}
	if !InSparseCheckout(out[4], paths) {
		t.Errorf("apps/web as a file is directly in apps/, a folder above apps/web")
	}

	if ChangesUnderPaths([]string{"apps/api/main.go", "docs/x.md"}, paths) {
		t.Error("changes outside the paths counted")
	}
	if !ChangesUnderPaths([]string{"docs/x.md", "pnpm-lock.yaml"}, paths) {
		t.Error("a root file did not count")
	}
	if ChangesUnderPaths(nil, paths) {
		t.Error("no changes counted")
	}
}

func TestIsLocalRemote(t *testing.T) {
	local := []string{"/srv/repo", "../repo", "./a:b", "repo", `C:\repos\app`, "C:/repos/app"}
	remote := []string{"https://host/repo", "file:///srv/repo", "git@github.com:o/r.git", "host:repo", "ssh://git@host/r"}
	for _, r := range local {
		if !IsLocalRemote(r) {
			t.Errorf("%s should be local", r)
		}
	}
	for _, r := range remote {
		if IsLocalRemote(r) {
			t.Errorf("%s should not be local", r)
		}
	}
}

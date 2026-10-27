package utils

import "testing"

func TestRedactSecrets(t *testing.T) {
	cases := map[string]string{
		// A password, a token after a username
		"https://git:k3y-with:colons@ibis.example/git/Projects/mono":  "https://git:***@ibis.example/git/Projects/mono",
		"https://oauth2:glpat-abcdef123456@gitlab.com/group/repo.git": "https://oauth2:***@gitlab.com/group/repo.git",
		"http://user:p%40ss@127.0.0.1:8080/repo":                      "http://user:***@127.0.0.1:8080/repo",
		// A token alone
		"https://ghp_abcdefghijklmnopqrstuvwxyz0123456789@github.com/o/r.git": "https://***@github.com/o/r.git",
		"https://0123456789abcdef0123456789abcdef01@host/r":                   "https://***@host/r",
		// What git prints about one
		"fatal: unable to access 'https://git:s3cret@ibis.example/git/x/': The requested URL returned error: 503": "fatal: unable to access 'https://git:***@ibis.example/git/x/': The requested URL returned error: 503",
	}
	for in, want := range cases {
		if got := RedactSecrets(in); got != want {
			t.Errorf("RedactSecrets(%q) = %q, want %q", in, got, want)
		}
		if !HasSecret(in) {
			t.Errorf("HasSecret(%q) = false", in)
		}
	}

	// Remotes without a secret are left exactly as they are
	for _, remote := range []string{
		"https://github.com/wufe/polo.git",
		"https://simone@host.example/repo.git",
		"https://host.example:8443/path/with@sign",
		"git@github.com:wufe/polo.git",
		"ssh://git@host.example:2222/repo.git",
		"/Users/me/repositories/app",
		"file:///tmp/remote",
		"Cloning from remote https://ibis.example/git/x into /tmp/a",
	} {
		if got := RedactSecrets(remote); got != remote {
			t.Errorf("RedactSecrets(%q) = %q: changed a remote without a secret", remote, got)
		}
		if HasSecret(remote) {
			t.Errorf("HasSecret(%q) = true", remote)
		}
	}
}

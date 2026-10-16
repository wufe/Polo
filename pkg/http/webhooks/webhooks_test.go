package webhooks

import "testing"

func TestNormalizeRemote(t *testing.T) {
	for remote, want := range map[string]string{
		"git@github.com:acme/shop.git":             "github.com/acme/shop",
		"https://github.com/acme/shop":             "github.com/acme/shop",
		"https://GitHub.com/acme/shop.git/":        "github.com/acme/shop",
		"ssh://git@github.com/acme/shop.git":       "github.com/acme/shop",
		"ssh://git@gitlab.example.com:2222/a/b":    "gitlab.example.com/a/b",
		"https://user:pass@gitlab.example.com/a/b": "gitlab.example.com/a/b",
		"git://github.com/acme/shop.git":           "github.com/acme/shop",
		"/srv/git/shop":                            "/srv/git/shop",
		"/srv/git/shop.git":                        "/srv/git/shop",
	} {
		if got := NormalizeRemote(remote); got != want {
			t.Errorf("NormalizeRemote(%q) = %q, want %q", remote, got, want)
		}
	}
}

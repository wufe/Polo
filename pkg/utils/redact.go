package utils

import "regexp"

// What a URL's user info holds of a secret, the ways git hosts take one: a password or token
// after the username (https://git:<key>@ibis.example/…, https://oauth2:glpat-…@gitlab.com/…),
// or a token alone as the username (https://ghp_…@github.com/…).
var (
	urlPassword = regexp.MustCompile(`([A-Za-z][A-Za-z0-9+.\-]*://[^/@\s:'"]*):[^/@\s'"]+@`)
	urlToken    = regexp.MustCompile(`([A-Za-z][A-Za-z0-9+.\-]*://)(?:gh[pousr]_[A-Za-z0-9_]+|github_pat_[A-Za-z0-9_]+|glpat-[A-Za-z0-9_\-]+|[A-Za-z0-9_\-]{32,})@`)
)

// RedactSecrets masks the secrets of the URLs in text (a remote, or what git printed about
// one): https://git:***@ibis.example/…. A URL without one comes out exactly as it went in.
func RedactSecrets(text string) string {
	text = urlPassword.ReplaceAllString(text, "${1}:***@")
	return urlToken.ReplaceAllString(text, "${1}***@")
}

// HasSecret tells whether a remote carries a password or a token in its URL
func HasSecret(remote string) bool {
	return RedactSecrets(remote) != remote
}

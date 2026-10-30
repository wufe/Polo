// Package auth protects Polo once somebody has to sign in: people sign in with a name and
// a password (the users of polo.db, the first one an admin created with the setup code) or
// with an OIDC provider, CI (and small teams) with tokens. Admins manage the users, builders
// create and delete sessions, viewers look at them. While nobody has to (no user, no
// global.auth) everybody is a builder, as Polo always was.
package auth

import (
	"context"
	"net/http"
	"strings"
)

type Role string

const (
	Viewer  Role = "viewer"
	Builder Role = "builder"
	// Admin may what builders may, and manage the users
	Admin Role = "admin"
)

// Builds tells whether the role may create and delete sessions: builders, and admins
func (r Role) Builds() bool {
	return r == Builder || r == Admin
}

// Identity is who sends a request
type Identity struct {
	// Who is the credential they signed in with (see credential), empty without a sign-in
	Who  string `json:"-"`
	Name string `json:"n"`
	Role Role   `json:"r"`
	// Expires is a Unix time (signed cookies)
	Expires int64 `json:"e,omitempty"`
	// Scopes and Applications restrict an API key to some capabilities, and maybe to some
	// applications: nil for every other credential (see allows)
	Scopes       []Capability `json:"-"`
	Applications []string     `json:"-"`
	// SignIn is the sign-in of the browser's cookie ("" for the other credentials)
	SignIn string `json:"-"`
}

// Kind is what signed them in: user (of polo.db), configured (global.auth.users), token or oidc
func (i *Identity) Kind() string {
	switch {
	case strings.HasPrefix(i.Who, "u:"):
		return "user"
	case strings.HasPrefix(i.Who, "y:"):
		return "configured"
	case strings.HasPrefix(i.Who, "t:"):
		return "token"
	case strings.HasPrefix(i.Who, "o:"):
		return "oidc"
	case strings.HasPrefix(i.Who, "k:"):
		return "key"
	}
	return ""
}

type identityKey struct{}

func withIdentity(ctx context.Context, identity *Identity) context.Context {
	return context.WithValue(ctx, identityKey{}, identity)
}

// FromRequest returns who sent the request, nil when nobody signed in
func FromRequest(r *http.Request) *Identity {
	identity, _ := r.Context().Value(identityKey{}).(*Identity)
	return identity
}

// ParseRole reads a configured role (builder when empty)
func ParseRole(role string) (Role, bool) {
	switch role {
	case "", string(Builder):
		return Builder, true
	case string(Viewer):
		return Viewer, true
	case string(Admin):
		return Admin, true
	}
	return "", false
}

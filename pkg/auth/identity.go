// Package auth protects Polo when global.auth is configured: people sign in with an
// OIDC provider, CI (and small teams) with tokens. Builders may create and delete
// sessions; viewers may look at them. Without configuration everybody is a builder,
// as Polo always was.
package auth

import (
	"context"
	"net/http"
)

type Role string

const (
	Viewer  Role = "viewer"
	Builder Role = "builder"
)

// Identity is who sends a request
type Identity struct {
	Name string `json:"n"`
	Role Role   `json:"r"`
	// Expires is a Unix time (signed cookies)
	Expires int64 `json:"e,omitempty"`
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

// CanBuild tells whether the sender of the request may create and delete sessions
func CanBuild(r *http.Request) bool {
	identity := FromRequest(r)
	return identity != nil && identity.Role == Builder
}

// ParseRole reads a configured role (builder when empty)
func ParseRole(role string) (Role, bool) {
	switch role {
	case "", string(Builder):
		return Builder, true
	case string(Viewer):
		return Viewer, true
	}
	return "", false
}

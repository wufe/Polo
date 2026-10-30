package auth

import "net/http"

// What the sender of a request may do, once the middleware let it through (visitors.go
// decides which requests the visitors may send): what their role may do with an application
// is Can (capabilities.go); managing Polo itself is the admins'.

// CanAdminister tells whether the sender of the request may manage the users: an admin
func CanAdminister(r *http.Request) bool {
	identity := FromRequest(r)
	return identity != nil && identity.Role == Admin && identity.Scopes == nil
}

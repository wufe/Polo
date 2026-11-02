package rest

import (
	"encoding/json"
	"errors"
	"net/http"
	"strings"
	"time"

	"github.com/julienschmidt/httprouter"
	response_builder "github.com/wufe/polo/internal/rest/response-builder"
	"github.com/wufe/polo/pkg/auth"
	"github.com/wufe/polo/pkg/storage"
)

// The users of Polo: admins manage them (the admin page), and each user of polo.db changes their
// own password. The failures answer a reason the page explains: invalid_name, weak_password,
// invalid_role, name_taken, last_admin, wrong_password, too_many, not_a_user.
func (h *Handler) registerUsers(router *httprouter.Router, authenticator *auth.Authenticator) {
	router.GET("/_polo_/api/users", h.admins(h.getUsers(authenticator)))
	router.POST("/_polo_/api/users", h.admins(h.addUser(authenticator)))
	router.PATCH("/_polo_/api/users/:id", h.admins(h.updateUser(authenticator)))
	router.DELETE("/_polo_/api/users/:id", h.admins(h.deleteUser(authenticator)))
	// Signs the user out everywhere
	router.DELETE("/_polo_/api/users/:id/sign-ins", h.admins(h.signOutUser(authenticator)))
	router.DELETE("/_polo_/api/users/:id/sign-ins/:signin", h.admins(h.signOutBrowser(authenticator)))
	router.POST("/_polo_/api/configured-users/:name/promote", h.admins(h.promoteUser(authenticator)))
	// Signs everybody out (the admin who asks stays)
	router.DELETE("/_polo_/api/sign-ins", h.admins(h.signOutEverybody(authenticator)))
	router.POST("/_polo_/api/account/password", h.changePassword(authenticator))
	// The API keys of the user who asks (a user of polo.db, signed in themselves)
	router.GET("/_polo_/api/account/keys", h.getKeys(authenticator))
	router.POST("/_polo_/api/account/keys", h.addKey(authenticator))
	router.DELETE("/_polo_/api/account/keys/:id", h.deleteKey(authenticator))
	// The key itself, again (key_not_kept for those Polo has the hash of only)
	router.GET("/_polo_/api/account/keys/:id/key", h.revealKey(authenticator))
}

// KeyResponseObject is an API key, without the key (GET …/keys/:id/key shows it)
type KeyResponseObject struct {
	ID     string `json:"id"`
	Name   string `json:"name"`
	Prefix string `json:"prefix"`
	// Kept tells whether Polo can show the key again (not the keys made before it kept them)
	Kept         bool       `json:"kept"`
	Capabilities []string   `json:"capabilities"`
	Applications []string   `json:"applications"`
	CreatedAt    time.Time  `json:"createdAt"`
	LastUsedAt   *time.Time `json:"lastUsedAt"`
	ExpiresAt    *time.Time `json:"expiresAt"`
}

// KeysResponseObject are the keys of a user, and what a new one may be given
type KeysResponseObject struct {
	Keys         []KeyResponseObject `json:"keys"`
	Capabilities []string            `json:"capabilities"`
	Applications []string            `json:"applications"`
	// MCP tells whether Polo serves its MCP server (global.mcp.enabled), where the keys go
	MCP bool `json:"mcp"`
}

// NewKeyResponseObject is a key just made: the key itself, this once
type NewKeyResponseObject struct {
	KeyResponseObject
	Key string `json:"key"`
}

func timeOrNil(at time.Time) *time.Time {
	if at.IsZero() {
		return nil
	}
	return &at
}

func keyObject(key storage.APIKeyRecord, kept bool) KeyResponseObject {
	capabilities, applications := key.Capabilities, key.Applications
	if capabilities == nil {
		capabilities = []string{}
	}
	if applications == nil {
		applications = []string{}
	}
	return KeyResponseObject{ID: key.ID, Name: key.Name, Prefix: key.Prefix, Kept: kept, Capabilities: capabilities, Applications: applications,
		CreatedAt: key.CreatedAt, LastUsedAt: timeOrNil(key.LastUsedAt), ExpiresAt: timeOrNil(key.ExpiresAt)}
}

// accountUser is the user of polo.db who sends the request, signed in themselves (not with a key)
func accountUser(r *http.Request) (string, auth.Role, bool) {
	identity := auth.FromRequest(r)
	if identity == nil || identity.Kind() != "user" {
		return "", "", false
	}
	return strings.TrimPrefix(identity.Who, "u:"), identity.Role, true
}

func (h *Handler) getKeys(authenticator *auth.Authenticator) httprouter.Handle {
	return func(w http.ResponseWriter, r *http.Request, p httprouter.Params) {
		userID, role, ok := accountUser(r)
		if !ok {
			h.refuse(w, auth.ErrNotAUser)
			return
		}
		keys, err := authenticator.APIKeys(userID)
		if err != nil {
			h.refuse(w, err)
			return
		}
		result := KeysResponseObject{Keys: []KeyResponseObject{}, Capabilities: []string{}, Applications: authenticator.ApplicationNames(), MCP: h.mcp}
		for _, key := range keys {
			result.Keys = append(result.Keys, keyObject(key, authenticator.KeyKept(key)))
		}
		for _, capability := range authenticator.GivableCapabilities(role) {
			result.Capabilities = append(result.Capabilities, string(capability))
		}
		h.r.Write(w)(h.r.Ok(result))
	}
}

func (h *Handler) addKey(authenticator *auth.Authenticator) httprouter.Handle {
	return func(w http.ResponseWriter, r *http.Request, p httprouter.Params) {
		userID, _, ok := accountUser(r)
		if !ok {
			h.refuse(w, auth.ErrNotAUser)
			return
		}
		var input struct {
			Name         string   `json:"name"`
			Capabilities []string `json:"capabilities"`
			Applications []string `json:"applications"`
			// ExpiresInDays: 0 never
			ExpiresInDays int `json:"expiresInDays"`
		}
		if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 64<<10)).Decode(&input); err != nil || input.ExpiresInDays < 0 {
			h.r.Write(w)(h.r.BadRequest())
			return
		}
		capabilities := []auth.Capability{}
		for _, capability := range input.Capabilities {
			capabilities = append(capabilities, auth.Capability(capability))
		}
		expires := time.Time{}
		if input.ExpiresInDays > 0 {
			expires = time.Now().AddDate(0, 0, input.ExpiresInDays)
		}
		record, key, err := authenticator.CreateAPIKey(userID, input.Name, capabilities, input.Applications, expires)
		if err != nil {
			h.refuse(w, err)
			return
		}
		h.r.Write(w)(h.r.Ok(NewKeyResponseObject{KeyResponseObject: keyObject(record, true), Key: key}))
	}
}

// KeyValueResponseObject is a key itself
type KeyValueResponseObject struct {
	Key string `json:"key"`
}

func (h *Handler) revealKey(authenticator *auth.Authenticator) httprouter.Handle {
	return func(w http.ResponseWriter, r *http.Request, p httprouter.Params) {
		userID, _, ok := accountUser(r)
		if !ok {
			h.refuse(w, auth.ErrNotAUser)
			return
		}
		key, err := authenticator.RevealAPIKey(userID, p.ByName("id"))
		if err != nil {
			h.refuse(w, err)
			return
		}
		w.Header().Set("Cache-Control", "no-store")
		h.r.Write(w)(h.r.Ok(KeyValueResponseObject{Key: key}))
	}
}

func (h *Handler) deleteKey(authenticator *auth.Authenticator) httprouter.Handle {
	return func(w http.ResponseWriter, r *http.Request, p httprouter.Params) {
		userID, _, ok := accountUser(r)
		if !ok {
			h.refuse(w, auth.ErrNotAUser)
			return
		}
		if err := authenticator.DeleteAPIKey(userID, p.ByName("id")); err != nil {
			h.refuse(w, err)
			return
		}
		h.r.Write(w)(h.r.Ok(nil))
	}
}

// UserResponseObject is a user of polo.db
type UserResponseObject struct {
	ID        string    `json:"id"`
	Name      string    `json:"name"`
	Role      string    `json:"role"`
	Disabled  bool      `json:"disabled"`
	CreatedAt time.Time `json:"createdAt"`
	UpdatedAt time.Time `json:"updatedAt"`
	// LastSeenAt is their last request with a cookie (null: never)
	LastSeenAt *time.Time `json:"lastSeenAt"`
	// TemporaryPassword: an admin chose it, they choose another at their next sign-in
	TemporaryPassword bool       `json:"temporaryPassword"`
	DisabledAt        *time.Time `json:"disabledAt"`
	// CreatedBy is the admin who added them ("" when Polo or a command did)
	CreatedBy         string     `json:"createdBy"`
	PasswordChangedAt *time.Time `json:"passwordChangedAt"`
	// Browsers are the browsers they are signed in with
	Browsers []BrowserResponseObject `json:"browsers"`
}

// BrowserResponseObject is a browser a user is signed in with
type BrowserResponseObject struct {
	ID         string    `json:"id"`
	UserAgent  string    `json:"userAgent"`
	Address    string    `json:"address"`
	SignedInAt time.Time `json:"signedInAt"`
	LastSeenAt time.Time `json:"lastSeenAt"`
	// Current is the browser that asks
	Current bool `json:"current"`
}

// ConfiguredUserResponseObject is a user of the configuration (global.auth.users)
type ConfiguredUserResponseObject struct {
	Name string `json:"name"`
	Role string `json:"role"`
}

// UsersResponseObject are the users, for the admin page
type UsersResponseObject struct {
	Users []UserResponseObject `json:"users"`
	// Configured are the users of the configuration polo.db does not have: they can be promoted
	Configured []ConfiguredUserResponseObject `json:"configured"`
	// ConfigurationFile is where they are written ("" when no file has a global section)
	ConfigurationFile string `json:"configurationFile"`
	// You is the ID of the admin who asks, when they are a user of polo.db
	You string `json:"you"`
}

// PromotedResponseObject is a user promoted into polo.db; removed tells whether Polo removed
// them from the configuration file (a person does it otherwise)
type PromotedResponseObject struct {
	User    UserResponseObject `json:"user"`
	Removed bool               `json:"removed"`
}

func userObject(user storage.UserRecord) UserResponseObject {
	return UserResponseObject{
		ID: user.ID, Name: user.Name, Role: user.Role, Disabled: user.Disabled, CreatedAt: user.CreatedAt, UpdatedAt: user.UpdatedAt,
		LastSeenAt: timeOrNil(user.LastSeenAt), TemporaryPassword: user.TemporaryPassword, DisabledAt: timeOrNil(user.DisabledAt),
		CreatedBy: user.CreatedBy, PasswordChangedAt: timeOrNil(user.PasswordChangedAt), Browsers: []BrowserResponseObject{},
	}
}

// signedInUserObject is a user with the browsers they are signed in with
func signedInUserObject(authenticator *auth.Authenticator, r *http.Request, user storage.UserRecord) UserResponseObject {
	object := userObject(user)
	current := ""
	if identity := auth.FromRequest(r); identity != nil {
		current = identity.SignIn
	}
	for _, signIn := range authenticator.SignInsOf(user) {
		object.Browsers = append(object.Browsers, BrowserResponseObject{
			ID: signIn.ID, UserAgent: signIn.UserAgent, Address: signIn.Address, SignedInAt: signIn.CreatedAt, LastSeenAt: signIn.LastSeenAt,
			Current: signIn.ID == current,
		})
		if object.LastSeenAt == nil || signIn.LastSeenAt.After(*object.LastSeenAt) {
			seen := signIn.LastSeenAt
			object.LastSeenAt = &seen
		}
	}
	return object
}

// admins lets only admins through
func (h *Handler) admins(handle httprouter.Handle) httprouter.Handle {
	return func(w http.ResponseWriter, r *http.Request, p httprouter.Params) {
		if !auth.CanAdminister(r) {
			h.r.Write(w)(h.r.Forbidden("only admins administer Polo"))
			return
		}
		handle(w, r, p)
	}
}

// refuse answers a failure with the reason the page explains
func (h *Handler) refuse(w http.ResponseWriter, err error) {
	write := h.r.Write(w)
	reason := func(status int, reason string) {
		message := http.StatusText(status)
		write(h.r.BuildResponse(response_builder.ResponseObjectWithFailingReason{ResponseObject: response_builder.ResponseObject{Message: message}, Reason: reason}, status))
	}
	switch {
	case errors.Is(err, auth.ErrNoUser), errors.Is(err, auth.ErrNoSignIn), auth.IsNoKey(err):
		write(h.r.NotFound())
	case errors.Is(err, auth.ErrKeyName):
		reason(http.StatusBadRequest, "invalid_key_name")
	case errors.Is(err, auth.ErrKeyCapabilities):
		reason(http.StatusBadRequest, "invalid_capabilities")
	case errors.Is(err, auth.ErrKeyApplication):
		reason(http.StatusBadRequest, "invalid_application")
	case errors.Is(err, auth.ErrKeyNotKept):
		reason(http.StatusNotFound, "key_not_kept")
	case errors.Is(err, auth.ErrNameRules):
		reason(http.StatusBadRequest, "invalid_name")
	case auth.IsWeakPassword(err):
		reason(http.StatusBadRequest, "weak_password")
	case errors.Is(err, errInvalidRole):
		reason(http.StatusBadRequest, "invalid_role")
	case errors.Is(err, storage.ErrNameTaken):
		reason(http.StatusConflict, "name_taken")
	case errors.Is(err, auth.ErrLastAdmin):
		reason(http.StatusConflict, "last_admin")
	case errors.Is(err, auth.ErrWrongPassword):
		reason(http.StatusForbidden, "wrong_password")
	case errors.Is(err, auth.ErrNotAUser):
		reason(http.StatusForbidden, "not_a_user")
	case auth.IsTooMany(err):
		reason(http.StatusTooManyRequests, "too_many")
	default:
		write(h.r.ServerError(err.Error()))
	}
}

var errInvalidRole = errors.New("use admin, builder or viewer")

func role(value string) (auth.Role, error) {
	if value == "" {
		return "", errInvalidRole
	}
	parsed, ok := auth.ParseRole(value)
	if !ok {
		return "", errInvalidRole
	}
	return parsed, nil
}

func (h *Handler) getUsers(authenticator *auth.Authenticator) httprouter.Handle {
	return func(w http.ResponseWriter, r *http.Request, p httprouter.Params) {
		result := UsersResponseObject{Users: []UserResponseObject{}, Configured: []ConfiguredUserResponseObject{}, ConfigurationFile: authenticator.ConfigurationFile()}
		authenticator.PruneSignIns()
		for _, user := range authenticator.Users().List() {
			result.Users = append(result.Users, signedInUserObject(authenticator, r, user))
		}
		for _, user := range authenticator.ConfiguredUsers() {
			result.Configured = append(result.Configured, ConfiguredUserResponseObject{Name: user.Name, Role: string(user.Role)})
		}
		if identity := auth.FromRequest(r); identity != nil && identity.Kind() == "user" {
			result.You = identity.Who[len("u:"):]
		}
		h.r.Write(w)(h.r.Ok(result))
	}
}

func (h *Handler) addUser(authenticator *auth.Authenticator) httprouter.Handle {
	return func(w http.ResponseWriter, r *http.Request, p httprouter.Params) {
		var input struct {
			Name     string `json:"name"`
			Password string `json:"password"`
			Role     string `json:"role"`
			// Temporary: they choose a password of their own at their first sign-in
			Temporary bool `json:"temporary"`
		}
		if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 64<<10)).Decode(&input); err != nil {
			h.r.Write(w)(h.r.BadRequest())
			return
		}
		parsed, err := role(input.Role)
		if err != nil {
			h.refuse(w, err)
			return
		}
		createdBy := ""
		if identity := auth.FromRequest(r); identity != nil {
			createdBy = identity.Name
		}
		user, err := authenticator.CreateUser(input.Name, input.Password, parsed, input.Temporary, createdBy)
		if err != nil {
			h.refuse(w, err)
			return
		}
		h.r.Write(w)(h.r.Ok(signedInUserObject(authenticator, r, user)))
	}
}

func (h *Handler) updateUser(authenticator *auth.Authenticator) httprouter.Handle {
	return func(w http.ResponseWriter, r *http.Request, p httprouter.Params) {
		var input struct {
			Role     *string `json:"role"`
			Disabled *bool   `json:"disabled"`
			Password *string `json:"password"`
			// With a password: temporary (they choose another at their next sign-in), and
			// signOut (their browsers are signed out)
			Temporary bool `json:"temporary"`
			SignOut   bool `json:"signOut"`
		}
		if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 64<<10)).Decode(&input); err != nil {
			h.r.Write(w)(h.r.BadRequest())
			return
		}
		change := auth.UserChange{Disabled: input.Disabled, Password: input.Password, Temporary: input.Temporary, SignOut: input.SignOut}
		if input.Role != nil {
			parsed, err := role(*input.Role)
			if err != nil {
				h.refuse(w, err)
				return
			}
			change.Role = &parsed
		}
		user, err := authenticator.UpdateUser(p.ByName("id"), change)
		if err != nil {
			h.refuse(w, err)
			return
		}
		// Admins who sign themselves out stay signed in here
		authenticator.StaySignedIn(w, r)
		h.r.Write(w)(h.r.Ok(signedInUserObject(authenticator, r, user)))
	}
}

func (h *Handler) deleteUser(authenticator *auth.Authenticator) httprouter.Handle {
	return func(w http.ResponseWriter, r *http.Request, p httprouter.Params) {
		if err := authenticator.DeleteUser(p.ByName("id")); err != nil {
			h.refuse(w, err)
			return
		}
		h.r.Write(w)(h.r.Ok(nil))
	}
}

func (h *Handler) signOutUser(authenticator *auth.Authenticator) httprouter.Handle {
	return func(w http.ResponseWriter, r *http.Request, p httprouter.Params) {
		if err := authenticator.SignOutUser(p.ByName("id")); err != nil {
			h.refuse(w, err)
			return
		}
		authenticator.StaySignedIn(w, r)
		h.r.Write(w)(h.r.Ok(nil))
	}
}

func (h *Handler) signOutBrowser(authenticator *auth.Authenticator) httprouter.Handle {
	return func(w http.ResponseWriter, r *http.Request, p httprouter.Params) {
		user, ok := authenticator.Users().ByID(p.ByName("id"))
		if !ok {
			h.refuse(w, auth.ErrNoUser)
			return
		}
		if err := authenticator.SignOutBrowser(user, p.ByName("signin")); err != nil {
			h.refuse(w, err)
			return
		}
		h.r.Write(w)(h.r.Ok(nil))
	}
}

func (h *Handler) promoteUser(authenticator *auth.Authenticator) httprouter.Handle {
	return func(w http.ResponseWriter, r *http.Request, p httprouter.Params) {
		user, removed, err := authenticator.Promote(p.ByName("name"))
		if err != nil {
			h.refuse(w, err)
			return
		}
		// Their cookie named the user of the configuration: the admin who promotes themselves
		// stays signed in as the one of polo.db
		if identity := auth.FromRequest(r); identity != nil && identity.Kind() == "configured" && strings.EqualFold(identity.Name, user.Name) {
			authenticator.StaySignedInAs(w, r, user)
		}
		h.r.Write(w)(h.r.Ok(PromotedResponseObject{User: userObject(user), Removed: removed}))
	}
}

func (h *Handler) signOutEverybody(authenticator *auth.Authenticator) httprouter.Handle {
	return func(w http.ResponseWriter, r *http.Request, p httprouter.Params) {
		if err := authenticator.SignOutEverybody(); err != nil {
			h.refuse(w, err)
			return
		}
		authenticator.StaySignedIn(w, r)
		h.r.Write(w)(h.r.Ok(nil))
	}
}

func (h *Handler) changePassword(authenticator *auth.Authenticator) httprouter.Handle {
	return func(w http.ResponseWriter, r *http.Request, p httprouter.Params) {
		var input struct {
			Current  string `json:"current"`
			Password string `json:"password"`
		}
		if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 64<<10)).Decode(&input); err != nil {
			h.r.Write(w)(h.r.BadRequest())
			return
		}
		if err := auth.CheckPasswordRules(input.Password); err != nil {
			h.refuse(w, err)
			return
		}
		if err := authenticator.ChangePassword(w, r, input.Current, input.Password); err != nil {
			h.refuse(w, err)
			return
		}
		h.r.Write(w)(h.r.Ok(nil))
	}
}

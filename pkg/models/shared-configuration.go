package models

import (
	"fmt"
	"strings"
)

type SharedConfiguration struct {
	Commands              Commands          `json:"commands"`
	Forwards              []Forward         `json:"forwards"`
	Headers               Headers           `json:"headers"`
	Healthcheck           Healthcheck       `json:"healthCheck"`
	Helper                Helper            `json:"helper"`
	Host                  string            `json:"host"`
	Port                  PortConfiguration `yaml:"port" json:"port"`
	Recycle               Recycle           `json:"recycle"`
	Remote                string            `json:"remote"`
	DisableTerminalPrompt *bool             `yaml:"disable_terminal_prompt" json:"disableTerminalPrompt" default:"true"`
	RecurseSubmodules     *bool             `yaml:"recurse_submodules" json:"recurseSubmodules" default:"true"`
	Startup               Startup           `json:"startup"`
	Target                string            `json:"target"`
	Warmup                Warmups           `yaml:"warmup"`
	// PreserveHost sends the session the Host the client asked for (ibis.example.com)
	// instead of the host of its target (127.0.0.1:{{port}}); host, when set, still wins
	PreserveHost *bool `yaml:"preserve_host" json:"preserveHost,omitempty"`
	// Access says who may use the sessions while global.auth is on: signed_in only the
	// people signed in to Polo, public everybody; unset, auth.public_sessions decides.
	// Still read: roles.anonymous says it now (and wins when both are set)
	Access string `yaml:"access" json:"access,omitempty"`
	// Roles says what each role may do here: role → capabilities. A role set here replaces
	// what global.auth.roles (or the built-in default) gives it
	Roles Roles `yaml:"roles" json:"roles,omitempty"`
}

// Roles are capabilities by role (see ConfigurableRoles and Capabilities)
type Roles map[string][]string

// The roles a configuration gives capabilities to: admins may everything, always
var ConfigurableRoles = []string{"anonymous", "viewer", "builder"}

// Capabilities are what a role may do with an application (pkg/auth/capabilities.go)
var Capabilities = []string{"use", "watch", "helper", "logs", "build", "read_notes", "write_notes", "reply_notes", "resolve_notes", "delete_notes"}

// ValidateRoles checks the roles of a configuration: known roles, known capabilities
func ValidateRoles(roles Roles, location string) error {
	for role, capabilities := range roles {
		if !contains(ConfigurableRoles, role) {
			if role == "admin" {
				return fmt.Errorf("%s.roles.admin: admins may everything, always", location)
			}
			return fmt.Errorf("%s.roles.%s: the roles are anonymous, viewer and builder", location, role)
		}
		for _, capability := range capabilities {
			if !contains(Capabilities, capability) {
				return fmt.Errorf("%s.roles.%s: %q is not a capability (%s)", location, role, capability, strings.Join(Capabilities, ", "))
			}
			// A note is signed by who wrote it: nobody, without a sign-in
			if role == "anonymous" && capability != "read_notes" && strings.HasSuffix(capability, "_notes") {
				return fmt.Errorf("%s.roles.anonymous: %s needs somebody signed in (the notes are signed)", location, capability)
			}
		}
	}
	return nil
}

func contains(list []string, value string) bool {
	for _, item := range list {
		if item == value {
			return true
		}
	}
	return false
}

const (
	AccessPublic   = "public"
	AccessSignedIn = "signed_in"
)

// KeepsHost tells whether the session gets the Host of the client (preserve_host)
func (c SharedConfiguration) KeepsHost() bool {
	return c.PreserveHost != nil && *c.PreserveHost
}

// IsPublic tells whether people who did not sign in may use the sessions: as access says,
// else as auth.public_sessions (byDefault)
func (c SharedConfiguration) IsPublic(byDefault bool) bool {
	switch c.Access {
	case AccessPublic:
		return true
	case AccessSignedIn:
		return false
	}
	return byDefault
}

// accessReplacement says what replaces an access, for the warning that it is still read
func accessReplacement(access string) string {
	if access == AccessPublic {
		return "roles: { anonymous: [use, watch] } says the same (plus helper with auth.public_helper)"
	}
	return "roles: { anonymous: [] } says the same"
}

func validateAccess(access string, location string) error {
	switch access {
	case "", AccessPublic, AccessSignedIn:
		return nil
	}
	return fmt.Errorf("%s.access %q: use signed_in or public (unset, auth.public_sessions decides)", location, access)
}

type Warmups struct {
	MaxRetries    int      `yaml:"max_retries"`
	RetryInterval int      `yaml:"retry_interval"`
	URLs          []Warmup `yaml:"urls"`
}

type Warmup struct {
	RequestConfiguration `yaml:",inline"`
}

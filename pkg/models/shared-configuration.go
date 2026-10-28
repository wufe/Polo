package models

import "fmt"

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
	// people signed in to Polo, public everybody; unset, auth.public_sessions decides
	Access string `yaml:"access" json:"access,omitempty"`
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

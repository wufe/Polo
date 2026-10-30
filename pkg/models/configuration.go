package models

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strings"

	"github.com/wufe/polo/pkg/utils"
)

var (
	ErrMalformedHeader error = errors.New("Malformed header; the format should be key=value")
)

type RootConfiguration struct {
	Global                    GlobalConfiguration
	ApplicationConfigurations []*ApplicationConfiguration `yaml:"applications"`
	// GlobalFile is the file Global was read from ("" when none has a global section)
	GlobalFile string `yaml:"-" json:"-"`
	// Files are the configuration files Polo read at start, in order (those it could not read
	// too): it reads them again every 2 seconds
	Files []string `yaml:"-" json:"-"`
}

type GlobalConfiguration struct {
	Host      string
	Port      int
	PublicURL string `yaml:"public_url,omitempty"`
	// Debug serves pprof on 127.0.0.1:7779, and logs the debug lines too (the output of the commands)
	Debug                 bool                         `yaml:"debug,omitempty"`
	TLSCertFile           string                       `yaml:"tls_cert,omitempty"`
	TLSKeyFile            string                       `yaml:"tls_key,omitempty"`
	SessionsFolder        string                       `yaml:"sessions_folder"`
	MaxConcurrentSessions int                          `yaml:"max_concurrent_sessions" json:"maxConcurrentSessions"`
	FeaturesPreview       FeaturesPreviewConfiguration `yaml:"features_preview" json:"featuresPreview"`
	Integrations          IntegrationsConfiguration    `yaml:"integrations" json:"integrations"`
	Subdomains            SubdomainsConfiguration      `yaml:"subdomains" json:"subdomains"`
	Auth                  AuthConfiguration            `yaml:"auth" json:"-"`
	Webhooks              WebhooksConfiguration        `yaml:"webhooks" json:"-"`
	MCP                   MCPConfiguration             `yaml:"mcp" json:"-"`
	// TrustedProxies are the addresses (CIDRs, IPs, or private_ranges) whose X-Forwarded-*
	// headers the sessions get as they are: those of anybody else are replaced by what
	// Polo sees. Unset, the private ranges (loopback included) are trusted.
	TrustedProxies []string `yaml:"trusted_proxies" json:"-"`
	// ForceColors has the tools of the commands colour their output, which most of them leave
	// plain when it does not go to a terminal: the manager draws the colours. FORCE_COLOR and
	// CLICOLOR_FORCE are set, unless NO_COLOR is (in Polo's environment or the command's)
	ForceColors bool `yaml:"force_colors" json:"-"`
}

// WebhooksConfiguration receives the push and pull request events of git hosts at
// /_polo_/webhooks/github and /_polo_/webhooks/gitlab: the applications whose remote
// is that repository fetch right away (instead of at their next fetch.interval), and
// the sessions of a closed pull request stop. An endpoint without secret is off.
type WebhooksConfiguration struct {
	// GitHub.Secret signs the payloads (X-Hub-Signature-256)
	GitHub WebhookConfiguration `yaml:"github"`
	// GitLab.Secret is the secret token (X-Gitlab-Token)
	GitLab WebhookConfiguration `yaml:"gitlab"`
}

type WebhookConfiguration struct {
	Secret string `yaml:"secret"`
}

// MCPConfiguration serves Polo's MCP server at /_polo_/mcp (Streamable HTTP), for coding
// agents: they read the review notes left on the sessions' pages, and resolve them. Off by
// default; with global.auth it takes the same tokens as the API (Authorization: Bearer …).
type MCPConfiguration struct {
	Enabled bool `yaml:"enabled"`
}

// AuthConfiguration protects Polo: with neither tokens nor OIDC, everything stays open (as before).
// Secret values may be written as ${ENV_VAR}.
type AuthConfiguration struct {
	// Tokens are API keys (CI): "Authorization: Bearer <token>", or pasted in the sign-in page
	Tokens []AuthToken `yaml:"tokens"`
	// Users sign in with a name and a password, next to the users of polo.db (which win on the
	// same name); their hashes are written by a person (polo hash-password)
	Users []AuthUser `yaml:"users"`
	// OIDC signs people in with an identity provider (Google, Keycloak, GitLab…)
	OIDC *OIDCConfiguration `yaml:"oidc"`
	// CookieSecret signs the sign-in cookie (default: random, so a restart signs everybody out)
	CookieSecret string `yaml:"cookie_secret"`
	// CookieDomain shares the sign-in between hosts (example.com covers polo.example.com
	// and the session subdomains)
	CookieDomain string `yaml:"cookie_domain"`
	// SessionTTL is how long a sign-in lasts, in hours (default 12)
	SessionTTL int `yaml:"session_ttl"`
	// PublicSessions leaves the sessions (the proxied applications) open: only the manager,
	// the API and the builds need a sign-in
	PublicSessions bool `yaml:"public_sessions"`
	// PublicHelper shows the helper to the visitors of the public sessions too (who did not
	// sign in): its session status and its exit work for them, its other links ask for a sign-in
	PublicHelper bool `yaml:"public_helper"`
	// Roles says what each role may do with every application, unless an application (or a
	// branch rule) says otherwise for that role
	Roles Roles `yaml:"roles"`
}

// SecretVariables are the environment variables the secrets of the global configuration read
// (${ENV_VAR}): left out of the commands of the sessions, which must not see them
func (g GlobalConfiguration) SecretVariables() []string {
	secrets := []string{g.Auth.CookieSecret, g.Webhooks.GitHub.Secret, g.Webhooks.GitLab.Secret}
	for _, token := range g.Auth.Tokens {
		secrets = append(secrets, token.Token)
	}
	for _, user := range g.Auth.Users {
		secrets = append(secrets, user.PasswordHash)
	}
	if g.Auth.OIDC != nil {
		secrets = append(secrets, g.Auth.OIDC.ClientSecret)
	}
	return secretVariables(secrets...)
}

func secretVariables(secrets ...string) []string {
	names := []string{}
	for _, secret := range secrets {
		if name, ok := utils.SecretVariable(secret); ok {
			names = append(names, name)
		}
	}
	return names
}

type AuthToken struct {
	Name  string `yaml:"name"`
	Token string `yaml:"token"`
	// Role is builder (the default: may create and delete sessions) or viewer
	Role string `yaml:"role"`
}

type AuthUser struct {
	Name string `yaml:"name"`
	// PasswordHash is argon2id in the PHC format ($argon2id$v=19$m=…,t=…,p=…$salt$hash)
	PasswordHash string `yaml:"password_hash"`
	// Role is admin, builder (the default) or viewer
	Role string `yaml:"role"`
}

type OIDCConfiguration struct {
	Issuer       string `yaml:"issuer"`
	ClientID     string `yaml:"client_id"`
	ClientSecret string `yaml:"client_secret"`
	// RedirectURL is <public URL of Polo>/_polo_/auth/callback
	RedirectURL string   `yaml:"redirect_url"`
	Scopes      []string `yaml:"scopes"`
	// Who may sign in: e-mail addresses, or domains written @acme.dev (empty: anyone the provider accepts)
	Allowed []string `yaml:"allowed"`
	// Who of them is a builder, same format (empty: all of them); the others are viewers
	Builders []string `yaml:"builders"`
	// ProviderName is shown on the sign-in button
	ProviderName string `yaml:"provider_name"`
}

// Enabled tells whether the configuration asks for a sign-in (the users of polo.db may too)
func (a *AuthConfiguration) Enabled() bool {
	return len(a.Tokens) > 0 || len(a.Users) > 0 || a.OIDC != nil
}

// SubdomainsConfiguration routes requests by their host: with a domain set,
// <alias>.<domain> is a session (brave-turing.preview.example.com), and
// <branch or tag>.<domain> the session of that checkout (feature-login.preview…),
// built on demand like a smart URL. Two sessions open side by side in one browser,
// without the tracking cookie. DNS needs a wildcard record (and a wildcard certificate).
type SubdomainsConfiguration struct {
	Domain string `yaml:"domain" json:"domain"`
}

// SessionsDomain returns the domain of the session subdomains, normalised ("" when off)
func (g *GlobalConfiguration) SessionsDomain() string {
	return strings.Trim(strings.ToLower(g.Subdomains.Domain), ".")
}

type IntegrationsConfiguration struct {
	Enabled bool                            `yaml:"enabled" json:"enabled"`
	Server  IntegrationsServerConfiguration `yaml:"server" json:"server"`
	Tilt    TiltConfiguration               `yaml:"tilt" json:"tilt"`
}

type IntegrationsServerConfiguration struct {
	Host      string `yaml:"host" json:"host"`
	Port      int    `yaml:"port" json:"port"`
	PublicURL string `yaml:"public_url" json:"publicURL"`
}

type TiltConfiguration struct {
	Enabled bool `yaml:"enabled" json:"enabled"`
}

type FeaturesPreviewConfiguration struct {
	AdvancedTerminalOutput bool `yaml:"advanced_terminal_output"`
}

// ManagerConfiguration is the struct containing all the configuration
// pieced which will be serialized and sent to the manager
type ManagerConfiguration struct {
	AdvancedTerminalOutput bool   `json:"advancedTerminalOutput"`
	IntegrationsPublicURL  string `json:"integrationsPublicURL"`
}

func (c *RootConfiguration) GetManagerConfiguration() ManagerConfiguration {
	return ManagerConfiguration{
		AdvancedTerminalOutput: c.Global.FeaturesPreview.AdvancedTerminalOutput,
		IntegrationsPublicURL:  c.Global.Integrations.Server.PublicURL,
	}
}

// managerConfigurationPlaceholder is the script of manager.html that the configuration replaces
const managerConfigurationPlaceholder = "window.configuration = {}"

// InjectManagerConfiguration writes the manager configuration into manager.html
// (only there: the rest of the page may contain "{}" too)
func (c *RootConfiguration) InjectManagerConfiguration(page []byte) ([]byte, error) {
	serialized, err := json.Marshal(c.GetManagerConfiguration())
	if err != nil {
		return nil, err
	}
	return bytes.Replace(page, []byte(managerConfigurationPlaceholder), append([]byte("window.configuration = "), serialized...), 1), nil
}

type Header string

// Parse splits the header at its first "=": the value may contain more of them
// (base64 padding, cookies)
func (h Header) Parse() (string, string, error) {
	key, value, found := strings.Cut(string(h), "=")
	if !found || key == "" {
		return "", "", ErrMalformedHeader
	}
	return key, value, nil
}

// Validate returns ErrMalformedHeader, with the header itself, for the first malformed header
func (h *Headers) Validate() error {
	for _, list := range [][]Header{h.Add, h.Set, h.Replace} {
		for _, header := range list {
			if _, _, err := header.Parse(); err != nil {
				return fmt.Errorf("%w: %q", err, string(header))
			}
		}
	}
	return nil
}

type Headers struct {
	Add     []Header `json:"add"`
	Set     []Header `json:"set"`
	Del     []string `json:"del"`
	Replace []Header `json:"replace"`
}

func (h *Headers) ApplyTo(r *http.Request) error {
	var err error
	var k string
	var v string

	for _, header := range h.Replace {
		k, v, err = header.Parse()
		if err == nil {
			if o := r.Header.Get(k); o != "" {
				r.Header.Set(k, v)
			}
		}
	}

	for _, header := range h.Add {
		k, v, err = header.Parse()
		if err == nil {
			r.Header.Add(k, v)
		}
	}

	for _, header := range h.Set {
		k, v, err = header.Parse()
		if err == nil {
			r.Header.Set(k, v)
		}
	}

	for _, header := range h.Del {
		r.Header.Del(header)
	}

	return err
}

type Healthcheck struct {
	RequestConfiguration `yaml:",inline"`
	// Enabled set to false disables the healthcheck: the session is marked
	// as started as soon as its start commands succeed
	Enabled       *bool   `yaml:"enabled" json:"-"`
	MaxRetries    int     `yaml:"max_retries" json:"maxRetries"`
	RetryInterval float32 `yaml:"retry_interval" json:"retryInterval"`
}

// IsEnabled tells whether the healthcheck runs; it does unless explicitly disabled
func (h Healthcheck) IsEnabled() bool {
	return h.Enabled == nil || *h.Enabled
}

// overrideWith applies the fields set in override, keeping the others
func (h *Healthcheck) overrideWith(override Healthcheck) {
	if override.Enabled != nil {
		h.Enabled = override.Enabled
	}
	if override.Method != "" {
		h.Method = strings.ToUpper(override.Method)
	}
	if override.URL != "" {
		h.URL = override.URL
	}
	if override.Status != 0 {
		h.Status = override.Status
	}
	if override.Timeout > 0 {
		h.Timeout = override.Timeout
	}
	if override.MaxRetries > 0 {
		h.MaxRetries = override.MaxRetries
	}
	if override.RetryInterval > 0 {
		h.RetryInterval = override.RetryInterval
	}
}

type Recycle struct {
	InactivityTimeout int `yaml:"inactivity_timeout" json:"inactivityTimeout"`
	// Replace is how a new commit of a watched branch replaces its running session:
	// overlap (the default) starts the new session next to the old one and stops the old one
	// once the new one is ready; stop_first stops the old one right before the new one starts
	// serving, for applications that cannot run twice at once (one database, one data folder);
	// confirm is stop_first, waiting before that for a builder to switch to the new one
	Replace string `yaml:"replace" json:"replace,omitempty"`
}

const (
	ReplaceOverlap   = "overlap"
	ReplaceStopFirst = "stop_first"
	ReplaceConfirm   = "confirm"
)

// StopsFirst tells whether the sessions replaced by a new one stop before it starts serving
// (stop_first, and confirm once confirmed)
func (r Recycle) StopsFirst() bool {
	return r.Replace == ReplaceStopFirst || r.Replace == ReplaceConfirm
}

// Confirms tells whether a new session replacing others waits, built, for a builder to switch
// to it (recycle.replace: confirm)
func (r Recycle) Confirms() bool {
	return r.Replace == ReplaceConfirm
}

func validateReplace(replace string, location string) error {
	switch replace {
	case "", ReplaceOverlap, ReplaceStopFirst, ReplaceConfirm:
		return nil
	}
	return fmt.Errorf("%s.recycle.replace %q: use overlap (the default), stop_first or confirm", location, replace)
}

type Commands struct {
	Start []Command `json:"start"`
	Stop  []Command `json:"stop"`
	Clean []Command `json:"clean"`
}

// runsInBackground tells whether a start command is left running (fire_and_forget)
func (c Commands) runsInBackground() bool {
	for _, command := range c.Start {
		if command.FireAndForget {
			return true
		}
	}
	return false
}

type Command struct {
	Command             string   `json:"command"`
	Environment         []string `yaml:"environment,omitempty" json:"environment"`
	OutputVariable      string   `yaml:"output_variable,omitempty" json:"outputVariable"`
	ContinueOnError     bool     `yaml:"continue_on_error" json:"continueOnError"`
	WorkingDir          string   `yaml:"working_dir" json:"workingDir"`
	StartHealthchecking bool     `yaml:"start_healthchecking" json:"startHealthchecking"`
	Timeout             int      `json:"timeout"`
	FireAndForget       bool     `yaml:"fire_and_forget" json:"fireAndForget"`
}

type PortConfiguration struct {
	Except []int `json:"except"`
}

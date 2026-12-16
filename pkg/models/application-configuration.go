package models

import (
	"crypto/sha1"
	"errors"
	"fmt"
	"net"
	"reflect"
	"regexp"
	"slices"
	"strings"

	"github.com/jxskiss/base62"
	"github.com/kennygrant/sanitize"
	"github.com/wufe/polo/pkg/models/output"
	"github.com/wufe/polo/pkg/utils"
)

// ApplicationConfiguration contains the configuration of the application
// Usually its retrieval methods override the SharedConfiguration struct
// with the checkout-specific configuration
type ApplicationConfiguration struct {
	SharedConfiguration `yaml:",inline"` // Base configuration, common for branches and root application configuration
	utils.RWLocker      `json:"-"`
	ID                  string `json:"id"`
	Name                string `json:"name"`
	Hash                string `json:"hash"`
	Fetch               Fetch  `json:"fetch"`
	IsDefault           bool   `yaml:"is_default" json:"isDefault"`
	// DefaultHosts are the hosts the application is the default one on: there, the requests no
	// session claims go to its main branch instead of the default application's (see IsDefaultOn)
	DefaultHosts          []string `yaml:"default_hosts" json:"defaultHosts"`
	MaxConcurrentSessions int      `yaml:"max_concurrent_sessions" json:"maxConcurrentSessions"`
	Branches              Branches `yaml:"branches"`
	UseFolderCopy         bool     `yaml:"use_folder_copy" json:"useFolderCopy"`
	CleanOnExit           *bool    `yaml:"clean_on_exit" json:"cleanOnExit" default:"true"`
	// Runtime is where the sessions run: shell (the default: the commands, on this host) or kubernetes
	Runtime    string                   `yaml:"runtime" json:"runtime"`
	Kubernetes *KubernetesConfiguration `yaml:"kubernetes" json:"kubernetes,omitempty"`
	// Paths are the folders of the repository its sessions get, with the files at its root and
	// directly in each folder above them (see versioning/sparse.go); empty: the whole of it.
	// Only those contents are downloaded, and a watched branch is built again only for the
	// commits that change something there.
	Paths []string `yaml:"paths" json:"paths,omitempty"`
	// WatchIgnore are the files whose changes don't build a watched branch again: patterns as a
	// .gitignore at the root of the repository writes them (see versioning.IgnoredFiles). A new
	// head that changes only those (or files outside the paths) leaves the session as it is.
	WatchIgnore []string `yaml:"watch_ignore" json:"watchIgnore,omitempty"`
	// RepositoryPath is the first of the paths as written (Paths is sorted), "" without paths: the
	// folder whose polo.yaml the sessions take (see RepositoryConfiguration). Set at load.
	RepositoryPath string `yaml:"-" json:"-"`
	// Credentials sign Polo's own git commands (clone, fetch, reset) in to an http(s) remote,
	// so that its URL holds no secret. The commands of the sessions never get them.
	Credentials *Credentials `yaml:"credentials" json:"-"`
	// Warnings are the problems found in the configuration that don't prevent it from loading
	Warnings []string `yaml:"-" json:"-"`
	// SubApplications make it a template: Polo never serves it, and makes an application of each
	// folder their pattern matches (see SubApplications)
	SubApplications *SubApplications `yaml:"sub_applications" json:"-"`
	// Template is the template a sub-application comes from, and Folder its folder ("" for the
	// applications of the files)
	Template string `yaml:"-" json:"template,omitempty"`
	Folder   string `yaml:"-" json:"folder,omitempty"`
	// Logs is what Polo keeps of the output of the commands left running (fire_and_forget)
	Logs LogsConfiguration `yaml:"logs" json:"logs"`
}

// LogsConfiguration is what Polo keeps of the output of the commands left running for the
// sessions (fire_and_forget), besides the session logs (the last 10,000 lines, in memory)
type LogsConfiguration struct {
	// RotateSize is the size, in MB, past which the file a background command writes its output
	// into starts over, the part before kept next to it (<file>.1): at most twice this much on
	// disk per command. Negative: never. Default 5
	RotateSize int `yaml:"rotate_size" json:"rotateSize"`
	// ExitLines are how many of its last lines Polo keeps when one ends by itself with a status
	// other than 0, or is stopped because the session failed its health check (see
	// BackgroundExit). Negative: none. Default 1000: a Go program that crashes prints why first,
	// then every goroutine
	ExitLines int `yaml:"exit_lines" json:"exitLines"`
	// ExitRetention is how many days Polo keeps them. Default 14
	ExitRetention int `yaml:"exit_retention" json:"exitRetention"`
}

// The defaults of LogsConfiguration
const (
	DefaultLogsRotateSize    = 5
	DefaultLogsExitLines     = 1000
	DefaultLogsExitRetention = 14
)

// RotateBytes is the size past which the output file of a background command starts over, in
// bytes (0: never)
func (l LogsConfiguration) RotateBytes() int64 {
	if l.RotateSize <= 0 {
		return 0
	}
	return int64(l.RotateSize) << 20
}

func NewApplicationConfiguration(configuration *ApplicationConfiguration, mutexBuilder utils.MutexBuilder) (*ApplicationConfiguration, error) {
	configuration.RWLocker = mutexBuilder()
	if configuration.Name == "" {
		return nil, errors.New("application.name (required) not defined")
	}
	configuration.ID = sanitize.Name(configuration.Name)

	// Hash generation from sha1 of sanitized name
	configuration.Hash = newConfigurationHashFromAppID(configuration.ID)

	if configuration.CleanOnExit == nil {
		cleanOnExit := true
		configuration.CleanOnExit = &cleanOnExit
	}
	if configuration.Remote == "" {
		return nil, errors.New("application.remote (required) not defined; put the git repository URL")
	}
	if configuration.DisableTerminalPrompt == nil {
		configuration.DisableTerminalPrompt = func(b bool) *bool { return &b }(true)
	}
	if configuration.RecurseSubmodules == nil {
		configuration.RecurseSubmodules = func(b bool) *bool { return &b }(true)
	}
	configuration.Warnings = []string{}
	warn := func(format string, args ...interface{}) {
		configuration.Warnings = append(configuration.Warnings, fmt.Sprintf(format, args...))
	}
	paths, pathWarnings := NormalizePaths(configuration.Paths)
	for _, warning := range pathWarnings {
		warn("application.paths: %s", warning)
	}
	// Before they are sorted: the folder of the polo.yaml is the first one written
	configuration.RepositoryPath = FirstPath(configuration.Paths)
	configuration.Paths = paths
	ignore, ignoreWarnings := NormalizeWatchIgnore(configuration.WatchIgnore)
	for _, warning := range ignoreWarnings {
		warn("application.watch_ignore: %s", warning)
	}
	configuration.WatchIgnore = ignore
	if err := configuration.normalizeCredentials(warn); err != nil {
		return nil, err
	}
	forwards, err := normalizeForwards(configuration.Forwards, "application.forwards", warn)
	if err != nil {
		return nil, err
	}
	configuration.Forwards = forwards
	hosts := []string{}
	for i, host := range configuration.DefaultHosts {
		name := HostName(host)
		// A URL (https://app.example.com/) names more than a host
		if name == "" || strings.ContainsAny(host, "/@ ") {
			warn("application.default_hosts[%d] %q is not a host name like app.example.com (skipped)", i, host)
			continue
		}
		hosts = append(hosts, name)
	}
	configuration.DefaultHosts = hosts
	if err := configuration.Headers.Validate(); err != nil {
		warn("application.headers: %s (skipped)", err.Error())
	}
	for i, branch := range configuration.Branches {
		prefix := fmt.Sprintf("application.branches[%d]", i)
		if utils.HasSecret(branch.Remote) {
			warn("%s.remote has a password or token in its URL: %s", prefix, secretInRemote)
		}
		// An invalid pattern used to crash every build of the application
		if _, err := compilePattern(branch.Test); err != nil {
			return nil, fmt.Errorf("%s.test is not a valid regex: %s", prefix, err.Error())
		}
		if err := validateReplace(branch.Recycle.Replace, prefix); err != nil {
			return nil, err
		}
		if err := ValidateRoles(branch.Roles, prefix); err != nil {
			return nil, err
		}
		if len(branch.Forwards) > 0 {
			// Branch forwards were ignored before: a broken one is skipped, not fatal
			valid := []Forward{}
			for j, forward := range branch.Forwards {
				normalized, err := normalizeForward(forward, fmt.Sprintf("%s.forwards[%d]", prefix, j), warn)
				if err != nil {
					warn("%s (skipped)", err.Error())
					continue
				}
				valid = append(valid, normalized)
			}
			configuration.Branches[i].Forwards = valid
		}
		if err := branch.Headers.Validate(); err != nil {
			warn("%s.headers: %s (skipped)", prefix, err.Error())
		}
		validOnly := []string{}
		for j, pattern := range branch.Helper.Injection.Only {
			if _, err := compilePattern(pattern); err != nil {
				warn("%s.helper.injection.only[%d] is not a valid regex: %s (skipped)", prefix, j, err.Error())
				continue
			}
			validOnly = append(validOnly, pattern)
		}
		configuration.Branches[i].Helper.Injection.Only = validOnly
		configuration.Branches[i].Helper.Activity = normalizeHelperActivity(branch.Helper.Activity, prefix+".helper", warn)
	}
	configuration.Helper.Activity = normalizeHelperActivity(configuration.Helper.Activity, "application.helper", warn)
	if configuration.Fetch.Interval <= 0 {
		configuration.Fetch.Interval = 60
	}
	if err := ValidateRoles(configuration.Roles, "application"); err != nil {
		return nil, err
	}
	if err := validateReplace(configuration.Recycle.Replace, "application"); err != nil {
		return nil, err
	}
	// The runtime may choose the target
	switch configuration.Runtime {
	case "", "shell":
	case "kubernetes":
		if err := configuration.validateKubernetes(); err != nil {
			return nil, err
		}
	default:
		return nil, fmt.Errorf("application.runtime %q: use shell (the default) or kubernetes", configuration.Runtime)
	}
	if configuration.Target == "" {
		configuration.Target = "http://127.0.0.1:{{port}}"
	}
	if configuration.Headers.Add == nil {
		configuration.Headers.Add = []Header{}
	}
	if configuration.Headers.Del == nil {
		configuration.Headers.Del = []string{}
	}
	if configuration.Headers.Set == nil {
		configuration.Headers.Set = []Header{}
	}
	if configuration.Headers.Replace == nil {
		configuration.Headers.Replace = []Header{}
	}
	if configuration.Healthcheck.URL == "" {
		configuration.Healthcheck.Method = "GET"
	} else {
		configuration.Healthcheck.Method = strings.ToUpper(configuration.Healthcheck.Method)
	}
	if configuration.Healthcheck.URL == "" {
		configuration.Healthcheck.URL = "/"
	}
	if configuration.Healthcheck.Status == 0 {
		configuration.Healthcheck.Status = 200
	}
	if configuration.Healthcheck.MaxRetries <= 0 {
		configuration.Healthcheck.MaxRetries = 5
	}
	if configuration.Healthcheck.RetryInterval == 0 {
		configuration.Healthcheck.RetryInterval = 30
	}
	if configuration.Healthcheck.Timeout <= 0 {
		configuration.Healthcheck.Timeout = 20 // seconds
	}
	if configuration.Warmup.RetryInterval == 0 {
		configuration.Warmup.RetryInterval = 5
	} else if configuration.Warmup.RetryInterval == -1 {
		configuration.Warmup.RetryInterval = 0
	}
	if configuration.Warmup.URLs == nil {
		configuration.Warmup.URLs = []Warmup{}
	}
	urls := configuration.Warmup.URLs
	for i, u := range urls {
		if u.Status == 0 {
			urls[i].Status = 200
		}
		if u.Method == "" {
			urls[i].Method = "GET"
		} else {
			urls[i].Method = strings.ToUpper(u.Method)
		}
		if u.Timeout <= 0 {
			urls[i].Timeout = 20
		}
	}
	if configuration.Startup.Timeout <= 0 {
		configuration.Startup.Timeout = 300 // seconds
	}
	if configuration.Recycle.InactivityTimeout == 0 {
		configuration.Recycle.InactivityTimeout = 3600 // 1 hour
	}
	if configuration.Commands.Start == nil {
		return nil, errors.New("application.commands.start (required) not defined; put commands required for starting the application; commands accept placeholders")
	}
	if configuration.Commands.Stop == nil {
		if !configuration.Commands.runsInBackground() {
			return nil, errors.New("application.commands.stop (required) not defined; put commands required for stopping the application; commands accept placeholders")
		}
		// Polo stops what fire_and_forget commands started
		configuration.Commands.Stop = []Command{}
	}
	if configuration.MaxConcurrentSessions == 0 {
		configuration.MaxConcurrentSessions = 5
	}
	if configuration.Logs.RotateSize == 0 {
		configuration.Logs.RotateSize = DefaultLogsRotateSize
	}
	if configuration.Logs.ExitLines == 0 {
		configuration.Logs.ExitLines = DefaultLogsExitLines
	}
	if configuration.Logs.ExitRetention <= 0 {
		configuration.Logs.ExitRetention = DefaultLogsExitRetention
	}
	if configuration.Port.Except == nil {
		configuration.Port.Except = []int{}
	}
	return configuration, nil
}

func (a *ApplicationConfiguration) OverrideWith(override SharedConfiguration) {
	if override.Host != "" {
		a.Host = override.Host
	}
	if override.Remote != "" {
		a.Remote = override.Remote
	}
	if override.DisableTerminalPrompt != nil {
		a.DisableTerminalPrompt = override.DisableTerminalPrompt
	}
	if override.RecurseSubmodules != nil {
		a.RecurseSubmodules = override.RecurseSubmodules
	}
	if override.Target != "" {
		a.Target = override.Target
	}
	if len(override.Roles) > 0 {
		// The branch's roles replace the application's, role by role
		roles := Roles{}
		for role, capabilities := range a.Roles {
			roles[role] = capabilities
		}
		for role, capabilities := range override.Roles {
			roles[role] = capabilities
		}
		a.Roles = roles
	}
	if override.PreserveHost != nil {
		a.PreserveHost = override.PreserveHost
	}
	if override.RepositoryConfiguration != nil {
		a.RepositoryConfiguration = override.RepositoryConfiguration
	}
	if override.Helper.Position != "" {
		a.Helper.Position = override.Helper.Position
	}
	if override.Helper.Injection.Always {
		a.Helper.Injection.Always = override.Helper.Injection.Always
	}
	if len(override.Helper.Injection.Only) > 0 {
		a.Helper.Injection.Only = override.Helper.Injection.Only
	}
	if override.Helper.Activity != "" {
		a.Helper.Activity = override.Helper.Activity
	}
	if len(override.Forwards) > 0 {
		a.Forwards = override.Forwards
	}
	if len(override.Headers.Add) > 0 {
		a.Headers.Add = override.Headers.Add
	}
	if len(override.Headers.Del) > 0 {
		a.Headers.Del = override.Headers.Del
	}
	if len(override.Headers.Set) > 0 {
		a.Headers.Set = override.Headers.Set
	}
	if len(override.Headers.Replace) > 0 {
		a.Headers.Replace = override.Headers.Replace
	}
	// Field by field: a branch setting only the healthcheck url keeps
	// the status, retries and interval of the application
	a.Healthcheck.overrideWith(override.Healthcheck)
	if override.Startup != (Startup{}) {
		if override.Startup.Retries != 0 {
			a.Startup.Retries = override.Startup.Retries
		}
		if override.Startup.Timeout != 0 {
			a.Startup.Timeout = override.Startup.Timeout
		}
	}
	if override.Recycle.InactivityTimeout != 0 {
		a.Recycle.InactivityTimeout = override.Recycle.InactivityTimeout
	}
	if override.Recycle.Replace != "" {
		a.Recycle.Replace = override.Recycle.Replace
	}
	if len(override.Commands.Start) > 0 {
		a.Commands.Start = override.Commands.Start
	}
	if len(override.Commands.Stop) > 0 {
		a.Commands.Stop = override.Commands.Stop
	}
	if len(override.Port.Except) > 0 {
		a.Port.Except = override.Port.Except
	}
}

// ToOutput converts this model into an output model
func (a ApplicationConfiguration) ToOutput() output.ApplicationConfiguration {
	return mapApplicationConfiguration(a)
}

// normalizeForwards validates forwards and fills their defaults; prefix locates them in errors
func normalizeForwards(forwards []Forward, prefix string, warn func(string, ...interface{})) ([]Forward, error) {
	if forwards == nil {
		return make([]Forward, 0), nil
	}
	for i, forward := range forwards {
		normalized, err := normalizeForward(forward, fmt.Sprintf("%s[%d]", prefix, i), warn)
		if err != nil {
			return nil, err
		}
		forwards[i] = normalized
	}
	return forwards, nil
}

// normalizeForward validates a forward and fills its defaults; location names it in errors
func normalizeForward(forward Forward, location string, warn func(string, ...interface{})) (Forward, error) {
	if forward.Protocol == "" {
		forward.Protocol = "HTTP"
	}

	switch strings.ToLower(forward.Protocol) {
	case "http", "https":
		if forward.Pattern == "" {
			return forward, fmt.Errorf("%s.pattern not defined", location)
		}
		if _, err := compilePattern(forward.Pattern); err != nil {
			return forward, fmt.Errorf("%s.pattern is not a valid regex: %s", location, err.Error())
		}
		if forward.To == "" {
			return forward, fmt.Errorf("%s.to not defined", location)
		}
		if err := forward.Headers.Validate(); err != nil {
			warn("%s.headers: %s (skipped)", location, err.Error())
		}
		if forward.Headers.Add == nil {
			forward.Headers.Add = []Header{}
		}
		if forward.Headers.Del == nil {
			forward.Headers.Del = []string{}
		}
		if forward.Headers.Set == nil {
			forward.Headers.Set = []Header{}
		}
		if forward.Headers.Replace == nil {
			forward.Headers.Replace = []Header{}
		}
	case "tcp", "udp":
		if forward.SourceHost == "" {
			forward.SourceHost = "0.0.0.0"
		}
		if forward.SourcePort == "" {
			return forward, fmt.Errorf("%s.source_port is not valid: a %s forward needs a source port", location, strings.ToUpper(forward.Protocol))
		}
		if forward.DestinationHost == "" {
			return forward, fmt.Errorf("%s.destination_host is not valid: a %s forward needs a destination host", location, strings.ToUpper(forward.Protocol))
		}
		if forward.DestinationPort == "" {
			return forward, fmt.Errorf("%s.destination_port is not valid: a %s forward needs a destination port", location, strings.ToUpper(forward.Protocol))
		}
	default:
		return forward, fmt.Errorf("%s.protocol is not valid: supported protocols are TCP, UDP and HTTP", location)
	}
	return forward, nil
}

// CompiledForwardPatterns returns the HTTP forwards of this configuration with their compiled patterns
func (a *ApplicationConfiguration) CompiledForwardPatterns() []CompiledForwardPattern {
	compiled := []CompiledForwardPattern{}
	for _, forward := range a.Forwards {
		switch strings.ToLower(forward.Protocol) {
		case "http", "https", "":
			if pattern, err := compilePattern(forward.Pattern); err == nil {
				compiled = append(compiled, CompiledForwardPattern{Pattern: pattern, Forward: forward})
			}
		}
	}
	return compiled
}

// CompiledHelperInjectionPatterns returns the compiled helper.injection.only patterns of this configuration
func (a *ApplicationConfiguration) CompiledHelperInjectionPatterns() []*regexp.Regexp {
	compiled := make([]*regexp.Regexp, 0, len(a.Helper.Injection.Only))
	for _, pattern := range a.Helper.Injection.Only {
		if re, err := compilePattern(pattern); err == nil {
			compiled = append(compiled, re)
		}
	}
	return compiled
}

func newConfigurationHashFromAppID(appID string) string {
	h := sha1.New()
	h.Write([]byte(appID))
	bs := h.Sum(nil)
	return base62.EncodeToString(bs)[:6]
}

// ConfigurationAreEqual compares two configurations, ignoring their mutexes:
// their state (locked or not, by whom) is not part of the configuration
// HostName is a host as Polo compares them (App.Example.com:8080 and app.example.com. are
// app.example.com): lowercase, without the port and the final dot
func HostName(host string) string {
	if hostname, _, err := net.SplitHostPort(host); err == nil {
		host = hostname
	}
	return strings.TrimSuffix(strings.ToLower(strings.TrimSpace(host)), ".")
}

// IsDefaultOn tells whether the application is the default one on the host of a request,
// because it lists it in default_hosts
func (a *ApplicationConfiguration) IsDefaultOn(host string) bool {
	return slices.Contains(a.DefaultHosts, HostName(host))
}

func ConfigurationAreEqual(c1 ApplicationConfiguration, c2 ApplicationConfiguration) bool {
	c1.RWLocker = nil
	c2.RWLocker = nil
	return reflect.DeepEqual(c1, c2)
}

type Startup struct {
	Timeout int `json:"timeout"`
	Retries int `json:"retries"`
}

type Forward struct {
	Protocol        string  `json:"protocol"`
	SourceHost      string  `yaml:"source_host" json:"sourceHost"`
	SourcePort      string  `yaml:"source_port" json:"sourcePort"`
	DestinationHost string  `yaml:"destination_host" json:"destinationHost"`
	DestinationPort string  `yaml:"destination_port" json:"destinationPort"`
	Pattern         string  `json:"pattern"`
	To              string  `json:"to"`
	Host            string  `json:"host"`
	Headers         Headers `json:"headers"`
}

type Fetch struct {
	Interval int `json:"interval"`
}

type Helper struct {
	Position  HelperPosition  `json:"position"`
	Injection HelperInjection `json:"injection"`
	// Activity is what the helper shows while a new commit of the session's branch builds,
	// starts or waits to replace it: off (unset), ring or expand
	Activity HelperActivity `json:"activity"`
}

// HelperActivity is what the helper shows while the session that replaces its own builds,
// starts or waits: nothing more than before (off), a ring of light around its mark (ring), or
// the ring and a line saying what happens, unfolded by itself (expand)
type HelperActivity string

const (
	HelperActivityOff    HelperActivity = "off"
	HelperActivityRing   HelperActivity = "ring"
	HelperActivityExpand HelperActivity = "expand"
)

// Mode is the activity the helper shows: off when unset
func (a HelperActivity) Mode() HelperActivity {
	switch a {
	case HelperActivityRing, HelperActivityExpand:
		return a
	}
	return HelperActivityOff
}

// normalizeHelperActivity keeps a known value of helper.activity, and leaves another out
// with a warning (off, as v1)
func normalizeHelperActivity(value HelperActivity, location string, warn func(string, ...interface{})) HelperActivity {
	switch value {
	case "", HelperActivityOff, HelperActivityRing, HelperActivityExpand:
		return value
	}
	warn("%s.activity is %q: off, ring or expand (ignored)", location, string(value))
	return ""
}

type HelperInjection struct {
	Always bool     `yaml:"always" json:"always"`
	Only   []string `yaml:"only" json:"only"`
}

func (i *HelperInjection) CompileOnlyPatterns() ([]*regexp.Regexp, error) {
	compiled := make([]*regexp.Regexp, 0, len(i.Only))

	for _, pattern := range i.Only {
		re, err := regexp.Compile(pattern)
		if err != nil {
			return nil, err
		}
		compiled = append(compiled, re)
	}
	return compiled, nil
}

type HelperPosition string

func (p *HelperPosition) GetStyle() (x string, y string) {
	switch *p {
	case "right-bottom", "bottom-right":
		return "right", "bottom"
	case "right-top", "top-right":
		return "right", "top"
	case "left-top", "top-left":
		return "left", "top"
	case "left-bottom", "bottom-left":
		return "left", "bottom"
	default:
		return "left", "bottom"
	}
}

func (a *ApplicationConfiguration) WithLock(f func(*ApplicationConfiguration)) {
	a.Lock()
	defer a.Unlock()
	f(a)
}

func (a *ApplicationConfiguration) WithRLock(f func(*ApplicationConfiguration)) {
	a.RLock()
	defer a.RUnlock()
	f(a)
}

type RequestConfiguration struct {
	Method  string `json:"method"`
	URL     string `yaml:"url" json:"url"`
	Status  int    `json:"status"`
	Timeout int    `yaml:"timeout" json:"timeout"`
}

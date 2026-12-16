package output

import (
	"time"

	integrations_output_models "github.com/wufe/polo/pkg/integrations/models/output"
)

type Session struct {
	SessionStatus     `json:",inline"`
	UUID              string                              `json:"uuid"`
	Alias             string                              `json:"alias"`
	DisplayName       string                              `json:"displayName"`
	Target            string                              `json:"target"`
	Port              int                                 `json:"port"`
	ApplicationName   string                              `json:"applicationName"`
	CommitID          string                              `json:"commitID"` // The object to be checked out (branch/tag/commit id)
	CommitMessage     string                              `json:"commitMessage"`
	CommitAuthorName  string                              `json:"commitAuthorName"`
	CommitAuthorEmail string                              `json:"commitAuthorEmail"`
	CommitDate        time.Time                           `json:"commitDate"`
	CreatedAt         time.Time                           `json:"createdAt"`
	Checkout          string                              `json:"checkout"`
	Folder            string                              `json:"folder"`
	Variables         map[string]string                   `json:"variables"`
	Logs              []SessionLog                        `json:"-"`
	Metrics           []Metric                            `json:"metrics"`
	ReplacesSessions  []string                            `json:"replacesSessions,omitempty"`
	Configuration     SessionConfiguration                `json:"configuration"`
	ForwardLink       string                              `json:"forwardLink"`
	Permalink         string                              `json:"permalink"`
	SmartURL          string                              `json:"smartURL"`
	Integrations      *integrations_output_models.Session `json:"integrations"`
}

// WithoutRuntime is the session without where it runs (target, port, folder), the values its
// commands printed (variables) and its integrations: what who may not read the manager gets. The
// fields stay, empty
func (s Session) WithoutRuntime() Session {
	s.Target = ""
	s.Port = 0
	s.Folder = ""
	s.Variables = map[string]string{}
	s.Integrations = nil
	return s
}

type SessionConfiguration struct {
	// Application configuration
	IsDefault bool `json:"isDefault"`
	// Branch configuration
	Watch bool `json:"watch"`
}

type SessionStatus struct {
	Status     string `json:"status"`
	Age        int    `json:"age"`
	KillReason string `json:"killReason"`
	ReplacedBy string `json:"replacedBy"`
	// AwaitingConfirmation: built, it waits for a builder to switch to it (recycle.replace: confirm)
	AwaitingConfirmation bool `json:"awaitingConfirmation,omitempty"`
	// PendingReplacement is the session waiting for a confirmation to replace this one
	PendingReplacement string `json:"pendingReplacement,omitempty"`
	// Activity is what the session replacing this one does (the helper shows it): none when
	// nothing replaces it
	Activity *SessionActivity `json:"activity,omitempty"`
}

// SessionActivity is what the session replacing another does, for the helper of the other:
// building (its start commands), starting (its health check), switching (the other stops
// first: recycle.replace stop_first), waiting (for a builder to switch to it: confirm), live
// (it serves) or failed
type SessionActivity struct {
	Kind string `json:"kind"`
	// Session is its UUID (for who may watch it: its build page)
	Session       string `json:"session,omitempty"`
	CommitID      string `json:"commitID"`
	CommitMessage string `json:"commitMessage,omitempty"`
	// Seconds since it started
	Seconds int `json:"seconds"`
	// Step is the start command it runs, the Step-th of Steps; Command its program (who may
	// watch it)
	Step    int    `json:"step,omitempty"`
	Steps   int    `json:"steps,omitempty"`
	Command string `json:"command,omitempty"`
}

package output

import "time"

// ApplicationGraph is the recent history of the refs of an application (GET .../graph)
type ApplicationGraph struct {
	Application string `json:"application"`
	// Main is the main branch, empty when the application has none
	Main string `json:"main"`
	// FetchedAt is when the remote was last fetched, null before the first fetch
	FetchedAt *time.Time `json:"fetchedAt"`
	Refs      []GraphRef `json:"refs"`
	// Paths are the application's paths, absent without: its commits then tell whether they
	// change something there (touchesPaths)
	Paths []string `json:"paths,omitempty"`
	// WatchIgnore is the application's watch_ignore, absent without: its commits then tell
	// whether they change only those files (watchIgnored)
	WatchIgnore []string `json:"watchIgnore,omitempty"`
}

type GraphRef struct {
	Name string `json:"name"`
	// Kind is "branch" or "tag"
	Kind    string `json:"kind"`
	Head    string `json:"head"`
	Main    bool   `json:"main"`
	Watched bool   `json:"watched"`
	// Merged is set when the main branch contains the head (for a tag: the tag is on main);
	// MergedAt is the merge commit, when there is one
	Merged   bool   `json:"merged"`
	MergedAt string `json:"mergedAt"`
	// Fork is the commit of the main branch a branch started from, when found
	Fork string `json:"fork"`
	// More is set when older commits were left out
	More bool `json:"more"`
	// Commits of the ref, oldest first: for a branch, the ones on top of main
	Commits []GraphCommit `json:"commits"`
}

type GraphCommit struct {
	Hash        string    `json:"hash"`
	Message     string    `json:"message"`
	Author      string    `json:"author"`
	AuthorEmail string    `json:"authorEmail"`
	Date        time.Time `json:"date"`
	CommittedAt time.Time `json:"committedAt"`
	Merge       bool      `json:"merge"`
	// TouchesPaths, for an application with paths: whether the commit changes something in
	// their checkout. A watched branch is not built again for one that does not.
	TouchesPaths *bool `json:"touchesPaths,omitempty"`
	// WatchIgnored, for an application with watch_ignore: whether the commit changes only files
	// it lists (in the checkout of the paths). A watched branch is not built again for one that does.
	WatchIgnored *bool `json:"watchIgnored,omitempty"`
}

// SessionHealthcheck is how the health of a session is checked (GET .../session/:uuid/healthcheck),
// for the build page to show the attempts
type SessionHealthcheck struct {
	Enabled       bool    `json:"enabled"`
	Method        string  `json:"method"`
	URL           string  `json:"url"`
	Status        int     `json:"status"`
	MaxRetries    int     `json:"maxRetries"`
	RetryInterval float32 `json:"retryInterval"`
}

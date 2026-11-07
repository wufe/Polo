package services

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/wufe/polo/pkg/logging"
	"github.com/wufe/polo/pkg/models"
	"github.com/wufe/polo/pkg/utils"
	"github.com/wufe/polo/pkg/versioning"
)

// SubApplications keeps the folders of each template's branch (the applications with
// sub_applications), and makes their sub-applications: the configuration watcher loads them, as
// the applications of the files. It lists the folders through the inspector at start and every
// fetch.interval of the template; the last listing is kept in a file, so that a restart loads the
// sub-applications (and resumes their sessions) before the remote answers (without it, see TD-013).
type SubApplications struct {
	inspector *versioning.Inspector
	builder   *models.ApplicationBuilder
	// cache is the folder of the last listings
	cache     string
	log       logging.Logger
	mu        sync.Mutex
	templates map[string]*templateState
}

// GeneratedApplication is a sub-application: its configuration, its template and its folder
type GeneratedApplication struct {
	Configuration *models.ApplicationConfiguration
	Match         models.SubApplicationMatch
}

// TemplateStatus is what Polo knows of a template now
type TemplateStatus struct {
	Name   string `json:"name"`
	File   string `json:"file"`
	Remote string `json:"remote"`
	Branch string `json:"branch"`
	Commit string `json:"commit"`
	// ListedAt is when the folders were last listed (zero: never; then Error says why)
	ListedAt time.Time `json:"listedAt"`
	Error    string    `json:"error,omitempty"`
	// Folders are those the pattern matches, Excluded those an exclude pattern leaves out
	Folders  []string `json:"folders"`
	Excluded []string `json:"excluded"`
	// Applications are the sub-applications made of them, Problems why a folder makes none
	Applications []GeneratedApplication `json:"-"`
	Problems     []string               `json:"problems"`
}

type templateState struct {
	template *models.ApplicationTemplate
	status   TemplateStatus
	// folders are all the folders of the branch, as last listed
	folders []string
	kick    chan struct{}
	stop    chan struct{}
}

// listing is what the cache keeps of a template
type listing struct {
	Remote  string    `json:"remote"`
	Branch  string    `json:"branch"`
	Commit  string    `json:"commit"`
	Folders []string  `json:"folders"`
	At      time.Time `json:"at"`
}

// NewSubApplications keeps its listings in cache (a folder, created when needed)
func NewSubApplications(inspector *versioning.Inspector, builder *models.ApplicationBuilder, cache string, log logging.Logger) *SubApplications {
	return &SubApplications{inspector: inspector, builder: builder, cache: cache, log: log, templates: map[string]*templateState{}}
}

// SetTemplates are the templates of a file now: a new one starts listing its folders (from its
// cached listing first), a changed one makes its sub-applications again and lists them again, one
// gone stops (its sub-applications go with it), but those of keep (an edit made them invalid: they
// stay as they were). A name another file has a template of is left out
func (s *SubApplications) SetTemplates(file string, templates []*models.ApplicationTemplate, keep map[string]bool) []string {
	s.mu.Lock()
	defer s.mu.Unlock()
	problems := []string{}
	named := map[string]bool{}
	for _, template := range templates {
		template.File = file
		named[template.Name] = true
		state, ok := s.templates[template.Name]
		if ok && state.template.File != file {
			problems = append(problems, fmt.Sprintf("application %s left out: %s has a template of that name already", template.Name, filepath.Base(state.template.File)))
			continue
		}
		if !ok {
			state = &templateState{template: template, kick: make(chan struct{}, 1), stop: make(chan struct{})}
			state.status = TemplateStatus{Name: template.Name, File: file, Remote: utils.RedactSecrets(template.Configuration.Remote), Folders: []string{}, Excluded: []string{}, Problems: []string{}}
			if cached, ok := s.readCache(template); ok {
				state.folders = cached.Folders
				state.status.Branch, state.status.Commit, state.status.ListedAt = cached.Branch, cached.Commit, cached.At
			}
			s.templates[template.Name] = state
			s.generate(state)
			s.log.Infof("[TEMPLATE:%s] Makes an application of each folder matching %s", template.Name, template.Configuration.SubApplications.Pattern)
			go s.watch(state)
			continue
		}
		if !state.template.Equal(template) {
			remote := state.template.Configuration.Remote != template.Configuration.Remote
			state.template = template
			state.status.Remote = utils.RedactSecrets(template.Configuration.Remote)
			if remote {
				state.folders = nil
				state.status.Branch, state.status.Commit, state.status.ListedAt = "", "", time.Time{}
			}
			s.generate(state)
			select {
			case state.kick <- struct{}{}:
			default:
			}
		}
	}
	for name, state := range s.templates {
		if state.template.File == file && !named[name] && !keep[name] {
			close(state.stop)
			delete(s.templates, name)
			s.log.Infof("[TEMPLATE:%s] No longer in %s: its sub-applications go", name, filepath.Base(file))
		}
	}
	return problems
}

// Generated are the sub-applications the templates of a file make now, in order, with their problems
func (s *SubApplications) Generated(file string) ([]GeneratedApplication, []string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	names := []string{}
	for name, state := range s.templates {
		if state.template.File == file {
			names = append(names, name)
		}
	}
	sort.Strings(names)
	generated := []GeneratedApplication{}
	problems := []string{}
	for _, name := range names {
		state := s.templates[name]
		generated = append(generated, state.status.Applications...)
		problems = append(problems, state.status.Problems...)
	}
	return generated, problems
}

// Statuses are the templates, by name
func (s *SubApplications) Statuses() map[string]TemplateStatus {
	s.mu.Lock()
	defer s.mu.Unlock()
	statuses := map[string]TemplateStatus{}
	for name, state := range s.templates {
		statuses[name] = state.status
	}
	return statuses
}

// Status is what Polo knows of a template now
func (s *SubApplications) Status(name string) (TemplateStatus, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if state, ok := s.templates[name]; ok {
		return state.status, true
	}
	return TemplateStatus{}, false
}

// Template is a template of now (nil: none of that name)
func (s *SubApplications) Template(name string) *models.ApplicationTemplate {
	s.mu.Lock()
	defer s.mu.Unlock()
	if state, ok := s.templates[name]; ok {
		return state.template
	}
	return nil
}

// Kick lists the folders of the templates whose remote matches now (a webhook said it changed),
// and returns their names
func (s *SubApplications) Kick(matches func(remote string) bool) []string {
	s.mu.Lock()
	defer s.mu.Unlock()
	kicked := []string{}
	for name, state := range s.templates {
		if matches(state.template.Configuration.Remote) {
			kicked = append(kicked, name)
			select {
			case state.kick <- struct{}{}:
			default:
			}
		}
	}
	sort.Strings(kicked)
	return kicked
}

// watch lists the folders of a template now, then every fetch.interval, until it goes
func (s *SubApplications) watch(state *templateState) {
	for {
		s.list(state)
		s.mu.Lock()
		interval := time.Duration(state.template.FetchInterval()) * time.Second
		s.mu.Unlock()
		select {
		case <-state.stop:
			return
		case <-state.kick:
		case <-time.After(interval):
		}
	}
}

// Credentials are what Polo signs in to a template's remote with (nil: none)
func Credentials(conf models.ApplicationConfiguration) *versioning.Credentials {
	if conf.Credentials == nil {
		return nil
	}
	password := utils.SecretValue(conf.Credentials.Password)
	if password == "" {
		return nil
	}
	username := conf.Credentials.Username
	if username == "" {
		username = "git"
	}
	return &versioning.Credentials{Remote: conf.Remote, Username: username, Password: password}
}

// ChooseBranch is the branch asked for, else the first the main rule's test matches, else the
// remote's HEAD ("" when the remote has no branch)
func ChooseBranch(repository *versioning.InspectedRepository, branches []string, asked string, main string) string {
	if slices.Contains(branches, asked) {
		return asked
	}
	if main != "" {
		if test, err := regexp.Compile(main); err == nil {
			for _, branch := range branches {
				if test.MatchString(branch) {
					return branch
				}
			}
		}
	}
	if head := repository.DefaultBranch(); slices.Contains(branches, head) {
		return head
	}
	if len(branches) > 0 {
		return branches[0]
	}
	return ""
}

// list lists the folders of the template's branch; a failure keeps the folders of before
func (s *SubApplications) list(state *templateState) {
	s.mu.Lock()
	template := state.template
	s.mu.Unlock()
	conf := template.Configuration
	fail := func(err error) {
		s.mu.Lock()
		defer s.mu.Unlock()
		message := err.Error()
		if state.status.Error != message {
			s.log.Warnf("[TEMPLATE:%s] Could not list the folders of %s: %s", template.Name, utils.RedactSecrets(conf.Remote), message)
		}
		state.status.Error = message
	}
	repository, err := s.inspector.Open(conf.Remote, Credentials(conf))
	if err != nil {
		fail(err)
		return
	}
	branches, err := repository.Branches()
	if err != nil {
		fail(err)
		return
	}
	asked := conf.SubApplications.Branch
	branch := ChooseBranch(repository, branches, asked, template.MainTest())
	if asked != "" && branch != asked {
		fail(fmt.Errorf("the remote has no branch %s", asked))
		return
	}
	if branch == "" {
		fail(fmt.Errorf("the remote has no branch"))
		return
	}
	folders, err := repository.Folders(branch)
	if err != nil {
		fail(err)
		return
	}
	commit, _ := repository.Commit(branch)
	s.mu.Lock()
	defer s.mu.Unlock()
	if state.template != template {
		// Changed meanwhile: its own listing comes
		return
	}
	state.status.Error = ""
	state.status.Branch, state.status.Commit, state.status.ListedAt = branch, commit, time.Now()
	if !slices.Equal(state.folders, folders) {
		state.folders = folders
		s.generate(state)
	}
	s.writeCache(template, listing{Remote: conf.Remote, Branch: branch, Commit: commit, Folders: folders, At: state.status.ListedAt})
}

// generate makes the sub-applications of the folders of a template (with its lock held)
func (s *SubApplications) generate(state *templateState) {
	matches, excluded := state.template.Match(state.folders)
	status := &state.status
	status.Folders, status.Excluded, status.Problems, status.Applications = []string{}, excluded, []string{}, []GeneratedApplication{}
	for _, match := range matches {
		status.Folders = append(status.Folders, match.Folder)
		built, warnings, err := state.template.Build(match, s.builder)
		if err != nil {
			status.Problems = append(status.Problems, fmt.Sprintf("sub-application of %s (template %s) left out: %s", match.Folder, state.template.Name, err.Error()))
			continue
		}
		for _, warning := range warnings {
			status.Problems = append(status.Problems, fmt.Sprintf("sub-application %s (template %s): %s", built.Name, state.template.Name, warning))
		}
		status.Applications = append(status.Applications, GeneratedApplication{Configuration: built, Match: match})
	}
}

func (s *SubApplications) cacheFile(template *models.ApplicationTemplate) string {
	sum := sha256.Sum256([]byte(template.Name))
	return filepath.Join(s.cache, hex.EncodeToString(sum[:])[:16]+".json")
}

func (s *SubApplications) readCache(template *models.ApplicationTemplate) (listing, bool) {
	var cached listing
	content, err := os.ReadFile(s.cacheFile(template))
	if err != nil || json.Unmarshal(content, &cached) != nil || cached.Remote != template.Configuration.Remote {
		return listing{}, false
	}
	return cached, true
}

func (s *SubApplications) writeCache(template *models.ApplicationTemplate, l listing) {
	content, err := json.Marshal(l)
	if err != nil {
		return
	}
	if err := os.MkdirAll(s.cache, 0755); err != nil {
		return
	}
	file := s.cacheFile(template)
	if err := os.WriteFile(file+".new", content, 0644); err == nil {
		os.Rename(file+".new", file)
	}
}

// TestRequest is a template being written, as the tester sees it
type TestRequest struct {
	Template *models.ApplicationTemplate
	Branch   string
}

// TestResult is what a template would make at a branch
type TestResult struct {
	// Warnings are the template's own (a placeholder the pattern has no group of)
	Warnings []string            `json:"warnings"`
	Branches []string            `json:"branches"`
	Branch   string              `json:"branch"`
	Commit   string              `json:"commit"`
	Folders  int                 `json:"folders"`
	Excluded []string            `json:"excluded"`
	Results  []SubApplicationTry `json:"candidates"`
}

// SubApplicationTry is a folder the pattern matches, and the sub-application it would make
type SubApplicationTry struct {
	Folder   string            `json:"folder"`
	Captures map[string]string `json:"captures"`
	Name     string            `json:"name"`
	Hosts    []string          `json:"hosts"`
	Paths    []string          `json:"paths"`
	// Error is why it would be left out ("" when it would not)
	Error    string   `json:"error,omitempty"`
	Warnings []string `json:"warnings"`
}

// Test lists the folders of a branch of the template's remote, and what the template would make of
// them (without loading anything)
func (s *SubApplications) Test(template *models.ApplicationTemplate, branch string) (TestResult, error) {
	conf := template.Configuration
	result := TestResult{Warnings: append([]string{}, template.Warnings...), Branches: []string{}, Excluded: []string{}, Results: []SubApplicationTry{}}
	repository, err := s.inspector.Open(conf.Remote, Credentials(conf))
	if err != nil {
		return result, err
	}
	if result.Branches, err = repository.Branches(); err != nil {
		return result, err
	}
	asked := branch
	if asked == "" {
		asked = conf.SubApplications.Branch
	}
	result.Branch = ChooseBranch(repository, result.Branches, asked, template.MainTest())
	if result.Branch == "" {
		return result, nil
	}
	folders, err := repository.Folders(result.Branch)
	if err != nil {
		return result, err
	}
	result.Commit, _ = repository.Commit(result.Branch)
	result.Folders = len(folders)
	matches, excluded := template.Match(folders)
	result.Excluded = excluded
	for _, match := range matches {
		try := SubApplicationTry{Folder: match.Folder, Captures: match.Captures, Name: template.NameOf(match), Hosts: []string{}, Paths: []string{}, Warnings: []string{}}
		built, warnings, err := template.Build(match, s.builder)
		if err != nil {
			try.Error = err.Error()
		} else {
			try.Hosts, try.Paths, try.Warnings = built.DefaultHosts, built.Paths, append(try.Warnings, warnings...)
		}
		result.Results = append(result.Results, try)
	}
	return result, nil
}

// Names are the names of the applications made from a template now, by folder
func (s *SubApplications) Names(template string) map[string]string {
	s.mu.Lock()
	defer s.mu.Unlock()
	names := map[string]string{}
	if state, ok := s.templates[template]; ok {
		for _, generated := range state.status.Applications {
			names[generated.Match.Folder] = generated.Configuration.Name
		}
	}
	return names
}

// IsTemplate tells whether a name is a template's
func (s *SubApplications) IsTemplate(name string) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	for templateName := range s.templates {
		if strings.EqualFold(templateName, name) {
			return true
		}
	}
	return false
}

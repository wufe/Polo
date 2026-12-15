package services

import (
	"errors"
	"sort"
	"strings"
	"sync"

	"github.com/wufe/polo/pkg/logging"
	"github.com/wufe/polo/pkg/models"
	"github.com/wufe/polo/pkg/models/output"
	"github.com/wufe/polo/pkg/storage"
	"github.com/wufe/polo/pkg/versioning"
)

var ErrCommitNotFound = errors.New("Commit not found")

// GraphService reads the recent history of the applications for the manager.
// A graph is read again only when a ref moved (after a fetch).
type GraphService struct {
	applicationStorage *storage.Application
	sessionStorage     *storage.Session
	log                logging.Logger
	mu                 sync.Mutex
	cache              map[string]cachedGraph
}

type cachedGraph struct {
	key   string
	graph *versioning.Graph
}

func NewGraphService(applicationStorage *storage.Application, sessionStorage *storage.Session, log logging.Logger) *GraphService {
	return &GraphService{applicationStorage: applicationStorage, sessionStorage: sessionStorage, log: log, cache: map[string]cachedGraph{}}
}

// Graph returns the refs of an application with their recent commits
func (s *GraphService) Graph(name string) (*output.ApplicationGraph, error) {
	application := s.applicationStorage.Get(name)
	if application == nil {
		return nil, ErrApplicationNotFound
	}
	conf := application.GetConfiguration()
	var baseFolder string
	branches, tags := map[string]string{}, map[string]string{}
	application.WithRLock(func(a *models.Application) {
		baseFolder = a.BaseFolder
		for name, branch := range a.BranchesMap {
			branches[name] = branch.Hash
		}
		for name, tag := range a.TagsMap {
			tags[name] = tag.Hash
		}
	})
	main := s.mainBranch(conf, branches)

	graph, err := s.cached(name, main, baseFolder, branches, tags, conf.Paths, s.watchIgnore(application, conf, branches, tags))
	if err != nil {
		return nil, err
	}
	result := &output.ApplicationGraph{Application: conf.Name, Main: main, Refs: []output.GraphRef{}, Paths: conf.Paths, WatchIgnore: conf.WatchIgnore}
	if fetchedAt := application.GetFetchedAt(); !fetchedAt.IsZero() {
		result.FetchedAt = &fetchedAt
	}
	for _, ref := range graph.Refs {
		out := output.GraphRef{
			Name: ref.Name, Kind: "branch", Head: ref.Head, Merged: ref.Merged, MergedAt: ref.MergedAt,
			Fork: ref.Fork, More: ref.More, Commits: make([]output.GraphCommit, 0, len(ref.Commits)),
		}
		if ref.Tag {
			out.Kind = "tag"
		} else {
			out.Main = ref.Name == main
			out.Watched = conf.Branches.BranchIsBeingWatched(ref.Name, s.log)
		}
		for _, c := range ref.Commits {
			out.Commits = append(out.Commits, graphCommit(c))
		}
		result.Refs = append(result.Refs, out)
	}
	return result, nil
}

// Commit finds a commit of an application by its ID, or a prefix of it
func (s *GraphService) Commit(name string, id string) (*output.GraphCommit, error) {
	application := s.applicationStorage.Get(name)
	if application == nil {
		return nil, ErrApplicationNotFound
	}
	_, commit, found := application.LookupCommit(id)
	if !found || commit == nil {
		return nil, ErrCommitNotFound
	}
	c := graphCommit(versioning.GraphCommit{
		Hash: commit.Hash.String(), Message: commit.Message, Author: commit.Author.Name, AuthorEmail: commit.Author.Email,
		Date: commit.Author.When, CommittedAt: commit.Committer.When, Merge: commit.NumParents() > 1,
	})
	return &c, nil
}

// watchIgnore is what the watch of each ref leaves, as the fetch worker reads it: the watch_ignore
// of the polo.yaml its last session was built from, else the application's
func (s *GraphService) watchIgnore(application *models.Application, conf models.ApplicationConfiguration, refs ...map[string]string) map[string]versioning.WatchIgnore {
	ignore := map[string]versioning.WatchIgnore{}
	for _, names := range refs {
		for ref := range names {
			patterns := conf.WatchIgnore
			if last := s.sessionStorage.GetLastByCheckout(conf.Name, ref); last != nil {
				patterns = last.WatchIgnore()
			}
			if len(patterns) > 0 {
				ignore[ref] = versioning.WatchIgnore{Patterns: patterns, Keep: application.ConfigurationFor(ref).RepositoryManifests()}
			}
		}
	}
	return ignore
}

func (s *GraphService) cached(name, main, baseFolder string, branches, tags map[string]string, paths []string, ignore map[string]versioning.WatchIgnore) (*versioning.Graph, error) {
	ignoreKey := []string{}
	for ref, w := range ignore {
		ignoreKey = append(ignoreKey, ref+"="+w.Key())
	}
	sort.Strings(ignoreKey)
	key := graphKey(main, branches, tags) + "\npaths:" + strings.Join(paths, ":") + "\nignore:" + strings.Join(ignoreKey, "\x02")
	s.mu.Lock()
	defer s.mu.Unlock()
	cached, ok := s.cache[name]
	if ok && cached.key == key {
		return cached.graph, nil
	}
	graph, err := versioning.BuildGraph(baseFolder, versioning.GraphOptions{Main: main, Branches: branches, Tags: tags, Paths: paths, Ignore: ignore})
	if err != nil {
		if ok {
			// A fetch may be writing the repository: the last graph is still good
			s.log.Warnf("[APP:%s] Reading the history: %s", name, err)
			return cached.graph, nil
		}
		return nil, err
	}
	s.cache[name] = cachedGraph{key: key, graph: graph}
	return graph, nil
}

// mainBranch is the branch configured as main (main or master, if none is)
func (s *GraphService) mainBranch(conf models.ApplicationConfiguration, branches map[string]string) string {
	names := make([]string, 0, len(branches))
	for name := range branches {
		names = append(names, name)
	}
	sort.Strings(names)
	for _, name := range names {
		if conf.Branches.BranchIsMain(name, s.log) {
			return name
		}
	}
	for _, name := range []string{"main", "master"} {
		if _, ok := branches[name]; ok {
			return name
		}
	}
	return ""
}

func graphKey(main string, branches, tags map[string]string) string {
	parts := []string{main}
	for name, hash := range branches {
		parts = append(parts, "b:"+name+"="+hash)
	}
	for name, hash := range tags {
		parts = append(parts, "t:"+name+"="+hash)
	}
	sort.Strings(parts[1:])
	return strings.Join(parts, "\n")
}

func graphCommit(c versioning.GraphCommit) output.GraphCommit {
	return output.GraphCommit{
		Hash: c.Hash, Message: c.Message, Author: c.Author, AuthorEmail: c.AuthorEmail,
		Date: c.Date, CommittedAt: c.CommittedAt, Merge: c.Merge, TouchesPaths: c.TouchesPaths, WatchIgnored: c.WatchIgnored,
	}
}

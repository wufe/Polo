package versioning_fixture

import (
	"errors"
	"strings"
	"time"

	"github.com/go-git/go-git/v5/plumbing"
	"github.com/go-git/go-git/v5/plumbing/object"
	"github.com/google/uuid"
	"github.com/wufe/polo/pkg/models"
	"github.com/wufe/polo/pkg/versioning"
)

type FixtureRepositoryFetcher struct {
	result *versioning.FetchResult
	author object.Signature
	// changedFiles are the files SetChangedFiles said two commits differ by
	changedFiles map[string][]string
}

func NewRepositoryFetcher() *FixtureRepositoryFetcher {
	return &FixtureRepositoryFetcher{
		author: object.Signature{
			Name:  "AutomatedTest",
			Email: "test@test.com",
			When:  time.Now(),
		},
		result: &versioning.FetchResult{
			AppCommits:       []string{},
			ObjectsToHashMap: make(map[string]string),
			HashToObjectsMap: make(map[string]*models.RemoteObject),
			BranchesMap:      make(map[string]*models.Branch),
			TagsMap:          make(map[string]*models.Tag),
			Commits:          []string{},
			CommitMap:        make(map[string]*object.Commit),
		},
	}
}

func (f *FixtureRepositoryFetcher) Fetch(baseFolder string, opts ...versioning.GitFetchAllOpt) (*versioning.FetchResult, []*versioning.FetcherError) {
	return f.result, []*versioning.FetcherError{}
}

// ChangedFiles answers what SetChangedFiles said, and fails for other commits: the watch
// then builds them, as it does when it cannot compare two commits
func (f *FixtureRepositoryFetcher) ChangedFiles(baseFolder string, from string, to string) ([]string, error) {
	if files, ok := f.changedFiles[from+".."+to]; ok {
		return files, nil
	}
	return nil, errors.New("no changes recorded between these commits")
}

// SetChangedFiles records the files two commits differ by
func (f *FixtureRepositoryFetcher) SetChangedFiles(from *object.Commit, to *object.Commit, files ...string) {
	if f.changedFiles == nil {
		f.changedFiles = map[string][]string{}
	}
	f.changedFiles[from.Hash.String()+".."+to.Hash.String()] = files
}

func (f *FixtureRepositoryFetcher) Commit(baseFolder string, id string) (*object.Commit, error) {
	for hash, commit := range f.result.CommitMap {
		if strings.HasPrefix(hash, id) {
			return commit, nil
		}
	}
	return nil, plumbing.ErrObjectNotFound
}

func (f *FixtureRepositoryFetcher) NewCommit(message string) *object.Commit {
	commit := &object.Commit{
		// A real-looking hash: plumbing.NewHash expects hex, and a UUID with dashes
		// decoded to colliding garbage
		Hash:      plumbing.ComputeHash(plumbing.CommitObject, []byte(uuid.NewString())),
		Author:    f.author,
		Committer: f.author,
		Message:   message,
	}
	return commit
}

func (f *FixtureRepositoryFetcher) NewBranch(name string) *models.Branch {
	return &models.Branch{
		CheckoutObject: models.CheckoutObject{
			Name:        name,
			Hash:        "",
			Author:      f.author.Name,
			AuthorEmail: f.author.Email,
			Date:        time.Now(),
			Message:     "",
		},
	}
}

func (f *FixtureRepositoryFetcher) AddCommit(commit *object.Commit) {
	hash := commit.Hash.String()
	f.result.AppCommits = append(f.result.AppCommits, hash)
	f.result.ObjectsToHashMap[hash] = hash
	f.result.Commits = append(f.result.Commits, hash)
	f.result.CommitMap[hash] = commit
}

func (f *FixtureRepositoryFetcher) AddCommitToBranch(commit *object.Commit, branch *models.Branch) {
	hash := commit.Hash.String()
	branch.Hash = hash
	f.AddCommit(commit)
	f.result.ObjectsToHashMap[branch.Name] = hash
	if _, exists := f.result.HashToObjectsMap[hash]; !exists {
		f.result.HashToObjectsMap[hash] = &models.RemoteObject{
			Branches: []string{},
			Tags:     []string{},
		}
	}
	var foundBranch bool
	for _, b := range f.result.HashToObjectsMap[hash].Branches {
		if b == branch.Name {
			foundBranch = true
		}
	}
	if !foundBranch {
		f.result.HashToObjectsMap[hash].Branches = append(f.result.HashToObjectsMap[hash].Branches, branch.Name)
	}
	f.result.BranchesMap[branch.Name] = branch
}

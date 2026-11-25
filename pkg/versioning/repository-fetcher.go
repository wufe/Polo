package versioning

import (
	"fmt"
	"strings"

	"github.com/go-git/go-git/v5"
	"github.com/go-git/go-git/v5/plumbing"
	"github.com/go-git/go-git/v5/plumbing/object"
	"github.com/wufe/polo/pkg/models"
)

type FetcherError struct {
	Error    error
	Critical bool
}

type RepositoryFetcher interface {
	Fetch(baseFolder string, opts ...GitFetchAllOpt) (*FetchResult, []*FetcherError)
	// Commit finds a commit by its ID (or a prefix of it) in the repository
	Commit(baseFolder string, id string) (*object.Commit, error)
	// ChangedFiles are the files that differ between two commits (paths from the root)
	ChangedFiles(baseFolder string, from string, to string) ([]string, error)
}
type RepositoryFetcherImpl struct {
	gitClient GitClient
}

func NewRepositoryFetcher(gitClient GitClient) *RepositoryFetcherImpl {
	return &RepositoryFetcherImpl{
		gitClient: gitClient,
	}
}

type FetchResult struct {
	AppCommits       []string
	ObjectsToHashMap map[string]string
	HashToObjectsMap map[string]*models.RemoteObject
	BranchesMap      map[string]*models.Branch
	TagsMap          map[string]*models.Tag
	Commits          []string
	CommitMap        map[string]*object.Commit
}

func (fetcher *RepositoryFetcherImpl) Commit(baseFolder string, id string) (*object.Commit, error) {
	return readRepository(baseFolder, func(repo *git.Repository) (*object.Commit, error) {
		if len(id) == 40 {
			return repo.CommitObject(plumbing.NewHash(id))
		}
		// An abbreviated ID: ResolveRevision finds it, when unique
		hash, err := repo.ResolveRevision(plumbing.Revision(id))
		if err != nil {
			return nil, err
		}
		return repo.CommitObject(*hash)
	})
}

// ChangedFiles compares the trees of two commits, without looking for renames: that would
// read the contents of the files, which a partial clone does not have. Trees are all there.
func (fetcher *RepositoryFetcherImpl) ChangedFiles(baseFolder string, from string, to string) ([]string, error) {
	return readRepository(baseFolder, func(repo *git.Repository) ([]string, error) {
		return changedFiles(repo, from, to)
	})
}

func changedFiles(repo *git.Repository, from string, to string) ([]string, error) {
	tree := func(hash string) (*object.Tree, error) {
		c, err := repo.CommitObject(plumbing.NewHash(hash))
		if err != nil {
			return nil, err
		}
		return c.Tree()
	}
	fromTree, err := tree(from)
	if err != nil {
		return nil, err
	}
	toTree, err := tree(to)
	if err != nil {
		return nil, err
	}
	return diffTrees(fromTree, toTree)
}

func diffTrees(fromTree, toTree *object.Tree) ([]string, error) {
	changes, err := object.DiffTree(fromTree, toTree)
	if err != nil {
		return nil, err
	}
	files := []string{}
	for _, change := range changes {
		if change.From.Name != "" {
			files = append(files, change.From.Name)
		}
		if change.To.Name != "" && change.To.Name != change.From.Name {
			files = append(files, change.To.Name)
		}
	}
	return files, nil
}

func (fetcher *RepositoryFetcherImpl) Fetch(baseFolder string, opts ...GitFetchAllOpt) (*FetchResult, []*FetcherError) {
	errors := []*FetcherError{}

	// The folder is a clone: git fetches into it
	if _, err := openRepository(baseFolder); err != nil {
		errors = append(errors, &FetcherError{err, false})
		return nil, errors
	}

	// Fetch
	err := fetcher.gitClient.FetchAll(baseFolder, opts...)
	if err != nil && err != git.NoErrAlreadyUpToDate {
		errors = append(errors, &FetcherError{
			Error:    fmt.Errorf("%s\n\nEnsure your git cli can do a `fetch` inside %s", err.Error(), baseFolder),
			Critical: true,
		})
	}

	// The refs, once the fetch is over, on the repository opened then: one opened before lists
	// the packs as they were, and the gc the fetch may start in the background replaces them
	// while the refs are read (readRepository reads again)
	read, err := readRepository(baseFolder, fetcher.readRefs)
	if err != nil {
		errors = append(errors, &FetcherError{err, false})
		return nil, errors
	}
	return read.result, append(errors, read.problems...)
}

// refsRead is what readRefs makes of a repository: the result, and the problems that left a
// ref out
type refsRead struct {
	result   *FetchResult
	problems []*FetcherError
}

// readRefs reads the branches and tags of repo, and the commits they point to. The packs that
// changed under a read (packChanged) fail it whole, to be made again: a ref is never left out
// for that
func (fetcher *RepositoryFetcherImpl) readRefs(repo *git.Repository) (refsRead, error) {
	objectsToHashMap := make(map[string]string)
	hashToObjectsMap := make(map[string]*models.RemoteObject)
	appBranches := make(map[string]*models.Branch)
	appTags := make(map[string]*models.Tag)
	appCommits := []string{}
	appCommitMap := make(map[string]*object.Commit)
	problems := []*FetcherError{}

	checkObjectExists := func(hashToObjectsMap map[string]*models.RemoteObject) func(hash string) {
		return func(hash string) {
			if _, exists := hashToObjectsMap[hash]; !exists {
				hashToObjectsMap[hash] = &models.RemoteObject{
					Branches: []string{},
					Tags:     []string{},
				}
			}
		}
	}(hashToObjectsMap)

	registerHash := fetcher.registerObjectHash(objectsToHashMap)

	// Branches
	branches, err := repo.Branches()
	if err != nil {
		return refsRead{}, err
	}
	defer branches.Close()

	refPrefix := "refs/heads/"
	err = branches.ForEach(func(ref *plumbing.Reference) error {
		refName := ref.Name().String()
		refHash := ref.Hash().String()

		if !strings.HasPrefix(refName, refPrefix) {
			return nil
		}
		branchName := refName[len(refPrefix):]

		registerHash(branchName, refHash)
		registerHash(fmt.Sprintf("origin/%s", branchName), refHash)
		registerHash(ref.Name().String(), refHash)

		checkObjectExists(refHash)

		hashToObjectsMap[refHash].Branches = appendWithoutDup(hashToObjectsMap[refHash].Branches, branchName)

		commit, err := repo.CommitObject(ref.Hash())
		if err != nil {
			if packChanged(err) {
				return err
			}
			// This branch is left out, the others are read (they all were, before them)
			problems = append(problems, &FetcherError{fmt.Errorf("branch %s: %w", branchName, err), false})
			return nil
		}
		// The commit of the branch, by its ID too
		registerHash(refHash, refHash)
		appCommitMap[refHash] = commit

		appBranches[branchName] = &models.Branch{
			CheckoutObject: models.CheckoutObject{
				Name:        branchName,
				Hash:        refHash,
				Author:      commit.Author.Name,
				AuthorEmail: commit.Author.Email,
				Date:        commit.Author.When,
				Message:     commit.Message,
			},
		}

		return nil
	})
	if err != nil {
		return refsRead{}, err
	}

	// Tags, from their refs: a lightweight one points to its commit, an annotated one to a tag
	// object that names it. Never repo.TagObjects(): go-git keeps no list of the tag objects, so
	// it reads every object of the repository to find them, on every fetch (tens of thousands
	// of file reads a minute on Polo's own clones), and finds those of the deleted tags too.
	tags, err := repo.Tags()
	if err != nil {
		return refsRead{}, err
	}
	defer tags.Close()

	tagPrefix := "refs/tags/"
	err = tags.ForEach(func(ref *plumbing.Reference) error {
		refName := ref.Name().String()
		refHash := ref.Hash().String()

		if !strings.HasPrefix(refName, tagPrefix) {
			return nil
		}

		tagName := refName[len(tagPrefix):]
		registerHash(tagName, refHash)

		commit, annotated, err := tagCommit(repo, ref.Hash())
		if err != nil {
			if packChanged(err) {
				return err
			}
			// Not the tag of a commit (of a tree, of another tag): left out, the others are read
			return nil
		}

		appTags[tagName] = &models.Tag{
			CheckoutObject: models.CheckoutObject{
				Name:        tagName,
				Hash:        refHash,
				Author:      commit.Author.Name,
				AuthorEmail: commit.Author.Email,
				Date:        commit.Author.When,
				Message:     commit.Message,
			},
		}
		registerHash(refName, refHash)
		checkObjectExists(refHash)

		hashToObjectsMap[refHash].Tags = appendWithoutDup(hashToObjectsMap[refHash].Tags, tagName)

		if annotated {
			// The tag object stands for its commit, by its ID too
			registerHash(refHash, refHash)
			appCommitMap[refHash] = commit
		}

		return nil
	})
	if err != nil {
		return refsRead{}, err
	}

	// Only the commits the refs point to: walking the whole history on every fetch (P1)
	// kept every commit in memory, and took seconds on big repositories. Other commits
	// are looked up when asked for (Commit).
	for hash := range hashToObjectsMap {
		appCommits = append(appCommits, hash)
	}

	return refsRead{
		result: &FetchResult{
			AppCommits:       appCommits,
			ObjectsToHashMap: objectsToHashMap,
			HashToObjectsMap: hashToObjectsMap,
			BranchesMap:      appBranches,
			TagsMap:          appTags,
			Commits:          appCommits,
			CommitMap:        appCommitMap,
		},
		problems: problems,
	}, nil
}

// tagCommit is the commit a tag's ref leads to: the one it points to (a lightweight tag), or
// the one its tag object names (an annotated tag)
func tagCommit(repo *git.Repository, hash plumbing.Hash) (commit *object.Commit, annotated bool, err error) {
	if commit, err = repo.CommitObject(hash); err == nil {
		return commit, false, nil
	}
	tag, err := repo.TagObject(hash)
	if err != nil {
		return nil, false, err
	}
	commit, err = tag.Commit()
	return commit, true, err
}

func (fetcher *RepositoryFetcherImpl) registerObjectHash(objectsToHashMap map[string]string) func(refName string, hash string) {
	return func(refName, hash string) {
		objectsToHashMap[refName] = hash
	}
}

func appendWithoutDup(slice []string, elem ...string) []string {
	for _, currentElem := range elem {
		foundIndex := -1
		for i, sliceElem := range slice {
			if sliceElem == currentElem {
				foundIndex = i
			}
		}
		if foundIndex == -1 {
			slice = append(slice, currentElem)
		}
	}
	return slice
}

package versioning

import (
	"errors"
	"sort"
	"time"

	"github.com/go-git/go-git/v5"
	"github.com/go-git/go-git/v5/plumbing"
	"github.com/go-git/go-git/v5/plumbing/object"
)

// GraphCommit is a commit of the graph: the author signs it, the committer date places it in time
type GraphCommit struct {
	Hash        string
	Message     string
	Author      string
	AuthorEmail string
	Date        time.Time
	CommittedAt time.Time
	// Merge is set on commits with more than one parent
	Merge bool
}

// GraphRef is a branch or a tag with its recent commits, oldest first
type GraphRef struct {
	Name    string
	Tag     bool
	Head    string
	Commits []GraphCommit
	// More is set when older commits of the ref were left out
	More bool
	// Fork is the commit of the main branch the branch started from, when found
	Fork string
	// Merged is set when the main branch contains the head of the branch;
	// MergedAt is the merge commit, when the branch was not fast-forwarded
	Merged   bool
	MergedAt string
}

type Graph struct {
	Main string
	Refs []GraphRef
}

// GraphOptions are the refs of the graph (name to the hash they point to, as fetched)
// and how far back it goes
type GraphOptions struct {
	Main     string
	Branches map[string]string
	Tags     map[string]string
	// PerRef is the number of commits kept for each ref (main included)
	PerRef int
	// MainDepth is how many commits of the main branch the fork points are looked for in
	MainDepth int
}

// BuildGraph reads the history of the refs from the repository in baseFolder.
// Each branch is followed by its first parents down to the main branch (its fork point):
// only the commits of the branch are walked, never the whole history.
func BuildGraph(baseFolder string, opts GraphOptions) (*Graph, error) {
	if opts.PerRef <= 0 {
		opts.PerRef = 30
	}
	if opts.MainDepth <= 0 {
		opts.MainDepth = 400
	}
	repo, err := git.PlainOpen(baseFolder)
	if err != nil {
		return nil, err
	}
	commits := map[string]*object.Commit{}
	commit := func(hash string) (*object.Commit, error) {
		if c, ok := commits[hash]; ok {
			return c, nil
		}
		c, err := repo.CommitObject(plumbing.NewHash(hash))
		if err != nil {
			// An annotated tag points to its tag object
			if tag, tagErr := repo.TagObject(plumbing.NewHash(hash)); tagErr == nil {
				c, err = tag.Commit()
			}
		}
		if err != nil {
			return nil, err
		}
		commits[hash] = c
		return c, nil
	}

	graph := &Graph{Main: opts.Main}

	// The first-parent chain of the main branch, newest first
	chain := []*object.Commit{}
	onMain := map[string]bool{}
	// The merge of main that brought each commit of a merged branch in (the oldest one)
	mergedBy := map[string]string{}
	if mainHash, ok := opts.Branches[opts.Main]; ok && opts.Main != "" {
		c, err := commit(mainHash)
		if err != nil {
			return nil, err
		}
		for c != nil && len(chain) < opts.MainDepth {
			chain = append(chain, c)
			onMain[c.Hash.String()] = true
			if c.NumParents() == 0 {
				break
			}
			if c, err = firstParent(c, commit); err != nil {
				break
			}
		}
		for _, m := range chain {
			if m.NumParents() < 2 {
				continue
			}
			merged, err := commit(m.ParentHashes[1].String())
			for steps := 0; err == nil && steps < opts.PerRef && !onMain[merged.Hash.String()]; steps++ {
				// Newest merges first: an older merge of the same commit overwrites
				mergedBy[merged.Hash.String()] = m.Hash.String()
				if merged.NumParents() == 0 {
					break
				}
				merged, err = firstParent(merged, commit)
			}
		}
		main := GraphRef{Name: opts.Main, Head: mainHash}
		for i := 0; i < len(chain) && i < opts.PerRef; i++ {
			main.Commits = append(main.Commits, graphCommit(chain[i]))
		}
		main.More = len(chain) > opts.PerRef
		reverse(main.Commits)
		graph.Refs = append(graph.Refs, main)
	}

	for _, name := range sortedKeys(opts.Branches) {
		if name == opts.Main {
			continue
		}
		head, err := commit(opts.Branches[name])
		if err != nil {
			continue
		}
		ref := GraphRef{Name: name, Head: head.Hash.String()}
		if onMain[ref.Head] {
			// Fast-forwarded into main, or behind it: the head is a commit of main
			ref.Merged = true
			ref.Commits = []GraphCommit{graphCommit(head)}
		} else {
			if by, ok := mergedBy[ref.Head]; ok {
				ref.Merged, ref.MergedAt = true, by
			}
			c := head
			for {
				if onMain[c.Hash.String()] {
					ref.Fork = c.Hash.String()
					break
				}
				if len(ref.Commits) == opts.PerRef {
					ref.More = true
					break
				}
				ref.Commits = append(ref.Commits, graphCommit(c))
				if c.NumParents() == 0 {
					break
				}
				if c, err = firstParent(c, commit); err != nil {
					break
				}
			}
			reverse(ref.Commits)
		}
		graph.Refs = append(graph.Refs, ref)
	}

	for _, name := range sortedKeys(opts.Tags) {
		c, err := commit(opts.Tags[name])
		if err != nil {
			continue
		}
		hash := c.Hash.String()
		graph.Refs = append(graph.Refs, GraphRef{Name: name, Tag: true, Head: hash, Commits: []GraphCommit{graphCommit(c)}, Merged: onMain[hash]})
	}
	return graph, nil
}

var errNoParent = errors.New("no parent")

func firstParent(c *object.Commit, commit func(string) (*object.Commit, error)) (*object.Commit, error) {
	if c.NumParents() == 0 {
		return nil, errNoParent
	}
	return commit(c.ParentHashes[0].String())
}

func graphCommit(c *object.Commit) GraphCommit {
	return GraphCommit{
		Hash:        c.Hash.String(),
		Message:     c.Message,
		Author:      c.Author.Name,
		AuthorEmail: c.Author.Email,
		Date:        c.Author.When,
		CommittedAt: c.Committer.When,
		Merge:       c.NumParents() > 1,
	}
}

func reverse(commits []GraphCommit) {
	for i, j := 0, len(commits)-1; i < j; i, j = i+1, j-1 {
		commits[i], commits[j] = commits[j], commits[i]
	}
}

func sortedKeys(m map[string]string) []string {
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	return keys
}

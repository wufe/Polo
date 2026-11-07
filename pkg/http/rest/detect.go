package rest

import (
	"encoding/json"
	"errors"
	"net/http"
	"path"
	"regexp"
	"slices"
	"strings"

	"github.com/julienschmidt/httprouter"
	"github.com/wufe/polo/pkg/detect"
	"github.com/wufe/polo/pkg/models"
	"github.com/wufe/polo/pkg/storage"
	"github.com/wufe/polo/pkg/utils"
	"github.com/wufe/polo/pkg/versioning"
)

// Detect, for the administration's application editor: what a branch of a remote holds in the
// application's folder, the polo.yaml that would come before the application's options, and the
// presets its files suggest. Polo keeps a clone of the remote for it (versioning.Inspector):
// nothing of an application is touched, nothing is run.

// DetectRequestObject is what Detect looks at. An application named keeps its saved
// credentials when the request does not type the password again (the editor has it masked)
type DetectRequestObject struct {
	Application string `json:"application"`
	Remote      string `json:"remote"`
	Credentials *struct {
		Username string `json:"username"`
		Password string `json:"password"`
	} `json:"credentials"`
	Paths []string `json:"paths"`
	// Branch is the branch to look at; empty: the first branch Main matches, else the remote's HEAD
	Branch string `json:"branch"`
	// Main is the test of the application's main branch rule
	Main string `json:"main"`
}

// RepositoryFileObject is the polo.yaml of the folder
type RepositoryFileObject struct {
	Path     string   `json:"path"`
	Content  string   `json:"content"`
	Warnings []string `json:"warnings"`
	// Error is why a session would fail on it ("" when it takes it)
	Error string `json:"error,omitempty"`
	// Ignored: it is a configuration of Polo itself, which the sessions leave out
	Ignored bool `json:"ignored"`
	// LeftOut are the other names the folder has (polo.yml next to polo.yaml)
	LeftOut []string `json:"leftOut"`
}

// DetectResponseObject is what Detect found
type DetectResponseObject struct {
	Remote   string   `json:"remote"`
	Branches []string `json:"branches"`
	Branch   string   `json:"branch"`
	Commit   string   `json:"commit"`
	// Folder is the application's folder (the first of its paths; "" the root), and Found whether the branch has it
	Folder  string                      `json:"folder"`
	Found   bool                        `json:"found"`
	Entries []versioning.InspectedEntry `json:"entries"`
	// RepositoryFile is the folder's polo.yaml (null: none)
	RepositoryFile *RepositoryFileObject `json:"repositoryFile"`
	Presets        []detect.Preset       `json:"presets"`
}

// branchTree is a branch of an inspected remote, as the presets read it
type branchTree struct {
	repository *versioning.InspectedRepository
	branch     string
}

func (t branchTree) Entries(folder string) ([]detect.Entry, error) {
	entries, err := t.repository.Entries(t.branch, folder)
	if err != nil {
		return nil, err
	}
	result := make([]detect.Entry, len(entries))
	for i, entry := range entries {
		result[i] = detect.Entry{Name: entry.Name, Folder: entry.Folder}
	}
	return result, nil
}

func (t branchTree) Read(file string) ([]byte, error) {
	return t.repository.Read(t.branch, file)
}

// inspectedRemote is the remote and the credentials of a request: an application's saved ones
// where the request has them masked or left out
func (api *configurationAPI) inspectedRemote(name string, remote string, username string, password string) (string, *versioning.Credentials) {
	if application := api.loaded()[name]; application != nil && name != "" {
		conf := application.GetConfiguration()
		if strings.Contains(remote, storage.SecretMask) && utils.RedactSecrets(conf.Remote) == remote {
			remote = conf.Remote
		}
		if (password == "" || password == storage.SecretMask) && conf.Credentials != nil && conf.Remote == remote {
			username, password = conf.Credentials.Username, conf.Credentials.Password
		}
	}
	password = utils.SecretValue(password)
	if password == "" || password == storage.SecretMask {
		return remote, nil
	}
	if username == "" {
		username = "git"
	}
	return remote, &versioning.Credentials{Remote: remote, Username: username, Password: password}
}

// chooseBranch is the branch asked for, else the first the main rule matches, else the remote's HEAD
func chooseBranch(repository *versioning.InspectedRepository, branches []string, asked string, main string) string {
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

func (api *configurationAPI) detect(w http.ResponseWriter, r *http.Request, p httprouter.Params) {
	var request DetectRequestObject
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<20)).Decode(&request); err != nil || strings.TrimSpace(request.Remote) == "" {
		api.fail(w, invalidConfiguration(`send {"remote": …, "paths": […], "branch": …}`))
		return
	}
	if api.inspector == nil {
		api.fail(w, errors.New("Detect is not available"))
		return
	}
	username, password := "", ""
	if request.Credentials != nil {
		username, password = request.Credentials.Username, request.Credentials.Password
	}
	remote, credentials := api.inspectedRemote(request.Application, strings.TrimSpace(request.Remote), username, password)
	repository, err := api.inspector.Open(remote, credentials)
	if err != nil {
		api.fail(w, invalidConfiguration("Polo could not read the remote: "+err.Error()))
		return
	}
	branches, err := repository.Branches()
	if err != nil {
		api.fail(w, invalidConfiguration(err.Error()))
		return
	}
	paths, _ := models.NormalizePaths(request.Paths)
	result := DetectResponseObject{
		Remote: utils.RedactSecrets(remote), Branches: branches, Folder: models.RepositoryFolder(paths),
		Entries: []versioning.InspectedEntry{}, Presets: []detect.Preset{},
	}
	result.Branch = chooseBranch(repository, branches, request.Branch, request.Main)
	if result.Branch == "" {
		api.h.r.Write(w)(api.h.r.Ok(result))
		return
	}
	if result.Commit, err = repository.Commit(result.Branch); err != nil {
		api.fail(w, invalidConfiguration(err.Error()))
		return
	}
	if result.Entries, err = repository.Entries(result.Branch, result.Folder); err != nil {
		api.fail(w, invalidConfiguration(err.Error()))
		return
	}
	result.Found = result.Folder == "" || len(result.Entries) > 0
	for _, name := range models.RepositoryFileNames {
		inRepository := path.Join(result.Folder, name)
		content, err := repository.Read(result.Branch, inRepository)
		if err != nil || content == nil {
			continue
		}
		if result.RepositoryFile != nil {
			result.RepositoryFile.LeftOut = append(result.RepositoryFile.LeftOut, inRepository)
			continue
		}
		file := &RepositoryFileObject{Path: inRepository, Content: string(content), Warnings: []string{}, LeftOut: []string{}}
		_, warnings, err := models.ParseRepositoryConfiguration(content, result.Folder)
		file.Warnings = append(file.Warnings, warnings...)
		switch {
		case errors.Is(err, models.ErrServerConfiguration):
			file.Ignored = true
		case err != nil:
			file.Error = err.Error()
		}
		result.RepositoryFile = file
	}
	if result.Found {
		name := request.Application
		if presets, err := detect.Presets(branchTree{repository: repository, branch: result.Branch}, result.Folder, name); err == nil {
			result.Presets = presets
		}
	}
	api.h.r.Write(w)(api.h.r.Ok(result))
}

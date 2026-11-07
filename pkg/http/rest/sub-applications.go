package rest

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"time"

	"github.com/julienschmidt/httprouter"
	"github.com/wufe/polo/pkg/models"
	"github.com/wufe/polo/pkg/services"
	"github.com/wufe/polo/pkg/storage"
	yamlv2 "gopkg.in/yaml.v2"
)

// The templates of the configuration API: an application with sub_applications is listed with
// what Polo made of it (the folders it found, the sub-applications it loaded, those it left out),
// and its tester lists what a template being written would make of a branch.

// TemplateObject is what Polo knows of a template
type TemplateObject struct {
	Branch   string     `json:"branch"`
	Commit   string     `json:"commit"`
	ListedAt *time.Time `json:"listedAt"`
	// Error is why the last listing failed ("" when it did not)
	Error    string   `json:"error,omitempty"`
	Excluded []string `json:"excluded"`
}

// SubApplicationObject is a sub-application a template makes
type SubApplicationObject struct {
	Name   string `json:"name"`
	Folder string `json:"folder"`
	// Loaded: Polo has it, from this template
	Loaded bool `json:"loaded"`
	// Error is why Polo leaves it out ("" when it does not)
	Error string `json:"error,omitempty"`
}

// template is the template of that name the file has (nil when none)
func (f configurationFile) template(name string) *models.ApplicationTemplate {
	for _, template := range f.root.Templates {
		if template.Name == name {
			template.File = f.path
			return template
		}
	}
	return nil
}

// templateSummary fills what a template's summary says: whether Polo has it as written, what it
// found and what it made
func (api *configurationAPI) templateSummary(object *ConfiguredApplicationObject, template *models.ApplicationTemplate, loaded map[string]*models.Application) {
	object.Template = &TemplateObject{Excluded: []string{}}
	object.SubApplications = []SubApplicationObject{}
	object.DefaultHosts = append(object.DefaultHosts, template.Configuration.DefaultHosts...)
	if api.subApplications == nil {
		return
	}
	current := api.subApplications.Template(template.Name)
	status, ok := api.subApplications.Status(template.Name)
	if current == nil || !ok {
		return
	}
	object.Loaded = true
	object.Applied = current.Equal(template)
	object.Template.Branch, object.Template.Commit, object.Template.Error = status.Branch, status.Commit, status.Error
	object.Template.Excluded = append(object.Template.Excluded, status.Excluded...)
	if !status.ListedAt.IsZero() {
		listedAt := status.ListedAt
		object.Template.ListedAt = &listedAt
	}
	object.Warnings = append(object.Warnings, status.Problems...)
	for _, generated := range status.Applications {
		item := SubApplicationObject{Name: generated.Configuration.Name, Folder: generated.Match.Folder}
		for loadedName, application := range loaded {
			if !strings.EqualFold(loadedName, item.Name) {
				continue
			}
			if conf := application.GetConfiguration(); conf.Template == template.Name && loadedName == item.Name {
				item.Loaded = true
			} else {
				item.Error = fmt.Sprintf("the application %s has that name already: left out", loadedName)
			}
		}
		object.SubApplications = append(object.SubApplications, item)
	}
}

// waitForTemplate waits for Polo to take a template as its file writes it (6 seconds at most)
func (api *configurationAPI) waitForTemplate(name string, path string) {
	if api.subApplications == nil {
		return
	}
	deadline := time.Now().Add(3 * configurationInterval * time.Second)
	for time.Now().Before(deadline) {
		if template := api.read(path).template(name); template != nil && template.Equal(api.subApplications.Template(name)) {
			return
		}
		time.Sleep(100 * time.Millisecond)
	}
}

// TestSubApplicationsRequestObject is a template being written, as its file would write it, and
// the branch to look at (empty: the one the template says, else its main rule's, else the HEAD)
type TestSubApplicationsRequestObject struct {
	// Application is the saved template, which lends its secrets the editor has masked
	Application string          `json:"application"`
	Template    json.RawMessage `json:"template"`
	Branch      string          `json:"branch"`
}

// SubApplicationCandidateObject is a folder the pattern matches, and what Polo would make of it
type SubApplicationCandidateObject struct {
	services.SubApplicationTry
	// State is new (Polo would load it), loaded (it runs, from this template) or taken (its
	// name is another application's: left out)
	State string `json:"state"`
}

// SubApplicationsTestObject is what a template would make of a branch
type SubApplicationsTestObject struct {
	Warnings   []string                        `json:"warnings"`
	Branches   []string                        `json:"branches"`
	Branch     string                          `json:"branch"`
	Commit     string                          `json:"commit"`
	Folders    int                             `json:"folders"`
	Excluded   []string                        `json:"excluded"`
	Candidates []SubApplicationCandidateObject `json:"candidates"`
}

// draftTemplate is a template as the editor sends it, with the saved one's secrets where the
// editor has them masked
func (api *configurationAPI) draftTemplate(raw json.RawMessage, saved string) (*models.ApplicationTemplate, error) {
	node, err := storage.JSONNode(raw)
	if err != nil {
		return nil, invalidConfiguration("template is not an object")
	}
	content, err := storage.EncodeNode(node)
	if err != nil {
		return nil, err
	}
	var conf models.ApplicationConfiguration
	if err := yamlv2.Unmarshal(content, &conf); err != nil {
		var typeErr *yamlv2.TypeError
		if !errors.As(err, &typeErr) {
			return nil, invalidConfiguration(err.Error())
		}
	}
	var item yamlv2.MapSlice
	yamlv2.Unmarshal(content, &item)
	if conf.SubApplications == nil {
		return nil, invalidConfiguration("sub_applications is not set: it is not a template")
	}
	if template := api.subApplications.Template(saved); template != nil && saved != "" {
		if strings.Contains(conf.Remote, storage.SecretMask) {
			conf.Remote = template.Configuration.Remote
		}
		if conf.Credentials != nil && conf.Credentials.Password == storage.SecretMask && template.Configuration.Credentials != nil {
			conf.Credentials.Password = template.Configuration.Credentials.Password
		}
	}
	template, err := models.NewApplicationTemplate(&conf, item, api.builder)
	if err != nil {
		return nil, invalidConfiguration(err.Error())
	}
	return template, nil
}

func (api *configurationAPI) testSubApplications(w http.ResponseWriter, r *http.Request, p httprouter.Params) {
	var request TestSubApplicationsRequestObject
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<20)).Decode(&request); err != nil || len(request.Template) == 0 {
		api.fail(w, invalidConfiguration(`send {"template": {"name": …, "remote": …, "sub_applications": {…}}, "branch": …}`))
		return
	}
	if api.subApplications == nil {
		api.fail(w, errors.New("sub-applications are not available"))
		return
	}
	template, err := api.draftTemplate(request.Template, request.Application)
	if err != nil {
		api.fail(w, err)
		return
	}
	tried, err := api.subApplications.Test(template, request.Branch)
	if err != nil {
		api.fail(w, invalidConfiguration("Polo could not read the remote: "+err.Error()))
		return
	}
	result := SubApplicationsTestObject{Warnings: tried.Warnings, Branches: tried.Branches, Branch: tried.Branch, Commit: tried.Commit, Folders: tried.Folders, Excluded: tried.Excluded, Candidates: []SubApplicationCandidateObject{}}
	loaded := api.loaded()
	seen := map[string]string{}
	for _, try := range tried.Results {
		candidate := SubApplicationCandidateObject{SubApplicationTry: try, State: "new"}
		key := strings.ToLower(try.Name)
		switch folder, twice := seen[key]; {
		case try.Error != "":
			candidate.State = "error"
		case twice:
			candidate.State, candidate.Error = "taken", fmt.Sprintf("the folder %s makes an application of that name already", folder)
		default:
			seen[key] = try.Folder
			for loadedName, application := range loaded {
				if !strings.EqualFold(loadedName, try.Name) {
					continue
				}
				if conf := application.GetConfiguration(); conf.Template == request.Application && request.Application != "" && loadedName == try.Name {
					candidate.State = "loaded"
				} else {
					candidate.State, candidate.Error = "taken", fmt.Sprintf("the application %s has that name already", loadedName)
				}
			}
			if candidate.State == "new" && api.taken(try.Name, "", "") {
				candidate.State, candidate.Error = "taken", "an application of the files has that name already"
			}
		}
		result.Candidates = append(result.Candidates, candidate)
	}
	api.h.r.Write(w)(api.h.r.Ok(result))
}

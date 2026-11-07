package rest

import (
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"net/http"
	"os"
	"path/filepath"
	"reflect"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/julienschmidt/httprouter"
	response_builder "github.com/wufe/polo/internal/rest/response-builder"
	"github.com/wufe/polo/pkg/auth"
	"github.com/wufe/polo/pkg/models"
	"github.com/wufe/polo/pkg/services"
	"github.com/wufe/polo/pkg/storage"
	"github.com/wufe/polo/pkg/utils"
	"github.com/wufe/polo/pkg/versioning"
	yamlv2 "gopkg.in/yaml.v2"
	"gopkg.in/yaml.v3"
)

// The configuration of Polo as its files say it, for the administration (admins only): the files
// and their applications, each as written (secrets masked), what Polo makes of it, and the
// defaults. A change is a JSON Patch (storage.ApplyPatch) of an application or of global,
// checked as Polo would read it, then written in its file: Polo reads the applications again
// every 2 seconds (the answer waits for it), global at its start only (but auth.roles and
// max_concurrent_sessions, taken at once).

// configurationInterval is how often Polo reads the files again, in seconds (watchConfiguration)
const configurationInterval = 2

type configurationAPI struct {
	h       *Handler
	files   []string
	folder  string
	running models.GlobalConfiguration
	builder *models.ApplicationBuilder
	auth    *auth.Authenticator
	// inspector reads remotes for Detect (nil: none)
	inspector *versioning.Inspector
	// subApplications are the templates and what they make (nil: none)
	subApplications *services.SubApplications
}

// RegisterConfiguration serves the configuration of the files Polo read at start; folder is
// Polo's (the default sessions folder is there)
func (h *Handler) RegisterConfiguration(configuration *models.RootConfiguration, folder string, builder *models.ApplicationBuilder, authenticator *auth.Authenticator, inspector *versioning.Inspector, subApplications *services.SubApplications) {
	api := &configurationAPI{h: h, files: configuration.Files, folder: folder, running: configuration.Global, builder: builder, auth: authenticator, inspector: inspector, subApplications: subApplications}
	h.subApplications = subApplications
	h.Router.GET("/_polo_/api/configuration", h.admins(api.getOverview))
	h.Router.GET("/_polo_/api/configuration/global", h.admins(api.getGlobal))
	h.Router.PATCH("/_polo_/api/configuration/global", h.admins(api.patchGlobal))
	h.Router.POST("/_polo_/api/configuration/applications", h.admins(api.addApplication))
	h.Router.GET("/_polo_/api/configuration/applications/:name", h.admins(api.getApplication))
	h.Router.PATCH("/_polo_/api/configuration/applications/:name", h.admins(api.patchApplication))
	h.Router.POST("/_polo_/api/configuration/detect", h.admins(api.detect))
	h.Router.POST("/_polo_/api/configuration/sub-applications/test", h.admins(api.testSubApplications))
}

// ConfiguredApplicationObject is an application of a configuration file
type ConfiguredApplicationObject struct {
	// Name is "" for an item without one (Polo leaves it out)
	Name string `json:"name"`
	// Index is its place in the file's applications
	Index        int      `json:"index"`
	Remote       string   `json:"remote"`
	IsDefault    bool     `json:"isDefault"`
	DefaultHosts []string `json:"defaultHosts"`
	// Loaded: Polo has it. Applied: what Polo uses is what the file says (it reads the file
	// again within 2 seconds)
	Loaded  bool `json:"loaded"`
	Applied bool `json:"applied"`
	// Error is why Polo leaves it out, or keeps its configuration of before
	Error    string   `json:"error,omitempty"`
	Warnings []string `json:"warnings"`
	// Template is set for a template (an application with sub_applications): what Polo found,
	// and SubApplications what it made of it
	Template        *TemplateObject        `json:"template,omitempty"`
	SubApplications []SubApplicationObject `json:"subApplications,omitempty"`
}

// ConfigurationFileObject is a configuration file Polo reads
type ConfigurationFileObject struct {
	Path    string `json:"path"`
	Name    string `json:"name"`
	Version string `json:"version"`
	// Global: it has a global section (the last file that has one is the one Polo reads)
	Global       bool                          `json:"global"`
	Error        string                        `json:"error,omitempty"`
	Applications []ConfiguredApplicationObject `json:"applications"`
}

// ConfigurationResponseObject is the files Polo reads, and their applications
type ConfigurationResponseObject struct {
	Files []ConfigurationFileObject `json:"files"`
	// GlobalFile is the file of the global section ("" when none has one)
	GlobalFile string `json:"globalFile"`
	// Removed are the applications Polo keeps until it restarts, though no file has them any more
	Removed []string `json:"removed"`
	// Interval is how often Polo reads the files again, in seconds
	Interval int `json:"interval"`
}

// ApplicationConfigurationObject is an application as its file writes it (Set), what Polo makes
// of it (Effective: null when it is left out) and what it uses for a key left out (Defaults);
// keys as in the file, secrets masked
type ApplicationConfigurationObject struct {
	ConfiguredApplicationObject
	Path      string `json:"path"`
	File      string `json:"file"`
	Version   string `json:"version"`
	Set       any    `json:"set"`
	Effective any    `json:"effective"`
	Defaults  any    `json:"defaults"`
	// YAML is the application as its file has it
	YAML string `json:"yaml"`
}

// GlobalConfigurationObject is the global section, as ApplicationConfigurationObject
type GlobalConfigurationObject struct {
	// Path is the file of the global section, or the one a change would write it in
	Path    string `json:"path"`
	File    string `json:"file"`
	Version string `json:"version"`
	// Files are the files with a global section: the last one replaces the others whole
	Files     []string `json:"files"`
	Set       any      `json:"set"`
	Effective any      `json:"effective"`
	Defaults  any      `json:"defaults"`
	YAML      string   `json:"yaml"`
	Warnings  []string `json:"warnings"`
	// Restart: the file says what Polo does not run with; it reads global at its start only
	// (the roles and max_concurrent_sessions apart: Polo takes them at once)
	Restart bool `json:"restart"`
}

// configurationFile is a configuration file as written, and what Polo makes of it
type configurationFile struct {
	path    string
	version string
	// document is the file's top mapping (nil when it cannot be parsed)
	document *yaml.Node
	root     models.RootConfiguration
	warnings []string
	invalid  []error
	err      error
}

func (api *configurationAPI) read(path string) configurationFile {
	content, err := os.ReadFile(path)
	if err != nil {
		return configurationFile{path: path, err: err}
	}
	return api.parse(path, content)
}

func (api *configurationAPI) parse(path string, content []byte) configurationFile {
	file := configurationFile{path: path, version: storage.ConfigurationVersion(content)}
	document, err := storage.ParseDocument(content)
	if err != nil {
		file.err = err
		return file
	}
	file.document = document.Content[0]
	file.root, file.warnings, file.invalid, file.err = storage.ReadConfigurationContent(content, api.builder)
	return file
}

// built is the application as Polo builds it from the file (nil when it is left out)
func (f configurationFile) built(name string) *models.ApplicationConfiguration {
	for _, conf := range f.root.ApplicationConfigurations {
		if conf.Name == name {
			return conf
		}
	}
	return nil
}

// problem is why Polo leaves the application out ("" when it does not)
func (f configurationFile) problem(label string) string {
	for _, problem := range f.invalid {
		var invalid *storage.InvalidApplicationError
		if errors.As(problem, &invalid) && invalid.Name == label {
			return invalid.Err.Error()
		}
	}
	return ""
}

// index is the place of the first application of that name in the file (-1: none)
func (f configurationFile) index(name string) int {
	for i, node := range storage.ApplicationNodes(f.document) {
		if storage.ApplicationName(node) == name {
			return i
		}
	}
	return -1
}

// applicationLines are the lines where the file writes an application
func (f configurationFile) applicationLines(index int) (int, int) {
	items := storage.ApplicationNodes(f.document)
	if index < 0 || index >= len(items) {
		return 0, -1
	}
	if index+1 < len(items) {
		return items[index].Line, items[index+1].Line - 1
	}
	return items[index].Line, f.endOf("applications")
}

// globalLines are the lines of the global section
func (f configurationFile) globalLines() (int, int) {
	content := f.document.Content
	for i := 0; i+1 < len(content); i += 2 {
		if content[i].Value == "global" {
			return content[i].Line, f.endOf("global")
		}
	}
	return 0, -1
}

// endOf is the last line of a key of the top mapping: the one before the next key
func (f configurationFile) endOf(key string) int {
	content := f.document.Content
	for i := 0; i+3 < len(content); i += 2 {
		if content[i].Value == key {
			return content[i+2].Line - 1
		}
	}
	return math.MaxInt
}

var warningLine = regexp.MustCompile(`^line (\d+): `)

// warningsOf are the warnings of the file about the lines start to end, and those that name
// the application (label: its name, or #n)
func (f configurationFile) warningsOf(start int, end int, label string) []string {
	warnings := []string{}
	prefix := "application " + label + ": "
	for _, warning := range f.warnings {
		if label != "" && strings.HasPrefix(warning, prefix) {
			warnings = append(warnings, strings.TrimPrefix(warning, prefix))
		} else if match := warningLine.FindStringSubmatch(warning); match != nil {
			if line, _ := strconv.Atoi(match[1]); line >= start && line <= end {
				warnings = append(warnings, warning)
			}
		}
	}
	return warnings
}

// ignored are the warnings about what Polo ignores (a misspelled key, a value of the wrong
// type), without their lines: an edit may not add one
func ignored(warnings []string) map[string]int {
	counts := map[string]int{}
	for _, warning := range warnings {
		if strings.HasSuffix(warning, "(ignored)") {
			counts[warningLine.ReplaceAllString(warning, "")]++
		}
	}
	return counts
}

func added(before map[string]int, after map[string]int) []string {
	warnings := []string{}
	for warning, count := range after {
		if count > before[warning] {
			warnings = append(warnings, warning)
		}
	}
	sort.Strings(warnings)
	return warnings
}

func label(name string, index int) string {
	if name == "" {
		return fmt.Sprintf("#%d", index+1)
	}
	return name
}

func filename(application *models.Application) string {
	var file string
	application.WithRLock(func(a *models.Application) { file = a.Filename })
	return file
}

// loaded are the applications of Polo, by name
func (api *configurationAPI) loaded() map[string]*models.Application {
	loaded := map[string]*models.Application{}
	for _, application := range api.h.query.GetAllApplications() {
		loaded[application.GetConfiguration().Name] = application
	}
	return loaded
}

func (api *configurationAPI) summary(file configurationFile, index int, loaded map[string]*models.Application) ConfiguredApplicationObject {
	node := storage.ApplicationNodes(file.document)[index]
	name := storage.ApplicationName(node)
	start, end := file.applicationLines(index)
	object := ConfiguredApplicationObject{Name: name, Index: index, DefaultHosts: []string{}, Warnings: file.warningsOf(start, end, label(name, index))}
	if remote := storage.MappingValue(node, "remote"); remote != nil {
		object.Remote = utils.RedactSecrets(remote.Value)
	}
	if template := file.template(name); template != nil && file.index(name) == index && storage.MappingValue(node, "sub_applications") != nil {
		api.templateSummary(&object, template, loaded)
		return object
	}
	built := file.built(name)
	if built != nil && file.index(name) == index {
		object.IsDefault = built.IsDefault
		object.DefaultHosts = append(object.DefaultHosts, built.DefaultHosts...)
	} else if built != nil {
		object.Error = "the file has an application of that name before it"
		built = nil
	} else if object.Error = file.problem(label(name, index)); object.Error == "" && file.err != nil {
		object.Error = file.err.Error()
	}
	for loadedName, application := range loaded {
		if name == "" || !strings.EqualFold(loadedName, name) {
			continue
		}
		if loadedName != name || filename(application) != file.path {
			if object.Error == "" {
				object.Error = fmt.Sprintf("Polo has %s from %s already (names are compared without case)", loadedName, filepath.Base(filename(application)))
			}
			continue
		}
		object.Loaded = true
		object.Applied = built != nil && models.ConfigurationAreEqual(application.GetConfiguration(), *built)
	}
	return object
}

func (api *configurationAPI) getOverview(w http.ResponseWriter, r *http.Request, p httprouter.Params) {
	loaded := api.loaded()
	result := ConfigurationResponseObject{Files: []ConfigurationFileObject{}, Removed: []string{}, Interval: configurationInterval}
	named := map[string]bool{}
	for _, path := range api.files {
		file := api.read(path)
		object := ConfigurationFileObject{Path: path, Name: filepath.Base(path), Version: file.version, Applications: []ConfiguredApplicationObject{}}
		if file.err != nil {
			object.Error = file.err.Error()
		}
		if file.document != nil {
			object.Global = storage.MappingValue(file.document, "global") != nil
			if object.Global {
				result.GlobalFile = path
			}
			for i := range storage.ApplicationNodes(file.document) {
				summary := api.summary(file, i, loaded)
				named[summary.Name] = true
				object.Applications = append(object.Applications, summary)
			}
		}
		result.Files = append(result.Files, object)
	}
	for name, application := range loaded {
		// The sub-applications are their templates'
		if !named[name] && application.GetConfiguration().Template == "" {
			result.Removed = append(result.Removed, name)
		}
	}
	sort.Strings(result.Removed)
	api.h.r.Write(w)(api.h.r.Ok(result))
}

// find is the file of the first application of that name
func (api *configurationAPI) find(name string) (configurationFile, bool) {
	for _, path := range api.files {
		if file := api.read(path); file.document != nil && file.index(name) >= 0 {
			return file, true
		}
	}
	return configurationFile{}, false
}

func (api *configurationAPI) detail(file configurationFile, name string) (ApplicationConfigurationObject, error) {
	index := file.index(name)
	node := storage.ApplicationNodes(file.document)[index]
	object := ApplicationConfigurationObject{
		ConfiguredApplicationObject: api.summary(file, index, api.loaded()),
		Path:                        file.path,
		File:                        filepath.Base(file.path),
		Version:                     file.version,
		Defaults:                    api.applicationDefaults(),
	}
	set, err := storage.NodeValue(node)
	if err != nil {
		return object, err
	}
	object.Set = storage.MaskValue(set, storage.ApplicationSecrets)
	if built := file.built(name); built != nil && object.Error == "" {
		if object.Effective, err = applicationValue(*built); err != nil {
			return object, err
		}
	}
	list := &yaml.Node{Kind: yaml.SequenceNode, Tag: "!!seq", Content: []*yaml.Node{storage.MaskNode(node, storage.ApplicationSecrets)}}
	object.YAML, err = sectionYAML("applications", list)
	return object, err
}

// sectionYAML is a key of the top mapping, as the file writes it (the URLs' secrets masked
// wherever they are)
func sectionYAML(key string, value *yaml.Node) (string, error) {
	mapping := &yaml.Node{Kind: yaml.MappingNode, Tag: "!!map", Content: []*yaml.Node{{Kind: yaml.ScalarNode, Tag: "!!str", Value: key}, value}}
	content, err := storage.EncodeNode(mapping)
	return utils.RedactSecrets(string(content)), err
}

// configurationValue is a configuration with the keys of the files (yaml), as JSON
func configurationValue(configuration any, secrets []storage.SecretPath, drop ...string) (any, error) {
	content, err := yamlv2.Marshal(configuration)
	if err != nil {
		return nil, err
	}
	document, err := storage.ParseDocument(content)
	if err != nil {
		return nil, err
	}
	value, err := storage.NodeValue(document.Content[0])
	if err != nil {
		return nil, err
	}
	if mapping, ok := value.(map[string]any); ok {
		for _, key := range drop {
			delete(mapping, key)
		}
	}
	return storage.MaskValue(value, secrets), nil
}

func applicationValue(conf models.ApplicationConfiguration, drop ...string) (any, error) {
	conf.RWLocker = nil
	return configurationValue(conf, storage.ApplicationSecrets, append(drop, "rwlocker", "id", "hash")...)
}

// applicationDefaults is what Polo uses for the keys an application leaves out
func (api *configurationAPI) applicationDefaults() any {
	conf := &models.ApplicationConfiguration{Name: "defaults"}
	conf.Remote = "defaults"
	conf.Commands = models.Commands{Start: []models.Command{}, Stop: []models.Command{}}
	built, err := api.builder.BuildConfiguration(conf)
	if err != nil {
		return nil
	}
	value, _ := applicationValue(*built, "name", "remote")
	return value
}

func (api *configurationAPI) getApplication(w http.ResponseWriter, r *http.Request, p httprouter.Params) {
	file, found := api.find(p.ByName("name"))
	if !found {
		api.h.r.Write(w)(api.h.r.NotFound())
		return
	}
	api.writeDetail(w, file, p.ByName("name"))
}

func (api *configurationAPI) writeDetail(w http.ResponseWriter, file configurationFile, name string) {
	object, err := api.detail(file, name)
	if err != nil {
		api.h.r.Write(w)(api.h.r.ServerError(err.Error()))
		return
	}
	w.Header().Set("ETag", strconv.Quote(object.Version))
	api.h.r.Write(w)(api.h.r.Ok(object))
}

// invalidConfiguration is a change Polo would not read as it is written
type invalidConfiguration string

func (e invalidConfiguration) Error() string {
	return string(e)
}

// fail answers a refused change
func (api *configurationAPI) fail(w http.ResponseWriter, err error) {
	status := http.StatusInternalServerError
	var patchError *storage.PatchError
	var invalid invalidConfiguration
	switch {
	case errors.As(err, &patchError):
		status = http.StatusBadRequest
	case errors.Is(err, storage.ErrConfigurationChanged):
		status = http.StatusPreconditionFailed
	case errors.As(err, &invalid):
		status = http.StatusUnprocessableEntity
	case errors.Is(err, storage.ErrNoApplication):
		status = http.StatusNotFound
	}
	api.h.r.Write(w)(api.h.r.BuildResponse(response_builder.ResponseObjectWithFailingReason{
		ResponseObject: response_builder.ResponseObject{Message: http.StatusText(status)},
		Reason:         err.Error(),
	}, status))
}

// readPatch reads a JSON Patch: a list of operations
func (api *configurationAPI) readPatch(w http.ResponseWriter, r *http.Request, secrets []storage.SecretPath) ([]storage.PatchOperation, bool) {
	var operations []storage.PatchOperation
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<20)).Decode(&operations); err != nil || len(operations) == 0 {
		api.fail(w, &storage.PatchError{Err: errors.New("a JSON Patch is a list of operations: [{\"op\": \"replace\", \"path\": \"/key\", \"value\": …}]")})
		return nil, false
	}
	if err := storage.CheckSecrets(operations, secrets); err != nil {
		api.fail(w, err)
		return nil, false
	}
	return operations, true
}

// version is the version of the file a change was made on (If-Match), "" for any
func version(r *http.Request) string {
	value := strings.TrimPrefix(strings.TrimSpace(r.Header.Get("If-Match")), "W/")
	if value == "*" {
		return ""
	}
	return strings.Trim(value, `"`)
}

// taken tells whether an application of that name (without case) is in a file or in Polo,
// but the first one named except in the file at path (the one changed)
func (api *configurationAPI) taken(name string, path string, except string) bool {
	for _, file := range api.files {
		document := api.read(file).document
		skipped := false
		for _, node := range storage.ApplicationNodes(document) {
			other := storage.ApplicationName(node)
			if file == path && other == except && except != "" && !skipped {
				skipped = true
				continue
			}
			if strings.EqualFold(other, name) {
				return true
			}
		}
	}
	for loadedName, application := range api.loaded() {
		if loadedName == except && filename(application) == path {
			continue
		}
		if strings.EqualFold(loadedName, name) {
			return true
		}
	}
	return false
}

// check refuses an application that Polo would not take as its file writes it: one left out,
// one named as another, one with a key Polo would ignore that it did not have before
func (api *configurationAPI) check(path string, content []byte, name string, before []string, except string) (*models.ApplicationConfiguration, error) {
	if name == "" {
		return nil, invalidConfiguration("name is required")
	}
	if name != except && api.taken(name, path, except) {
		return nil, invalidConfiguration(fmt.Sprintf("an application named %s exists already (names are compared without case)", name))
	}
	file := api.parse(path, content)
	if file.err != nil {
		return nil, invalidConfiguration(file.err.Error())
	}
	index := file.index(name)
	if problem := file.problem(name); problem != "" {
		return nil, invalidConfiguration(problem)
	}
	built := file.built(name)
	if built == nil && index >= 0 && file.template(name) != nil {
		// A template: it makes its sub-applications (nil: nothing to wait for as an application)
		built = nil
	} else if built == nil || index < 0 {
		return nil, invalidConfiguration("Polo would leave it out")
	}
	start, end := file.applicationLines(index)
	if warnings := added(ignored(before), ignored(file.warningsOf(start, end, name))); len(warnings) > 0 {
		return nil, invalidConfiguration(strings.Join(warnings, "; "))
	}
	return built, nil
}

// waitFor waits for Polo to read the file again and take the application as it writes it
// (6 seconds at most)
func (api *configurationAPI) waitFor(name string, path string, built *models.ApplicationConfiguration) {
	deadline := time.Now().Add(3 * configurationInterval * time.Second)
	for time.Now().Before(deadline) {
		if application, ok := api.loaded()[name]; ok && filename(application) == path && models.ConfigurationAreEqual(application.GetConfiguration(), *built) {
			return
		}
		time.Sleep(100 * time.Millisecond)
	}
}

func (api *configurationAPI) patchApplication(w http.ResponseWriter, r *http.Request, p httprouter.Params) {
	name := p.ByName("name")
	operations, ok := api.readPatch(w, r, storage.ApplicationSecrets)
	if !ok {
		return
	}
	file, found := api.find(name)
	if !found {
		api.h.r.Write(w)(api.h.r.NotFound())
		return
	}
	index := file.index(name)
	start, end := file.applicationLines(index)
	before := file.warningsOf(start, end, name)
	var renamed string
	var built *models.ApplicationConfiguration
	err := storage.ChangeConfiguration(file.path, storage.ConfigurationChange{
		Version: version(r),
		Edit: func(root *yaml.Node) error {
			node, err := storage.ApplicationNode(root, name)
			if err != nil {
				return err
			}
			if err := storage.ApplyPatch(node, operations); err != nil {
				return err
			}
			renamed = storage.ApplicationName(node)
			return nil
		},
		Check: func(content []byte) (err error) {
			built, err = api.check(file.path, content, renamed, before, name)
			return err
		},
	})
	if err != nil {
		api.fail(w, err)
		return
	}
	if built == nil {
		api.waitForTemplate(renamed, file.path)
	} else {
		api.waitFor(renamed, file.path, built)
	}
	api.writeDetail(w, api.read(file.path), renamed)
}

// AddApplicationRequestObject adds an application at the end of a file's applications
type AddApplicationRequestObject struct {
	// File is the path of a configuration file, or its name
	File        string          `json:"file"`
	Application json.RawMessage `json:"application"`
}

func (api *configurationAPI) addApplication(w http.ResponseWriter, r *http.Request, p httprouter.Params) {
	var request AddApplicationRequestObject
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<20)).Decode(&request); err != nil || len(request.Application) == 0 {
		api.fail(w, &storage.PatchError{Err: errors.New(`send {"file": …, "application": {"name": …, "remote": …, "commands": …}}`)})
		return
	}
	path := ""
	for _, file := range api.files {
		if path == "" && (file == request.File || filepath.Base(file) == request.File) {
			path = file
		}
	}
	if path == "" {
		api.fail(w, invalidConfiguration(fmt.Sprintf("%s is not a configuration file of Polo", request.File)))
		return
	}
	node, err := storage.JSONNode(request.Application)
	if err != nil || node.Kind != yaml.MappingNode {
		api.fail(w, &storage.PatchError{Err: errors.New("application is not an object")})
		return
	}
	var value any
	json.Unmarshal(request.Application, &value)
	if storage.HasMaskedSecret(value, storage.ApplicationSecrets) {
		api.fail(w, &storage.PatchError{Err: storage.ErrMaskedSecret})
		return
	}
	name := storage.ApplicationName(node)
	var built *models.ApplicationConfiguration
	err = storage.ChangeConfiguration(path, storage.ConfigurationChange{
		Version: version(r),
		Edit: func(root *yaml.Node) error {
			return storage.AddApplication(root, node)
		},
		Check: func(content []byte) (err error) {
			built, err = api.check(path, content, name, nil, "")
			return err
		},
	})
	if err != nil {
		api.fail(w, err)
		return
	}
	if built == nil {
		api.waitForTemplate(name, path)
	} else {
		api.waitFor(name, path, built)
	}
	api.writeDetail(w, api.read(path), name)
}

// globalFile is the file of the global section: the last one that has one, else the first file
// (where a change would write it); files are those that have one
func (api *configurationAPI) globalFile() (file configurationFile, files []string) {
	for _, path := range api.files {
		read := api.read(path)
		if read.document != nil && storage.MappingValue(read.document, "global") != nil {
			file = read
			files = append(files, path)
		}
	}
	if len(files) == 0 && len(api.files) > 0 {
		file = api.read(api.files[0])
	}
	return file, files
}

// sameGlobal tells whether two global sections say the same, but what Polo takes at once: the
// roles, max_concurrent_sessions
func sameGlobal(a models.GlobalConfiguration, b models.GlobalConfiguration) bool {
	a.Auth.Roles = nil
	b.Auth.Roles = nil
	a.MaxConcurrentSessions = 0
	b.MaxConcurrentSessions = 0
	return reflect.DeepEqual(a, b)
}

func (api *configurationAPI) globalDetail() (GlobalConfigurationObject, error) {
	file, files := api.globalFile()
	defaults := models.GlobalConfiguration{}
	storage.ApplyGlobalDefaults(&defaults, api.folder)
	object := GlobalConfigurationObject{Path: file.path, Version: file.version, Files: []string{}, Set: map[string]any{}, Warnings: []string{}}
	object.Files = append(object.Files, files...)
	var err error
	if object.Defaults, err = configurationValue(defaults, storage.GlobalSecrets); err != nil {
		return object, err
	}
	if file.path == "" {
		return object, nil
	}
	object.File = filepath.Base(file.path)
	if file.document == nil {
		object.Warnings = append(object.Warnings, file.err.Error())
		return object, nil
	}
	global := file.root.Global
	storage.ApplyGlobalDefaults(&global, api.folder)
	if object.Effective, err = configurationValue(global, storage.GlobalSecrets); err != nil {
		return object, err
	}
	object.Restart = !sameGlobal(global, api.running)
	if node := storage.MappingValue(file.document, "global"); node != nil {
		set, err := storage.NodeValue(node)
		if err != nil {
			return object, err
		}
		if set != nil {
			object.Set = storage.MaskValue(set, storage.GlobalSecrets)
		}
		if object.YAML, err = sectionYAML("global", storage.MaskNode(node, storage.GlobalSecrets)); err != nil {
			return object, err
		}
		start, end := file.globalLines()
		object.Warnings = append(object.Warnings, file.warningsOf(start, end, "")...)
	}
	configurations := []models.ApplicationConfiguration{}
	for _, application := range api.loaded() {
		configurations = append(configurations, application.GetConfiguration())
	}
	if warning := models.SessionsOverLimit(global.MaxConcurrentSessions, configurations); warning != "" {
		object.Warnings = append(object.Warnings, warning)
	}
	return object, nil
}

func (api *configurationAPI) getGlobal(w http.ResponseWriter, r *http.Request, p httprouter.Params) {
	object, err := api.globalDetail()
	if err != nil {
		api.h.r.Write(w)(api.h.r.ServerError(err.Error()))
		return
	}
	w.Header().Set("ETag", strconv.Quote(object.Version))
	api.h.r.Write(w)(api.h.r.Ok(object))
}

func (api *configurationAPI) patchGlobal(w http.ResponseWriter, r *http.Request, p httprouter.Params) {
	operations, ok := api.readPatch(w, r, storage.GlobalSecrets)
	if !ok {
		return
	}
	file, _ := api.globalFile()
	if file.path == "" {
		api.fail(w, invalidConfiguration("Polo reads no configuration file: add one next to it"))
		return
	}
	var before []string
	if file.document != nil {
		start, end := file.globalLines()
		before = file.warningsOf(start, end, "")
	}
	var roles models.Roles
	err := storage.ChangeConfiguration(file.path, storage.ConfigurationChange{
		Version: version(r),
		Edit: func(root *yaml.Node) error {
			global, err := storage.Mapping(root, "global")
			if err != nil {
				return err
			}
			if err := storage.ApplyPatch(global, operations); err != nil {
				return err
			}
			if len(global.Content) == 0 {
				storage.DeletePath(root, []string{"global"})
			}
			return nil
		},
		Check: func(content []byte) error {
			changed := api.parse(file.path, content)
			if changed.err != nil {
				return invalidConfiguration(changed.err.Error())
			}
			start, end := changed.globalLines()
			if warnings := added(ignored(before), ignored(changed.warningsOf(start, end, ""))); len(warnings) > 0 {
				return invalidConfiguration(strings.Join(warnings, "; "))
			}
			if err := auth.CheckConfiguration(changed.root.Global.Auth); err != nil {
				return invalidConfiguration(err.Error())
			}
			roles = changed.root.Global.Auth.Roles
			return nil
		},
	})
	if err != nil {
		api.fail(w, err)
		return
	}
	// The roles apply at once, as the access page's
	if current := api.auth.GlobalRoles(); !(len(current) == 0 && len(roles) == 0) && !reflect.DeepEqual(current, roles) {
		api.auth.SetGlobalRoles(roles)
	}
	api.getGlobal(w, r, p)
}

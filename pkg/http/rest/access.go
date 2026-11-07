package rest

import (
	"encoding/json"
	"errors"
	"net/http"
	"reflect"
	"sort"
	"strings"
	"time"

	"github.com/julienschmidt/httprouter"
	"github.com/wufe/polo/pkg/auth"
	"github.com/wufe/polo/pkg/models"
	"github.com/wufe/polo/pkg/storage"
	"gopkg.in/yaml.v3"
)

// What each role may do with each application (the admin page's Access): the roles of the applications and of global.auth, with where each comes from, and
// their changes, written in the configuration files (Polo reads them again every 2 seconds)
func (h *Handler) registerAccess(router *httprouter.Router, authenticator *auth.Authenticator) {
	router.GET("/_polo_/api/access", h.admins(h.getAccess(authenticator)))
	router.PUT("/_polo_/api/access/applications/:name", h.admins(h.setApplicationAccess(authenticator)))
	router.PUT("/_polo_/api/access/global", h.admins(h.setGlobalAccess(authenticator)))
}

// RoleAccessObject is what a role may, and where it comes from (auth.From…); set when this level
// says it itself
type RoleAccessObject struct {
	Capabilities []string `json:"capabilities"`
	Source       string   `json:"source"`
	Set          bool     `json:"set"`
}

// BranchAccessObject is a branch rule that says something of the roles
type BranchAccessObject struct {
	Test  string              `json:"test"`
	Roles map[string][]string `json:"roles,omitempty"`
}

// ApplicationAccessObject is what each role may with an application
type ApplicationAccessObject struct {
	Name     string                      `json:"name"`
	File     string                      `json:"file"`
	Roles    map[string]RoleAccessObject `json:"roles"`
	Branches []BranchAccessObject        `json:"branches"`
	// IsTemplate: a template, whose roles its sub-applications inherit; Template is the template
	// of a sub-application (its roles inherit the template's), and Folder its folder
	IsTemplate bool   `json:"isTemplate,omitempty"`
	Template   string `json:"template,omitempty"`
	Folder     string `json:"folder,omitempty"`
}

// AccessResponseObject is the roles, the capabilities, and what each role may
type AccessResponseObject struct {
	Roles        []string                  `json:"roles"`
	Capabilities []string                  `json:"capabilities"`
	Global       ApplicationAccessObject   `json:"global"`
	Applications []ApplicationAccessObject `json:"applications"`
	// Members are who has each role (admin too): people and tokens
	Members map[string]MembersObject `json:"members"`
}

// MembersObject is who has a role: the people who sign in with it, and the tokens of the configuration
type MembersObject struct {
	People int `json:"people"`
	Tokens int `json:"tokens"`
}

func capabilityNames(capabilities []auth.Capability) []string {
	names := []string{}
	for _, capability := range capabilities {
		names = append(names, string(capability))
	}
	return names
}

func (h *Handler) accessState(authenticator *auth.Authenticator) AccessResponseObject {
	configurationFile := authenticator.ConfigurationFile()
	result := AccessResponseObject{Roles: models.ConfigurableRoles, Capabilities: models.Capabilities, Applications: []ApplicationAccessObject{}, Members: map[string]MembersObject{}}
	members := authenticator.MembersOf()
	for _, role := range append([]string{string(auth.Admin)}, models.ConfigurableRoles...) {
		result.Members[role] = MembersObject{People: members[auth.Role(role)].People, Tokens: members[auth.Role(role)].Tokens}
	}
	global := authenticator.GlobalRoles()
	result.Global = ApplicationAccessObject{Name: "", File: configurationFile, Roles: map[string]RoleAccessObject{}, Branches: []BranchAccessObject{}}
	for _, role := range models.ConfigurableRoles {
		capabilities, source := authenticator.Explain(auth.Role(role), "")
		_, set := global[role]
		result.Global.Roles[role] = RoleAccessObject{Capabilities: capabilityNames(capabilities), Source: source, Set: set}
	}
	for _, application := range h.query.GetAllApplications() {
		conf := application.GetConfiguration()
		var file string
		application.WithRLock(func(a *models.Application) { file = a.Filename })
		item := ApplicationAccessObject{Name: conf.Name, File: file, Roles: map[string]RoleAccessObject{}, Branches: []BranchAccessObject{}, Template: conf.Template, Folder: conf.Folder}
		// A sub-application sets a role itself when its folder's own options do; else it is the template's
		var template *models.ApplicationTemplate
		if conf.Template != "" && h.subApplications != nil {
			template = h.subApplications.Template(conf.Template)
		}
		for _, role := range models.ConfigurableRoles {
			capabilities, source := authenticator.Explain(auth.Role(role), conf.Name)
			_, set := conf.Roles[role]
			if template != nil {
				_, set = template.OwnRoles(conf.Folder)[role]
				if _, inherited := template.Configuration.Roles[role]; !set && inherited {
					source = "template"
				}
			}
			item.Roles[role] = RoleAccessObject{Capabilities: capabilityNames(capabilities), Source: source, Set: set}
		}
		for _, branch := range conf.Branches {
			if len(branch.Roles) > 0 {
				item.Branches = append(item.Branches, BranchAccessObject{Test: branch.Test, Roles: branch.Roles})
			}
		}
		result.Applications = append(result.Applications, item)
	}
	// The templates: what their sub-applications inherit
	if h.subApplications != nil {
		statuses := h.subApplications.Statuses()
		for name, status := range statuses {
			template := h.subApplications.Template(name)
			if template == nil {
				continue
			}
			item := ApplicationAccessObject{Name: name, File: status.File, Roles: map[string]RoleAccessObject{}, Branches: []BranchAccessObject{}, IsTemplate: true}
			for _, role := range models.ConfigurableRoles {
				if capabilities, set := template.Configuration.Roles[role]; set {
					item.Roles[role] = RoleAccessObject{Capabilities: append([]string{}, capabilities...), Source: "application", Set: true}
					continue
				}
				capabilities, source := authenticator.Explain(auth.Role(role), "")
				item.Roles[role] = RoleAccessObject{Capabilities: capabilityNames(capabilities), Source: source}
			}
			for _, branch := range template.Configuration.Branches {
				if len(branch.Roles) > 0 {
					item.Branches = append(item.Branches, BranchAccessObject{Test: branch.Test, Roles: branch.Roles})
				}
			}
			result.Applications = append(result.Applications, item)
		}
		sort.SliceStable(result.Applications, func(i, j int) bool { return accessOrder(result.Applications[i]) < accessOrder(result.Applications[j]) })
	}
	return result
}

// accessOrder sorts the applications by name, each template before its sub-applications
func accessOrder(item ApplicationAccessObject) string {
	if item.Template != "" {
		return strings.ToLower(item.Template) + "\x00" + strings.ToLower(item.Name)
	}
	return strings.ToLower(item.Name)
}

func (h *Handler) getAccess(authenticator *auth.Authenticator) httprouter.Handle {
	return func(w http.ResponseWriter, r *http.Request, p httprouter.Params) {
		h.r.Write(w)(h.r.Ok(h.accessState(authenticator)))
	}
}

// rolesChange is a change of roles: a list sets a role's capabilities there, null takes them
// away (the level above decides again); the roles it does not name stay
type rolesChange struct {
	Roles map[string]*[]string `json:"roles"`
}

func (c rolesChange) validate(location string) error {
	set := models.Roles{}
	for role, capabilities := range c.Roles {
		if capabilities != nil {
			set[role] = *capabilities
		} else if !contains(models.ConfigurableRoles, role) {
			set[role] = nil
		}
	}
	return models.ValidateRoles(set, location)
}

func contains(list []string, value string) bool {
	for _, item := range list {
		if item == value {
			return true
		}
	}
	return false
}

// apply writes the change under a mapping (an application's, or global.auth): roles.<role>
func (c rolesChange) apply(mapping *yaml.Node, prefix ...string) {
	for role, capabilities := range c.Roles {
		path := append(append([]string{}, prefix...), "roles", role)
		if capabilities == nil {
			storage.DeletePath(mapping, path)
		} else {
			storage.SetPath(mapping, path, storage.StringList(*capabilities))
		}
	}
}

func (h *Handler) readRolesChange(w http.ResponseWriter, r *http.Request, location string) (rolesChange, bool) {
	var change rolesChange
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 64<<10)).Decode(&change); err != nil {
		h.r.Write(w)(h.r.BadRequest())
		return change, false
	}
	if err := change.validate(location); err != nil {
		h.r.Write(w)(h.r.Conflict(err.Error()))
		return change, false
	}
	return change, true
}

func (h *Handler) setApplicationAccess(authenticator *auth.Authenticator) httprouter.Handle {
	return func(w http.ResponseWriter, r *http.Request, p httprouter.Params) {
		var application *models.Application
		for _, a := range h.query.GetAllApplications() {
			if a.GetConfiguration().Name == p.ByName("name") {
				application = a
			}
		}
		// A template: its roles are what its sub-applications inherit
		var template *models.ApplicationTemplate
		if application == nil && h.subApplications != nil {
			template = h.subApplications.Template(p.ByName("name"))
		}
		if application == nil && template == nil {
			h.r.Write(w)(h.r.NotFound())
			return
		}
		change, ok := h.readRolesChange(w, r, "application")
		if !ok {
			return
		}
		var file, name string
		var prefix []string
		switch {
		case template != nil:
			file, name = template.File, template.Name
		case application.GetConfiguration().Template != "":
			// A sub-application: its folder's own options, in its template
			conf := application.GetConfiguration()
			if h.subApplications == nil || h.subApplications.Template(conf.Template) == nil {
				h.r.Write(w)(h.r.Conflict("its template is gone"))
				return
			}
			template = h.subApplications.Template(conf.Template)
			file, name, prefix = template.File, template.Name, []string{"sub_applications", "applications", conf.Folder}
		default:
			application.WithRLock(func(a *models.Application) { file = a.Filename })
			name = application.GetConfiguration().Name
		}
		err := storage.EditConfiguration(file, func(root *yaml.Node) error {
			node, err := storage.ApplicationNode(root, name)
			if err != nil {
				return err
			}
			change.apply(node, prefix...)
			return nil
		})
		if err != nil {
			h.r.Write(w)(h.r.ServerError(err.Error()))
			return
		}
		// Polo reads the file again within 2 seconds: the answer waits for it
		deadline := time.Now().Add(6 * time.Second)
		for time.Now().Before(deadline) {
			if template != nil {
				// The template (its sub-applications follow within 2 seconds)
				if current := h.subApplications.Template(template.Name); current != nil && current != template {
					break
				}
			} else if applied(application.GetConfiguration().Roles, change) {
				break
			}
			time.Sleep(100 * time.Millisecond)
		}
		h.r.Write(w)(h.r.Ok(h.accessState(authenticator)))
	}
}

// applied tells whether a configuration's roles have a change already
func applied(roles models.Roles, change rolesChange) bool {
	for role, capabilities := range change.Roles {
		current, set := roles[role]
		if capabilities == nil {
			if set {
				return false
			}
			continue
		}
		if !set || !reflect.DeepEqual(append([]string{}, current...), append([]string{}, *capabilities...)) {
			return false
		}
	}
	return true
}

var errNoGlobalFile = errors.New("no configuration file has a global section: add one to write global.auth.roles")

func (h *Handler) setGlobalAccess(authenticator *auth.Authenticator) httprouter.Handle {
	return func(w http.ResponseWriter, r *http.Request, p httprouter.Params) {
		configurationFile := authenticator.ConfigurationFile()
		change, ok := h.readRolesChange(w, r, "global.auth")
		if !ok {
			return
		}
		if configurationFile == "" {
			h.r.Write(w)(h.r.Conflict(errNoGlobalFile.Error()))
			return
		}
		err := storage.EditConfiguration(configurationFile, func(root *yaml.Node) error {
			change.apply(root, "global", "auth")
			return nil
		})
		if err != nil {
			h.r.Write(w)(h.r.ServerError(err.Error()))
			return
		}
		// The global section is read at start: Polo takes the change now
		roles := models.Roles{}
		for role, capabilities := range authenticator.GlobalRoles() {
			roles[role] = capabilities
		}
		for role, capabilities := range change.Roles {
			if capabilities == nil {
				delete(roles, role)
			} else {
				roles[role] = *capabilities
			}
		}
		authenticator.SetGlobalRoles(roles)
		h.r.Write(w)(h.r.Ok(h.accessState(authenticator)))
	}
}

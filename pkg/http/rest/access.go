package rest

import (
	"encoding/json"
	"errors"
	"net/http"
	"reflect"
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
	Test   string              `json:"test"`
	Access string              `json:"access,omitempty"`
	Roles  map[string][]string `json:"roles,omitempty"`
}

// ApplicationAccessObject is what each role may with an application
type ApplicationAccessObject struct {
	Name     string                      `json:"name"`
	File     string                      `json:"file"`
	Access   string                      `json:"access,omitempty"`
	Roles    map[string]RoleAccessObject `json:"roles"`
	Branches []BranchAccessObject        `json:"branches"`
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
		item := ApplicationAccessObject{Name: conf.Name, File: file, Access: conf.Access, Roles: map[string]RoleAccessObject{}, Branches: []BranchAccessObject{}}
		for _, role := range models.ConfigurableRoles {
			capabilities, source := authenticator.Explain(auth.Role(role), conf.Name)
			_, set := conf.Roles[role]
			item.Roles[role] = RoleAccessObject{Capabilities: capabilityNames(capabilities), Source: source, Set: set}
		}
		for _, branch := range conf.Branches {
			if branch.Access != "" || len(branch.Roles) > 0 {
				item.Branches = append(item.Branches, BranchAccessObject{Test: branch.Test, Access: branch.Access, Roles: branch.Roles})
			}
		}
		result.Applications = append(result.Applications, item)
	}
	return result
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

// names tells whether the change says something of a role
func (c rolesChange) names(role string) bool {
	_, named := c.Roles[role]
	return named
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
		if application == nil {
			h.r.Write(w)(h.r.NotFound())
			return
		}
		change, ok := h.readRolesChange(w, r, "application")
		if !ok {
			return
		}
		var file string
		application.WithRLock(func(a *models.Application) { file = a.Filename })
		name := application.GetConfiguration().Name
		err := storage.EditConfiguration(file, func(root *yaml.Node) error {
			node, err := storage.ApplicationNode(root, name)
			if err != nil {
				return err
			}
			change.apply(node)
			// access says what roles.anonymous would: it goes when anonymous is set here, or given back
			// to the level above (where it would still decide)
			if change.names("anonymous") {
				storage.DeletePath(node, []string{"access"})
			}
			return nil
		})
		if err != nil {
			h.r.Write(w)(h.r.ServerError(err.Error()))
			return
		}
		// Polo reads the file again within 2 seconds: the answer waits for it
		deadline := time.Now().Add(6 * time.Second)
		for time.Now().Before(deadline) {
			if conf := application.GetConfiguration(); applied(conf.Roles, change) && !(change.names("anonymous") && conf.Access != "") {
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

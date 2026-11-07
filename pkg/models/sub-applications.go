package models

import (
	"errors"
	"fmt"
	"regexp"
	"slices"
	"sort"
	"strconv"
	"strings"

	"gopkg.in/yaml.v2"
)

// SubApplications makes an application of each folder of the repository its pattern matches. The
// application that has them is their template: Polo never serves it, and what it says (with the
// pattern's groups as ${placeholders}) is what each of them gets
type SubApplications struct {
	// Pattern is a regex on the paths of the folders, from the root (^Docs/(?P<guide>[^/]+)$): its
	// groups are ${1}, ${2}… and ${name} for a named one; ${folder} is the whole folder
	Pattern string `yaml:"pattern" json:"pattern"`
	// Exclude are regexes of folders left out, though the pattern matches them
	Exclude []string `yaml:"exclude" json:"exclude,omitempty"`
	// Branch is where Polo looks for the folders (empty: the main branch rule's, else the
	// remote's HEAD)
	Branch string `yaml:"branch" json:"branch,omitempty"`
	// Name is the name of each sub-application: names must differ, so it uses the groups
	Name string `yaml:"name" json:"name"`
	// Applications are a folder's own options (its roles, a host…), over the template's
	Applications yaml.MapSlice `yaml:"applications" json:"-"`
}

// ApplicationTemplate is an application with sub_applications, as its file writes it
type ApplicationTemplate struct {
	Name string
	// Configuration is the template as decoded, without defaults (its placeholders as written)
	Configuration ApplicationConfiguration
	// File is the configuration file it is in
	File    string
	raw     yaml.MapSlice
	pattern *regexp.Regexp
	exclude []*regexp.Regexp
	// Warnings are the problems that don't prevent it from making its sub-applications
	Warnings []string
}

// SubApplicationMatch is a folder the pattern matched, and the values of its placeholders
type SubApplicationMatch struct {
	Folder   string            `json:"folder"`
	Captures map[string]string `json:"captures"`
}

// placeholder is ${name}, ${1}; $${…} is written as it is
var placeholder = regexp.MustCompile(`\$?\$\{([A-Za-z_][A-Za-z0-9_]*|[0-9]+)\}`)

// NewApplicationTemplate checks a template: its pattern, the name of its sub-applications, and a
// sub-application of it built with sample values (a template that could make none is refused)
func NewApplicationTemplate(conf *ApplicationConfiguration, raw yaml.MapSlice, builder *ApplicationBuilder) (*ApplicationTemplate, error) {
	sub := conf.SubApplications
	if conf.Name == "" {
		return nil, errors.New("application.name (required) not defined")
	}
	template := &ApplicationTemplate{Name: conf.Name, Configuration: *conf, raw: raw, Warnings: []string{}}
	if strings.TrimSpace(sub.Pattern) == "" {
		return nil, errors.New("sub_applications.pattern (required) not defined: a regex of the folders, like ^apps/(?P<app>[^/]+)$")
	}
	pattern, err := regexp.Compile(sub.Pattern)
	if err != nil {
		return nil, fmt.Errorf("sub_applications.pattern is not a valid regex: %s", err.Error())
	}
	if slices.Contains(pattern.SubexpNames(), "folder") {
		return nil, errors.New("sub_applications.pattern: a group cannot be named folder, ${folder} is the whole folder")
	}
	template.pattern = pattern
	for i, exclude := range sub.Exclude {
		compiled, err := regexp.Compile(exclude)
		if err != nil {
			return nil, fmt.Errorf("sub_applications.exclude[%d] is not a valid regex: %s", i, err.Error())
		}
		template.exclude = append(template.exclude, compiled)
	}
	if strings.TrimSpace(sub.Name) == "" {
		return nil, errors.New("sub_applications.name (required) not defined: the name of each sub-application, like web - ${app}")
	}
	if conf.Remote == "" {
		return nil, errors.New("application.remote (required) not defined; put the git repository URL")
	}
	sample := template.sample()
	if template.substitute(conf.Remote, sample) != conf.Remote {
		return nil, errors.New("application.remote cannot hold the pattern's placeholders: Polo looks for the folders there")
	}
	// Where Polo reads no environment variable, a ${…} that is no group is a mistake
	unknown := func(location string, values ...string) {
		for _, value := range values {
			for _, found := range placeholder.FindAllStringSubmatch(value, -1) {
				if _, ok := sample.Captures[found[1]]; !ok && !strings.HasPrefix(found[0], "$$") {
					template.Warnings = append(template.Warnings, fmt.Sprintf("%s holds %s: the pattern has no group of that name (written as it is)", location, found[0]))
				}
			}
		}
	}
	unknown("sub_applications.name", sub.Name)
	unknown("default_hosts", conf.DefaultHosts...)
	unknown("paths", conf.Paths...)
	unknown("host", conf.Host)
	unknown("target", conf.Target)
	if !placeholder.MatchString(sub.Name) {
		template.Warnings = append(template.Warnings, "sub_applications.name has no placeholder: every folder makes an application of that same name, and only the first one is loaded")
	}
	if conf.IsDefault {
		template.Warnings = append(template.Warnings, "is_default is left out of the sub-applications: only one application is the default")
	}
	for _, item := range sub.Applications {
		if folder, ok := item.Key.(string); !ok || !pattern.MatchString(folder) {
			template.Warnings = append(template.Warnings, fmt.Sprintf("sub_applications.applications: %v is not a folder the pattern matches (its options do nothing)", item.Key))
		}
	}
	if _, _, err := template.Build(sample, builder); err != nil {
		return nil, fmt.Errorf("its sub-applications would be left out: %s", err.Error())
	}
	return template, nil
}

// sample is a match of every placeholder, for the checks
func (t *ApplicationTemplate) sample() SubApplicationMatch {
	captures := map[string]string{"folder": "sample", "0": "sample"}
	for i, name := range t.pattern.SubexpNames() {
		if i == 0 {
			continue
		}
		captures[strconv.Itoa(i)] = "sample"
		if name != "" {
			captures[name] = "sample"
		}
	}
	return SubApplicationMatch{Folder: "sample", Captures: captures}
}

// Pattern is the compiled pattern
func (t *ApplicationTemplate) Pattern() *regexp.Regexp {
	return t.pattern
}

// Equal tells whether two templates are written the same
func (t *ApplicationTemplate) Equal(other *ApplicationTemplate) bool {
	if other == nil {
		return false
	}
	a, _ := yaml.Marshal(t.raw)
	b, _ := yaml.Marshal(other.raw)
	return string(a) == string(b) && t.File == other.File
}

// FetchInterval is how often Polo looks for the folders, in seconds (the template's fetch.interval)
func (t *ApplicationTemplate) FetchInterval() int {
	if t.Configuration.Fetch.Interval > 0 {
		return t.Configuration.Fetch.Interval
	}
	return 60
}

// MainTest is the test of the template's main branch rule ("" without one)
func (t *ApplicationTemplate) MainTest() string {
	for _, branch := range t.Configuration.Branches {
		if branch.Main {
			return branch.Test
		}
	}
	return ""
}

// Match are the folders the pattern matches, in order, with their placeholders; excluded are those
// an exclude pattern leaves out
func (t *ApplicationTemplate) Match(folders []string) (matches []SubApplicationMatch, excluded []string) {
	matches = []SubApplicationMatch{}
	excluded = []string{}
	sorted := append([]string{}, folders...)
	sort.Strings(sorted)
	names := t.pattern.SubexpNames()
	for _, folder := range sorted {
		groups := t.pattern.FindStringSubmatch(folder)
		if groups == nil {
			continue
		}
		if slices.ContainsFunc(t.exclude, func(exclude *regexp.Regexp) bool { return exclude.MatchString(folder) }) {
			excluded = append(excluded, folder)
			continue
		}
		captures := map[string]string{"folder": folder, "0": groups[0]}
		for i := 1; i < len(groups); i++ {
			captures[strconv.Itoa(i)] = groups[i]
			if names[i] != "" {
				captures[names[i]] = groups[i]
			}
		}
		matches = append(matches, SubApplicationMatch{Folder: folder, Captures: captures})
	}
	return matches, excluded
}

// substitute writes the placeholders of a match into a text; the others (${ENV}) and $${…} stay
func (t *ApplicationTemplate) substitute(text string, match SubApplicationMatch) string {
	return placeholder.ReplaceAllStringFunc(text, func(found string) string {
		if strings.HasPrefix(found, "$$") {
			return found
		}
		if value, ok := match.Captures[found[2:len(found)-1]]; ok {
			return value
		}
		return found
	})
}

// NameOf is the name of the sub-application of a match: its folder's own, else the template's
func (t *ApplicationTemplate) NameOf(match SubApplicationMatch) string {
	for _, item := range t.Own(match.Folder) {
		if key, _ := item.Key.(string); key == "name" {
			if name, ok := item.Value.(string); ok && name != "" {
				return t.substitute(name, match)
			}
		}
	}
	return t.substitute(t.Configuration.SubApplications.Name, match)
}

// Own are the options a folder sets itself (nil: none)
func (t *ApplicationTemplate) Own(folder string) yaml.MapSlice {
	for _, item := range t.Configuration.SubApplications.Applications {
		if key, ok := item.Key.(string); ok && key == folder {
			own, _ := asMapSlice(item.Value)
			return own
		}
	}
	return nil
}

// OwnRoles are the roles a folder sets itself (none: an empty map)
func (t *ApplicationTemplate) OwnRoles(folder string) Roles {
	roles := Roles{}
	for _, item := range t.Own(folder) {
		if key, _ := item.Key.(string); key != "roles" {
			continue
		}
		mapping, _ := asMapSlice(item.Value)
		for _, role := range mapping {
			capabilities := []string{}
			if list, ok := role.Value.([]interface{}); ok {
				for _, capability := range list {
					capabilities = append(capabilities, fmt.Sprint(capability))
				}
			}
			roles[fmt.Sprint(role.Key)] = capabilities
		}
	}
	return roles
}

// Expand is the sub-application of a match, as a configuration file would write it: the
// template's options with the placeholders written, its name, its paths (the folder, unless the
// template says them) and the folder's own options over them
func (t *ApplicationTemplate) Expand(match SubApplicationMatch) yaml.MapSlice {
	item := yaml.MapSlice{}
	hasPaths := false
	for _, entry := range t.raw {
		key, _ := entry.Key.(string)
		switch key {
		case "sub_applications", "is_default":
			continue
		case "name":
			entry.Value = t.substitute(t.Configuration.SubApplications.Name, match)
		case "paths":
			hasPaths = true
			entry.Value = t.substituteValue(entry.Value, match)
		default:
			entry.Value = t.substituteValue(entry.Value, match)
		}
		item = append(item, entry)
	}
	if !hasPaths {
		item = append(item, yaml.MapItem{Key: "paths", Value: []interface{}{match.Folder}})
	}
	if own := t.Own(match.Folder); own != nil {
		item = mergeOptions(item, t.substituteValue(own, match).(yaml.MapSlice))
	}
	return item
}

func (t *ApplicationTemplate) substituteValue(value interface{}, match SubApplicationMatch) interface{} {
	switch v := value.(type) {
	case string:
		return t.substitute(v, match)
	case yaml.MapSlice:
		result := make(yaml.MapSlice, len(v))
		for i, item := range v {
			result[i] = yaml.MapItem{Key: item.Key, Value: t.substituteValue(item.Value, match)}
		}
		return result
	case map[interface{}]interface{}:
		result, _ := asMapSlice(v)
		return t.substituteValue(result, match)
	case []interface{}:
		result := make([]interface{}, len(v))
		for i, item := range v {
			result[i] = t.substituteValue(item, match)
		}
		return result
	}
	return value
}

// asMapSlice is a mapping as a MapSlice (its keys in order)
func asMapSlice(value interface{}) (yaml.MapSlice, bool) {
	switch v := value.(type) {
	case yaml.MapSlice:
		return v, true
	case map[interface{}]interface{}:
		keys := make([]string, 0, len(v))
		byKey := map[string]interface{}{}
		for key, item := range v {
			k := fmt.Sprint(key)
			keys = append(keys, k)
			byKey[k] = item
		}
		sort.Strings(keys)
		result := yaml.MapSlice{}
		for _, key := range keys {
			result = append(result, yaml.MapItem{Key: key, Value: byKey[key]})
		}
		return result, true
	}
	return nil, false
}

// mergeOptions is over on under: mappings key by key, anything else replaced
func mergeOptions(under yaml.MapSlice, over yaml.MapSlice) yaml.MapSlice {
	result := append(yaml.MapSlice{}, under...)
	for _, item := range over {
		index := slices.IndexFunc(result, func(existing yaml.MapItem) bool { return fmt.Sprint(existing.Key) == fmt.Sprint(item.Key) })
		if index < 0 {
			result = append(result, item)
			continue
		}
		below, belowIsMapping := asMapSlice(result[index].Value)
		above, aboveIsMapping := asMapSlice(item.Value)
		if belowIsMapping && aboveIsMapping {
			result[index].Value = mergeOptions(below, above)
		} else {
			result[index].Value = item.Value
		}
	}
	return result
}

// Build is the configuration of the sub-application of a match, as Polo builds an application,
// with the problems that don't prevent it
func (t *ApplicationTemplate) Build(match SubApplicationMatch, builder *ApplicationBuilder) (*ApplicationConfiguration, []string, error) {
	content, err := yaml.Marshal(t.Expand(match))
	if err != nil {
		return nil, nil, err
	}
	warnings := []string{}
	var conf ApplicationConfiguration
	if err := yaml.Unmarshal(content, &conf); err != nil {
		var typeErr *yaml.TypeError
		if !errors.As(err, &typeErr) {
			return nil, nil, err
		}
		for _, e := range typeErr.Errors {
			warnings = append(warnings, withoutLine(e)+" (ignored)")
		}
	}
	built, err := builder.BuildConfiguration(&conf)
	if err != nil {
		return nil, warnings, err
	}
	built.Template = t.Name
	built.Folder = match.Folder
	return built, append(warnings, built.Warnings...), nil
}

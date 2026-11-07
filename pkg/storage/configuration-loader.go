package storage

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"

	"github.com/wufe/polo/pkg/logging"
	"github.com/wufe/polo/pkg/models"
	"github.com/wufe/polo/pkg/utils"
	"gopkg.in/yaml.v2"
)

// Injected at compile time
var configurationFolder string

const mainServerPort = 8888
const mainServerHost = "0.0.0.0"
const integrationsServerPort = 8889
const integrationsServerHost = "0.0.0.0"

// DefaultMaxConcurrentSessions is global.max_concurrent_sessions when the file leaves it out
const DefaultMaxConcurrentSessions = 10

func LoadConfigurations(environment utils.Environment, applicationBuilder *models.ApplicationBuilder, logger logging.Logger) (*models.RootConfiguration, []*models.Application) {

	logger.Infof("Looking for configuration in folder: %s", configurationFolder)

	files := []string{}

	// Try get yaml files from configuration folder first
	if configurationFolder != "" {
		files = append(files, getYamlFiles(configurationFolder, logger)...)
	}

	executableFolder := environment.GetExecutableFolder()

	logger.Infof("Looking for configuration in folder: %s", executableFolder)

	// Then try with yaml files in the executable folder
	files = append(files, getYamlFiles(executableFolder, logger)...)

	return unmarshalConfigurations(uniqueFiles(files), applicationBuilder, logger, environment)

}

// getYamlFiles are the files of a folder ending in .yml or .yaml, in alphabetical order
func getYamlFiles(root string, logger logging.Logger) []string {
	files := []string{}

	entries, err := os.ReadDir(root)
	if err != nil {
		logger.Warnln("Error reading from directory", err)
		return []string{}
	}
	for _, entry := range entries {
		name := entry.Name()
		if !entry.IsDir() && (strings.HasSuffix(name, ".yml") || strings.HasSuffix(name, ".yaml")) {
			abs, err := filepath.Abs(filepath.Join(root, name))
			if err != nil {
				logger.Fatalln("Error resolving configuration file", err)
			} else {
				files = append(files, abs)
			}
		}
	}

	return files
}

// uniqueFiles leaves out the files listed already: the two folders may be one (POLO_CWD set to
// the configuration folder), or a link leads to a file of the other, whose applications would
// then be loaded twice
func uniqueFiles(files []string) []string {
	seen := map[string]bool{}
	unique := []string{}
	for _, file := range files {
		key := file
		if resolved, err := filepath.EvalSymlinks(file); err == nil {
			key = resolved
		}
		if seen[key] {
			continue
		}
		seen[key] = true
		unique = append(unique, file)
	}
	return unique
}

func unmarshalConfigurations(files []string, applicationBuilder *models.ApplicationBuilder, logger logging.Logger, environment utils.Environment) (*models.RootConfiguration, []*models.Application) {
	rootConfiguration := &models.RootConfiguration{
		ApplicationConfigurations: []*models.ApplicationConfiguration{},
	}
	applications := []*models.Application{}
	// The files with a global section: the last one read replaces the others whole
	globalFiles := []string{}
	for _, file := range files {
		logger.Infof("Found configuration file %s", file)
		root, err := UnmarshalConfiguration(file, applicationBuilder, logger)
		if errors.Is(err, ErrNotAConfiguration) {
			continue
		}
		rootConfiguration.Files = append(rootConfiguration.Files, file)
		if err != nil {
			continue
		}
		if !reflect.DeepEqual(root.Global, models.GlobalConfiguration{}) {
			rootConfiguration.Global = root.Global
			globalFiles = append(globalFiles, file)
		}
		if root.ApplicationConfigurations != nil {
			for _, conf := range root.ApplicationConfigurations {

				builtApplication, err := applicationBuilder.Build(conf, file)
				if err != nil {
					logger.Errorf("Configuration file %s: application %s left out: %s", file, conf.Name, err.Error())
				} else {
					applications = append(applications, builtApplication)
				}
			}
		}
	}

	if len(globalFiles) > 0 {
		rootConfiguration.GlobalFile = globalFiles[len(globalFiles)-1]
	}
	if len(globalFiles) > 1 {
		logger.Warnf("global: is in %d files (%s): it does not merge, the last one read (%s) replaces the others whole",
			len(globalFiles), strings.Join(globalFiles, ", "), globalFiles[len(globalFiles)-1])
	}

	// A host has one main application: the first one that lists it in default_hosts
	owners := map[string]string{}
	for _, application := range applications {
		conf := application.GetConfiguration()
		for _, host := range conf.DefaultHosts {
			if owner, ok := owners[host]; ok {
				logger.Warnf("Application %s: %s is a default host of %s already (ignored)", conf.Name, host, owner)
				continue
			}
			owners[host] = conf.Name
		}
	}

	// A relative sessions folder is in Polo's folder (POLO_CWD, else the executable's), with the
	// default one and polo.db: the working directory is / under launchd. Not in the folder of the
	// file that sets it, which may be /etc/polo, read-only in the image and in the Helm chart
	if folder := rootConfiguration.Global.SessionsFolder; folder != "" && !filepath.IsAbs(folder) {
		rootConfiguration.Global.SessionsFolder = sessionsFolder(folder, environment.GetExecutableFolder(), logger)
	}
	ApplyGlobalDefaults(&rootConfiguration.Global, environment.GetExecutableFolder())

	return rootConfiguration, applications
}

// ApplyGlobalDefaults fills what the global section leaves out; folder is Polo's (POLO_CWD, else
// the executable's)
func ApplyGlobalDefaults(global *models.GlobalConfiguration, folder string) {
	if global.Port == 0 {
		global.Port = mainServerPort
	}
	if global.Host == "" {
		global.Host = mainServerHost
	}
	if global.PublicURL == "" {
		scheme := "http"
		if global.Port == 443 {
			scheme = "https"
		}
		global.PublicURL = fmt.Sprintf("%s://127.0.0.1:%d", scheme, global.Port)
	}
	if global.SessionsFolder == "" {
		global.SessionsFolder = filepath.Join(folder, ".sessions")
	} else if !filepath.IsAbs(global.SessionsFolder) {
		global.SessionsFolder = filepath.Join(folder, global.SessionsFolder)
	}
	if global.MaxConcurrentSessions == 0 {
		global.MaxConcurrentSessions = DefaultMaxConcurrentSessions
	}
	if global.Integrations.Server.Host == "" {
		global.Integrations.Server.Host = integrationsServerHost
	}
	if global.Integrations.Server.Port == 0 {
		global.Integrations.Server.Port = integrationsServerPort
	}
	if global.Integrations.Server.PublicURL == "" {
		scheme := "http"
		if global.Integrations.Server.Port == 443 {
			scheme = "https"
		}
		global.Integrations.Server.PublicURL = fmt.Sprintf("%s://127.0.0.1:%d", scheme, global.Integrations.Server.Port)
	}
}

// UnmarshalConfiguration reads a configuration file, logging what is wrong with it
func UnmarshalConfiguration(file string, applicationBuilder *models.ApplicationBuilder, logger logging.Logger) (models.RootConfiguration, error) {
	root, warnings, invalid, err := ReadConfiguration(file, applicationBuilder)
	if errors.Is(err, ErrNotAConfiguration) {
		logger.Infof("Skipped %s: it has neither global: nor applications: (not a configuration of Polo)", file)
		return root, err
	}
	for _, warning := range warnings {
		logger.Warnf("Configuration file %s: %s", file, warning)
	}
	for _, application := range invalid {
		logger.Errorf("Configuration file %s: %s", file, application.Error())
	}
	if err != nil {
		logger.Errorf("Error in configuration file %s: %s", file, err.Error())
	}
	return root, err
}

// ErrNotAConfiguration is a YAML file with neither global: nor applications: at its top level,
// which Polo skips: the folders it reads may hold other YAML files (pnpm-lock.yaml, a compose file)
var ErrNotAConfiguration = errors.New("neither global: nor applications: (not a configuration of Polo)")

// InvalidApplicationError is an application of a configuration file that fails validation
// (no name, no remote, no start command…): it is left out, the rest of its file loads
type InvalidApplicationError struct {
	// Name is the name of the application, or its position in the file when it has none (#2)
	Name string
	Err  error
}

func (e *InvalidApplicationError) Error() string {
	return fmt.Sprintf("application %s left out: %s", e.Name, e.Err.Error())
}

func (e *InvalidApplicationError) Unwrap() error {
	return e.Err
}

// ReadConfiguration reads a configuration file and builds its application configurations.
// It returns the problems that don't prevent the configuration from loading as warnings, and
// the applications that fail validation as invalid (InvalidApplicationError): those are left
// out of the configuration, whose global section and other applications still load. err is
// for a file that cannot be read or parsed at all.
func ReadConfiguration(file string, applicationBuilder *models.ApplicationBuilder) (root models.RootConfiguration, warnings []string, invalid []error, err error) {
	content, err := os.ReadFile(file)
	if err != nil {
		return models.RootConfiguration{}, nil, nil, fmt.Errorf("could not read the file: %w", err)
	}
	return ReadConfigurationContent(content, applicationBuilder)
}

// ReadConfigurationContent is ReadConfiguration of the contents of a file
func ReadConfigurationContent(content []byte, applicationBuilder *models.ApplicationBuilder) (root models.RootConfiguration, warnings []string, invalid []error, err error) {
	var top yaml.MapSlice
	if yaml.Unmarshal(content, &top) == nil && !hasKey(top, "global", "applications") {
		return models.RootConfiguration{}, nil, nil, ErrNotAConfiguration
	}
	root, warnings, err = ParseConfiguration(content)
	if err != nil {
		return models.RootConfiguration{}, warnings, nil, err
	}
	// The applications as written: a template makes its sub-applications from them
	var items struct {
		Applications []yaml.MapSlice `yaml:"applications"`
	}
	yaml.Unmarshal(content, &items)
	valid := make([]*models.ApplicationConfiguration, 0, len(root.ApplicationConfigurations))
	for i, c := range root.ApplicationConfigurations {
		if c == nil {
			invalid = append(invalid, &InvalidApplicationError{Name: fmt.Sprintf("#%d", i+1), Err: errors.New("empty item of applications")})
			continue
		}
		name := c.Name
		if name == "" {
			name = fmt.Sprintf("#%d", i+1)
		}
		if c.SubApplications != nil {
			var item yaml.MapSlice
			if i < len(items.Applications) {
				item = items.Applications[i]
			}
			template, err := models.NewApplicationTemplate(c, item, applicationBuilder)
			if err != nil {
				invalid = append(invalid, &InvalidApplicationError{Name: name, Err: err})
				continue
			}
			for _, warning := range template.Warnings {
				warnings = append(warnings, fmt.Sprintf("application %s: %s", name, warning))
			}
			root.Templates = append(root.Templates, template)
			continue
		}
		built, err := applicationBuilder.BuildConfiguration(c)
		if err != nil {
			invalid = append(invalid, &InvalidApplicationError{Name: name, Err: err})
			continue
		}
		for _, warning := range built.Warnings {
			warnings = append(warnings, fmt.Sprintf("application %s: %s", name, warning))
		}
		valid = append(valid, built)
	}
	if root.ApplicationConfigurations != nil {
		root.ApplicationConfigurations = valid
	}

	return root, warnings, invalid, nil
}

func hasKey(mapping yaml.MapSlice, keys ...string) bool {
	for _, item := range mapping {
		if key, ok := item.Key.(string); ok && slices.Contains(keys, key) {
			return true
		}
	}
	return false
}

// ParseConfiguration decodes the YAML of a configuration file.
// Syntax errors are returned as errors. Values of the wrong type are skipped, as before,
// and unknown or repeated keys are ignored: both are returned as warnings, since a
// misspelled key (healthcheck.enabled, retry_timeout) silently did nothing.
func ParseConfiguration(content []byte) (models.RootConfiguration, []string, error) {
	warnings := []string{}

	var root models.RootConfiguration
	err := yaml.Unmarshal(content, &root)
	var typeErr *yaml.TypeError
	if err != nil && !errors.As(err, &typeErr) {
		return models.RootConfiguration{}, warnings, err
	}
	reported := map[string]bool{}
	if typeErr != nil {
		for _, e := range typeErr.Errors {
			reported[e] = true
			warnings = append(warnings, e+" (ignored)")
		}
	}

	var strict models.RootConfiguration
	if err := yaml.UnmarshalStrict(content, &strict); err != nil && errors.As(err, &typeErr) {
		for _, e := range typeErr.Errors {
			if !reported[e] {
				warnings = append(warnings, e+" (ignored)")
			}
		}
	}

	return root, warnings, nil
}

// sessionsFolder resolves a relative sessions_folder in Polo's folder. Polo before v2 resolved it
// in the working directory: a folder it left there, with nothing yet in Polo's folder, stays in
// use (its clones and sessions are not lost), with a warning saying how to move it
func sessionsFolder(relative string, poloFolder string, logger logging.Logger) string {
	resolved := filepath.Join(poloFolder, relative)
	workingDirectory, err := os.Getwd()
	if err != nil {
		return resolved
	}
	before := filepath.Join(workingDirectory, relative)
	if before == resolved || isFolder(resolved) || !isFolder(before) {
		return resolved
	}
	logger.Warnf("sessions_folder %q: using %s, where Polo before v2 put it (the working directory); "+
		"move it to %s, or set sessions_folder to %s, before this warning goes", relative, before, resolved, before)
	return before
}

func isFolder(path string) bool {
	info, err := os.Stat(path)
	return err == nil && info.IsDir()
}

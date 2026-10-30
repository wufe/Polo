package storage

import (
	"errors"
	"fmt"
	"io/ioutil"
	"os"
	"path/filepath"
	"reflect"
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

	return unmarshalConfigurations(files, applicationBuilder, logger, environment)

}

func getYamlFiles(root string, logger logging.Logger) []string {
	files := []string{}

	fileInfos, err := ioutil.ReadDir(root)
	if err != nil {
		logger.Warnln("Error reading from directory", err)
		return []string{}
	}
	for _, info := range fileInfos {
		if !info.IsDir() && strings.HasSuffix(info.Name(), ".yml") {
			abs, err := filepath.Abs(filepath.Join(root, info.Name()))
			if err != nil {
				logger.Fatalln("Error resolving configuration file", err)
			} else {
				files = append(files, abs)
			}
		}
	}

	return files
}

func unmarshalConfigurations(files []string, applicationBuilder *models.ApplicationBuilder, logger logging.Logger, environment utils.Environment) (*models.RootConfiguration, []*models.Application) {
	rootConfiguration := &models.RootConfiguration{
		ApplicationConfigurations: []*models.ApplicationConfiguration{},
	}
	applications := []*models.Application{}
	for _, file := range files {
		logger.Infof("Found configuration file %s", file)
		root, err := UnmarshalConfiguration(file, applicationBuilder, logger)
		if err != nil {
			continue
		}
		if !reflect.DeepEqual(root.Global, models.GlobalConfiguration{}) {
			rootConfiguration.Global = root.Global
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

	// Default global configurations
	if rootConfiguration.Global.Port == 0 {
		rootConfiguration.Global.Port = mainServerPort
	}

	if rootConfiguration.Global.Host == "" {
		rootConfiguration.Global.Host = mainServerHost
	}

	if rootConfiguration.Global.PublicURL == "" {
		scheme := "http"
		if rootConfiguration.Global.Port == 443 {
			scheme = "https"
		}
		rootConfiguration.Global.PublicURL = fmt.Sprintf("%s://127.0.0.1:%d", scheme, rootConfiguration.Global.Port)
	}

	if rootConfiguration.Global.SessionsFolder == "" {
		rootConfiguration.Global.SessionsFolder = filepath.Join(environment.GetExecutableFolder(), ".sessions")
	}

	if rootConfiguration.Global.MaxConcurrentSessions == 0 {
		rootConfiguration.Global.MaxConcurrentSessions = 10
	}

	if rootConfiguration.Global.Integrations.Server.Host == "" {
		rootConfiguration.Global.Integrations.Server.Host = integrationsServerHost
	}

	if rootConfiguration.Global.Integrations.Server.Port == 0 {
		rootConfiguration.Global.Integrations.Server.Port = integrationsServerPort
	}

	if rootConfiguration.Global.Integrations.Server.PublicURL == "" {
		scheme := "http"
		if rootConfiguration.Global.Integrations.Server.Port == 443 {
			scheme = "https"
		}
		rootConfiguration.Global.Integrations.Server.PublicURL = fmt.Sprintf("%s://127.0.0.1:%d", scheme, rootConfiguration.Global.Integrations.Server.Port)
	}

	return rootConfiguration, applications
}

// UnmarshalConfiguration reads a configuration file, logging what is wrong with it
func UnmarshalConfiguration(file string, applicationBuilder *models.ApplicationBuilder, logger logging.Logger) (models.RootConfiguration, error) {
	root, warnings, invalid, err := ReadConfiguration(file, applicationBuilder)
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

	root, warnings, err = ParseConfiguration(content)
	if err != nil {
		return models.RootConfiguration{}, warnings, nil, err
	}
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

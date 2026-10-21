package routing

import (
	"fmt"
	"net/http"
	"net/url"
	"strings"

	"github.com/wufe/polo/pkg/logging"
	"github.com/wufe/polo/pkg/models"
)

// ForwardRules defines a set of rules applied to a proxied request
// A ruleset is composed of change to http headers and url rewrites.
type ForwardRules func(w http.ResponseWriter, r *http.Request) (http.ResponseWriter, *http.Request)

// BuildDefaultForwardRules builds the rule set given the application configuration
func BuildDefaultForwardRules(conf *models.ApplicationConfiguration, variables models.Variables, log logging.Logger) (ForwardRules, error) {

	target := conf.Target
	target = variables.ApplyTo(target)

	url, err := url.Parse(target)
	if err != nil {
		return nil, err
	}
	return (func(w http.ResponseWriter, r *http.Request) (http.ResponseWriter, *http.Request) {
		r.URL.Host = url.Host
		r.URL.Scheme = url.Scheme
		if !conf.KeepsHost() {
			r.Host = url.Host
		}

		if conf.Host != "" {
			r.Header.Add("Host", conf.Host)
			r.Host = conf.Host
		}

		err := conf.Headers.ApplyTo(r)
		if err != nil {
			log.Errorf("Error applying headers to the request: %s", err.Error())
		}

		return w, r
	}), nil
}

func BuildForwardRules(r *http.Request, pattern models.CompiledForwardPattern, conf *models.ApplicationConfiguration, variables models.Variables, log logging.Logger) (ForwardRules, error) {
	defaultTarget := conf.Target
	defaultTarget = variables.ApplyTo(defaultTarget)
	defaultTo, err := url.Parse(defaultTarget)
	if err != nil {
		return nil, err
	}

	path := r.URL.Path
	if r.URL.RawQuery != "" {
		path += "?" + r.URL.RawQuery
	}

	matches := pattern.Pattern.FindStringSubmatch(path)
	log.Traceln("Matching additional forward rule")

	target := pattern.Forward.To
	for index, match := range matches {
		target = strings.ReplaceAll(target, fmt.Sprintf("$%d", index), match)
	}
	target = variables.ApplyTo(target)

	to, err := url.Parse(target)
	if err != nil {
		return nil, err
	}

	return func(w http.ResponseWriter, r *http.Request) (http.ResponseWriter, *http.Request) {
		host := r.Host

		if to.IsAbs() {
			r.URL = to
			r.Host = to.Host
		} else {
			r.URL = defaultTo
			r.URL.Host = defaultTo.Host
			r.URL.Scheme = defaultTo.Scheme
			r.Host = defaultTo.Host
			r.URL.Path = to.Path
			r.URL.RawQuery = to.RawQuery
		}

		if pattern.Forward.Host != "" {
			r.Header.Add("Host", pattern.Forward.Host)
			r.Host = pattern.Forward.Host
		} else if conf.KeepsHost() {
			r.Host = host
		}

		err := pattern.Forward.Headers.ApplyTo(r)
		if err != nil {
			log.Errorf("Error applying headers to the request: %s", err.Error())
		}

		return w, r
	}, nil
}

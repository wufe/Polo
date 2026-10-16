package models

import (
	"regexp"
	"sync"
)

// compiledPatterns caches the regular expressions found in configurations
// (branches[].test, forwards[].pattern, helper.injection.only),
// which are matched on every request and every fetch.
var compiledPatterns sync.Map

// compilePattern compiles pattern once and returns the cached result afterwards
func compilePattern(pattern string) (*regexp.Regexp, error) {
	if re, ok := compiledPatterns.Load(pattern); ok {
		return re.(*regexp.Regexp), nil
	}
	re, err := regexp.Compile(pattern)
	if err != nil {
		return nil, err
	}
	compiledPatterns.Store(pattern, re)
	return re, nil
}

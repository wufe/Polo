package storage

import (
	"fmt"
	"strings"

	"gopkg.in/yaml.v3"
)

// RemoveConfiguredUser removes the user with that name (without regard to case) from
// global.auth.users of a configuration file, and the list when it is left empty (see
// EditConfiguration)
func RemoveConfiguredUser(file string, name string) error {
	return EditConfiguration(file, func(root *yaml.Node) error {
		auth := mappingValue(mappingValue(root, "global"), "auth")
		users := mappingValue(auth, "users")
		if users == nil || users.Kind != yaml.SequenceNode {
			return fmt.Errorf("no global.auth.users in %s", file)
		}
		kept := []*yaml.Node{}
		for _, user := range users.Content {
			if value := mappingValue(user, "name"); value != nil && strings.EqualFold(value.Value, name) {
				continue
			}
			kept = append(kept, user)
		}
		if len(kept) == len(users.Content) {
			return fmt.Errorf("%s is not in global.auth.users of %s", name, file)
		}
		users.Content = kept
		if len(kept) == 0 {
			removeKey(auth, "users")
		}
		return nil
	})
}

// mappingValue is the value of a key of a mapping node; nil when there is none
func mappingValue(mapping *yaml.Node, key string) *yaml.Node {
	if mapping == nil || mapping.Kind != yaml.MappingNode {
		return nil
	}
	for i := 0; i+1 < len(mapping.Content); i += 2 {
		if mapping.Content[i].Value == key {
			return mapping.Content[i+1]
		}
	}
	return nil
}

// removeKey removes a key, and its value, from a mapping node
func removeKey(mapping *yaml.Node, key string) {
	for i := 0; i+1 < len(mapping.Content); i += 2 {
		if mapping.Content[i].Value == key {
			mapping.Content = append(mapping.Content[:i], mapping.Content[i+2:]...)
			return
		}
	}
}

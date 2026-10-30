package storage

import (
	"bytes"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"gopkg.in/yaml.v3"
)

// RemoveConfiguredUser removes the user with that name (without regard to case) from
// global.auth.users of a configuration file, and the list when it is left empty. The rest of
// the file stays, comments included, though yaml writes it in its own layout. The file is
// replaced whole (through a link, the file it leads to).
func RemoveConfiguredUser(file string, name string) error {
	if target, err := filepath.EvalSymlinks(file); err == nil {
		file = target
	}
	info, err := os.Stat(file)
	if err != nil {
		return err
	}
	content, err := os.ReadFile(file)
	if err != nil {
		return err
	}
	var document yaml.Node
	if err := yaml.Unmarshal(content, &document); err != nil {
		return err
	}
	if len(document.Content) == 0 {
		return errors.New("an empty file")
	}
	auth := mappingValue(mappingValue(document.Content[0], "global"), "auth")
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

	var out bytes.Buffer
	encoder := yaml.NewEncoder(&out)
	encoder.SetIndent(2)
	if err := encoder.Encode(&document); err != nil {
		return err
	}
	encoder.Close()
	temporary, err := os.CreateTemp(filepath.Dir(file), "."+filepath.Base(file)+".*")
	if err != nil {
		return err
	}
	defer os.Remove(temporary.Name())
	if _, err := temporary.Write(out.Bytes()); err != nil {
		temporary.Close()
		return err
	}
	if err := temporary.Close(); err != nil {
		return err
	}
	if err := os.Chmod(temporary.Name(), info.Mode().Perm()); err != nil {
		return err
	}
	return os.Rename(temporary.Name(), file)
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

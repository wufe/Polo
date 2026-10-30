package storage

import (
	"bytes"
	"errors"
	"fmt"
	"os"
	"path/filepath"

	"gopkg.in/yaml.v3"
)

// Polo edits its configuration files as yaml.v3 nodes: what it does not change stays, comments
// included, though yaml writes the file in its own layout (two spaces). A file is replaced whole
// (through a link, the file it leads to), so that Polo, which reads the files again every 2
// seconds, never reads half of one.

// EditConfiguration reads a configuration file, lets edit change its document, and writes it
// back; nothing is written when edit fails
func EditConfiguration(file string, edit func(document *yaml.Node) error) error {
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
		document = yaml.Node{Kind: yaml.DocumentNode, Content: []*yaml.Node{{Kind: yaml.MappingNode, Tag: "!!map"}}}
	}
	if err := edit(document.Content[0]); err != nil {
		return err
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

// ErrNoApplication is an application a file does not have
var ErrNoApplication = errors.New("no application of that name in the file")

// ApplicationNode is the mapping of the application with that name in a document's applications
func ApplicationNode(root *yaml.Node, name string) (*yaml.Node, error) {
	applications := mappingValue(root, "applications")
	if applications == nil || applications.Kind != yaml.SequenceNode {
		return nil, ErrNoApplication
	}
	for _, application := range applications.Content {
		if value := mappingValue(application, "name"); value != nil && value.Value == name {
			return application, nil
		}
	}
	return nil, ErrNoApplication
}

// SetPath sets the value at a path of keys under a mapping, making the mappings on the way
func SetPath(mapping *yaml.Node, path []string, value *yaml.Node) error {
	for i, key := range path {
		if mapping.Kind != yaml.MappingNode {
			return fmt.Errorf("%s is not a mapping", key)
		}
		existing := mappingValue(mapping, key)
		if i == len(path)-1 {
			if existing != nil {
				*existing = *value
				return nil
			}
			mapping.Content = append(mapping.Content, &yaml.Node{Kind: yaml.ScalarNode, Tag: "!!str", Value: key}, value)
			return nil
		}
		if existing == nil {
			existing = &yaml.Node{Kind: yaml.MappingNode, Tag: "!!map"}
			mapping.Content = append(mapping.Content, &yaml.Node{Kind: yaml.ScalarNode, Tag: "!!str", Value: key}, existing)
		}
		mapping = existing
	}
	return nil
}

// DeletePath removes the value at a path of keys under a mapping, and the mappings it leaves
// empty on the way
func DeletePath(mapping *yaml.Node, path []string) {
	if mapping == nil || mapping.Kind != yaml.MappingNode || len(path) == 0 {
		return
	}
	if len(path) == 1 {
		removeKey(mapping, path[0])
		return
	}
	child := mappingValue(mapping, path[0])
	DeletePath(child, path[1:])
	if child != nil && child.Kind == yaml.MappingNode && len(child.Content) == 0 {
		removeKey(mapping, path[0])
	}
}

// StringList is a yaml flow list of strings: [use, watch]
func StringList(values []string) *yaml.Node {
	list := &yaml.Node{Kind: yaml.SequenceNode, Tag: "!!seq", Style: yaml.FlowStyle}
	for _, value := range values {
		list.Content = append(list.Content, &yaml.Node{Kind: yaml.ScalarNode, Tag: "!!str", Value: value})
	}
	return list
}

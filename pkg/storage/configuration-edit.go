package storage

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sync"

	"gopkg.in/yaml.v3"
)

// Polo edits its configuration files as yaml.v3 nodes: what it does not change stays, comments
// included, though yaml writes the file in its own layout (two spaces). A file is replaced whole
// (through a link, the file it leads to), so that Polo, which reads the files again every 2
// seconds, never reads half of one.

// EditConfiguration reads a configuration file, lets edit change its document, and writes it
// back; nothing is written when edit fails
func EditConfiguration(file string, edit func(document *yaml.Node) error) error {
	return ChangeConfiguration(file, ConfigurationChange{Edit: edit})
}

// ConfigurationChange is a change of a configuration file
type ConfigurationChange struct {
	// Version, when set, is the version of the file the change was made on (ConfigurationVersion):
	// a file changed since then is left as it is (ErrConfigurationChanged)
	Version string
	// Edit changes the document's top mapping
	Edit func(document *yaml.Node) error
	// Check, when set, may refuse the file as Edit leaves it, before it is written
	Check func(content []byte) error
}

// ErrConfigurationChanged is a change made on a version of the file that is not the one there
var ErrConfigurationChanged = errors.New("the file changed since it was read: read it again")

// The changes of the files, one at a time: each reads what the one before wrote
var editing sync.Mutex

// ConfigurationVersion tells the contents of a file apart
func ConfigurationVersion(content []byte) string {
	sum := sha256.Sum256(content)
	return hex.EncodeToString(sum[:8])
}

// ParseDocument is the YAML document of a file, whose top is a mapping (an empty one for an
// empty file)
func ParseDocument(content []byte) (*yaml.Node, error) {
	var document yaml.Node
	if err := yaml.Unmarshal(content, &document); err != nil {
		return nil, err
	}
	if len(document.Content) == 0 {
		return &yaml.Node{Kind: yaml.DocumentNode, Content: []*yaml.Node{{Kind: yaml.MappingNode, Tag: "!!map"}}}, nil
	}
	if document.Content[0].Kind != yaml.MappingNode {
		return nil, errors.New("the file is not a mapping (global:, applications:)")
	}
	return &document, nil
}

// EncodeNode writes a node (a document, or a part of one) as Polo writes its files
func EncodeNode(node *yaml.Node) ([]byte, error) {
	var out bytes.Buffer
	encoder := yaml.NewEncoder(&out)
	encoder.SetIndent(2)
	if err := encoder.Encode(node); err != nil {
		return nil, err
	}
	if err := encoder.Close(); err != nil {
		return nil, err
	}
	return out.Bytes(), nil
}

// ChangeConfiguration reads a configuration file, lets the change edit its document, and writes
// it back; nothing is written when the edit or the check fails
func ChangeConfiguration(file string, change ConfigurationChange) error {
	editing.Lock()
	defer editing.Unlock()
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
	if change.Version != "" && change.Version != ConfigurationVersion(content) {
		return ErrConfigurationChanged
	}
	document, err := ParseDocument(content)
	if err != nil {
		return err
	}
	if err := change.Edit(document.Content[0]); err != nil {
		return err
	}
	out, err := EncodeNode(document)
	if err != nil {
		return err
	}
	if change.Check != nil {
		if err := change.Check(out); err != nil {
			return err
		}
	}
	temporary, err := os.CreateTemp(filepath.Dir(file), "."+filepath.Base(file)+".*")
	if err != nil {
		return err
	}
	defer os.Remove(temporary.Name())
	if _, err := temporary.Write(out); err != nil {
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

// MappingValue is the value of a key of a mapping (nil when it is not set)
func MappingValue(mapping *yaml.Node, key string) *yaml.Node {
	return mappingValue(mapping, key)
}

// ApplicationNodes are the items of a document's applications
func ApplicationNodes(root *yaml.Node) []*yaml.Node {
	applications := mappingValue(root, "applications")
	if applications == nil || applications.Kind != yaml.SequenceNode {
		return nil
	}
	return applications.Content
}

// ApplicationName is the name an application's mapping says ("" without one)
func ApplicationName(application *yaml.Node) string {
	if name := mappingValue(application, "name"); name != nil && name.Kind == yaml.ScalarNode {
		return name.Value
	}
	return ""
}

// AddApplication appends an application to a document's applications, making the list if needed
func AddApplication(root *yaml.Node, application *yaml.Node) error {
	applications := mappingValue(root, "applications")
	if applications == nil || isNull(applications) {
		return SetPath(root, []string{"applications"}, &yaml.Node{Kind: yaml.SequenceNode, Tag: "!!seq", Content: []*yaml.Node{application}})
	}
	if applications.Kind != yaml.SequenceNode {
		return errors.New("applications is not a list")
	}
	applications.Content = append(applications.Content, application)
	return nil
}

// Mapping is the mapping under a key of a mapping, made when the key is not set
func Mapping(parent *yaml.Node, key string) (*yaml.Node, error) {
	node := mappingValue(parent, key)
	if node == nil || isNull(node) {
		node = &yaml.Node{Kind: yaml.MappingNode, Tag: "!!map"}
		return node, SetPath(parent, []string{key}, node)
	}
	if node.Kind != yaml.MappingNode {
		return nil, fmt.Errorf("%s is not a mapping", key)
	}
	return node, nil
}

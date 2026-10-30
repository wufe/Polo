package storage

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"reflect"
	"strconv"
	"strings"
	"time"

	"github.com/wufe/polo/pkg/utils"
	"gopkg.in/yaml.v3"
)

// The administration changes a configuration with a JSON Patch (RFC 6902) on the yaml.v3 nodes of
// a mapping (an application, or global), so that what it does not change stays as written. Two
// differences from the RFC, for a configuration whose keys may be left to their defaults: add and
// replace both set a key of a mapping, making the mappings missing on the way, and remove leaves
// nothing to do for a key that is not set (and removes the mappings it leaves empty).

// PatchOperation is an operation of a JSON Patch: add, remove, replace, move, copy or test, at
// JSON Pointers (RFC 6901) under the mapping patched
type PatchOperation struct {
	Op    string          `json:"op"`
	Path  string          `json:"path"`
	From  string          `json:"from,omitempty"`
	Value json.RawMessage `json:"value,omitempty"`
}

// PatchError is an operation that cannot apply: the request is wrong, not the file
type PatchError struct {
	Index int
	Err   error
}

func (e *PatchError) Error() string {
	return fmt.Sprintf("operation %d: %s", e.Index, e.Err.Error())
}

func (e *PatchError) Unwrap() error {
	return e.Err
}

// ApplyPatch applies the operations in order to a mapping; it stops at the first that fails,
// leaving the mapping half changed (EditConfiguration then writes nothing)
func ApplyPatch(mapping *yaml.Node, operations []PatchOperation) error {
	for i, operation := range operations {
		if err := applyOperation(mapping, operation); err != nil {
			return &PatchError{Index: i, Err: err}
		}
	}
	return nil
}

func applyOperation(mapping *yaml.Node, operation PatchOperation) error {
	path, err := ParsePointer(operation.Path)
	if err != nil {
		return err
	}
	switch operation.Op {
	case "add", "replace":
		if len(operation.Value) == 0 {
			return fmt.Errorf("%s %s: no value", operation.Op, operation.Path)
		}
		value, err := JSONNode(operation.Value)
		if err != nil {
			return fmt.Errorf("%s %s: %w", operation.Op, operation.Path, err)
		}
		return addAt(mapping, path, value, operation.Op == "replace")
	case "remove":
		return removeAt(mapping, path)
	case "move", "copy":
		from, err := ParsePointer(operation.From)
		if err != nil {
			return err
		}
		value, err := nodeAt(mapping, from)
		if err != nil {
			return fmt.Errorf("%s from %s: %w", operation.Op, operation.From, err)
		}
		if operation.Op == "move" {
			if len(path) > len(from) && reflect.DeepEqual(path[:len(from)], from) {
				return fmt.Errorf("move %s into itself", operation.From)
			}
			if err := removeAt(mapping, from); err != nil {
				return err
			}
		} else {
			value = copyNode(value)
		}
		return addAt(mapping, path, value, false)
	case "test":
		node, err := nodeAt(mapping, path)
		if err != nil {
			return fmt.Errorf("test %s: %w", operation.Path, err)
		}
		var expected any
		if err := json.Unmarshal(operation.Value, &expected); err != nil {
			return fmt.Errorf("test %s: %w", operation.Path, err)
		}
		actual, err := NodeValue(node)
		if err != nil {
			return err
		}
		if !reflect.DeepEqual(normalizeJSON(actual), expected) {
			return fmt.Errorf("test %s: the value differs", operation.Path)
		}
		return nil
	default:
		return fmt.Errorf("unknown operation %q (add, remove, replace, move, copy, test)", operation.Op)
	}
}

// ParsePointer splits a JSON Pointer in its keys: /healthcheck/url, /branches/0/test
func ParsePointer(pointer string) ([]string, error) {
	if pointer == "" {
		return nil, errors.New("the whole of it cannot be changed: name a key")
	}
	if !strings.HasPrefix(pointer, "/") {
		return nil, fmt.Errorf("%q is not a JSON Pointer (/key/0/key)", pointer)
	}
	keys := strings.Split(pointer[1:], "/")
	for i, key := range keys {
		keys[i] = strings.ReplaceAll(strings.ReplaceAll(key, "~1", "/"), "~0", "~")
	}
	return keys, nil
}

// child is the node under key of a mapping or a list (nil when there is none)
func child(node *yaml.Node, key string) (*yaml.Node, error) {
	switch node.Kind {
	case yaml.MappingNode:
		return mappingValue(node, key), nil
	case yaml.SequenceNode:
		index, err := listIndex(node, key, false)
		if err != nil {
			return nil, err
		}
		return node.Content[index], nil
	case yaml.AliasNode:
		return nil, errors.New("it is a YAML alias (*name): change it in the file")
	default:
		return nil, errors.New("it is neither a mapping nor a list")
	}
}

func listIndex(list *yaml.Node, key string, inserting bool) (int, error) {
	if key == "-" && inserting {
		return len(list.Content), nil
	}
	index, err := strconv.Atoi(key)
	limit := len(list.Content) - 1
	if inserting {
		limit = len(list.Content)
	}
	if err != nil || index < 0 || index > limit || (key != "0" && strings.HasPrefix(key, "0")) {
		return 0, fmt.Errorf("%q is not an item of the list (0 to %d)", key, limit)
	}
	return index, nil
}

func nodeAt(mapping *yaml.Node, path []string) (*yaml.Node, error) {
	node := mapping
	for i, key := range path {
		next, err := child(node, key)
		if err != nil {
			return nil, fmt.Errorf("/%s: %w", strings.Join(path[:i], "/"), err)
		}
		if next == nil {
			return nil, fmt.Errorf("/%s is not set", strings.Join(path[:i+1], "/"))
		}
		node = next
	}
	return node, nil
}

func addAt(mapping *yaml.Node, path []string, value *yaml.Node, replace bool) error {
	parent := mapping
	for i, key := range path[:len(path)-1] {
		next, err := child(parent, key)
		if err != nil {
			return fmt.Errorf("/%s: %w", strings.Join(path[:i], "/"), err)
		}
		if next == nil || isNull(next) {
			if parent.Kind != yaml.MappingNode {
				return fmt.Errorf("/%s is not set", strings.Join(path[:i+1], "/"))
			}
			if next == nil {
				next = &yaml.Node{Kind: yaml.MappingNode, Tag: "!!map"}
				parent.Content = append(parent.Content, keyNode(key), next)
			} else {
				*next = yaml.Node{Kind: yaml.MappingNode, Tag: "!!map", HeadComment: next.HeadComment, LineComment: next.LineComment}
			}
		}
		parent = next
	}
	key := path[len(path)-1]
	switch parent.Kind {
	case yaml.MappingNode:
		if existing := mappingValue(parent, key); existing != nil {
			keepComments(existing, value)
			*existing = *value
			return nil
		}
		parent.Content = append(parent.Content, keyNode(key), value)
		return nil
	case yaml.SequenceNode:
		index, err := listIndex(parent, key, !replace)
		if err != nil {
			return err
		}
		if replace {
			keepComments(parent.Content[index], value)
			parent.Content[index] = value
			return nil
		}
		parent.Content = append(parent.Content[:index], append([]*yaml.Node{value}, parent.Content[index:]...)...)
		return nil
	case yaml.AliasNode:
		return errors.New("it is a YAML alias (*name): change it in the file")
	default:
		return fmt.Errorf("/%s is neither a mapping nor a list", strings.Join(path[:len(path)-1], "/"))
	}
}

func removeAt(mapping *yaml.Node, path []string) error {
	parent := mapping
	parents := []*yaml.Node{mapping}
	for i, key := range path[:len(path)-1] {
		next, err := child(parent, key)
		if err != nil {
			return fmt.Errorf("/%s: %w", strings.Join(path[:i], "/"), err)
		}
		if next == nil {
			return nil
		}
		parent = next
		parents = append(parents, next)
	}
	key := path[len(path)-1]
	switch parent.Kind {
	case yaml.MappingNode:
		removeKey(parent, key)
	case yaml.SequenceNode:
		index, err := listIndex(parent, key, false)
		if err != nil {
			return err
		}
		parent.Content = append(parent.Content[:index], parent.Content[index+1:]...)
		return nil
	default:
		return fmt.Errorf("/%s is neither a mapping nor a list", strings.Join(path[:len(path)-1], "/"))
	}
	// The mappings left empty go too: their keys go back to the defaults
	for i := len(parents) - 1; i > 0; i-- {
		if parents[i].Kind != yaml.MappingNode || len(parents[i].Content) > 0 || parents[i-1].Kind != yaml.MappingNode {
			break
		}
		removeKey(parents[i-1], path[i-1])
	}
	return nil
}

func keyNode(key string) *yaml.Node {
	return &yaml.Node{Kind: yaml.ScalarNode, Tag: "!!str", Value: key}
}

func isNull(node *yaml.Node) bool {
	return node.Kind == yaml.ScalarNode && node.ShortTag() == "!!null"
}

// keepComments carries the comments of a value over to the one replacing it
func keepComments(old *yaml.Node, value *yaml.Node) {
	if value.HeadComment == "" {
		value.HeadComment = old.HeadComment
	}
	if value.LineComment == "" {
		value.LineComment = old.LineComment
	}
	if value.FootComment == "" {
		value.FootComment = old.FootComment
	}
}

func copyNode(node *yaml.Node) *yaml.Node {
	copied := *node
	copied.Content = make([]*yaml.Node, len(node.Content))
	for i, item := range node.Content {
		copied.Content[i] = copyNode(item)
	}
	return &copied
}

// JSONNode is the YAML node of a JSON value, its keys in the order written
func JSONNode(raw json.RawMessage) (*yaml.Node, error) {
	decoder := json.NewDecoder(bytes.NewReader(raw))
	decoder.UseNumber()
	node, err := jsonNode(decoder)
	if err != nil {
		return nil, err
	}
	if decoder.More() {
		return nil, errors.New("more than one JSON value")
	}
	return node, nil
}

func jsonNode(decoder *json.Decoder) (*yaml.Node, error) {
	token, err := decoder.Token()
	if err != nil {
		return nil, err
	}
	switch value := token.(type) {
	case json.Delim:
		if value == '{' {
			mapping := &yaml.Node{Kind: yaml.MappingNode, Tag: "!!map"}
			for decoder.More() {
				key, err := decoder.Token()
				if err != nil {
					return nil, err
				}
				item, err := jsonNode(decoder)
				if err != nil {
					return nil, err
				}
				mapping.Content = append(mapping.Content, keyNode(key.(string)), item)
			}
			_, err := decoder.Token()
			return mapping, err
		}
		list := &yaml.Node{Kind: yaml.SequenceNode, Tag: "!!seq"}
		for decoder.More() {
			item, err := jsonNode(decoder)
			if err != nil {
				return nil, err
			}
			list.Content = append(list.Content, item)
		}
		_, err := decoder.Token()
		return list, err
	case string:
		return &yaml.Node{Kind: yaml.ScalarNode, Tag: "!!str", Value: value}, nil
	case json.Number:
		if _, err := value.Int64(); err == nil {
			return &yaml.Node{Kind: yaml.ScalarNode, Tag: "!!int", Value: value.String()}, nil
		}
		return &yaml.Node{Kind: yaml.ScalarNode, Tag: "!!float", Value: value.String()}, nil
	case bool:
		return &yaml.Node{Kind: yaml.ScalarNode, Tag: "!!bool", Value: strconv.FormatBool(value)}, nil
	default:
		return &yaml.Node{Kind: yaml.ScalarNode, Tag: "!!null", Value: "null"}, nil
	}
}

// NodeValue is a node as JSON would have it (aliases and merge keys resolved)
func NodeValue(node *yaml.Node) (any, error) {
	var value any
	if err := node.Decode(&value); err != nil {
		return nil, err
	}
	return normalizeJSON(value), nil
}

// normalizeJSON makes a decoded value what encoding/json reads back: string keys, float64 numbers
func normalizeJSON(value any) any {
	switch v := value.(type) {
	case map[string]any:
		normalized := make(map[string]any, len(v))
		for key, item := range v {
			normalized[key] = normalizeJSON(item)
		}
		return normalized
	case map[any]any:
		normalized := make(map[string]any, len(v))
		for key, item := range v {
			normalized[fmt.Sprint(key)] = normalizeJSON(item)
		}
		return normalized
	case []any:
		normalized := make([]any, len(v))
		for i, item := range v {
			normalized[i] = normalizeJSON(item)
		}
		return normalized
	case int:
		return float64(v)
	case int64:
		return float64(v)
	case uint64:
		return float64(v)
	case time.Time:
		return v.Format(time.RFC3339)
	default:
		return v
	}
}

// SecretPath is where a configuration keeps a secret: keys, "*" for any item of a list
type SecretPath struct {
	Path []string
	// URL masks the password or token of a URL only (a remote), else the whole value goes
	URL bool
}

// ApplicationSecrets are the secrets of an application's configuration
var ApplicationSecrets = []SecretPath{
	{Path: []string{"remote"}, URL: true},
	{Path: []string{"branches", "*", "remote"}, URL: true},
	{Path: []string{"credentials", "password"}},
}

// GlobalSecrets are the secrets of the global section
var GlobalSecrets = []SecretPath{
	{Path: []string{"auth", "cookie_secret"}},
	{Path: []string{"auth", "tokens", "*", "token"}},
	{Path: []string{"auth", "users", "*", "password_hash"}},
	{Path: []string{"auth", "oidc", "client_secret"}},
	{Path: []string{"webhooks", "github", "secret"}},
	{Path: []string{"webhooks", "gitlab", "secret"}},
}

// SecretMask is what a secret is shown as
const SecretMask = "***"

// MaskSecret is how a secret is shown: a ${ENV_VAR} as written (it names the secret, it is not one)
func MaskSecret(value string, url bool) string {
	if url {
		return utils.RedactSecrets(value)
	}
	if _, reference := utils.SecretVariable(value); value == "" || reference {
		return value
	}
	return SecretMask
}

// MaskValue masks the secrets of a JSON value (NodeValue) at their paths
func MaskValue(value any, secrets []SecretPath) any {
	for _, secret := range secrets {
		value = maskAt(value, secret.Path, secret.URL)
	}
	return value
}

func maskAt(value any, path []string, url bool) any {
	if len(path) == 0 {
		if text, ok := value.(string); ok {
			return MaskSecret(text, url)
		}
		return value
	}
	switch v := value.(type) {
	case map[string]any:
		if path[0] == "*" {
			for key, item := range v {
				v[key] = maskAt(item, path[1:], url)
			}
		} else if item, ok := v[path[0]]; ok {
			v[path[0]] = maskAt(item, path[1:], url)
		}
	case []any:
		for i, item := range v {
			if path[0] == "*" || path[0] == strconv.Itoa(i) {
				v[i] = maskAt(item, path[1:], url)
			}
		}
	}
	return value
}

// MaskNode is a copy of a node with its secrets masked
func MaskNode(node *yaml.Node, secrets []SecretPath) *yaml.Node {
	copied := copyNode(node)
	for _, secret := range secrets {
		maskNodeAt(copied, secret.Path, secret.URL)
	}
	return copied
}

func maskNodeAt(node *yaml.Node, path []string, url bool) {
	if len(path) == 0 {
		if node.Kind == yaml.ScalarNode {
			node.Value = MaskSecret(node.Value, url)
		}
		return
	}
	switch node.Kind {
	case yaml.MappingNode:
		for i := 0; i+1 < len(node.Content); i += 2 {
			if path[0] == "*" || node.Content[i].Value == path[0] {
				maskNodeAt(node.Content[i+1], path[1:], url)
			}
		}
	case yaml.SequenceNode:
		for i, item := range node.Content {
			if path[0] == "*" || path[0] == strconv.Itoa(i) {
				maskNodeAt(item, path[1:], url)
			}
		}
	}
}

// HasMaskedSecret tells whether a JSON value has a secret as it is shown (masked) at its paths
func HasMaskedSecret(value any, secrets []SecretPath) bool {
	for _, secret := range secrets {
		if masked(value, secret.Path) {
			return true
		}
	}
	return false
}

// ErrMaskedSecret is a patch that writes a secret as it was shown: masked
var ErrMaskedSecret = errors.New("a secret is shown masked (***): send the secret itself, or leave it out")

// CheckSecrets refuses the operations that would write a masked secret back
func CheckSecrets(operations []PatchOperation, secrets []SecretPath) error {
	for i, operation := range operations {
		if len(operation.Value) == 0 || (operation.Op != "add" && operation.Op != "replace") {
			continue
		}
		path, err := ParsePointer(operation.Path)
		if err != nil {
			continue
		}
		var value any
		if json.Unmarshal(operation.Value, &value) != nil {
			continue
		}
		for _, secret := range secrets {
			if len(path) > len(secret.Path) || !matches(secret.Path[:len(path)], path) {
				continue
			}
			if masked(value, secret.Path[len(path):]) {
				return &PatchError{Index: i, Err: ErrMaskedSecret}
			}
		}
	}
	return nil
}

func matches(pattern []string, path []string) bool {
	for i, key := range pattern {
		if key != "*" && key != path[i] {
			return false
		}
	}
	return true
}

func masked(value any, path []string) bool {
	if len(path) == 0 {
		text, ok := value.(string)
		return ok && strings.Contains(text, SecretMask)
	}
	switch v := value.(type) {
	case map[string]any:
		if item, ok := v[path[0]]; ok {
			return masked(item, path[1:])
		}
	case []any:
		for i, item := range v {
			if (path[0] == "*" || path[0] == strconv.Itoa(i)) && masked(item, path[1:]) {
				return true
			}
		}
	}
	return false
}

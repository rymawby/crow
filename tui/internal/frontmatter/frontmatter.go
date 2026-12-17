// Package frontmatter reads and writes valid YAML front matter while
// preserving key order, value types and unrecognized fields. It is shared by
// Inbox note creation, board-card conversion and destination merge.
package frontmatter

import (
	"bytes"
	"errors"
	"fmt"
	"reflect"
	"strings"

	"gopkg.in/yaml.v3"
)

type Field struct {
	Key  string
	Node *yaml.Node
}

type Document struct {
	HasFrontMatter bool
	Fields         []Field
	Body           string
}

// Split separates a leading closed front matter block from the body. It keeps
// the original body line endings and content after the closing delimiter.
func Split(text string) (rawFront string, body string, has bool) {
	normalized := strings.ReplaceAll(text, "\r\n", "\n")
	normalized = strings.ReplaceAll(normalized, "\r", "\n")
	if !strings.HasPrefix(normalized, "---\n") {
		return "", text, false
	}
	rest := normalized[len("---\n"):]
	end := strings.Index(rest, "\n---")
	if end < 0 {
		return "", text, false
	}
	after := rest[end+len("\n---"):]
	if strings.HasPrefix(after, "\n") {
		after = after[1:]
	}
	return rest[:end], after, true
}

// Parse decodes front matter into ordered fields. Malformed YAML or non-string
// keys return an error rather than silently discarding metadata.
func Parse(text string) (Document, error) {
	raw, body, has := Split(text)
	doc := Document{HasFrontMatter: has, Body: body}
	if !has {
		return doc, nil
	}
	if strings.TrimSpace(raw) == "" {
		return doc, nil
	}
	var root yaml.Node
	if err := yaml.Unmarshal([]byte(raw), &root); err != nil {
		return Document{}, fmt.Errorf("front matter is not valid YAML: %w", err)
	}
	if len(root.Content) == 0 {
		return doc, nil
	}
	mapping := root.Content[0]
	if mapping.Kind != yaml.MappingNode {
		return Document{}, errors.New("front matter must be a YAML mapping")
	}
	for index := 0; index+1 < len(mapping.Content); index += 2 {
		key, value := mapping.Content[index], mapping.Content[index+1]
		if key.Kind != yaml.ScalarNode || key.Tag != "!!str" {
			return Document{}, errors.New("front matter contains a non-string key")
		}
		doc.Fields = append(doc.Fields, Field{Key: key.Value, Node: cloneNode(value)})
	}
	return doc, nil
}

// Encode renders fields and body as a Markdown document with valid YAML front
// matter. No front matter is emitted when fields is empty.
func Encode(fields []Field, body string) (string, error) {
	if len(fields) == 0 {
		return body, nil
	}
	mapping := &yaml.Node{Kind: yaml.MappingNode, Tag: "!!map"}
	for _, field := range fields {
		if strings.TrimSpace(field.Key) == "" {
			return "", errors.New("front matter key is empty")
		}
		mapping.Content = append(mapping.Content,
			&yaml.Node{Kind: yaml.ScalarNode, Tag: "!!str", Value: field.Key},
			cloneNode(field.Node),
		)
	}
	var buffer bytes.Buffer
	encoder := yaml.NewEncoder(&buffer)
	encoder.SetIndent(2)
	if err := encoder.Encode(mapping); err != nil {
		return "", err
	}
	if err := encoder.Close(); err != nil {
		return "", err
	}
	rendered := strings.TrimSuffix(buffer.String(), "\n")
	// yaml.v3 may add an explicit document start; strip it so we control it.
	rendered = strings.TrimPrefix(rendered, "---\n")
	rendered = strings.TrimSuffix(rendered, "\n...")
	rendered = strings.TrimSuffix(rendered, "\n")
	return "---\n" + rendered + "\n---\n" + body, nil
}

func String(value string) *yaml.Node {
	// yaml.v3 emits quoted strings when required for special forms and always
	// keeps this value as a YAML string, even numeric or boolean-looking text.
	node := &yaml.Node{Kind: yaml.ScalarNode, Tag: "!!str"}
	node.Value = value
	if needsStringQuoting(value) {
		node.Style = yaml.DoubleQuotedStyle
	}
	return node
}

func needsStringQuoting(value string) bool {
	if value == "" {
		return true
	}
	lower := strings.ToLower(strings.TrimSpace(value))
	switch lower {
	case "true", "false", "null", "~", "yes", "no", "on", "off":
		return true
	}
	for _, r := range value {
		if r < 0x20 || r == 0x7f {
			return true
		}
	}
	// Leading/trailing whitespace or YAML indicator prefixes could otherwise be
	// normalized by readers.
	if strings.TrimSpace(value) != value {
		return true
	}
	switch value[0] {
	case '-', '?', ':', ',', '[', ']', '{', '}', '#', '&', '*', '!', '|', '>', '\'', '"', '%', '@', '`':
		return true
	}
	// Numbers and dates stay strings.
	if (value[0] >= '0' && value[0] <= '9') || value[0] == '+' || value[0] == '.' {
		return true
	}
	return strings.ContainsAny(value, "\n") || strings.Contains(value, ": ") || strings.HasSuffix(value, ":") || strings.Contains(value, " #")
}

func Bool(value bool) *yaml.Node {
	text := "false"
	if value {
		text = "true"
	}
	return &yaml.Node{Kind: yaml.ScalarNode, Tag: "!!bool", Value: text}
}

func List(values []string) *yaml.Node {
	node := &yaml.Node{Kind: yaml.SequenceNode, Tag: "!!seq"}
	for _, value := range values {
		node.Content = append(node.Content, String(value))
	}
	return node
}

func Map(entries []Field) *yaml.Node {
	node := &yaml.Node{Kind: yaml.MappingNode, Tag: "!!map"}
	for _, entry := range entries {
		node.Content = append(node.Content,
			&yaml.Node{Kind: yaml.ScalarNode, Tag: "!!str", Value: entry.Key},
			cloneNode(entry.Node),
		)
	}
	return node
}

func cloneNode(node *yaml.Node) *yaml.Node {
	if node == nil {
		return String("")
	}
	copy := *node
	if node.Content != nil {
		copy.Content = make([]*yaml.Node, len(node.Content))
		for index, child := range node.Content {
			copy.Content[index] = cloneNode(child)
		}
	}
	return &copy
}

// Equal reports whether two YAML values have the same semantic content (tags
// and decoded values, ignoring formatting style).
func Equal(first, second *yaml.Node) bool {
	if first == nil || second == nil {
		return first == second
	}
	if first.Kind != second.Kind || first.Tag != second.Tag {
		return false
	}
	if first.Kind == yaml.ScalarNode {
		return first.Value == second.Value
	}
	if len(first.Content) != len(second.Content) {
		return false
	}
	for index := range first.Content {
		if !Equal(first.Content[index], second.Content[index]) {
			return false
		}
	}
	return true
}

// Display renders a node's YAML scalar/collection value for conflict prompts.
func Display(node *yaml.Node) string {
	if node == nil {
		return ""
	}
	if node.Kind == yaml.ScalarNode {
		return node.Value
	}
	var buffer bytes.Buffer
	encoder := yaml.NewEncoder(&buffer)
	encoder.SetIndent(2)
	_ = encoder.Encode(node)
	_ = encoder.Close()
	return strings.TrimSpace(strings.TrimPrefix(buffer.String(), "---\n"))
}

// ParseValue turns a manually entered merge value into a YAML string scalar.
func ParseValue(value string) *yaml.Node { return String(value) }

// SameFields is a small helper for tests and callers.
func SameFields(first, second []Field) bool {
	if len(first) != len(second) {
		return false
	}
	for index := range first {
		if first[index].Key != second[index].Key || !Equal(first[index].Node, second[index].Node) {
			return false
		}
	}
	return true
}

// Diff lists keys whose presence or typed value differs between two documents
// in existing-then-incoming key order.
func Diff(existing, incoming []Field) []string {
	seen := map[string]bool{}
	var result []string
	existingByKey := map[string]*yaml.Node{}
	for _, field := range existing {
		existingByKey[field.Key] = field.Node
	}
	incomingByKey := map[string]*yaml.Node{}
	for _, field := range incoming {
		incomingByKey[field.Key] = field.Node
	}
	for _, field := range existing {
		if seen[field.Key] {
			continue
		}
		seen[field.Key] = true
		other, ok := incomingByKey[field.Key]
		if ok && !Equal(field.Node, other) {
			result = append(result, field.Key)
		}
	}
	return result
}

func nodesEqualDebug(a, b *yaml.Node) bool { return reflect.DeepEqual(a, b) }

// Package agents owns portable agent-session domain rules: joined prompt and
// file snapshots, prompt composition with {title} expansion, prompt catalogs,
// terminal readiness and generation-checked process lifecycle, provider
// resume arguments, per-target session history and the compact joined row.
//
// It deliberately performs no process launches and writes no files. A host
// supplies process drivers and persistence, which keeps tests and the terminal
// integration inside explicit external boundaries.
package agents

import (
	"crypto/rand"
	"encoding/hex"
	"net/url"
	"strings"
	"unicode/utf8"
)

// JoinKind distinguishes editable prompt snapshots from read-only file
// references.
type JoinKind string

const (
	JoinPrompt JoinKind = "prompt"
	JoinFile   JoinKind = "file"
)

// JoinItem is one snapshot in a card's ordered join stack. Prompt joins keep
// the name and text captured when joined; later edits to the source prompt do
// not rewrite the join. File joins keep an authorized path only.
type JoinItem struct {
	ID   string   `json:"id"`
	Kind JoinKind `json:"kind"`
	Name string   `json:"name"`
	Text string   `json:"text,omitempty"`
	Path string   `json:"path,omitempty"`
}

func (i JoinItem) DisplayName() string { return i.Name }

func (i JoinItem) IsReadOnlyReference() bool { return i.Kind == JoinFile }

// JoinStack preserves join order, including deliberately repeated selections,
// because every join has its own identity.
type JoinStack struct {
	Items []JoinItem `json:"items"`
}

func (s JoinStack) Empty() bool { return len(s.Items) == 0 }

func (s *JoinStack) AddPrompt(name, text string) string {
	id := NewID()
	s.Items = append(s.Items, JoinItem{ID: id, Kind: JoinPrompt, Name: name, Text: text})
	return id
}

func (s *JoinStack) AddFile(name, path string) string {
	id := NewID()
	s.Items = append(s.Items, JoinItem{ID: id, Kind: JoinFile, Name: name, Path: path})
	return id
}

func (s *JoinStack) Remove(id string) {
	for index, item := range s.Items {
		if item.ID == id {
			s.Items = append(s.Items[:index], s.Items[index+1:]...)
			return
		}
	}
}

func (s *JoinStack) Clear() { s.Items = nil }

// Consume removes exactly the prepared batch and returns the removed snapshots
// so a T3 restore album can keep their order. Joins added later stay pending.
func (s *JoinStack) Consume(ids []string) []JoinItem {
	if len(ids) == 0 {
		return nil
	}
	wanted := make(map[string]bool, len(ids))
	for _, id := range ids {
		wanted[id] = true
	}
	var consumed, remaining []JoinItem
	for _, item := range s.Items {
		if wanted[item.ID] {
			consumed = append(consumed, item)
			continue
		}
		remaining = append(remaining, item)
	}
	s.Items = remaining
	return consumed
}

// Compose renders joins in order. nil ids select every item; an empty non-nil
// slice selects none. A prompt expands the exact {title} token when title is
// non-empty, without changing the stored snapshot. File joins render as
// read-only Markdown links.
func (s JoinStack) Compose(title string, ids []string) string {
	selected := s.Items
	if ids != nil {
		wanted := make(map[string]bool, len(ids))
		for _, id := range ids {
			wanted[id] = true
		}
		selected = make([]JoinItem, 0, len(ids))
		for _, item := range s.Items {
			if wanted[item.ID] {
				selected = append(selected, item)
			}
		}
	}
	parts := make([]string, 0, len(selected))
	for _, item := range selected {
		switch item.Kind {
		case JoinFile:
			parts = append(parts, "["+item.Name+"]("+FileURL(item.Path)+")")
		default:
			text := item.Text
			if title != "" {
				text = ExpandTitle(text, title)
			}
			parts = append(parts, text)
		}
	}
	return strings.Join(parts, "\n\n")
}

// FileURL renders a path as a file URL. The path is data; it is never shell
// quoted or evaluated.
func FileURL(path string) string {
	return (&url.URL{Scheme: "file", Path: path}).String()
}

// ExpandTitle replaces the exact case-sensitive {title} token in one pass.
// Text inserted for the title is not rescanned, so a title containing the token
// stays literal. `{{title}}`, `{Title}`, `{titles}` and unrelated brace
// expressions remain untouched. Whitespace and line breaks are preserved.
func ExpandTitle(text, title string) string {
	const token = "{title}"
	if !strings.Contains(text, token) {
		return text
	}
	var builder strings.Builder
	builder.Grow(len(text) + len(title))
	for index := 0; index < len(text); {
		if strings.HasPrefix(text[index:], token) {
			var before rune
			if index > 0 {
				before, _ = utf8.DecodeLastRuneInString(text[:index])
			}
			var after rune
			if index+len(token) < len(text) {
				after, _ = utf8.DecodeRuneInString(text[index+len(token):])
			}
			if before != '{' && after != '}' {
				builder.WriteString(title)
				index += len(token)
				continue
			}
		}
		value, size := utf8.DecodeRuneInString(text[index:])
		builder.WriteRune(value)
		index += size
	}
	return builder.String()
}

// HandoffText composes the joined prompt prefix, the selected payload and any
// file links in join order. The title is expanded at composition time only.
func HandoffText(joins JoinStack, payload, title string) string {
	prefix := joins.Compose(title, nil)
	if prefix == "" {
		return payload
	}
	return prefix + "\n\n" + payload
}

// NewID returns a random join/session identity. Hosts may supply their own
// stored identities when restoring older state.
func NewID() string {
	var buffer [16]byte
	if _, err := rand.Read(buffer[:]); err != nil {
		panic("agents: cannot read random identity: " + err.Error())
	}
	return hex.EncodeToString(buffer[:])
}

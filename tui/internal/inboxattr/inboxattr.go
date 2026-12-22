// Package inboxattr resolves display-only project and board attribution for
// Inbox capture and agent-session records. It reads only the explicitly linked
// note and originating board paths; it never scans vaults, guesses from names
// or writes source files.
package inboxattr

import (
	"errors"
	"path/filepath"
	"strings"

	"gopkg.in/yaml.v3"

	"crow/tui/internal/frontmatter"
	"crow/tui/internal/safeio"
)

type Kind string

const (
	KindNone         Kind = ""
	KindNoteProject  Kind = "note-project"
	KindBoardProject Kind = "board-project"
	KindBoard        Kind = "board"
)

// Source identifies the only source paths attribution may inspect. RecordedBoardPath
// is an explicit originating board (for example a session's BoardPath).
type Source struct {
	NotePath             string
	RecordedBoardPath    string
	AuthorizedBoardPaths []string
}

// Context is display-only attribution. It is never persisted or used as an
// explicit project value by other features.
type Context struct {
	Kind      Kind
	Project   string
	BoardPath string
	BoardName string
}

// Label returns the visibly labelled, color-independent attribution text.
func (c Context) Label() string {
	switch c.Kind {
	case KindNoteProject:
		if c.Project != "" {
			return "Project: " + c.Project
		}
	case KindBoardProject:
		if c.Project != "" {
			return "Board project: " + c.Project
		}
	case KindBoard:
		if c.BoardName != "" {
			return "Board: " + c.BoardName
		}
	}
	return "No project"
}

type cachedRead struct {
	text string
	err  error
}

// Loader deduplicates reads within one refresh pass. A new Loader should be
// used for each refresh so removed or unreadable sources never keep stale data.
type Loader struct {
	read  func(string) (string, error)
	cache map[string]cachedRead
}

func NewLoader() *Loader {
	return &Loader{cache: map[string]cachedRead{}}
}

// NewLoaderWithRead builds a Loader with an injected reader, used by callers
// that need to observe or bound file access.
func NewLoaderWithRead(read func(string) (string, error)) *Loader {
	return &Loader{read: read, cache: map[string]cachedRead{}}
}

// Resolve performs one bounded pass with a fresh Loader.
func Resolve(source Source) Context {
	return NewLoader().Resolve(source)
}

func (l *Loader) readFile(path string) (string, error) {
	if l.cache == nil {
		l.cache = map[string]cachedRead{}
	}
	if cached, ok := l.cache[path]; ok {
		return cached.text, cached.err
	}
	var (
		text string
		err  error
	)
	if l.read != nil {
		text, err = l.read(path)
	} else {
		var snapshot safeio.Snapshot
		snapshot, err = safeio.Read(path)
		text = snapshot.Text
	}
	l.cache[path] = cachedRead{text: text, err: err}
	return text, err
}

// Resolve applies the agreed precedence: a readable explicit note project,
// then the explicit originating-board project with provenance, then a recorded
// board name, otherwise No project. Stored session projects are never inputs.
func (l *Loader) Resolve(source Source) Context {
	noteProject := ""
	noteBoard := ""
	if notePath := strings.TrimSpace(source.NotePath); notePath != "" {
		if text, err := l.readFile(notePath); err == nil {
			if document, parseErr := parseDocument(text); parseErr == nil {
				if project, fieldErr := singleStringField(document, "project"); fieldErr == nil && project != "" {
					noteProject = project
				}
				if board, fieldErr := singleStringField(document, "agent_board"); fieldErr == nil && validBoardPath(board) {
					noteBoard = strings.TrimSpace(board)
				}
			}
		}
	}
	if noteProject != "" {
		return Context{Kind: KindNoteProject, Project: noteProject}
	}

	origin := ""
	recorded := strings.TrimSpace(source.RecordedBoardPath)
	if recorded != "" {
		// A present but invalid recorded origin fails closed rather than
		// silently substituting a different board from the note.
		if validBoardPath(recorded) {
			origin = recorded
		}
	} else if noteBoard != "" {
		// A note's agent_board field is untrusted history, never a path grant.
		// Only match a board already recorded or explicitly authorized by the
		// workspace/session; never read the path the note names by itself.
		origin = matchingAuthorizedBoard(noteBoard, source.AuthorizedBoardPaths)
	}
	if origin == "" {
		return Context{Kind: KindNone}
	}

	if text, err := l.readFile(origin); err == nil {
		if document, parseErr := parseDocument(text); parseErr == nil {
			if project, fieldErr := singleStringField(document, "project"); fieldErr == nil && project != "" {
				return Context{
					Kind: KindBoardProject, Project: project,
					BoardPath: origin, BoardName: boardName(origin),
				}
			}
		}
	}
	if name := boardName(origin); name != "" {
		return Context{Kind: KindBoard, BoardPath: origin, BoardName: name}
	}
	return Context{Kind: KindNone}
}

func parseDocument(text string) (frontmatter.Document, error) {
	document, err := frontmatter.Parse(text)
	if err != nil {
		return frontmatter.Document{}, err
	}
	normalized := strings.ReplaceAll(text, "\r\n", "\n")
	normalized = strings.ReplaceAll(normalized, "\r", "\n")
	if !document.HasFrontMatter && (strings.HasPrefix(normalized, "---\n") || normalized == "---") {
		return frontmatter.Document{}, errors.New("front matter is not closed")
	}
	return document, nil
}

func singleStringField(document frontmatter.Document, key string) (string, error) {
	found := false
	value := ""
	for _, field := range document.Fields {
		if field.Key != key {
			continue
		}
		if found {
			return "", errors.New(key + " is defined more than once")
		}
		found = true
		node := field.Node
		if node == nil || node.Kind != yaml.ScalarNode || node.Tag != "!!str" {
			return "", errors.New(key + " must be a string")
		}
		if node.Style&(yaml.LiteralStyle|yaml.FoldedStyle) != 0 {
			return "", errors.New(key + " must be a single-line string")
		}
		normalized, err := normalizeSingleLine(node.Value)
		if err != nil {
			return "", err
		}
		value = normalized
	}
	if !found {
		return "", nil
	}
	if value == "" {
		return "", errors.New(key + " must not be blank")
	}
	return value, nil
}

func normalizeSingleLine(raw string) (string, error) {
	if strings.ContainsAny(raw, "\r\n") {
		return "", errors.New("value must be a single line")
	}
	trimmed := strings.TrimSpace(raw)
	for _, r := range trimmed {
		if r < 0x20 || r == 0x7f {
			return "", errors.New("value contains an invalid control character")
		}
	}
	return trimmed, nil
}

func validBoardPath(raw string) bool {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return false
	}
	for _, r := range trimmed {
		if r < 0x20 || r == 0x7f {
			return false
		}
	}
	cleaned := filepath.Clean(trimmed)
	base := filepath.Base(cleaned)
	return base != "" && base != "." && base != ".." && base != string(filepath.Separator)
}

func matchingAuthorizedBoard(candidate string, authorized []string) string {
	if !validBoardPath(candidate) {
		return ""
	}
	cleaned := filepath.Clean(strings.TrimSpace(candidate))
	for _, raw := range authorized {
		board := strings.TrimSpace(raw)
		if !validBoardPath(board) {
			continue
		}
		if filepath.Clean(board) == cleaned {
			return board
		}
	}
	return ""
}

func boardName(path string) string {
	trimmed := strings.TrimSpace(path)
	if trimmed == "" {
		return ""
	}
	base := filepath.Base(filepath.Clean(trimmed))
	name := strings.TrimSpace(strings.TrimSuffix(base, filepath.Ext(base)))
	if name != "" {
		return name
	}
	return strings.TrimSpace(base)
}

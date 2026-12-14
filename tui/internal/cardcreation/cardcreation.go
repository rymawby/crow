// Package cardcreation holds portable naming, collision, card insertion and
// board-target rules shared by the terminal card composers. It is pure except
// for explicit note creation helpers, which use exclusive creates and never
// overwrite an existing note.
package cardcreation

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"unicode"
	"unicode/utf8"

	"crow/tui/internal/markdown"
)

var (
	ErrEmptyText             = errors.New("enter some card text first")
	ErrEmptyTitle            = errors.New("enter a note title first")
	ErrRequiresCaptureFolder = errors.New("choose a capture folder before saving this card")
	ErrNoCreationRoot        = errors.New("no authorized folder is available for the new note")
	ErrUnusableFolder        = errors.New("the destination folder is missing or is not a folder")
)

// InvalidTitleError explains why a note title cannot become a filename.
type InvalidTitleError struct{ Reason string }

func (e InvalidTitleError) Error() string { return e.Reason }

// RequiresNameError asks the user to accept a collision-free proposed name or
// revise the title. No file has been created when it is returned.
type RequiresNameError struct{ Proposed string }

func (e RequiresNameError) Error() string {
	return fmt.Sprintf("that name is already used; use %q or revise the title", e.Proposed)
}

// PartiallySavedError keeps the saved note path visible when the board or
// workspace step failed after the note already existed.
type PartiallySavedError struct {
	Message  string
	NotePath string
}

func (e PartiallySavedError) Error() string {
	if e.NotePath == "" {
		return e.Message
	}
	return e.Message + " The note was saved at " + e.NotePath + "."
}

// ValidateTitle trims and validates an explicit Markdown-card title. Path
// separators, control characters and dot-only names are rejected inline.
func ValidateTitle(raw string) (string, error) {
	title := strings.TrimSpace(raw)
	if title == "" {
		return "", ErrEmptyTitle
	}
	if strings.ContainsAny(title, "\r\n") {
		return "", InvalidTitleError{Reason: "use a single-line title"}
	}
	if strings.ContainsAny(title, `/\:`) || strings.ContainsRune(title, '\x00') {
		return "", InvalidTitleError{Reason: "titles cannot contain path separators"}
	}
	if title == "." || title == ".." {
		return "", InvalidTitleError{Reason: "choose a normal file name"}
	}
	return title, nil
}

// SafeFilename derives a safe note filename from quick-capture text. The
// authored text is preserved separately; only the filename is normalized.
func SafeFilename(text string) string {
	first := text
	if index := strings.IndexAny(first, "\r\n\u0085\u2028\u2029"); index >= 0 {
		first = first[:index]
	}
	first = strings.TrimSpace(first)
	for strings.HasPrefix(first, "#") {
		first = strings.TrimSpace(strings.TrimPrefix(first, "#"))
	}
	for _, marker := range []string{"- [ ] ", "- [x] ", "- [X] ", "- ", "* ", "+ ", "> "} {
		if strings.HasPrefix(first, marker) {
			first = strings.TrimSpace(strings.TrimPrefix(first, marker))
			break
		}
	}
	var builder strings.Builder
	for _, r := range first {
		switch r {
		case '/', '\\', ':', '*', '?', '"', '<', '>', '|', '\x00':
			builder.WriteRune('-')
		default:
			builder.WriteRune(r)
		}
	}
	result := strings.TrimFunc(builder.String(), func(r rune) bool {
		return r == '.' || unicode.IsSpace(r)
	})
	if utf8.RuneCountInString(result) > 100 {
		result = strings.TrimSpace(string([]rune(result)[:100]))
	}
	if result == "" {
		return "Untitled"
	}
	return result
}

// AvailableName returns base or the first free numeric suffix (" 2", " 3", …).
// Existing files are never overwritten; the caller still creates exclusively.
func AvailableName(base, directory string, exists func(string) bool) string {
	base = strings.TrimSpace(base)
	if extension := filepath.Ext(base); strings.EqualFold(extension, ".md") {
		base = strings.TrimSuffix(base, extension)
	}
	if base == "" {
		base = "Untitled"
	}
	if exists == nil {
		exists = fileExists
	}
	if !exists(filepath.Join(directory, base+".md")) {
		return base
	}
	for index := 2; ; index++ {
		candidate := fmt.Sprintf("%s %d", base, index)
		if !exists(filepath.Join(directory, candidate+".md")) {
			return candidate
		}
	}
}

// CreateNote writes an exclusive note in directory using base or a free suffix.
// The content is written exactly as authored. A missing or unusable capture
// folder is reported instead of being created silently.
func CreateNote(directory, base, content string) (string, error) {
	if !isDirectory(directory) {
		return "", ErrUnusableFolder
	}
	base = SafeFilename(base)
	if strings.TrimSpace(base) == "" {
		base = "Untitled"
	}
	for attempt := 0; attempt < 100; attempt++ {
		name := AvailableName(base, directory, nil)
		path := filepath.Join(directory, name+".md")
		created, err := CreateNoteAt(path, content)
		if err != nil {
			return "", err
		}
		if created {
			return path, nil
		}
	}
	return "", errors.New("a free file name could not be found in that folder")
}

// CreateNoteAt creates a note at path unless it already exists. It reports
// whether it created the file and never overwrites existing content.
func CreateNoteAt(path, content string) (bool, error) {
	if info, err := os.Lstat(path); err == nil {
		if !info.Mode().IsRegular() {
			return false, fmt.Errorf("%s is not a regular file", path)
		}
		return false, nil
	} else if !errors.Is(err, fs.ErrNotExist) {
		return false, err
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return false, err
	}
	handle, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if errors.Is(err, fs.ErrExist) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	failed := func(err error) (bool, error) {
		_ = handle.Close()
		_ = os.Remove(path)
		return false, err
	}
	if _, err := handle.WriteString(content); err != nil {
		return failed(err)
	}
	if err := handle.Sync(); err != nil {
		return failed(err)
	}
	if err := handle.Close(); err != nil {
		_ = os.Remove(path)
		return false, err
	}
	return true, nil
}

// CreateEmptyNote creates an empty Markdown note at path.
func CreateEmptyNote(path string) (bool, error) {
	return CreateNoteAt(path, "")
}

// InsertResult describes a board card insertion in one revision.
type InsertResult struct {
	Markdown string
	ItemID   int
	Hidden   bool
}

// InsertTextCard inserts a text card at the top of the exact column and
// reports whether the active filter hides it. The caller owns the guarded save
// and lock checks.
func InsertTextCard(source string, columnID int, text, filter string) (InsertResult, error) {
	if strings.TrimSpace(text) == "" {
		return InsertResult{}, ErrEmptyText
	}
	updated, err := markdown.InsertTask(source, columnID, text)
	if err != nil {
		return InsertResult{}, err
	}
	board := markdown.ParseBoard(updated)
	for _, column := range board.Columns {
		if column.ID != columnID {
			continue
		}
		if len(column.Cards) == 0 {
			return InsertResult{}, markdown.ErrInvalidTarget
		}
		item := column.Cards[0]
		return InsertResult{
			Markdown: updated,
			ItemID:   item.ID,
			Hidden:   !markdown.TaskMatches(item, filter),
		}, nil
	}
	return InsertResult{}, markdown.ErrInvalidTarget
}

// InsertLinkedNoteCard inserts a task that references a newly created note.
func InsertLinkedNoteCard(source string, columnID int, noteName, filter string) (InsertResult, error) {
	name := strings.TrimSpace(noteName)
	if name == "" {
		return InsertResult{}, ErrEmptyTitle
	}
	return InsertTextCard(source, columnID, LinkedTaskText(name), filter)
}

// LinkedTaskText is the quick task text that references a note.
func LinkedTaskText(noteName string) string {
	return "[[" + strings.TrimSpace(noteName) + "]]"
}

// BoardTarget is the resolved destination for a new board card.
type BoardTarget struct {
	ColumnID          int
	NeedsAddColumn    bool
	NeedsColumnChoice bool
}

// ResolveBoardTarget applies the active-column, first-visible and zero-column
// rules without changing the board. A zero-column board requests Add Column; an
// explicit active column wins even when the filter hides it; with no active
// column the first visible column is used, and if every column is hidden the
// caller must offer the full board in board order.
func ResolveBoardTarget(board markdown.Board, activeIndex int, filter string) BoardTarget {
	if len(board.Columns) == 0 {
		return BoardTarget{NeedsAddColumn: true}
	}
	if activeIndex >= 0 && activeIndex < len(board.Columns) {
		return BoardTarget{ColumnID: board.Columns[activeIndex].ID}
	}
	if strings.TrimSpace(filter) == "" {
		return BoardTarget{ColumnID: board.Columns[0].ID}
	}
	for _, column := range board.Columns {
		for _, item := range column.Cards {
			if markdown.TaskMatches(item, filter) {
				return BoardTarget{ColumnID: column.ID}
			}
		}
	}
	return BoardTarget{NeedsColumnChoice: true}
}

// InsertAtGroupTop returns a new slice with item inserted before the first
// existing entry in the target workflow group, or appended when the group is
// empty. Workspace cards are rendered in membership order, so this is the
// portable "new card appears at the top of its column" rule. The input slice is
// not modified.
func InsertAtGroupTop[T any](items []T, item T, statusOf func(T) markdown.Workflow, target markdown.Workflow) []T {
	insertion := len(items)
	for index, existing := range items {
		if statusOf(existing) == target {
			insertion = index
			break
		}
	}
	result := make([]T, 0, len(items)+1)
	result = append(result, items[:insertion]...)
	result = append(result, item)
	result = append(result, items[insertion:]...)
	return result
}

func fileExists(path string) bool {
	_, err := os.Stat(path)
	return err == nil
}

func isDirectory(path string) bool {
	info, err := os.Stat(path)
	return err == nil && info.IsDir()
}

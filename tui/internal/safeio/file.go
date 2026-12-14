package safeio

import (
	"crypto/sha256"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"unicode/utf8"
)

// Revision is a content digest used for conflict checks.
type Revision [32]byte

func (r Revision) String() string { return fmt.Sprintf("%x", r[:]) }

type Snapshot struct {
	Text     string
	Revision Revision
	Mode     fs.FileMode
}

const maxFileSize = 5 << 20

var (
	ErrChanged     = errors.New("the file changed on disk; the draft was kept")
	ErrLargeFile   = errors.New("the file exceeds the 5 MB terminal editing limit")
	ErrInvalidUTF8 = errors.New("the file is not valid UTF-8")
)

// Read loads a UTF-8 Markdown snapshot and its content revision.
func Read(path string) (Snapshot, error) {
	info, err := os.Stat(path)
	if err != nil {
		return Snapshot{}, err
	}
	if info.Size() > maxFileSize {
		return Snapshot{}, ErrLargeFile
	}
	if !info.Mode().IsRegular() {
		return Snapshot{}, errors.New("the path is not a regular file")
	}
	file, err := os.Open(path)
	if err != nil {
		return Snapshot{}, err
	}
	defer file.Close()
	data, err := io.ReadAll(io.LimitReader(file, maxFileSize+1))
	if err != nil {
		return Snapshot{}, err
	}
	if len(data) > maxFileSize {
		return Snapshot{}, ErrLargeFile
	}
	if !utf8.Valid(data) {
		return Snapshot{}, ErrInvalidUTF8
	}
	return Snapshot{Text: string(data), Revision: sha256.Sum256(data), Mode: info.Mode().Perm()}, nil
}

// Save replaces a file only when its current content matches expected. The
// lock serializes cooperating Crow terminal processes; the comparison and
// atomic replacement both happen while the lock is held.
func Save(path, text string, expected Revision) (Snapshot, error) {
	if len(text) > maxFileSize {
		return Snapshot{}, ErrLargeFile
	}
	if !utf8.ValidString(text) {
		return Snapshot{}, ErrInvalidUTF8
	}
	unlock, err := LockFile(path)
	if err != nil {
		return Snapshot{}, err
	}
	defer unlock()

	current, err := Read(path)
	if err != nil {
		return Snapshot{}, err
	}
	if current.Revision != expected {
		return Snapshot{}, ErrChanged
	}
	data := []byte(text)
	dir := filepath.Dir(path)
	temp, err := os.CreateTemp(dir, ".crow-terminal-save-*.tmp")
	if err != nil {
		return Snapshot{}, err
	}
	name := temp.Name()
	defer os.Remove(name)
	if err := temp.Chmod(current.Mode); err != nil {
		temp.Close()
		return Snapshot{}, err
	}
	if _, err := temp.Write(data); err != nil {
		temp.Close()
		return Snapshot{}, err
	}
	if err := temp.Sync(); err != nil {
		temp.Close()
		return Snapshot{}, err
	}
	if err := temp.Close(); err != nil {
		return Snapshot{}, err
	}
	// Recheck after staging so a non-cooperating write during staging is detected.
	latest, err := Read(path)
	if err != nil {
		return Snapshot{}, err
	}
	if latest.Revision != expected || latest.Mode != current.Mode {
		return Snapshot{}, ErrChanged
	}
	if err := os.Rename(name, path); err != nil {
		return Snapshot{}, err
	}
	if directory, err := os.Open(dir); err == nil {
		_ = directory.Sync()
		_ = directory.Close()
	}
	return Snapshot{Text: text, Revision: sha256.Sum256(data), Mode: current.Mode}, nil
}

// PreservingLineEndings applies the file's existing line-ending convention to
// edited text while retaining unchanged lines' exact endings.
func PreservingLineEndings(draft, baseline string) string {
	original, edited := splitPreserving(baseline), splitPreserving(draft)
	if len(original.endings) == 0 || len(edited.endings) == 0 {
		return draft
	}
	counts := map[string]int{}
	for _, ending := range original.endings {
		counts[ending]++
	}
	preferred := original.endings[0]
	best := 0
	for _, ending := range original.endings {
		if counts[ending] > best {
			best = counts[ending]
			preferred = ending
		}
	}
	if len(counts) == 1 {
		var builder strings.Builder
		for index, value := range edited.lines {
			builder.WriteString(value)
			if index < len(edited.endings) {
				builder.WriteString(preferred)
			}
		}
		return builder.String()
	}
	prefix := 0
	for prefix < len(original.lines) && prefix < len(edited.lines) && original.lines[prefix] == edited.lines[prefix] {
		prefix++
	}
	suffix := 0
	for suffix < len(original.lines)-prefix && suffix < len(edited.lines)-prefix &&
		original.lines[len(original.lines)-1-suffix] == edited.lines[len(edited.lines)-1-suffix] {
		suffix++
	}
	var builder strings.Builder
	for index, value := range edited.lines {
		builder.WriteString(value)
		if index >= len(edited.endings) {
			continue
		}
		ending := preferred
		switch {
		case index < prefix && index < len(original.endings):
			ending = original.endings[index]
		case index >= len(edited.lines)-suffix:
			oldIndex := len(original.lines) - 1 - (len(edited.lines) - 1 - index)
			if oldIndex >= 0 && oldIndex < len(original.endings) {
				ending = original.endings[oldIndex]
			}
		}
		builder.WriteString(ending)
	}
	return builder.String()
}

func EquivalentEditorText(a, b string) bool {
	return normalizeEndings(a) == normalizeEndings(b)
}

func normalizeEndings(value string) string {
	value = strings.ReplaceAll(value, "\r\n", "\n")
	return strings.ReplaceAll(value, "\r", "\n")
}

type lineText struct {
	lines   []string
	endings []string
}

func splitPreserving(text string) lineText {
	var result lineText
	start := 0
	for i := 0; i < len(text); i++ {
		switch text[i] {
		case '\r':
			result.lines = append(result.lines, text[start:i])
			if i+1 < len(text) && text[i+1] == '\n' {
				result.endings = append(result.endings, "\r\n")
				i++
			} else {
				result.endings = append(result.endings, "\r")
			}
			start = i + 1
		case '\n':
			result.lines = append(result.lines, text[start:i])
			result.endings = append(result.endings, "\n")
			start = i + 1
		}
	}
	result.lines = append(result.lines, text[start:])
	return result
}

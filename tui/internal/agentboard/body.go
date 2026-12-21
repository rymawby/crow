package agentboard

import (
	"errors"
	"fmt"
	"path/filepath"
	"strings"

	"gopkg.in/yaml.v3"

	"crow/tui/internal/safeio"
)

// BodyRequest replaces one note's entire Markdown body. Expected is the
// reviewed SHA-256 content revision of the whole note; a zero revision is
// rejected. Front matter and the file's line-ending convention are retained.
type BodyRequest struct {
	NotePath string
	Body     string
	Expected safeio.Revision
	Guard    Guard
}

// BodyResult reports whether the guarded body write changed the note and the
// revision of the content now on disk (or the unchanged snapshot).
type BodyResult struct {
	NotePath string
	Changed  bool
	Snapshot safeio.Snapshot
}

// UpdateBody applies an explicit whole-body replacement after checking the
// expected note revision and guard. The guard is checked before reading and
// again before saving, as with SetStatus. Front matter bytes are copied
// unchanged; only the body is replaced, with line endings normalized to the
// note's existing convention. Malformed or unclosed front matter is rejected
// without changing the file. The save itself compares and atomically replaces
// the reviewed revision while holding safeio's file lock, so concurrent edits
// fail with safeio.ErrChanged rather than being overwritten.
func UpdateBody(request BodyRequest) (BodyResult, error) {
	notePath, err := canonicalFilePath(request.NotePath, "note")
	if err != nil {
		return BodyResult{}, err
	}
	if request.Expected == (safeio.Revision{}) {
		return BodyResult{}, errors.New("the expected note revision is required")
	}
	if request.Guard != nil {
		if err := request.Guard(canonicalGuardPath(notePath)); err != nil {
			return BodyResult{}, err
		}
	}
	snapshot, err := safeio.Read(notePath)
	if err != nil {
		return BodyResult{}, err
	}
	if snapshot.Revision != request.Expected {
		return BodyResult{}, safeio.ErrChanged
	}
	prefix, rawYAML, hasFrontMatter, err := splitFrontMatterPrefix(snapshot.Text)
	if err != nil {
		return BodyResult{}, err
	}
	if hasFrontMatter {
		if err := validateFrontMatterYAML(rawYAML); err != nil {
			return BodyResult{}, err
		}
	}
	body := safeio.PreservingLineEndings(request.Body, snapshot.Text)
	if hasFrontMatter && body != "" && !hasTrailingLineEnding(prefix) {
		prefix += preferredLineEnding(snapshot.Text)
	}
	updated := prefix + body
	if updated == snapshot.Text {
		return BodyResult{NotePath: notePath, Changed: false, Snapshot: snapshot}, nil
	}
	if request.Guard != nil {
		if err := request.Guard(canonicalGuardPath(notePath)); err != nil {
			return BodyResult{}, err
		}
	}
	saved, err := safeio.Save(notePath, updated, snapshot.Revision)
	if err != nil {
		return BodyResult{}, err
	}
	return BodyResult{NotePath: notePath, Changed: true, Snapshot: saved}, nil
}

// SetBody is an alias for UpdateBody matching SetStatus's naming convention.
func SetBody(request BodyRequest) (BodyResult, error) { return UpdateBody(request) }

func canonicalGuardPath(path string) string {
	absolute, err := filepath.Abs(path)
	if err != nil {
		absolute = filepath.Clean(path)
	}
	if resolved, resolveErr := filepath.EvalSymlinks(absolute); resolveErr == nil {
		absolute = resolved
	}
	return filepath.Clean(absolute)
}

type bodyLine struct {
	text   string
	ending string
}

func splitBodyLines(text string) []bodyLine {
	lines := make([]bodyLine, 0, strings.Count(text, "\n")+2)
	start := 0
	for index := 0; index < len(text); index++ {
		switch text[index] {
		case '\r':
			ending := "\r"
			if index+1 < len(text) && text[index+1] == '\n' {
				ending = "\r\n"
				index++
			}
			lines = append(lines, bodyLine{text: text[start : index+1-len(ending)], ending: ending})
			start = index + 1
		case '\n':
			lines = append(lines, bodyLine{text: text[start:index], ending: "\n"})
			start = index + 1
		}
	}
	if start < len(text) || len(lines) == 0 {
		lines = append(lines, bodyLine{text: text[start:]})
	}
	return lines
}

// splitFrontMatterPrefix finds a leading closed front matter block without
// normalizing it. It returns the exact byte prefix through the closing
// delimiter line (including that line's ending, if any) and the YAML content
// between the delimiters for validation.
func splitFrontMatterPrefix(text string) (string, string, bool, error) {
	lines := splitBodyLines(text)
	if len(lines) == 0 {
		return "", "", false, nil
	}
	first := strings.TrimPrefix(lines[0].text, "\uFEFF")
	if strings.HasPrefix(first, " ") || strings.TrimSpace(first) != "---" {
		return "", "", false, nil
	}
	closing := -1
	for index := 1; index < len(lines); index++ {
		if strings.TrimSpace(lines[index].text) == "---" {
			closing = index
			break
		}
	}
	if closing < 0 {
		return "", "", false, errors.New("front matter has no closing delimiter; the note was not changed")
	}
	var prefix strings.Builder
	for index := 0; index <= closing; index++ {
		prefix.WriteString(lines[index].text)
		prefix.WriteString(lines[index].ending)
	}
	var yamlContent strings.Builder
	for index := 1; index < closing; index++ {
		if index > 1 {
			yamlContent.WriteByte('\n')
		}
		yamlContent.WriteString(lines[index].text)
	}
	return prefix.String(), yamlContent.String(), true, nil
}

func validateFrontMatterYAML(raw string) error {
	if strings.TrimSpace(raw) == "" {
		return nil
	}
	var root yaml.Node
	if err := yaml.Unmarshal([]byte(raw), &root); err != nil {
		return fmt.Errorf("front matter is not valid YAML: %w; the note was not changed", err)
	}
	if len(root.Content) == 0 {
		return nil
	}
	mapping := root.Content[0]
	if mapping.Kind != yaml.MappingNode {
		return errors.New("front matter must be a YAML mapping; the note was not changed")
	}
	seen := map[string]bool{}
	for index := 0; index+1 < len(mapping.Content); index += 2 {
		key := mapping.Content[index]
		if key.Kind != yaml.ScalarNode || key.Tag != "!!str" {
			return errors.New("front matter contains a non-string key; the note was not changed")
		}
		if seen[key.Value] {
			return fmt.Errorf("front matter contains duplicate property %q; the note was not changed", key.Value)
		}
		seen[key.Value] = true
	}
	return nil
}

func hasTrailingLineEnding(text string) bool {
	return strings.HasSuffix(text, "\n") || strings.HasSuffix(text, "\r")
}

func preferredLineEnding(text string) string {
	counts := map[string]int{}
	var order []string
	for _, line := range splitBodyLines(text) {
		if line.ending == "" {
			continue
		}
		if counts[line.ending] == 0 {
			order = append(order, line.ending)
		}
		counts[line.ending]++
	}
	best := "\n"
	bestCount := 0
	for _, ending := range order {
		if counts[ending] > bestCount {
			best = ending
			bestCount = counts[ending]
		}
	}
	return best
}

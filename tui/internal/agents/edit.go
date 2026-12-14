package agents

import (
	"path/filepath"
	"strings"
	"unicode/utf16"
)

// EditConflict is one proposed change that could not be applied without
// overwriting text the user changed while the agent was working.
type EditConflict struct {
	BaseText     string `json:"baseText"`
	ProposedText string `json:"proposedText"`
	Reason       string `json:"reason"`
}

// EditResult is the outcome of merging line hunks from a provider response into
// the current Crow draft. UndoText is the draft to restore when changes applied.
type EditResult struct {
	Text         string
	AppliedCount int
	Conflicts    []EditConflict
	UndoText     string
}

func (r EditResult) HasChanges() bool { return r.UndoText != "" }

type editHunk struct {
	oldStart int
	oldLines []string
	newLines []string
	before   []string
	after    []string
}

type editOperation struct {
	kind  int // 0 equal, 1 delete, 2 insert
	index int
}

const (
	opEqual = iota
	opDelete
	opInsert
)

// Merge applies line hunks from a provider response to the current draft. Clear
// hunks apply; overlapping or ambiguous hunks are returned as conflicts and the
// user's current text is preserved. It never writes a file.
func Merge(base, proposed, current string) EditResult {
	baseLines := strings.Split(base, "\n")
	proposedLines := strings.Split(proposed, "\n")
	currentLines := strings.Split(current, "\n")
	if base == proposed {
		return EditResult{Text: current}
	}
	if len(baseLines) > 1500 || len(proposedLines) > 1500 {
		if current == base {
			return EditResult{Text: proposed, AppliedCount: 1, UndoText: current}
		}
		return EditResult{
			Text: current,
			Conflicts: []EditConflict{{
				BaseText: base, ProposedText: proposed,
				Reason: "The response is too large to merge line by line.",
			}},
		}
	}

	operations := diffLines(baseLines, proposedLines)
	var hunks []editHunk
	basePos := 0
	for index := 0; index < len(operations); {
		if operations[index].kind == opEqual {
			basePos++
			index++
			continue
		}
		start := basePos
		var deleted, inserted []string
		scan := index
		for scan < len(operations) {
			switch operations[scan].kind {
			case opDelete:
				deleted = append(deleted, baseLines[operations[scan].index])
				basePos++
			case opInsert:
				inserted = append(inserted, proposedLines[operations[scan].index])
			}
			scan++
			if scan < len(operations) && operations[scan].kind == opEqual {
				break
			}
		}
		beforeStart := max(0, start-3)
		afterStart := start + len(deleted)
		afterEnd := min(len(baseLines), afterStart+3)
		var after []string
		if afterStart <= afterEnd {
			after = append([]string(nil), baseLines[afterStart:afterEnd]...)
		}
		hunks = append(hunks, editHunk{
			oldStart: start, oldLines: deleted, newLines: inserted,
			before: append([]string(nil), baseLines[beforeStart:start]...), after: after,
		})
		index = scan
	}

	working := append([]string(nil), currentLines...)
	applied := 0
	var conflicts []EditConflict
	for index := len(hunks) - 1; index >= 0; index-- {
		hunk := hunks[index]
		location, ok := locateHunk(hunk, working, current == base)
		if !ok {
			reason := "The edited section changed."
			if len(hunk.oldLines) == 0 {
				reason = "The insertion point changed."
			}
			conflicts = append(conflicts, EditConflict{
				BaseText:     strings.Join(hunk.oldLines, "\n"),
				ProposedText: strings.Join(hunk.newLines, "\n"),
				Reason:       reason,
			})
			continue
		}
		if location+len(hunk.oldLines) > len(working) {
			conflicts = append(conflicts, EditConflict{
				BaseText:     strings.Join(hunk.oldLines, "\n"),
				ProposedText: strings.Join(hunk.newLines, "\n"),
				Reason:       "The edit overlaps a changed section.",
			})
			continue
		}
		working = replaceLines(working, location, location+len(hunk.oldLines), hunk.newLines)
		applied++
	}
	// Restore the natural top-to-bottom order for display.
	for left, right := 0, len(conflicts)-1; left < right; left, right = left+1, right-1 {
		conflicts[left], conflicts[right] = conflicts[right], conflicts[left]
	}
	result := EditResult{Text: strings.Join(working, "\n"), AppliedCount: applied, Conflicts: conflicts}
	if applied > 0 {
		result.UndoText = current
	}
	return result
}

func diffLines(base, proposed []string) []editOperation {
	n, m := len(base), len(proposed)
	table := make([]int, (n+1)*(m+1))
	at := func(i, j int) int { return table[i*(m+1)+j] }
	if n > 0 && m > 0 {
		for i := n - 1; i >= 0; i-- {
			for j := m - 1; j >= 0; j-- {
				if base[i] == proposed[j] {
					table[i*(m+1)+j] = at(i+1, j+1) + 1
				} else {
					table[i*(m+1)+j] = max(at(i+1, j), at(i, j+1))
				}
			}
		}
	}
	var operations []editOperation
	i, j := 0, 0
	for i < n || j < m {
		switch {
		case i < n && j < m && base[i] == proposed[j]:
			operations = append(operations, editOperation{kind: opEqual, index: i})
			i++
			j++
		case j < m && (i == n || at(i, j+1) >= at(i+1, j)):
			operations = append(operations, editOperation{kind: opInsert, index: j})
			j++
		case i < n:
			operations = append(operations, editOperation{kind: opDelete, index: i})
			i++
		default:
			operations = append(operations, editOperation{kind: opInsert, index: j})
			j++
		}
	}
	return operations
}

func locateHunk(hunk editHunk, current []string, currentEqualsBase bool) (int, bool) {
	if currentEqualsBase {
		return min(hunk.oldStart, len(current)), true
	}
	if len(hunk.oldLines) == 0 {
		before := tail(hunk.before, 2)
		after := head(hunk.after, 2)
		if len(before) == 0 && len(after) == 0 {
			return 0, false
		}
		var matches []int
		for index := 0; index+len(before)+len(after) <= len(current); index++ {
			if equalLines(current[index:index+len(before)], before) &&
				equalLines(current[index+len(before):index+len(before)+len(after)], after) {
				matches = append(matches, index+len(before))
			}
		}
		if len(matches) == 1 {
			return matches[0], true
		}
		return 0, false
	}
	var matches []int
	if len(hunk.oldLines) <= len(current) {
		for index := 0; index+len(hunk.oldLines) <= len(current); index++ {
			if equalLines(current[index:index+len(hunk.oldLines)], hunk.oldLines) {
				matches = append(matches, index)
			}
		}
	}
	if len(matches) == 1 {
		return matches[0], true
	}
	if len(matches) < 2 {
		return 0, false
	}
	var contextual []int
	for _, index := range matches {
		beforeStart := max(0, index-len(hunk.before))
		before := current[beforeStart:index]
		afterStart := index + len(hunk.oldLines)
		afterEnd := min(len(current), afterStart+len(hunk.after))
		var after []string
		if afterStart <= afterEnd {
			after = current[afterStart:afterEnd]
		}
		if equalLines(before, hunk.before) && equalLines(after, hunk.after) {
			contextual = append(contextual, index)
		}
	}
	if len(contextual) == 1 {
		return contextual[0], true
	}
	return 0, false
}

func equalLines(left, right []string) bool {
	if len(left) != len(right) {
		return false
	}
	for index := range left {
		if left[index] != right[index] {
			return false
		}
	}
	return true
}

func replaceLines(lines []string, start, end int, replacement []string) []string {
	result := make([]string, 0, len(lines)-(end-start)+len(replacement))
	result = append(result, lines[:start]...)
	result = append(result, replacement...)
	result = append(result, lines[end:]...)
	return result
}

func tail(values []string, count int) []string {
	if len(values) <= count {
		return values
	}
	return values[len(values)-count:]
}

func head(values []string, count int) []string {
	if len(values) <= count {
		return values
	}
	return values[:count]
}

// Review holds a proposed agent edit until the user applies or rejects it. The
// merge is recomputed at apply time so typing during review is preserved.
type Review struct {
	Base     string
	Proposed string
	Current  string
	Result   EditResult
}

func NewReview(base, proposed, current string) *Review {
	return &Review{Base: base, Proposed: proposed, Current: current, Result: Merge(base, proposed, current)}
}

func (r *Review) HasChanges() bool { return r.Proposed != r.Base }

func (r *Review) Conflicts() []EditConflict { return r.Result.Conflicts }

func (r *Review) ResolvedResult(current string) EditResult {
	return Merge(r.Base, r.Proposed, current)
}

func (r *Review) Apply() { r.Current = r.Result.Text }

func (r *Review) Reject() { r.Current = r.Base }

// WriteTargets states the write boundary for one session: the selected draft is
// the only editable target and joined files remain read-only references.
type WriteTargets struct {
	Selected   string
	References []string
}

func NewWriteTargets(selected string, references []string) WriteTargets {
	clean := make([]string, len(references))
	for index, path := range references {
		clean[index] = filepath.Clean(path)
	}
	return WriteTargets{Selected: filepath.Clean(selected), References: clean}
}

func (w WriteTargets) CanEdit(path string) bool {
	return filepath.Clean(path) == w.Selected
}

func (w WriteTargets) ReadOnlyFiles() []string { return append([]string(nil), w.References...) }

// UTF16Length counts the UTF-16 units a string occupies. T3 links use UTF-16
// code units, so an astral character counts as two.
func UTF16Length(value string) int {
	return len(utf16.Encode([]rune(value)))
}

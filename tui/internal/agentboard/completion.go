package agentboard

import (
	"bytes"
	"errors"
	"fmt"
	"net/url"
	"path"
	"path/filepath"
	"strings"
	"time"

	"crow/tui/internal/frontmatter"
	"crow/tui/internal/markdown"
	"crow/tui/internal/safeio"
	"crow/tui/internal/vaults"
)

// CompleteRequest records a completed implementation in its supporting note
// and moves the uniquely linked board task to the unique existing Done column.
// The note and board are separate durable writes; each uses its own guard and
// revision check.
type CompleteRequest struct {
	NotePath     string
	BoardPath    string
	Result       string
	Verification string
	Limitations  string
	Now          time.Time
	GuardNote    Guard
	GuardBoard   Guard
}

// CompleteResult reports which durable half of completion succeeded. When an
// error is returned, NoteRecorded and BoardMoved still describe what persisted.
type CompleteResult struct {
	NotePath      string
	BoardPath     string
	NoteRecorded  bool
	NoteChanged   bool
	BoardMoved    bool
	AlreadyDone   bool
	NoteSnapshot  safeio.Snapshot
	BoardSnapshot safeio.Snapshot
}

// CompletionError names whether the failure happened while recording the note
// or while moving the linked board task, so callers neither hide a successful
// note write nor claim an unperformed move.
type CompletionError struct {
	Stage        string
	NoteRecorded bool
	Err          error
}

func (e *CompletionError) Error() string {
	if e.Stage == "note" {
		return "the note completion was not recorded and the board was not changed: " + e.Err.Error() + "; resolve the problem and retry"
	}
	return "completion is recorded in the note, but the board task was not moved: " + e.Err.Error() + "; resolve the problem and retry without duplicating the recorded note completion"
}

func (e *CompletionError) Unwrap() error { return e.Err }

// Complete performs the two explicit completion writes in order: first record
// result, verification, limitations and lifecycle done in the supporting note,
// then move its uniquely linked board task to the single Done column. It never
// creates a column, never checks the task, and never resolves the task by title
// or a stale line key. A note with no linked board task is rejected before any
// note write so unrelated Markdown is never mutated.
func Complete(request CompleteRequest) (CompleteResult, error) {
	var result CompleteResult
	noteDisplay, notePath, err := canonicalCompletionPath(request.NotePath, "note")
	if err != nil {
		return result, err
	}
	boardDisplay, boardPath, err := canonicalCompletionPath(request.BoardPath, "board")
	if err != nil {
		return result, err
	}
	result.NotePath = noteDisplay
	result.BoardPath = boardDisplay
	if sameResolvedPath(notePath, boardPath) {
		return result, errors.New("the supporting note and board must be different files")
	}
	resultText := strings.TrimSpace(request.Result)
	if resultText == "" {
		return result, errors.New("a completion result is required")
	}
	if err := preflightLinkedBoard(boardPath, notePath); err != nil {
		return result, &CompletionError{Stage: "note", NoteRecorded: false, Err: err}
	}

	noteSnapshot, noteChanged, err := recordCompletion(notePath, request, resultText)
	if err != nil {
		return result, &CompletionError{Stage: "note", NoteRecorded: false, Err: err}
	}
	result.NoteRecorded = true
	result.NoteChanged = noteChanged
	result.NoteSnapshot = noteSnapshot

	boardSnapshot, boardMoved, alreadyDone, err := completeBoard(boardPath, notePath, request.GuardBoard)
	if err != nil {
		return result, &CompletionError{Stage: "board", NoteRecorded: true, Err: err}
	}
	result.BoardSnapshot = boardSnapshot
	result.BoardMoved = boardMoved
	result.AlreadyDone = alreadyDone
	return result, nil
}

// canonicalCompletionPath keeps the caller-facing absolute path for reporting
// while resolving symlinks for reads, writes and guards so a symlink is never
// replaced and guards see the same canonical identity as retained drafts.
func canonicalCompletionPath(raw, label string) (string, string, error) {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return "", "", fmt.Errorf("%s is required", label)
	}
	absolute, err := filepath.Abs(trimmed)
	if err != nil {
		return "", "", err
	}
	if !strings.EqualFold(filepath.Ext(absolute), ".md") {
		return "", "", fmt.Errorf("%s must be a Markdown file", label)
	}
	resolved := resolvedPath(absolute)
	if !strings.EqualFold(filepath.Ext(resolved), ".md") {
		return "", "", fmt.Errorf("%s must be a Markdown file", label)
	}
	return filepath.Clean(absolute), resolved, nil
}

// preflightLinkedBoard verifies that the board is a marked board with a link
// to the note before any note bytes are written. Ambiguous and duplicate links
// are allowed through here so the existing ordered note-then-board partial
// completion contract is retained; they still fail before the board is saved.
func preflightLinkedBoard(boardPath, notePath string) error {
	snapshot, err := safeio.Read(boardPath)
	if err != nil {
		return fmt.Errorf("the board could not be read before recording completion: %w", err)
	}
	if !markdown.IsKanbanBoard(snapshot.Text) {
		return errors.New("the board lacks an Obsidian Kanban board marker; the note was not changed and the board was not changed")
	}
	board := markdown.ParseBoard(snapshot.Text)
	itemIDs, _, ambiguousTargets, err := scanLinkedTasks(boardPath, notePath, board)
	if err != nil {
		return err
	}
	if len(itemIDs) == 0 && len(ambiguousTargets) == 0 {
		return fmt.Errorf("no board task links to the supporting note %s; the note was not changed and the board was not changed", filepath.Base(resolvedPath(notePath)))
	}
	return nil
}

func recordCompletion(notePath string, request CompleteRequest, resultText string) (safeio.Snapshot, bool, error) {
	if request.GuardNote != nil {
		if err := request.GuardNote(notePath); err != nil {
			return safeio.Snapshot{}, false, err
		}
	}
	snapshot, err := safeio.Read(notePath)
	if err != nil {
		return safeio.Snapshot{}, false, err
	}
	updated := snapshot.Text
	changed := false
	set := func(key, value string) error {
		next, fieldChanged, setErr := frontmatter.SetScalar(updated, key, value)
		if setErr != nil {
			return setErr
		}
		updated = next
		changed = changed || fieldChanged
		return nil
	}
	for _, field := range []struct{ key, value string }{
		{"agent_status", string(StatusDone)},
		{"agent_status_detail", resultText},
		{"agent_result", resultText},
	} {
		if err := set(field.key, field.value); err != nil {
			return snapshot, false, err
		}
	}
	// Optional evidence flags are omitted on many retries. Empty values must
	// preserve previously recorded verification and limitations instead of
	// erasing them during an otherwise idempotent retry.
	if value := strings.TrimSpace(request.Verification); value != "" {
		if err := set("agent_verification", value); err != nil {
			return snapshot, false, err
		}
	}
	if value := strings.TrimSpace(request.Limitations); value != "" {
		if err := set("agent_limitations", value); err != nil {
			return snapshot, false, err
		}
	}
	if !changed {
		return snapshot, false, nil
	}
	now := timestamp(request.Now)
	if err := set("agent_completed", now); err != nil {
		return snapshot, false, err
	}
	if err := set("agent_updated", now); err != nil {
		return snapshot, false, err
	}
	if request.GuardNote != nil {
		if err := request.GuardNote(notePath); err != nil {
			return snapshot, false, err
		}
	}
	saved, err := safeio.Save(notePath, updated, snapshot.Revision)
	if err != nil {
		return snapshot, false, err
	}
	return saved, true, nil
}

func completeBoard(boardPath, notePath string, guard Guard) (safeio.Snapshot, bool, bool, error) {
	if guard != nil {
		if err := guard(boardPath); err != nil {
			return safeio.Snapshot{}, false, false, err
		}
	}
	snapshot, err := safeio.Read(boardPath)
	if err != nil {
		return safeio.Snapshot{}, false, false, err
	}
	if !markdown.IsKanbanBoard(snapshot.Text) {
		return snapshot, false, false, errors.New("the board lacks an Obsidian Kanban board marker; it was not changed")
	}
	board := markdown.ParseBoard(snapshot.Text)
	itemID, sourceColumnID, err := linkedTask(boardPath, notePath, board)
	if err != nil {
		return snapshot, false, false, err
	}
	doneID, doneCount := -1, 0
	for _, column := range board.Columns {
		if strings.EqualFold(strings.TrimSpace(column.Title), "Done") {
			doneID = column.ID
			doneCount++
		}
	}
	switch {
	case doneCount == 0:
		return snapshot, false, false, errors.New("the board has no Done column; add one unique Done column before completing; the board was not changed")
	case doneCount > 1:
		return snapshot, false, false, fmt.Errorf("the board has %d Done columns; duplicate Done headings are ambiguous; the board was not changed", doneCount)
	}
	if sourceColumnID == doneID {
		return snapshot, false, true, nil
	}
	updated, err := markdown.MoveTask(snapshot.Text, itemID, doneID, 0)
	if err != nil {
		return snapshot, false, false, fmt.Errorf("the linked board task could not be moved: %w", err)
	}
	if guard != nil {
		if err := guard(boardPath); err != nil {
			return snapshot, false, false, err
		}
	}
	saved, err := safeio.Save(boardPath, updated, snapshot.Revision)
	if err != nil {
		return snapshot, false, false, err
	}
	return saved, true, false, nil
}

func linkedTask(boardPath, notePath string, board markdown.Board) (int, int, error) {
	itemIDs, columnIDs, ambiguousTargets, err := scanLinkedTasks(boardPath, notePath, board)
	if err != nil {
		return 0, 0, err
	}
	if len(ambiguousTargets) > 0 {
		return 0, 0, fmt.Errorf("the board wiki link [[%s]] is ambiguous: it could refer to the supporting note among multiple Markdown files; qualify the link with a unique path; the board was not changed", ambiguousTargets[0])
	}
	switch len(itemIDs) {
	case 0:
		return 0, 0, fmt.Errorf("no board task links to the supporting note %s; the board was not changed", filepath.Base(resolvedPath(notePath)))
	case 1:
		return itemIDs[0], columnIDs[0], nil
	default:
		return 0, 0, fmt.Errorf("the board has more than one task linking to the supporting note %s; resolve duplicate wiki links before completing; the board was not changed", filepath.Base(resolvedPath(notePath)))
	}
}

func scanLinkedTasks(boardPath, notePath string, board markdown.Board) ([]int, []int, []string, error) {
	noteCanonical := resolvedPath(notePath)
	root := filepath.Dir(resolvedPath(boardPath))
	if vaultRoot, ok := vaults.EnclosingVault(boardPath); ok {
		root = resolvedPath(vaultRoot)
	}
	files, err := vaults.IndexFiles(root)
	if err != nil {
		return nil, nil, nil, fmt.Errorf("the authorized note folder could not be inspected to resolve the board link: %w", err)
	}
	foundNote := false
	resolved := make([]string, len(files))
	for index, file := range files {
		resolved[index] = resolvedPath(file)
		if resolved[index] == noteCanonical {
			foundNote = true
		}
	}
	if !foundNote {
		return nil, nil, nil, fmt.Errorf("the supporting note %s is not an authorized Markdown note in the board folder; the board was not changed", filepath.Base(noteCanonical))
	}
	index := newCompletionIndex(resolved)

	var itemIDs, columnIDs []int
	var ambiguousTargets []string
	for _, column := range board.Columns {
		for _, card := range column.Cards {
			matched := false
			for _, reference := range vaults.ParseReferences(maskCardMarkdown(card.Text)) {
				target := strings.TrimSpace(reference.Target)
				if target == "" || strings.Contains(target, "://") {
					continue
				}
				matches := index.matches(target)
				if len(matches) == 0 {
					continue
				}
				includesNote := false
				for _, match := range matches {
					if resolved[match] == noteCanonical {
						includesNote = true
						break
					}
				}
				if !includesNote {
					continue
				}
				if len(matches) == 1 {
					matched = true
				} else {
					ambiguousTargets = append(ambiguousTargets, target)
				}
			}
			if matched {
				itemIDs = append(itemIDs, card.ID)
				columnIDs = append(columnIDs, column.ID)
			}
		}
	}
	return itemIDs, columnIDs, ambiguousTargets, nil
}

// completionIndex matches wiki targets against indexed Markdown files without
// treating dots in note names as file extensions. Only an explicit trailing
// ".md" is removed; a name such as "Plan v1.2" stays intact.
type completionIndex struct {
	full []string
	base []string
}

func newCompletionIndex(resolved []string) *completionIndex {
	index := &completionIndex{}
	for _, canonical := range resolved {
		slash := filepath.ToSlash(canonical)
		if strings.HasSuffix(strings.ToLower(slash), ".md") {
			slash = slash[:len(slash)-3]
		}
		lower := strings.ToLower(slash)
		index.full = append(index.full, lower)
		index.base = append(index.base, path.Base(lower))
	}
	return index
}

func (i *completionIndex) matches(rawTarget string) []int {
	target := rawTarget
	if decoded, err := url.PathUnescape(target); err == nil {
		target = decoded
	}
	normalized := strings.ToLower(strings.TrimSpace(target))
	normalized = strings.Trim(normalized, "/")
	if strings.HasSuffix(normalized, ".md") {
		normalized = normalized[:len(normalized)-3]
	}
	normalized = strings.Trim(normalized, "/")
	if normalized == "" {
		return nil
	}
	var matches []int
	if strings.Contains(normalized, "/") {
		for index, full := range i.full {
			if full == normalized || strings.HasSuffix(full, "/"+normalized) {
				matches = append(matches, index)
			}
		}
		return matches
	}
	for index, base := range i.base {
		if base == normalized {
			matches = append(matches, index)
		}
	}
	return matches
}

// maskCardMarkdown blanks fenced code, inline code spans, escaped brackets,
// HTML comments and Obsidian %% comments before wiki links are scanned.
func maskCardMarkdown(text string) string {
	normalized := strings.ReplaceAll(text, "\r\n", "\n")
	normalized = strings.ReplaceAll(normalized, "\r", "\n")
	src := []byte(normalized)
	dst := append([]byte(nil), src...)
	maskRange := func(start, end int) {
		for index := start; index < end && index < len(dst); index++ {
			if dst[index] != '\n' {
				dst[index] = ' '
			}
		}
	}
	lineEndAt := func(start int) int {
		if rel := bytes.IndexByte(src[start:], '\n'); rel >= 0 {
			return start + rel
		}
		return len(src)
	}
	index := 0
	atLineStart := true
	var fenceMarker byte
	fenceLength := 0
	htmlComment := false
	obsidianComment := false
	for index < len(src) {
		if fenceMarker != 0 {
			lineEnd := lineEndAt(index)
			trimmed := strings.TrimSpace(string(src[index:lineEnd]))
			maskRange(index, lineEnd)
			if marker, count, ok := fenceRun(trimmed); ok && marker == fenceMarker && count >= fenceLength {
				fenceMarker, fenceLength = 0, 0
			}
			index = lineEnd
			if index < len(src) && src[index] == '\n' {
				index++
			}
			atLineStart = true
			continue
		}
		if atLineStart && !htmlComment && !obsidianComment {
			lineEnd := lineEndAt(index)
			trimmed := strings.TrimSpace(string(src[index:lineEnd]))
			if marker, count, ok := fenceRun(trimmed); ok {
				fenceMarker, fenceLength = marker, count
				maskRange(index, lineEnd)
				index = lineEnd
				if index < len(src) && src[index] == '\n' {
					index++
				}
				atLineStart = true
				continue
			}
		}
		if htmlComment {
			if index+2 < len(src) && src[index] == '-' && src[index+1] == '-' && src[index+2] == '>' {
				maskRange(index, index+3)
				index += 3
				htmlComment = false
				atLineStart = false
				continue
			}
			if src[index] == '\n' {
				atLineStart = true
				index++
				continue
			}
			dst[index] = ' '
			index++
			atLineStart = false
			continue
		}
		if obsidianComment {
			if index+1 < len(src) && src[index] == '%' && src[index+1] == '%' {
				maskRange(index, index+2)
				index += 2
				obsidianComment = false
				atLineStart = false
				continue
			}
			if src[index] == '\n' {
				atLineStart = true
				index++
				continue
			}
			dst[index] = ' '
			index++
			atLineStart = false
			continue
		}
		current := src[index]
		if current == '\n' {
			atLineStart = true
			index++
			continue
		}
		if current == '`' {
			start := index
			endRun := index
			for endRun < len(src) && src[endRun] == '`' {
				endRun++
			}
			run := endRun - start
			closing := -1
			for cursor := endRun; cursor < len(src); {
				if src[cursor] != '`' {
					cursor++
					continue
				}
				end := cursor
				for end < len(src) && src[end] == '`' {
					end++
				}
				if end-cursor == run {
					closing = end
					break
				}
				cursor = end
			}
			if closing >= 0 {
				maskRange(start, closing)
				index = closing
				atLineStart = false
				continue
			}
			index = endRun
			atLineStart = false
			continue
		}
		if current == '<' && index+3 < len(src) && src[index+1] == '!' && src[index+2] == '-' && src[index+3] == '-' {
			htmlComment = true
			maskRange(index, index+4)
			index += 4
			atLineStart = false
			continue
		}
		if current == '%' && index+1 < len(src) && src[index+1] == '%' {
			obsidianComment = true
			maskRange(index, index+2)
			index += 2
			atLineStart = false
			continue
		}
		index++
		atLineStart = false
	}
	for index := 0; index < len(dst); index++ {
		if dst[index] != '[' {
			continue
		}
		backslashes := 0
		for cursor := index - 1; cursor >= 0 && dst[cursor] == '\\'; cursor-- {
			backslashes++
		}
		if backslashes%2 == 1 {
			dst[index] = ' '
		}
	}
	return string(dst)
}

func fenceRun(trimmed string) (byte, int, bool) {
	if trimmed == "" || (trimmed[0] != '`' && trimmed[0] != '~') {
		return 0, 0, false
	}
	marker := trimmed[0]
	count := 0
	for count < len(trimmed) && trimmed[count] == marker {
		count++
	}
	if count < 3 {
		return 0, 0, false
	}
	return marker, count, true
}

func resolvedPath(path string) string {
	absolute, err := filepath.Abs(path)
	if err != nil {
		absolute = filepath.Clean(path)
	}
	if resolved, resolveErr := filepath.EvalSymlinks(absolute); resolveErr == nil {
		return filepath.Clean(resolved)
	}
	current := filepath.Clean(absolute)
	var missing []string
	for {
		parent := filepath.Dir(current)
		if parent == current {
			return filepath.Clean(absolute)
		}
		missing = append(missing, filepath.Base(current))
		current = parent
		resolved, resolveErr := filepath.EvalSymlinks(current)
		if resolveErr != nil {
			continue
		}
		for index := len(missing) - 1; index >= 0; index-- {
			resolved = filepath.Join(resolved, missing[index])
		}
		return filepath.Clean(resolved)
	}
}

func sameResolvedPath(first, second string) bool {
	return resolvedPath(first) == resolvedPath(second)
}

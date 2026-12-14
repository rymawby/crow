// Package filing performs the guarded destination writes shared by the TUI and
// headless CLI: a workspace membership backed by Markdown, or one Obsidian
// board column through the task insertion path. A failed destination write
// leaves the Inbox row active.
package filing

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"
	"unicode"

	"crow/tui/internal/capture"
	"crow/tui/internal/markdown"
	"crow/tui/internal/safeio"
	"crow/tui/internal/workspace"
)

var (
	ErrCaptureFolder = errors.New("choose a capture folder before filing this card")
	ErrNotActive     = errors.New("that Inbox card is no longer active")
	ErrInvalidColumn = errors.New("that board column no longer exists")
)

// Result describes a successful filing.
type Result struct {
	Item         capture.Item
	NotePath     string
	MembershipID string
	BoardPath    string
	ColumnTitle  string
	ColumnID     int
	Workflow     string
	BoardItemID  *int
	Warning      string
}

// Committed describes a filing that became durable. Kind is "workflow" or
// "board"; Result carries the destination identity used by automation events.
type Committed struct {
	Kind     string
	Workflow markdown.Workflow
	Result   Result
}

// Hook runs after a durable filing. Its failure is reported in Result.Warning
// and never rolls the filing back.
type Hook func(Committed) error

// ToWorkflowWithHook files an active Inbox card and then invokes the optional
// committed hook.
func ToWorkflowWithHook(ws *workspace.Workspace, workspacePath, itemID string, workflow markdown.Workflow, folder string, now time.Time, hook Hook) (Result, error) {
	return toWorkflow(ws, workspacePath, itemID, workflow, folder, now, hook)
}

// ToBoardAtRevisionWithHook files an active Inbox card at a captured board
// revision and then invokes the optional committed hook.
func ToBoardAtRevisionWithHook(ws *workspace.Workspace, workspacePath, itemID, boardPath string, columnIndex int, folder string, now time.Time, expected safeio.Revision, hook Hook) (Result, error) {
	return toBoard(ws, workspacePath, itemID, boardPath, columnIndex, folder, now, &expected, hook)
}

// ToWorkflow files an active Inbox card into a workflow destination.
func ToWorkflow(ws *workspace.Workspace, workspacePath, itemID string, workflow markdown.Workflow, folder string, now time.Time) (Result, error) {
	return toWorkflow(ws, workspacePath, itemID, workflow, folder, now, nil)
}

func toWorkflow(ws *workspace.Workspace, workspacePath, itemID string, workflow markdown.Workflow, folder string, now time.Time, hook Hook) (Result, error) {
	item, ok := activeItem(ws, itemID)
	if !ok {
		return Result{}, ErrNotActive
	}
	if folder == "" {
		folder = ws.CaptureFolder
	}
	text := capture.BackingText(item)
	notePath, _, err := ensureNote(folder, item, text)
	if err != nil {
		return Result{}, err
	}
	previous := item
	record, hadRecord := ws.InboxRequests[item.RequestID]

	file, added := ws.AddFile(capture.NewID(), notePath, workflow)
	if !added {
		for index := range ws.Files {
			if ws.Files[index].ID == file.ID {
				ws.Files[index].Override = workflow
				file = ws.Files[index]
				break
			}
		}
	}
	ws.MarkInboxFiled(item.ID, workflow.Label(), false, notePath, "", nil, notePath, "", now)
	if err := ws.Save(workspacePath); err != nil {
		restoreItem(ws, previous, record, hadRecord)
		return Result{}, fmt.Errorf("the destination could not be saved: %w", err)
	}
	filed, _ := ws.InboxItem(item.ID)
	result := Result{Item: filed, NotePath: notePath, MembershipID: file.ID, Workflow: string(workflow)}
	if warning := runHook(hook, Committed{Kind: "workflow", Workflow: workflow, Result: result}); warning != "" {
		result.Warning = warning
	}
	return result, nil
}

// ToBoard files an active Inbox card into a column of an explicit Obsidian
// board. The board path identifies one source file; columnIndex is its
// positional identity in the current revision.
func ToBoard(ws *workspace.Workspace, workspacePath, itemID, boardPath string, columnIndex int, folder string, now time.Time) (Result, error) {
	return toBoard(ws, workspacePath, itemID, boardPath, columnIndex, folder, now, nil, nil)
}

// ToBoardWithHook files into a board and then invokes the optional committed
// hook. The caller that already displayed a revision should use
// ToBoardAtRevisionWithHook instead.
func ToBoardWithHook(ws *workspace.Workspace, workspacePath, itemID, boardPath string, columnIndex int, folder string, now time.Time, hook Hook) (Result, error) {
	return toBoard(ws, workspacePath, itemID, boardPath, columnIndex, folder, now, nil, hook)
}

// ToBoardAtRevision requires the column index to belong to the same board
// revision the user saw when choosing their destination.
func ToBoardAtRevision(ws *workspace.Workspace, workspacePath, itemID, boardPath string, columnIndex int, folder string, now time.Time, expected safeio.Revision) (Result, error) {
	return toBoard(ws, workspacePath, itemID, boardPath, columnIndex, folder, now, &expected, nil)
}

func toBoard(ws *workspace.Workspace, workspacePath, itemID, boardPath string, columnIndex int, folder string, now time.Time, expected *safeio.Revision, hook Hook) (Result, error) {
	item, ok := activeItem(ws, itemID)
	if !ok {
		return Result{}, ErrNotActive
	}
	if strings.TrimSpace(boardPath) == "" {
		return Result{}, errors.New("choose an Obsidian board before filing")
	}
	absolute, err := filepath.Abs(boardPath)
	if err != nil {
		return Result{}, err
	}
	canonical := filepath.Clean(absolute)
	snapshot, err := safeio.Read(canonical)
	if err != nil {
		return Result{}, fmt.Errorf("the board could not be read: %w", err)
	}
	if expected != nil && snapshot.Revision != *expected {
		return Result{}, errors.New("the board changed on disk; reload it and choose the destination again")
	}
	if !markdown.IsKanbanBoard(snapshot.Text) {
		return Result{}, errors.New("the destination lacks an Obsidian Kanban board marker")
	}
	board := markdown.ParseBoard(snapshot.Text)
	if columnIndex < 0 || columnIndex >= len(board.Columns) {
		return Result{}, ErrInvalidColumn
	}
	column := board.Columns[columnIndex]
	taskText, err := boardTaskText(item)
	if err != nil {
		return Result{}, err
	}
	if err := materializeNote(item); err != nil {
		return Result{}, err
	}
	updated, err := markdown.InsertTask(snapshot.Text, column.ID, taskText)
	if err != nil {
		return Result{}, fmt.Errorf("the card could not be inserted: %w", err)
	}
	written, err := safeio.Save(canonical, updated, snapshot.Revision)
	if err != nil {
		return Result{}, fmt.Errorf("the board changed on disk; the Inbox card was kept: %w", err)
	}
	newItemID := locateInserted(updated, column.ID, taskText)
	title := strings.TrimSuffix(filepath.Base(canonical), filepath.Ext(canonical))
	label := title + " · " + column.Title

	previous := item
	record, hadRecord := ws.InboxRequests[item.RequestID]
	ws.MarkInboxFiled(item.ID, label, true, canonical, "", newItemID, "", written.Revision.String(), now)
	if err := ws.Save(workspacePath); err != nil {
		restoreItem(ws, previous, record, hadRecord)
		rollbackErr := rollbackBoard(canonical, snapshot.Text, written.Revision)
		if rollbackErr != nil {
			return Result{}, fmt.Errorf("the Inbox could not be saved: %v; the board could not be restored: %v", err, rollbackErr)
		}
		return Result{}, fmt.Errorf("the Inbox could not be saved; the board was restored: %w", err)
	}
	filed, _ := ws.InboxItem(item.ID)
	result := Result{Item: filed, BoardPath: canonical, ColumnTitle: column.Title, ColumnID: column.ID, BoardItemID: newItemID}
	if filed.NotePath != "" {
		result.NotePath = filed.NotePath
	}
	if warning := runHook(hook, Committed{Kind: "board", Result: result}); warning != "" {
		result.Warning = warning
	}
	return result, nil
}

func runHook(hook Hook, committed Committed) string {
	if hook == nil {
		return ""
	}
	if err := hook(committed); err != nil {
		return "The destination was kept, but its automation did not run: " + err.Error()
	}
	return ""
}

func activeItem(ws *workspace.Workspace, itemID string) (capture.Item, bool) {
	item, ok := ws.InboxItem(itemID)
	if !ok || item.IsFiled() {
		return capture.Item{}, false
	}
	return item, true
}

func boardTaskText(item capture.Item) (string, error) {
	if item.NotePath != "" {
		if info, err := os.Stat(item.NotePath); err == nil && info.Mode().IsRegular() {
			name := strings.TrimSuffix(filepath.Base(item.NotePath), filepath.Ext(item.NotePath))
			return "[[" + name + "]]", nil
		}
	}
	return capture.BoardTaskText(item), nil
}

// materializeNote fills a still-empty note created by newMarkdown. A note with
// user edits is left untouched.
func materializeNote(item capture.Item) error {
	if item.NotePath == "" {
		return nil
	}
	info, err := os.Stat(item.NotePath)
	if err != nil || !info.Mode().IsRegular() || info.Size() != 0 {
		return nil
	}
	snapshot, err := safeio.Read(item.NotePath)
	if err != nil {
		return err
	}
	_, err = safeio.Save(item.NotePath, capture.BackingText(item), snapshot.Revision)
	return err
}

// ensureNote returns an existing note for the item, materializes a still-empty
// newMarkdown note, or creates a unique backing note. It never overwrites user
// edits and reuses an identical existing note on retry.
func ensureNote(folder string, item capture.Item, text string) (string, bool, error) {
	if item.NotePath != "" {
		if info, err := os.Stat(item.NotePath); err == nil && info.Mode().IsRegular() {
			if info.Size() == 0 {
				snapshot, err := safeio.Read(item.NotePath)
				if err != nil {
					return "", false, err
				}
				if _, err := safeio.Save(item.NotePath, text, snapshot.Revision); err != nil {
					return "", false, err
				}
			}
			return item.NotePath, false, nil
		}
	}
	if strings.TrimSpace(folder) == "" {
		return "", false, ErrCaptureFolder
	}
	if err := os.MkdirAll(folder, 0o700); err != nil {
		return "", false, fmt.Errorf("the capture folder could not be prepared: %w", err)
	}
	slug := slugify(item.Title)
	candidates := []string{filepath.Join(folder, slug+".md")}
	for attempt := 2; attempt <= 100; attempt++ {
		candidates = append(candidates, filepath.Join(folder, fmt.Sprintf("%s-%d.md", slug, attempt)))
	}
	for _, candidate := range candidates {
		info, err := os.Lstat(candidate)
		if err != nil {
			if errors.Is(err, os.ErrNotExist) {
				continue
			}
			return "", false, err
		}
		if !info.Mode().IsRegular() || info.Mode()&os.ModeSymlink != 0 {
			continue
		}
		data, err := os.ReadFile(candidate)
		if err == nil && string(data) == text {
			return candidate, false, nil
		}
	}
	for _, candidate := range candidates {
		if _, err := os.Lstat(candidate); err == nil {
			continue
		}
		handle, err := os.OpenFile(candidate, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600)
		if err != nil {
			continue
		}
		if _, err := handle.WriteString(text); err != nil {
			handle.Close()
			_ = os.Remove(candidate)
			return "", false, err
		}
		if err := handle.Sync(); err != nil {
			handle.Close()
			_ = os.Remove(candidate)
			return "", false, err
		}
		if err := handle.Close(); err != nil {
			_ = os.Remove(candidate)
			return "", false, err
		}
		return candidate, true, nil
	}
	return "", false, errors.New("could not choose a unique capture note name")
}

func restoreItem(ws *workspace.Workspace, previous capture.Item, record capture.RequestRecord, hadRecord bool) {
	for index := range ws.InboxItems {
		if ws.InboxItems[index].ID == previous.ID {
			ws.InboxItems[index] = previous
			break
		}
	}
	if previous.RequestID == "" {
		return
	}
	if hadRecord {
		ws.InboxRequests[previous.RequestID] = record
	} else {
		delete(ws.InboxRequests, previous.RequestID)
	}
}

func rollbackBoard(path, text string, revision safeio.Revision) error {
	_, err := safeio.Save(path, text, revision)
	return err
}

func locateInserted(boardText string, columnID int, taskText string) *int {
	first := strings.Split(strings.ReplaceAll(strings.ReplaceAll(taskText, "\r\n", "\n"), "\r", "\n"), "\n")[0]
	first = strings.TrimSpace(first)
	first = strings.TrimPrefix(first, "- [ ] ")
	board := markdown.ParseBoard(boardText)
	for _, column := range board.Columns {
		if column.ID != columnID {
			continue
		}
		for _, item := range column.Cards {
			if strings.TrimSpace(item.Text) == strings.TrimSpace(first) {
				id := item.ID
				return &id
			}
		}
	}
	return nil
}

func slugify(value string) string {
	var builder strings.Builder
	dash := false
	for _, r := range strings.ToLower(value) {
		if unicode.IsLetter(r) || unicode.IsDigit(r) {
			builder.WriteRune(r)
			dash = false
		} else if !dash && builder.Len() > 0 {
			builder.WriteRune('-')
			dash = true
		}
	}
	result := strings.Trim(builder.String(), "-")
	if len([]rune(result)) > 60 {
		result = string([]rune(result)[:60])
	}
	if result == "" {
		result = "card"
	}
	return result
}

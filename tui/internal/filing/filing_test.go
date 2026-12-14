package filing

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"crow/tui/internal/capture"
	"crow/tui/internal/markdown"
	"crow/tui/internal/workspace"
)

func TestFileToWorkflowCreatesBackingNoteMembershipAndFiledHistory(t *testing.T) {
	dir := t.TempDir()
	workspacePath := filepath.Join(dir, "workspace.json")
	folder := filepath.Join(dir, "inbox")
	if err := os.MkdirAll(folder, 0o700); err != nil {
		t.Fatal(err)
	}
	ws := workspace.New()
	ws.CaptureFolder = folder
	request := capture.Request{Title: "Reading", Origin: "Alfred", Body: "Selected", SourceURL: "https://example.test/a"}
	item := ws.CommitCapture(request, "Reading", "", nil, nil, time.Unix(1, 0))
	if err := ws.Save(workspacePath); err != nil {
		t.Fatal(err)
	}

	result, err := ToWorkflow(ws, workspacePath, item.ID, markdown.Work, folder, time.Unix(2, 0))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasSuffix(result.NotePath, "reading.md") {
		t.Errorf("note path = %q", result.NotePath)
	}
	if text := read(t, result.NotePath); !strings.Contains(text, "# Reading") || !strings.Contains(text, "https://example.test/a") {
		t.Errorf("note text = %q", text)
	}
	if len(ws.Files) != 1 || ws.Files[0].Path != result.NotePath || ws.Files[0].Override != markdown.Work {
		t.Errorf("membership = %#v", ws.Files)
	}
	if len(ws.ActiveInbox()) != 0 {
		t.Error("the filed card is still active")
	}
	filed := ws.FiledInbox()
	if len(filed) != 1 || filed[0].DestinationLabel != "Work" || filed[0].DestinationIsBoard || filed[0].NotePath != result.NotePath {
		t.Errorf("filed = %#v", filed)
	}
	reloaded, err := workspace.Load(workspacePath)
	if err != nil {
		t.Fatal(err)
	}
	if len(reloaded.FiledInbox()) != 1 || len(reloaded.Files) != 1 {
		t.Errorf("reloaded = %#v / %#v", reloaded.FiledInbox(), reloaded.Files)
	}

	if _, err := ToWorkflow(ws, workspacePath, item.ID, markdown.Done, folder, time.Unix(3, 0)); err == nil {
		t.Error("filing an already filed card succeeded")
	}
}

func TestFileToWorkflowReusesAnIdenticalNoteInsteadOfDuplicating(t *testing.T) {
	dir := t.TempDir()
	workspacePath := filepath.Join(dir, "workspace.json")
	folder := filepath.Join(dir, "inbox")
	if err := os.MkdirAll(folder, 0o700); err != nil {
		t.Fatal(err)
	}
	ws := workspace.New()
	ws.CaptureFolder = folder
	request := capture.Request{Title: "Reading", Body: "Selected"}
	first := ws.CommitCapture(request, "Reading", "", nil, nil, time.Unix(1, 0))
	if err := ws.Save(workspacePath); err != nil {
		t.Fatal(err)
	}
	firstResult, err := ToWorkflow(ws, workspacePath, first.ID, markdown.Work, folder, time.Unix(2, 0))
	if err != nil {
		t.Fatal(err)
	}

	second := ws.CommitCapture(capture.Request{Title: "Reading", Body: "Selected"}, "Reading", "", nil, nil, time.Unix(3, 0))
	if err := ws.Save(workspacePath); err != nil {
		t.Fatal(err)
	}
	secondResult, err := ToWorkflow(ws, workspacePath, second.ID, markdown.Work, folder, time.Unix(4, 0))
	if err != nil {
		t.Fatal(err)
	}
	if secondResult.NotePath != firstResult.NotePath {
		t.Errorf("paths = %q and %q, want the existing identical note reused", firstResult.NotePath, secondResult.NotePath)
	}
	entries, err := os.ReadDir(folder)
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) != 1 {
		t.Errorf("folder entries = %d, want one note", len(entries))
	}
	if len(ws.Files) != 1 {
		t.Errorf("memberships = %#v, want one note-backed card", ws.Files)
	}
}

func TestFileToWorkflowRequiresAFolderAndKeepsTheCardActive(t *testing.T) {
	dir := t.TempDir()
	workspacePath := filepath.Join(dir, "workspace.json")
	ws := workspace.New()
	item := ws.CommitCapture(capture.Request{Title: "No folder"}, "No folder", "", nil, nil, time.Unix(1, 0))
	if err := ws.Save(workspacePath); err != nil {
		t.Fatal(err)
	}
	if _, err := ToWorkflow(ws, workspacePath, item.ID, markdown.Work, "", time.Unix(2, 0)); err == nil {
		t.Fatal("filing without a folder succeeded")
	}
	if len(ws.ActiveInbox()) != 1 {
		t.Error("a failed filing removed the active card")
	}
}

func TestFileToBoardInsertsTaskPreservesBoardAndRecordsDestination(t *testing.T) {
	dir := t.TempDir()
	workspacePath := filepath.Join(dir, "workspace.json")
	boardPath := filepath.Join(dir, "Board.md")
	original := "---\nkanban-plugin: board\n---\n## To do\n- [ ] Existing\n## Done\n\n%% kanban:settings\n```\n{}\n```\n%%\n"
	if err := os.WriteFile(boardPath, []byte(original), 0o600); err != nil {
		t.Fatal(err)
	}
	ws := workspace.New()
	item := ws.CommitCapture(capture.Request{Title: "Reading", Body: "Selected"}, "Reading", "", nil, nil, time.Unix(1, 0))
	if err := ws.Save(workspacePath); err != nil {
		t.Fatal(err)
	}
	result, err := ToBoard(ws, workspacePath, item.ID, boardPath, 1, "", time.Unix(2, 0))
	if err != nil {
		t.Fatal(err)
	}
	board := read(t, boardPath)
	if !strings.Contains(board, "## Done\n- [ ] Reading\n  Selected") {
		t.Errorf("board = %q, want the task with details in Done", board)
	}
	if !strings.Contains(board, "- [ ] Existing") || !strings.Contains(board, "%% kanban:settings") {
		t.Error("unrelated board content or settings changed")
	}
	filed := ws.FiledInbox()
	if len(filed) != 1 || !filed[0].DestinationIsBoard || filed[0].DestinationLabel != "Board · Done" {
		t.Fatalf("filed = %#v", filed)
	}
	if result.BoardItemID == nil || filed[0].DestinationItemID == nil || *result.BoardItemID != *filed[0].DestinationItemID {
		t.Errorf("result = %#v, filed = %#v", result, filed[0])
	}
}

func TestFileToBoardRejectsInvalidColumnWithoutWriting(t *testing.T) {
	dir := t.TempDir()
	workspacePath := filepath.Join(dir, "workspace.json")
	boardPath := filepath.Join(dir, "Board.md")
	original := "---\nkanban-plugin: board\n---\n## To do\n- [ ] Existing\n"
	if err := os.WriteFile(boardPath, []byte(original), 0o600); err != nil {
		t.Fatal(err)
	}
	ws := workspace.New()
	item := ws.CommitCapture(capture.Request{Title: "Reading"}, "Reading", "", nil, nil, time.Unix(1, 0))
	if err := ws.Save(workspacePath); err != nil {
		t.Fatal(err)
	}
	if _, err := ToBoard(ws, workspacePath, item.ID, boardPath, 9, "", time.Unix(2, 0)); err == nil {
		t.Fatal("an invalid column succeeded")
	}
	if got := read(t, boardPath); got != original {
		t.Errorf("board changed: %q", got)
	}
	if len(ws.ActiveInbox()) != 1 {
		t.Error("the active card was removed after a failed board filing")
	}
}

func TestFileToBoardRollsBackTheBoardWhenTheWorkspaceCannotBeSaved(t *testing.T) {
	dir := t.TempDir()
	workspacePath := filepath.Join(dir, "workspace.json")
	boardPath := filepath.Join(dir, "Board.md")
	original := "---\nkanban-plugin: board\n---\n## To do\n- [ ] Existing\n"
	if err := os.WriteFile(boardPath, []byte(original), 0o600); err != nil {
		t.Fatal(err)
	}
	ws := workspace.New()
	item := ws.CommitCapture(capture.Request{Title: "Reading"}, "Reading", "", nil, nil, time.Unix(1, 0))
	if err := ws.Save(workspacePath); err != nil {
		t.Fatal(err)
	}
	// Simulate another process changing the workspace after this session loaded it.
	other, err := workspace.Load(workspacePath)
	if err != nil {
		t.Fatal(err)
	}
	other.LastView = "Done"
	if err := other.Save(workspacePath); err != nil {
		t.Fatal(err)
	}
	if _, err := ToBoard(ws, workspacePath, item.ID, boardPath, 0, "", time.Unix(2, 0)); err == nil {
		t.Fatal("a stale workspace save succeeded")
	}
	if got := read(t, boardPath); got != original {
		t.Errorf("board was not rolled back: %q", got)
	}
	if len(ws.ActiveInbox()) != 1 {
		t.Error("the in-memory card was not left active")
	}
}

func TestFileToBoardMaterializesAnEmptyNewMarkdownNote(t *testing.T) {
	dir := t.TempDir()
	workspacePath := filepath.Join(dir, "workspace.json")
	boardPath := filepath.Join(dir, "Board.md")
	if err := os.WriteFile(boardPath, []byte("---\nkanban-plugin: board\n---\n## To do\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	note := filepath.Join(dir, "reading.md")
	if err := os.WriteFile(note, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	ws := workspace.New()
	item := ws.CommitCapture(capture.Request{Title: "Reading", Body: "Selected", NewMarkdown: true}, "Reading", note, nil, nil, time.Unix(1, 0))
	if err := ws.Save(workspacePath); err != nil {
		t.Fatal(err)
	}
	if _, err := ToBoard(ws, workspacePath, item.ID, boardPath, 0, "", time.Unix(2, 0)); err != nil {
		t.Fatal(err)
	}
	if text := read(t, note); !strings.Contains(text, "Selected") || !strings.Contains(text, "# Reading") {
		t.Errorf("empty newMarkdown note was not materialized: %q", text)
	}
	if board := read(t, boardPath); !strings.Contains(board, "- [ ] [[reading]]") {
		t.Errorf("board = %q", board)
	}
}

func TestFileToBoardUsesANoteLinkWhenBackingNoteExists(t *testing.T) {
	dir := t.TempDir()
	workspacePath := filepath.Join(dir, "workspace.json")
	boardPath := filepath.Join(dir, "Board.md")
	if err := os.WriteFile(boardPath, []byte("---\nkanban-plugin: board\n---\n## To do\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	folder := filepath.Join(dir, "inbox")
	if err := os.MkdirAll(folder, 0o700); err != nil {
		t.Fatal(err)
	}
	ws := workspace.New()
	item := ws.CommitCapture(capture.Request{Title: "Reading", Body: "Selected"}, "Reading", filepath.Join(folder, "reading.md"), nil, nil, time.Unix(1, 0))
	if err := os.WriteFile(item.NotePath, []byte("# Reading\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := ws.Save(workspacePath); err != nil {
		t.Fatal(err)
	}
	if _, err := ToBoard(ws, workspacePath, item.ID, boardPath, 0, folder, time.Unix(2, 0)); err != nil {
		t.Fatal(err)
	}
	if board := read(t, boardPath); !strings.Contains(board, "- [ ] [[reading]]") {
		t.Errorf("board = %q, want a note link", board)
	}
}

func read(t *testing.T, path string) string {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return string(data)
}

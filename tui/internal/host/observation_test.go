package host

import (
	"bytes"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"crow/tui/internal/automation"
	"crow/tui/internal/capture"
	"crow/tui/internal/markdown"
	"crow/tui/internal/observation"
	"crow/tui/internal/workspace"
)

func testObservationWorkspace(t *testing.T, dir string, build func(*workspace.Workspace, string)) string {
	t.Helper()
	path := filepath.Join(dir, "workspace.json")
	ws := workspace.New()
	if build != nil {
		build(ws, dir)
	}
	if err := ws.Save(path); err != nil {
		t.Fatal(err)
	}
	return path
}

func TestScanObservationBuildsStableNoteAndBoardTargets(t *testing.T) {
	dir := t.TempDir()
	note := writeTestNote(t, dir, "note.md", "---\nstatus: work\nproject: Crow\n---\n# Alpha note\n\nBody\n")
	missing := filepath.Join(dir, "missing.md")
	memberBoard := writeTestNote(t, dir, "Member.md", "---\nkanban-plugin: board\n---\n## To do\n- [ ] Member task\n")
	openBoard := writeTestNote(t, dir, "Open.md", "---\nkanban-plugin: board\n---\n## Done\n- [ ] Open task\n")
	workspacePath := testObservationWorkspace(t, dir, func(ws *workspace.Workspace, dir string) {
		ws.AddFile("m1", note, "")
		ws.AddFile("m2", missing, "")
		ws.AddFile("m3", memberBoard, "")
		ws.RecordOpenBoard(openBoard, "Open")
	})
	h := testHost(t, dir, Options{WorkspacePath: workspacePath})
	scan, err := h.ScanObservation()
	if err != nil {
		t.Fatal(err)
	}
	if scan.WorkspaceRevision == "" {
		t.Error("scan did not report a workspace revision")
	}
	if len(scan.Notes) != 1 {
		t.Fatalf("notes = %#v, want exactly the readable non-board membership", scan.Notes)
	}
	got := scan.Notes[0]
	if got.CardKey != "workspace:m1" || got.ColumnID != "workflow:work" || got.ColumnName != "Work" || got.Title != "Alpha note" {
		t.Fatalf("note target = %#v", got)
	}
	if got.Revision == "" || got.FrontMatter["project"] != "Crow" {
		t.Fatalf("note metadata = %#v", got)
	}
	if len(scan.Boards) != 2 {
		t.Fatalf("boards = %#v, want the member board and the opened board", scan.Boards)
	}
	for _, board := range scan.Boards {
		if board.Path != memberBoard && board.Path != openBoard {
			t.Fatalf("unexpected board target %q", board.Path)
		}
		if board.Revision == "" || len(board.Columns) != 1 || len(board.Columns[0].Cards) != 1 {
			t.Fatalf("board target = %#v", board)
		}
	}
}

func TestObservedBoardEditRunsOnlyAfterExactAcknowledgmentAndOncePerRevision(t *testing.T) {
	dir := t.TempDir()
	board := writeTestNote(t, dir, "Board.md", "---\nkanban-plugin: board\n---\n## To do\n- [ ] Alpha\n")
	folder := filepath.Join(dir, "automation")
	if err := os.MkdirAll(folder, 0o700); err != nil {
		t.Fatal(err)
	}
	columnID, itemID := testBoardIDs(t, board)
	rules := "version: 1\nrules:\n  - id: board-edit\n    name: Board edit\n    column: '" +
		observation.BoardColumnID(board, columnID) + "'\n    columnName: To do\n    event: edited\n    action:\n      type: script\n      script: /scripts/edit.sh\n    completion: manual\n"
	if err := os.WriteFile(filepath.Join(folder, "rules.yaml"), []byte(rules), 0o600); err != nil {
		t.Fatal(err)
	}
	workspacePath := testObservationWorkspace(t, dir, func(ws *workspace.Workspace, dir string) {
		ws.RecordOpenBoard(board, "Board")
	})
	scripts := &fakeScripts{}
	h := testHost(t, dir, Options{WorkspacePath: workspacePath, AutomationFolder: folder, ScriptExecutor: scripts})
	change := observation.Change{
		Kind: observation.Edited, Path: board, CardKey: observation.BoardCardKey(board, itemID),
		ColumnID: observation.BoardColumnID(board, columnID), ColumnName: "To do",
		Title: "Alpha", ItemID: itemID, Revision: "rev-before-ack",
	}
	outcome, err := h.DispatchObserved([]observation.Change{change})
	if err != nil {
		t.Fatal(err)
	}
	if scripts.count() != 0 {
		t.Fatal("an unacknowledged observed edit executed its script")
	}
	if len(outcome.Runs) != 1 || outcome.Runs[0].State != automation.RunSkipped {
		t.Fatalf("runs = %#v, want one skipped run until acknowledgment", outcome.Runs)
	}
	if _, err := h.AcknowledgeAutomation(); err != nil {
		t.Fatal(err)
	}
	change.Revision = "rev2"
	outcome, err = h.DispatchObserved([]observation.Change{change})
	if err != nil {
		t.Fatal(err)
	}
	if scripts.count() != 1 {
		t.Fatalf("script runs = %d, want one after the exact acknowledgment", scripts.count())
	}
	if len(outcome.Runs) != 1 || outcome.Runs[0].State != automation.RunStarted {
		t.Fatalf("runs = %#v", outcome.Runs)
	}
	outcome, err = h.DispatchObserved([]observation.Change{change})
	if err != nil {
		t.Fatal(err)
	}
	if scripts.count() != 1 || outcome.Duplicates != 1 {
		t.Fatalf("script runs/duplicates = %d/%d, want one run and one duplicate", scripts.count(), outcome.Duplicates)
	}
}

func TestObservedDestinationAdditionIsDeferredWhileTheSourceRunBlocksMovement(t *testing.T) {
	dir := t.TempDir()
	board := writeTestNote(t, dir, "Board.md", "---\nkanban-plugin: board\n---\n## To do\n- [ ] Alpha\n## Done\n- [ ] Alpha\n")
	workspacePath := testObservationWorkspace(t, dir, func(ws *workspace.Workspace, dir string) {
		ws.RecordOpenBoard(board, "Board")
		ws.Automation.AppendRuns(automation.Run{
			ID: "run-1", RuleID: "build", RuleName: "Build",
			CardKey: observation.BoardCardKey(board, 2), ColumnID: observation.BoardColumnID(board, 0),
			State: automation.RunStarted, Completion: automation.CompletionManual,
			StartedAt: time.Unix(10, 0), CardTitle: "Alpha",
		})
	})
	toDoColumn, toDoItem := testBoardIDs(t, board)
	content, err := os.ReadFile(board)
	if err != nil {
		t.Fatal(err)
	}
	parsed := markdown.ParseBoard(string(content))
	doneColumn := parsed.Columns[1].ID
	doneItem := parsed.Columns[1].Cards[0].ID
	scripts := &fakeScripts{}
	h := testHost(t, dir, Options{WorkspacePath: workspacePath, ScriptExecutor: scripts})
	change := observation.Change{
		Kind: observation.Added, Path: board, CardKey: observation.BoardCardKey(board, doneItem),
		ColumnID: observation.BoardColumnID(board, doneColumn), ColumnName: "Done",
		Title: "Alpha", ItemID: doneItem, Revision: "rev-move",
		MoveFrom: observation.BoardCardKey(board, toDoItem),
	}
	_ = toDoColumn
	outcome, err := h.DispatchObserved([]observation.Change{change})
	if err != nil {
		t.Fatal(err)
	}
	if len(outcome.Deferred) != 1 {
		t.Fatalf("deferred = %#v, want the destination action held back", outcome.Deferred)
	}
	if len(outcome.Runs) != 0 || scripts.count() != 0 {
		t.Fatalf("runs = %#v, script runs = %d", outcome.Runs, scripts.count())
	}
}

func TestObservedBoardAdditionAlreadyFiledByTheCLIIsNotDispatchedTwice(t *testing.T) {
	dir := t.TempDir()
	board := writeTestNote(t, dir, "Board.md", "---\nkanban-plugin: board\n---\n## To do\n- [ ] Filed capture\n")
	columnID, itemID := testBoardIDs(t, board)
	workspacePath := testObservationWorkspace(t, dir, func(ws *workspace.Workspace, dir string) {
		ws.RecordOpenBoard(board, "Board")
		item := ws.CommitCapture(capture.Request{Title: "Filed capture"}, "Filed capture", "", nil, nil, time.Unix(1, 0))
		ws.MarkInboxFiled(item.ID, "To do", true, board, "", &itemID, "", "rev-filed", time.Unix(2, 0))
	})
	scripts := &fakeScripts{}
	h := testHost(t, dir, Options{WorkspacePath: workspacePath, ScriptExecutor: scripts})
	change := observation.Change{
		Kind: observation.Added, Path: board, CardKey: observation.BoardCardKey(board, itemID),
		ColumnID: observation.BoardColumnID(board, columnID), ColumnName: "To do",
		Title: "Filed capture", ItemID: itemID, Revision: "rev-filed",
	}
	outcome, err := h.DispatchObserved([]observation.Change{change})
	if err != nil {
		t.Fatal(err)
	}
	if len(outcome.AlreadyCommitted) != 1 {
		t.Fatalf("already committed = %#v, want the committed CLI filing recognized", outcome.AlreadyCommitted)
	}
	if len(outcome.Runs) != 0 || scripts.count() != 0 {
		t.Fatalf("runs = %#v, script runs = %d", outcome.Runs, scripts.count())
	}
	change.Title = "Unrelated task at the same line"
	change.Revision = "later-revision"
	outcome, err = h.DispatchObserved([]observation.Change{change})
	if err != nil || len(outcome.AlreadyCommitted) != 0 {
		t.Fatalf("later addition was mistaken for an old filing: %+v, %v", outcome, err)
	}

}

func testBoardIDs(t *testing.T, path string) (int, int) {
	t.Helper()
	content, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	board := markdown.ParseBoard(string(content))
	if len(board.Columns) == 0 || len(board.Columns[0].Cards) == 0 {
		t.Fatalf("fixture board %q has no first column card", path)
	}
	return board.Columns[0].ID, board.Columns[0].Cards[0].ID
}

func writeTestNote(t *testing.T, dir, name, content string) string {
	t.Helper()
	path := filepath.Join(dir, name)
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
	return path
}

func TestScanObservationHandlesFiveHundredSmallNotes(t *testing.T) {
	dir := t.TempDir()
	workspacePath := testObservationWorkspace(t, dir, func(ws *workspace.Workspace, dir string) {
		for index := 0; index < 500; index++ {
			name := "note-" + strconv.Itoa(index) + ".md"
			path := writeTestNote(t, dir, name, "---\nstatus: work\nproject: Fixture\n---\n# Note "+strconv.Itoa(index)+"\n\n"+strings.Repeat("body text\n", 40))
			ws.AddFile("m"+strconv.Itoa(index), path, "")
		}
	})
	h := testHost(t, dir, Options{WorkspacePath: workspacePath})
	start := time.Now()
	scan, err := h.ScanObservation()
	first := time.Since(start)
	if err != nil {
		t.Fatal(err)
	}
	if len(scan.Notes) != 500 {
		t.Fatalf("notes = %d, want 500", len(scan.Notes))
	}
	start = time.Now()
	if _, err := h.ScanObservation(); err != nil {
		t.Fatal(err)
	}
	warm := time.Since(start)
	t.Logf("500-note observation scan: first %s, warm %s", first, warm)
	if warm > 10*time.Second {
		t.Fatalf("the representative scan took %s, too slow for periodic observation", warm)
	}
}

func TestRefreshThreadsDoesNotRewriteTheWorkspaceWhenNothingChanged(t *testing.T) {
	dir := t.TempDir()
	thread := "thread-unknown"
	workspacePath := testObservationWorkspace(t, dir, func(ws *workspace.Workspace, dir string) {
		ws.Automation.AppendRuns(automation.Run{
			ID: "run-unknown", RuleID: "rule", RuleName: "Rule", CardKey: "workspace:m1",
			State: automation.RunStarted, Completion: automation.CompletionT3Tracked,
			StartedAt: time.Unix(1, 0), ThreadID: thread,
		})
	})
	h := testHost(t, dir, Options{
		WorkspacePath: workspacePath,
		T3Runner:      &fakeRunner{fail: map[string]bool{thread: true}},
	})
	first, err := h.RefreshThreads()
	if err != nil {
		t.Fatal(err)
	}
	if !first.Changed {
		t.Fatal("the first unreachable poll did not record the unknown status")
	}
	afterFirst, err := os.ReadFile(workspacePath)
	if err != nil {
		t.Fatal(err)
	}
	second, err := h.RefreshThreads()
	if err != nil {
		t.Fatal(err)
	}
	if second.Changed {
		t.Fatal("an unchanged unreachable status rewrote the workspace")
	}
	afterSecond, err := os.ReadFile(workspacePath)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(afterFirst, afterSecond) {
		t.Fatal("a no-op periodic poll rewrote the workspace and would invalidate the next UI save")
	}
}

func TestObservedAdditionFromAnotherWindowDoesNotRedispatchInboxCopy(t *testing.T) {
	board := filepath.Join(t.TempDir(), "Board.md")
	ws := workspace.New()
	item := ws.CommitCapture(capture.Request{Title: "Copied capture"}, "Copied capture", "", nil, nil, time.Unix(1, 0))
	itemID := 4
	ws.AddInboxCopy(item.ID, capture.TransferRecord{
		ID: "fixture-copy", Kind: "copy", BoardPath: board, BoardItemID: &itemID, DestinationRevision: "copy-revision",
	})
	change := observation.Change{Kind: observation.Added, Path: board, ItemID: itemID, Revision: "copy-revision"}
	if !committedFiling(ws, change) {
		t.Fatal("the observer would redispatch the committed Inbox copy")
	}
	change.Revision = "later-revision"
	if committedFiling(ws, change) {
		t.Fatal("the old copy receipt suppressed an unrelated later addition")
	}
}

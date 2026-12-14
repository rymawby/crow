package filing

import (
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"

	"crow/tui/internal/capture"
	"crow/tui/internal/markdown"
	"crow/tui/internal/safeio"
	"crow/tui/internal/workspace"
)

func TestCommittedHooksRunAfterWorkflowAndBoardFiling(t *testing.T) {
	dir := t.TempDir()
	workspacePath := filepath.Join(dir, "workspace.json")
	ws := workspace.New()
	if err := ws.Save(workspacePath); err != nil {
		t.Fatal(err)
	}
	item := workspaceFixtureItem(t, ws, workspacePath, "Workflow hook")

	var workflowCommitted []Committed
	result, err := ToWorkflowWithHook(ws, workspacePath, item, markdown.Work, filepath.Join(dir, "notes"), time.Unix(10, 0), func(value Committed) error {
		workflowCommitted = append(workflowCommitted, value)
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(workflowCommitted) != 1 {
		t.Fatalf("workflow hooks = %d", len(workflowCommitted))
	}
	committed := workflowCommitted[0]
	if committed.Kind != "workflow" || committed.Workflow != markdown.Work {
		t.Fatalf("workflow committed = %+v", committed)
	}
	if committed.Result.MembershipID == "" || result.Workflow != string(markdown.Work) {
		t.Fatalf("workflow result = %+v", result)
	}

	board := filepath.Join(dir, "Board.md")
	if err := os.WriteFile(board, []byte("---\nkanban-plugin: board\n---\n## To do\n- [ ] Existing\n## Done\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	second := workspaceFixtureItem(t, ws, workspacePath, "Board hook")
	var boardCommitted []Committed
	boardResult, err := ToBoardAtRevisionWithHook(ws, workspacePath, second, board, 0, filepath.Join(dir, "notes"), time.Unix(11, 0), mustRevision(t, board), func(value Committed) error {
		boardCommitted = append(boardCommitted, value)
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(boardCommitted) != 1 {
		t.Fatalf("board hooks = %d", len(boardCommitted))
	}
	if boardCommitted[0].Kind != "board" || boardCommitted[0].Result.ColumnID != boardResult.ColumnID {
		t.Fatalf("board committed = %+v result = %+v", boardCommitted[0], boardResult)
	}
}

func TestCommittedHookFailureKeepsTheFiledRowAndReportsAWarning(t *testing.T) {
	dir := t.TempDir()
	workspacePath := filepath.Join(dir, "workspace.json")
	ws := workspace.New()
	if err := ws.Save(workspacePath); err != nil {
		t.Fatal(err)
	}
	item := workspaceFixtureItem(t, ws, workspacePath, "Warning hook")
	result, err := ToWorkflowWithHook(ws, workspacePath, item, markdown.Work, filepath.Join(dir, "notes"), time.Unix(12, 0), func(Committed) error {
		return errors.New("automation unavailable")
	})
	if err != nil {
		t.Fatalf("hook failure undid filing: %v", err)
	}
	if !result.Item.IsFiled() {
		t.Fatal("the Inbox row was not filed")
	}
	if result.Warning == "" {
		t.Fatal("hook failure was not reported")
	}
}

func workspaceFixtureItem(t *testing.T, ws *workspace.Workspace, path, title string) string {
	t.Helper()
	request := capture.Request{Title: title}
	ws.BeginCapture(request, time.Unix(1, 0))
	item := ws.CommitCapture(request, title, "", nil, nil, time.Unix(1, 0))
	if err := ws.Save(path); err != nil {
		t.Fatal(err)
	}
	return item.ID
}

func mustRevision(t *testing.T, path string) safeio.Revision {
	t.Helper()
	snapshot, err := safeio.Read(path)
	if err != nil {
		t.Fatal(err)
	}
	return snapshot.Revision
}

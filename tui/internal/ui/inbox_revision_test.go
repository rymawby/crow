package ui

import (
	"os"
	"strings"
	"testing"
	"time"

	"crow/tui/internal/capture"
)

func TestInboxFilingRejectsStaleBoardColumnIdentity(t *testing.T) {
	board := writeNote(t, t.TempDir(), "Board.md", "---\nkanban-plugin: board\n---\n## First\n## Second\n")
	m := newLegacyTestModel(t, Options{Paths: []string{board}})
	request := capture.Request{Title: "Inbox fixture"}
	item := m.ws.CommitCapture(request, request.Title, "", nil, nil, time.Unix(1, 0))
	if err := m.ws.Save(m.workspacePath); err != nil {
		t.Fatal(err)
	}
	m.openInbox()
	changed := "---\nkanban-plugin: board\n---\n## External column\n## First\n## Second\n"
	if err := os.WriteFile(board, []byte(changed), 0o600); err != nil {
		t.Fatal(err)
	}
	m.requestInboxFile(pendingFileTarget{itemID: item.ID, useBoard: true, boardPath: m.board.path, columnIndex: 1})
	if readFile(t, board) != changed {
		t.Fatal("a column from an older board revision accepted the write")
	}
	current, ok := m.ws.InboxItem(item.ID)
	if !ok || current.IsFiled() || !strings.Contains(strings.ToLower(m.message), "changed") {
		t.Fatalf("expected the active item and a changed-board error, got %+v and %q", current, m.message)
	}
}

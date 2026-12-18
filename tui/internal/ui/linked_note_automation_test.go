package ui

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"

	"crow/tui/internal/automation"
	"crow/tui/internal/markdown"
	"crow/tui/internal/workspace"
)

func linkedNoteModel(t *testing.T, boardText, noteText string) (*Model, string, string, string) {
	t.Helper()
	dir := t.TempDir()
	if err := os.MkdirAll(filepath.Join(dir, ".obsidian"), 0o700); err != nil {
		t.Fatal(err)
	}
	board := writeNote(t, dir, "Board.md", boardText)
	note := writeNote(t, dir, "Note.md", noteText)
	folder := filepath.Join(dir, "automation")
	writeUIRules(t, folder, boardNoteRules(t, board))
	t.Setenv("CROW_AUTOMATION_FOLDER", folder)
	workspacePath := filepath.Join(dir, "workspace.json")
	ws := workspace.New()
	ws.AddVault("vault-1", dir)
	if err := ws.Save(workspacePath); err != nil {
		t.Fatal(err)
	}
	model := newLegacyTestModelAt(t, workspacePath, Options{Paths: []string{board}})
	if err := model.acknowledgeAutomation(); err != nil {
		t.Fatal(err)
	}
	return model, dir, board, note
}

func boardNoteRules(t *testing.T, board string) string {
	t.Helper()
	data, err := os.ReadFile(board)
	if err != nil {
		t.Fatal(err)
	}
	parsed := markdown.ParseBoard(string(data))
	columnID := 0
	for _, column := range parsed.Columns {
		if strings.HasPrefix(column.Title, "Backlog") {
			columnID = column.ID
		}
	}
	canonical, err := filepath.EvalSymlinks(board)
	if err != nil {
		canonical = board
	}
	return "version: 1\nrules:\n  - id: project-crow\n    name: Set Crow project\n    column: '" +
		automation.BoardColumnSelector(canonical, columnID) +
		"'\n    columnName: Backlog\n    event: added\n    action:\n      type: frontmatter\n      property: project\n      value: Crow\n"
}

func TestBoardMoveAddedEventRunsFrontMatterActionOnce(t *testing.T) {
	// Moving from a column above Backlog shifts Backlog's heading line. The
	// committed local move carries the reviewed selector safely; external
	// observation retains the normal stale-binding pause.
	model, _, _, note := linkedNoteModel(t,
		"---\nkanban-plugin: board\n---\n## Work\n- [ ] Task [[Note]]\n## Backlog\n",
		"# Note\n",
	)
	if model.screen != ScreenBoard || model.board == nil {
		t.Fatalf("screen=%v board=%v", model.screen, model.board != nil)
	}
	press(model, tea.KeyPressMsg{Code: 'l', Text: "L", Mod: tea.ModShift})
	if got := readFile(t, note); !strings.Contains(got, "project: Crow") {
		t.Fatalf("note = %q; message = %q", got, model.message)
	}
	runs := model.ws.Automation.Runs
	if len(runs) != 1 || runs[0].State != automation.RunSucceeded {
		t.Fatalf("runs = %+v; message = %q", runs, model.message)
	}
	if model.automationBlocksMovement("board:" + model.board.path + "#4") {
		t.Fatal("completed front matter update left movement blocked")
	}
}

func TestBoardCreationAddedEventRunsFrontMatterActionAndCancellationDoesNot(t *testing.T) {
	model, dir, board, note := linkedNoteModel(t,
		"---\nkanban-plugin: board\n---\n## Backlog\n",
		"# Note\n",
	)
	model.beginNewCard()
	if model.mode != ModePrompt || promptKind(model) != "new-board-card" {
		t.Fatalf("mode=%v prompt=%q", model.mode, promptKind(model))
	}
	press(model, tea.KeyPressMsg{Code: tea.KeyEscape})
	if got := readFile(t, note); strings.Contains(got, "project:") {
		t.Fatalf("cancelled creation changed note: %q", got)
	}
	if len(model.ws.Automation.Runs) != 0 {
		t.Fatalf("cancelled creation dispatched: %+v", model.ws.Automation.Runs)
	}

	model.beginNewCard()
	answerPrompt(t, model, "New task [[Note]]")
	if got := readFile(t, note); !strings.Contains(got, "project: Crow") {
		t.Fatalf("created card did not run front matter action: %q; message = %q", got, model.message)
	}
	if len(model.ws.Automation.Runs) != 1 || model.ws.Automation.Runs[0].State != automation.RunSucceeded {
		t.Fatalf("creation runs = %+v; message = %q", model.ws.Automation.Runs, model.message)
	}
	if !strings.Contains(readFile(t, board), "New task [[Note]]") {
		t.Fatalf("board = %q", readFile(t, board))
	}
	_ = dir
}

func TestBoardCreationFailedSaveDoesNotRunFrontMatterAction(t *testing.T) {
	model, _, board, note := linkedNoteModel(t,
		"---\nkanban-plugin: board\n---\n## Backlog\n",
		"# Note\n",
	)
	model.beginNewCard()
	if model.mode != ModePrompt || promptKind(model) != "new-board-card" {
		t.Fatalf("mode=%v prompt=%q", model.mode, promptKind(model))
	}
	if err := os.WriteFile(board, []byte("---\nkanban-plugin: board\n---\n## Backlog\n- [ ] External\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	answerPrompt(t, model, "Failed task [[Note]]")
	if got := readFile(t, note); strings.Contains(got, "project:") {
		t.Fatalf("failed creation changed note: %q", got)
	}
	if len(model.ws.Automation.Runs) != 0 {
		t.Fatalf("failed creation dispatched: %+v", model.ws.Automation.Runs)
	}
	if !strings.Contains(readFile(t, board), "External") || strings.Contains(readFile(t, board), "Failed task") {
		t.Fatalf("failed creation overwrote board: %q", readFile(t, board))
	}
}

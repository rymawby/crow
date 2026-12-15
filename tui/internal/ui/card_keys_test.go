package ui

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
)

func TestCommandArrowsAndLettersMoveStandaloneBoardCards(t *testing.T) {
	dir := t.TempDir()
	boardPath := writeNote(t, dir, "Board.md", "---\nkanban-plugin: board\n---\n## To do\n- [ ] Alpha\n- [ ] Beta\n## Done\n- [ ] Gamma\n")
	m := newTestModel(t, Options{Paths: []string{boardPath}})
	if m.screen != ScreenBoard || m.board == nil {
		t.Fatalf("startup screen = %v, want standalone board", m.screen)
	}
	original := readFile(t, boardPath)

	// Plain arrows only change focus and never rewrite the board.
	press(m, tea.KeyPressMsg{Code: tea.KeyRight})
	if m.board.selection.Col != 1 || readFile(t, boardPath) != original {
		t.Fatalf("plain Right changed a card or selection: col=%d board=%q", m.board.selection.Col, readFile(t, boardPath))
	}
	press(m, tea.KeyPressMsg{Code: tea.KeyLeft})
	if m.board.selection.Col != 0 || readFile(t, boardPath) != original {
		t.Fatalf("plain Left changed a card or selection: col=%d", m.board.selection.Col)
	}

	// Super (CSI-u Command) moves the selected task between columns.
	press(m, tea.KeyPressMsg{Code: tea.KeyRight, Mod: tea.ModSuper})
	content := readFile(t, boardPath)
	if !strings.Contains(content, "## To do\n- [ ] Beta\n## Done\n- [ ] Alpha\n- [ ] Gamma\n") {
		t.Fatalf("Super Right did not move Alpha to Done:\n%s", content)
	}
	if m.board.selection.Col != 1 || m.board.selection.Row != 0 {
		t.Fatalf("selection after Super Right = %+v, want focused moved card", m.board.selection)
	}

	// Meta (xterm-style Command/Meta) moves it back.
	press(m, tea.KeyPressMsg{Code: tea.KeyLeft, Mod: tea.ModMeta})
	content = readFile(t, boardPath)
	if !strings.Contains(content, "## To do\n- [ ] Alpha\n- [ ] Beta\n## Done\n- [ ] Gamma\n") {
		t.Fatalf("Meta Left did not move Alpha back to To do:\n%s", content)
	}

	// Command+Down/Up reorder vertically without changing columns.
	press(m, tea.KeyPressMsg{Code: tea.KeyDown, Mod: tea.ModSuper})
	content = readFile(t, boardPath)
	if !strings.Contains(content, "## To do\n- [ ] Beta\n- [ ] Alpha\n## Done\n") {
		t.Fatalf("Super Down did not reorder Alpha below Beta:\n%s", content)
	}
	if m.board.selection.Col != 0 || m.board.selection.Row != 1 {
		t.Fatalf("selection after Super Down = %+v, want row 1", m.board.selection)
	}
	press(m, tea.KeyPressMsg{Code: tea.KeyUp, Mod: tea.ModSuper})
	content = readFile(t, boardPath)
	if !strings.Contains(content, "## To do\n- [ ] Alpha\n- [ ] Beta\n## Done\n") {
		t.Fatalf("Super Up did not reorder Alpha above Beta:\n%s", content)
	}

	// Command/Super plus letter keys work as the native H/J/K/L contract.
	press(m, tea.KeyPressMsg{Code: 'l', Text: "l", Mod: tea.ModSuper})
	content = readFile(t, boardPath)
	if !strings.Contains(content, "## To do\n- [ ] Beta\n## Done\n- [ ] Alpha\n- [ ] Gamma\n") {
		t.Fatalf("Super+l did not move Alpha to Done:\n%s", content)
	}
	press(m, tea.KeyPressMsg{Code: 'h', Text: "h", Mod: tea.ModSuper})
	content = readFile(t, boardPath)
	if !strings.Contains(content, "## To do\n- [ ] Alpha\n- [ ] Beta\n## Done\n- [ ] Gamma\n") {
		t.Fatalf("Super+h did not move Alpha back to To do:\n%s", content)
	}

	// Shift fallbacks remain available when the terminal intercepts Command.
	press(m, tea.KeyPressMsg{Code: tea.KeyRight, Mod: tea.ModShift})
	if content := readFile(t, boardPath); !strings.Contains(content, "## To do\n- [ ] Beta\n## Done\n- [ ] Alpha\n- [ ] Gamma\n") {
		t.Fatalf("Shift Right fallback did not move Alpha:\n%s", content)
	}
	if view := m.View().Content; !strings.Contains(view, "Cmd+←↑↓→ move") {
		t.Fatalf("board footer does not advertise Command movement:\n%s", view)
	}
}

func TestCommandBackspaceDeletesFocusedBoardCardSafely(t *testing.T) {
	dir := t.TempDir()
	linked := writeNote(t, dir, "Linked.md", "# Linked\n\nKeep me unchanged.\n")
	linkedBefore := readFile(t, linked)
	boardPath := writeNote(t, dir, "Board.md", "---\nkanban-plugin: board\n---\n## To do\n- [ ] Alpha [[Linked]]\n  Detail stays with the card\n- [ ] Beta\n## Done\n- [ ] Gamma\n\n%% kanban:settings\n```\n{}\n```\n%%\n")
	m := newTestModel(t, Options{Paths: []string{boardPath}})
	if m.screen != ScreenBoard || m.board == nil {
		t.Fatalf("startup screen = %v, want standalone board", m.screen)
	}

	press(m, tea.KeyPressMsg{Code: tea.KeyBackspace, Mod: tea.ModSuper})
	content := readFile(t, boardPath)
	if strings.Contains(content, "Alpha") || strings.Contains(content, "Detail stays") {
		t.Fatalf("Super+Backspace did not delete the focused board card:\n%s", content)
	}
	if !strings.Contains(content, "- [ ] Beta") || !strings.Contains(content, "- [ ] Gamma") {
		t.Fatalf("deleting Alpha changed another card:\n%s", content)
	}
	if !strings.Contains(content, "%% kanban:settings") {
		t.Fatalf("deleting a card lost the board settings block:\n%s", content)
	}
	if got := readFile(t, linked); got != linkedBefore {
		t.Fatalf("deleting a board card changed its linked note:\n%s", got)
	}
	if !strings.Contains(strings.ToLower(m.message), "removed board card") {
		t.Fatalf("message = %q, want removal report", m.message)
	}

	// Meta-decoded Command+Backspace removes the next focused card too.
	press(m, tea.KeyPressMsg{Code: tea.KeyBackspace, Mod: tea.ModMeta})
	content = readFile(t, boardPath)
	if strings.Contains(content, "Beta") {
		t.Fatalf("Meta+Backspace did not delete Beta:\n%s", content)
	}
	if !strings.Contains(content, "## To do\n## Done\n- [ ] Gamma\n") {
		t.Fatalf("deleting Beta damaged the columns or Gamma:\n%s", content)
	}

	// Ctrl+Backspace is the portable terminal fallback.
	ctrlBoard := writeNote(t, dir, "Ctrl Board.md", "---\nkanban-plugin: board\n---\n## To do\n- [ ] Ctrl card\n## Done\n- [ ] Keep\n")
	ctrl := newTestModel(t, Options{Paths: []string{ctrlBoard}})
	press(ctrl, tea.KeyPressMsg{Code: tea.KeyBackspace, Mod: tea.ModCtrl})
	if content := readFile(t, ctrlBoard); strings.Contains(content, "Ctrl card") || !strings.Contains(content, "- [ ] Keep") {
		t.Fatalf("Ctrl+Backspace fallback did not delete only the focused card:\n%s", content)
	}
}

func TestCommandBackspaceRefusesLockedStaleAndEmptyBoards(t *testing.T) {
	t.Run("locked board", func(t *testing.T) {
		dir := t.TempDir()
		boardPath := writeNote(t, dir, "Board.md", "---\nkanban-plugin: board\n---\n## To do\n- [ ] Alpha\n")
		lockPath := filepath.Join(dir, "locks.json")
		if err := os.WriteFile(lockPath, []byte(`[{"path":"`+boardPath+`","owner":"Fixture agent","updated":"today"}]`), 0o600); err != nil {
			t.Fatal(err)
		}
		m := newTestModel(t, Options{Paths: []string{boardPath}, LockPath: lockPath})
		before := readFile(t, boardPath)
		press(m, tea.KeyPressMsg{Code: tea.KeyBackspace, Mod: tea.ModSuper})
		if got := readFile(t, boardPath); got != before {
			t.Fatalf("locked Command+Backspace rewrote the board:\n%s", got)
		}
		if !strings.Contains(strings.ToLower(m.message), "locked") {
			t.Fatalf("locked deletion message = %q, want lock report", m.message)
		}
	})

	t.Run("external change", func(t *testing.T) {
		dir := t.TempDir()
		boardPath := writeNote(t, dir, "Board.md", "---\nkanban-plugin: board\n---\n## To do\n- [ ] Alpha\n")
		m := newTestModel(t, Options{Paths: []string{boardPath}})
		external := readFile(t, boardPath) + "- [ ] External\n"
		if err := os.WriteFile(boardPath, []byte(external), 0o600); err != nil {
			t.Fatal(err)
		}
		press(m, tea.KeyPressMsg{Code: tea.KeyBackspace, Mod: tea.ModSuper})
		if got := readFile(t, boardPath); got != external {
			t.Fatalf("stale Command+Backspace overwrote the external change:\n%s", got)
		}
		if !strings.Contains(strings.ToLower(m.message), "changed") {
			t.Fatalf("stale deletion message = %q, want changed-on-disk report", m.message)
		}
	})

	t.Run("empty selection", func(t *testing.T) {
		dir := t.TempDir()
		boardPath := writeNote(t, dir, "Board.md", "---\nkanban-plugin: board\n---\n## To do\n")
		m := newTestModel(t, Options{Paths: []string{boardPath}})
		before := readFile(t, boardPath)
		press(m, tea.KeyPressMsg{Code: tea.KeyBackspace, Mod: tea.ModSuper})
		if got := readFile(t, boardPath); got != before {
			t.Fatalf("Command+Backspace with no selected card rewrote the board:\n%s", got)
		}
		if !strings.Contains(strings.ToLower(m.message), "no board card") {
			t.Fatalf("empty-selection message = %q, want no-card report", m.message)
		}
	})
}

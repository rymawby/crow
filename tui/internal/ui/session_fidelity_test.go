package ui

import (
	"image/color"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
	uv "github.com/charmbracelet/ultraviolet"

	"crow/tui/internal/agents"
	"crow/tui/internal/sessions"
)

func drawStyledFrame(t *testing.T, content string, width, height int) uv.ScreenBuffer {
	t.Helper()
	buf := uv.NewScreenBuffer(width, height)
	uv.NewStyledString(content).Draw(buf, buf.Bounds())
	return buf
}

func findScreenText(buf uv.ScreenBuffer, text string) (int, int, bool) {
	if text == "" {
		return 0, 0, false
	}
	runes := []rune(text)
	for y := 0; y < buf.Height(); y++ {
		for x := 0; x < buf.Width(); x++ {
			match := true
			for index, want := range runes {
				cell := buf.CellAt(x+index, y)
				if cell == nil || cell.Content != string(want) {
					match = false
					break
				}
			}
			if match {
				return x, y, true
			}
		}
	}
	return 0, 0, false
}

func cellRGB(value color.Color) (uint8, uint8, uint8) {
	if value == nil {
		return 0, 0, 0
	}
	r, g, b, _ := value.RGBA()
	return uint8(r >> 8), uint8(g >> 8), uint8(b >> 8)
}

func requireCellColors(t *testing.T, cell *uv.Cell, fgR, fgG, fgB, bgR, bgG, bgB uint8) {
	t.Helper()
	if cell == nil {
		t.Fatal("cell is out of bounds")
	}
	if r, g, b := cellRGB(cell.Style.Fg); r != fgR || g != fgG || b != fgB {
		t.Errorf("foreground = %d,%d,%d, want %d,%d,%d (content=%q)", r, g, b, fgR, fgG, fgB, cell.Content)
	}
	if r, g, b := cellRGB(cell.Style.Bg); r != bgR || g != bgG || b != bgB {
		t.Errorf("background = %d,%d,%d, want %d,%d,%d (content=%q)", r, g, b, bgR, bgG, bgB, cell.Content)
	}
}

func requireBackground(t *testing.T, cell *uv.Cell, r0, g0, b0 uint8) {
	t.Helper()
	if cell == nil {
		t.Fatal("cell is out of bounds")
	}
	if r, g, b := cellRGB(cell.Style.Bg); r != r0 || g != g0 || b != b0 {
		t.Errorf("background = %d,%d,%d, want %d,%d,%d (content=%q)", r, g, b, r0, g0, b0, cell.Content)
	}
}

func waitForSessionContent(t *testing.T, m *Model, fragments ...string) sessions.SessionView {
	t.Helper()
	var result sessions.SessionView
	eventuallyUI(t, func() bool {
		m.sessionRequest(sessions.Request{Op: "snapshot"})
		view, ok := m.currentSessionView()
		if !ok {
			return false
		}
		joined := strings.Join(view.EditorLines, "\n") + "\n" + strings.Join(view.AgentLines, "\n")
		for _, fragment := range fragments {
			if !strings.Contains(joined, fragment) {
				return false
			}
		}
		result = view
		return true
	}, "session content never rendered: "+strings.Join(fragments, ", "))
	return result
}

func openBoardFullScreenSession(t *testing.T, dir string, starter *fakeAgentStarter, client *sessions.Client) (*Model, string) {
	t.Helper()
	writeNote(t, dir, "Card.md", "# Card\n\nBODY\n")
	board := writeNote(t, dir, "Board.md", "---\nkanban-plugin: board\n---\n## To do\n- [ ] [[Card]]\n")
	m := newLegacyTestModel(t, Options{
		Paths:           []string{board},
		SessionHost:     client,
		AgentExecutable: func(string) bool { return true },
	})
	m.Update(tea.WindowSizeMsg{Width: 120, Height: 30})
	press(m, tea.KeyPressMsg{Code: tea.KeySpace, Text: " "})
	press(m, tea.KeyPressMsg{Code: tea.KeySpace, Text: " "})
	if m.mode != ModeSession {
		t.Fatalf("full-screen session mode = %v message=%q", m.mode, m.message)
	}
	if starter.StartCount() != 1 {
		t.Fatalf("editor starts = %d, want 1", starter.StartCount())
	}
	return m, board
}

func openSplitSessionModel(t *testing.T, dir string, starter *fakeAgentStarter, client *sessions.Client) (*Model, string) {
	t.Helper()
	note := writeNote(t, dir, "Card.md", "# Card\n\nBODY\n")
	m := newLegacyTestModel(t, Options{
		Paths:                []string{note},
		SessionHost:          client,
		AgentExecutable:      func(string) bool { return true },
		AgentDefaultProvider: agents.ProviderCodex,
	})
	m.Update(tea.WindowSizeMsg{Width: 120, Height: 30})
	press(m, tea.KeyPressMsg{Code: tea.KeySpace, Text: " "})
	press(m, tea.KeyPressMsg{Code: 'A', Text: "A", Mod: tea.ModShift})
	if m.mode != ModeSession {
		t.Fatalf("split session mode = %v message=%q", m.mode, m.message)
	}
	if starter.StartCount() != 2 {
		t.Fatalf("split starts = %d, want editor + agent", starter.StartCount())
	}
	// Legacy test models inherit an Inbox status message; clear it so the
	// split layout exercises the no-message header row count deterministically.
	m.message = ""
	_ = m.View()
	return m, note
}

func latestResize(p *fakeAgentProcess) [2]int {
	p.mu.Lock()
	defer p.mu.Unlock()
	if len(p.resizes) == 0 {
		return [2]int{}
	}
	return p.resizes[len(p.resizes)-1]
}

func TestSessionFullScreenPreservesTerminalStyledCellsBackgroundAndLayout(t *testing.T) {
	dir := t.TempDir()
	starter := &fakeAgentStarter{}
	_, client := uiSessionHost(t, dir, starter, sessions.Options{})
	m, board := openBoardFullScreenSession(t, dir, starter, client)
	_ = m.View()
	// The status message adds a header line; the editor pane should still use
	// the full frame width and every body row left below the pane band.
	if got := latestResize(starter.ProcessAt(0)); got != [2]int{120, 21} {
		t.Fatalf("full-screen editor PTY size = %v, want [120 21] with Active strip and status header", got)
	}
	proc := starter.ProcessAt(0)
	proc.Feed("\x1b[1;1H\x1b[38;2;18;52;86;48;2;240;230;210;1mEDITOR_COLOUR\x1b[0m" +
		"\x1b[38;2;1;2;3;48;2;240;230;210m" + strings.Repeat(" ", 80) + "\x1b[0m" +
		"\x1b[1;1H\x1b[6 q")
	waitForSessionContent(t, m, "EDITOR_COLOUR")
	view := m.View()
	buf := drawStyledFrame(t, view.Content, m.width, m.height)
	x, y, ok := findScreenText(buf, "EDITOR_COLOUR")
	if !ok {
		t.Fatalf("styled editor text missing from frame:\n%s", view.Content)
	}
	cell := buf.CellAt(x, y)
	requireCellColors(t, cell, 18, 52, 86, 240, 230, 210)
	if cell.Style.Attrs&uv.AttrBold == 0 {
		t.Errorf("bold attribute was lost at %d,%d", x, y)
	}
	blank := buf.CellAt(x+len("EDITOR_COLOUR")+3, y)
	requireBackground(t, blank, 240, 230, 210)
	if blank.Content != " " {
		t.Fatalf("expected a background-painted blank cell, got %q", blank.Content)
	}
	if view.Cursor == nil {
		t.Fatal("focused full-screen editor shows no cursor")
	}
	if view.Cursor.Shape != tea.CursorBar || view.Cursor.Blink {
		t.Fatalf("cursor shape = %+v, want steady bar", view.Cursor)
	}
	// Detach and relaunch against the same live host: styles and cursor remain.
	press(m, tea.KeyPressMsg{Code: 'b', Mod: tea.ModCtrl})
	reloaded := newLegacyTestModelAt(t, m.workspacePath, Options{
		Paths:           []string{board},
		SessionHost:     client,
		AgentExecutable: func(string) bool { return true },
	})
	reloaded.Update(tea.WindowSizeMsg{Width: 120, Height: 30})
	press(reloaded, tea.KeyPressMsg{Code: tea.KeySpace, Text: " "})
	press(reloaded, tea.KeyPressMsg{Code: tea.KeySpace, Text: " "})
	if reloaded.mode != ModeSession || starter.StartCount() != 1 {
		t.Fatalf("reattach mode=%v starts=%d, want reused editor", reloaded.mode, starter.StartCount())
	}
	reattached := reloaded.View()
	buf = drawStyledFrame(t, reattached.Content, reloaded.width, reloaded.height)
	x, y, ok = findScreenText(buf, "EDITOR_COLOUR")
	if !ok {
		t.Fatalf("reattached frame lost styled editor text:\n%s", reattached.Content)
	}
	requireCellColors(t, buf.CellAt(x, y), 18, 52, 86, 240, 230, 210)
	if reattached.Cursor == nil || reattached.Cursor.Shape != tea.CursorBar || reattached.Cursor.Blink {
		t.Fatalf("reattached cursor = %+v, want steady bar", reattached.Cursor)
	}
}

func TestSessionSplitPreservesIndependentStylesAlignedBandsAndCursor(t *testing.T) {
	dir := t.TempDir()
	starter := &fakeAgentStarter{}
	_, client := uiSessionHost(t, dir, starter, sessions.Options{})
	m, _ := openSplitSessionModel(t, dir, starter, client)
	_ = m.View()
	editor := starter.ProcessAt(0)
	agent := starter.ProcessAt(1)
	editor.Feed("\x1b[1;1H\x1b[38;2;200;10;20;48;2;20;30;40;1mEDITOR_SPLIT\x1b[0m" +
		"\x1b[2;1H\x1b[38;2;200;10;20;48;2;20;30;40m" + strings.Repeat(" ", 60) + "\x1b[0m" +
		"\x1b[2;5H\x1b[6 q")
	agent.Feed("\x1b[1;1H\x1b[38;2;20;220;40;48;2;50;60;70mAGENT_SPLIT\x1b[0m" +
		"\x1b[2;1H\x1b[38;2;20;220;40;48;2;50;60;70m" + strings.Repeat(" ", 50) + "\x1b[0m" +
		"\x1b[1;7H")
	waitForSessionContent(t, m, "EDITOR_SPLIT", "AGENT_SPLIT")
	view := m.View()
	buf := drawStyledFrame(t, view.Content, m.width, m.height)
	// Frame rows: title, Active strip, status, then 3 body header rows; the
	// pane band is row 6 and pane content starts at row 7.
	ex, ey, ok := findScreenText(buf, "EDITOR_SPLIT")
	if !ok || ex != 0 || ey != 7 {
		t.Fatalf("editor text at %d,%d ok=%v, want 0,7", ex, ey, ok)
	}
	requireCellColors(t, buf.CellAt(ex, ey), 200, 10, 20, 20, 30, 40)
	requireBackground(t, buf.CellAt(30, ey+1), 20, 30, 40)
	ax, ay, ok := findScreenText(buf, "AGENT_SPLIT")
	if !ok || ax != 63 || ay != 7 {
		t.Fatalf("agent text at %d,%d ok=%v, want 63,7", ax, ay, ok)
	}
	requireCellColors(t, buf.CellAt(ax, ay), 20, 220, 40, 50, 60, 70)
	requireBackground(t, buf.CellAt(80, ay+1), 50, 60, 70)
	if got := buf.CellAt(61, 6).Content; got != "│" {
		t.Errorf("split band separator at x=61 = %q, want │ aligned with pane separator", got)
	}
	if got := buf.CellAt(64, 6).Content; got != "A" {
		t.Errorf("agent pane band label starts at x=%q, want x=64 aligned with pane", got)
	}
	// Focus starts on the agent pane; its cursor is at local (6,0).
	if view.Cursor == nil {
		t.Fatal("focused agent pane shows no cursor")
	}
	if view.Cursor.X != 63+6 || view.Cursor.Y != 7 {
		t.Fatalf("agent cursor = %dx%d, want %dx%d", view.Cursor.X, view.Cursor.Y, 63+6, 7)
	}
	// Switch focus to Neovim; cursor follows with its bar shape and position.
	press(m, tea.KeyPressMsg{Code: 'g', Mod: tea.ModCtrl})
	_ = waitForSessionContent(t, m)
	view = m.View()
	if view.Cursor == nil {
		t.Fatal("focused editor pane shows no cursor")
	}
	if view.Cursor.X != 4 || view.Cursor.Y != 8 {
		t.Fatalf("editor cursor = %dx%d, want 4x8", view.Cursor.X, view.Cursor.Y)
	}
	if view.Cursor.Shape != tea.CursorBar || view.Cursor.Blink {
		t.Fatalf("editor cursor shape = %+v, want steady bar", view.Cursor)
	}
	// Hiding the child cursor removes the Crow cursor instead of drawing a phantom.
	editor.Feed("\x1b[?25l")
	eventuallyUI(t, func() bool {
		m.sessionRequest(sessions.Request{Op: "snapshot"})
		v, ok := m.currentSessionView()
		return ok && v.EditorCursor.OK && v.EditorCursor.Hidden
	}, "editor cursor was never hidden")
	if cursor := m.View().Cursor; cursor != nil {
		t.Fatalf("hidden child cursor still drew a Crow cursor: %+v", cursor)
	}
}

func TestSessionSplitMouseForwardingFocusesPaneAndEncodesEvents(t *testing.T) {
	dir := t.TempDir()
	starter := &fakeAgentStarter{}
	_, client := uiSessionHost(t, dir, starter, sessions.Options{})
	m, _ := openSplitSessionModel(t, dir, starter, client)
	if view := m.View(); view.MouseMode != tea.MouseModeNone {
		t.Fatalf("mouse mode = %v before any child enabled mouse reporting", view.MouseMode)
	}
	editor := starter.ProcessAt(0)
	agent := starter.ProcessAt(1)
	editor.Feed("\x1b[?1002h\x1b[?1006h")
	eventuallyUI(t, func() bool {
		m.sessionRequest(sessions.Request{Op: "snapshot"})
		v, ok := m.currentSessionView()
		return ok && (v.EditorMouse || v.AgentMouse)
	}, "host never reported editor mouse mode")
	if view := m.View(); view.MouseMode != tea.MouseModeCellMotion {
		t.Fatalf("mouse mode = %v, want cell motion once child enabled mouse", view.MouseMode)
	}
	// Initial focus is the agent pane. A click in the editor pane must focus
	// it and forward pane-local coordinates (x=5,y=2 -> SGR 6;3).
	m.Update(tea.MouseClickMsg{X: 5, Y: 9, Button: tea.MouseLeft})
	eventuallyUI(t, func() bool { return strings.Contains(editor.Written(), "\x1b[<0;6;3M") }, "editor never received mouse press")
	eventuallyUI(t, func() bool {
		m.sessionRequest(sessions.Request{Op: "snapshot"})
		v, ok := m.currentSessionView()
		return ok && v.Focus == sessions.PaneEditor
	}, "clicking the editor pane did not move focus")
	// Drag motion and release stay captured to the pressed pane.
	m.Update(tea.MouseMotionMsg{X: 7, Y: 9, Button: tea.MouseLeft})
	m.Update(tea.MouseReleaseMsg{X: 9, Y: 9, Button: tea.MouseLeft})
	m.Update(tea.MouseWheelMsg{X: 6, Y: 9, Button: tea.MouseWheelUp})
	for _, want := range []string{"\x1b[<32;8;3M", "\x1b[<0;10;3m", "\x1b[<64;7;3M"} {
		eventuallyUI(t, func() bool { return strings.Contains(editor.Written(), want) }, "editor never received mouse event "+want)
	}
	// Clicks outside panes (title/header area) are not forwarded.
	before := editor.Written()
	m.Update(tea.MouseClickMsg{X: 0, Y: 0, Button: tea.MouseLeft})
	if after := editor.Written(); after != before {
		t.Fatalf("header click was forwarded: %q", strings.TrimPrefix(after, before))
	}
	if got := agent.Written(); got != "" {
		t.Fatalf("click in editor leaked to agent: %q", got)
	}
	// Disabling mouse in the child removes outer mouse capture.
	editor.Feed("\x1b[?1002l\x1b[?1006l")
	eventuallyUI(t, func() bool {
		m.sessionRequest(sessions.Request{Op: "snapshot"})
		v, ok := m.currentSessionView()
		return ok && !v.EditorMouse && !v.AgentMouse
	}, "host never cleared editor mouse mode")
	if view := m.View(); view.MouseMode != tea.MouseModeNone {
		t.Fatalf("mouse mode = %v after child disabled mouse reporting", view.MouseMode)
	}
}

func TestSessionPasteUsesBracketedPasteWhenChildEnabledIt(t *testing.T) {
	dir := t.TempDir()
	starter := &fakeAgentStarter{}
	_, client := uiSessionHost(t, dir, starter, sessions.Options{})
	m, _ := openBoardFullScreenSession(t, dir, starter, client)
	proc := starter.ProcessAt(0)
	proc.Feed("\x1b[?2004hPASTE_READY")
	waitForSessionContent(t, m, "PASTE_READY")
	m.Update(tea.PasteMsg{Content: "line one\nline two"})
	eventuallyUI(t, func() bool {
		return strings.Contains(proc.Written(), "\x1b[200~line one\nline two\x1b[201~")
	}, "session paste did not use bracketed paste: "+proc.Written())
}

func TestSessionControlKeyEncodingsForInteractiveEditor(t *testing.T) {
	cases := []struct {
		name string
		msg  tea.KeyPressMsg
		want string
	}{
		{"shift-tab", tea.KeyPressMsg{Code: tea.KeyTab, Mod: tea.ModShift}, "\x1b[Z"},
		{"insert", tea.KeyPressMsg{Code: tea.KeyInsert}, "\x1b[2~"},
		{"alt-enter", tea.KeyPressMsg{Code: tea.KeyEnter, Mod: tea.ModAlt}, "\x1b\r"},
		{"alt-backspace", tea.KeyPressMsg{Code: tea.KeyBackspace, Mod: tea.ModAlt}, "\x1b\x7f"},
		{"f1", tea.KeyPressMsg{Code: tea.KeyF1}, "\x1bOP"},
		{"f5", tea.KeyPressMsg{Code: tea.KeyF5}, "\x1b[15~"},
		{"f12", tea.KeyPressMsg{Code: tea.KeyF12}, "\x1b[24~"},
	}
	for _, tc := range cases {
		if got := string(agentKeyBytes(tc.msg)); got != tc.want {
			t.Errorf("%s = %q, want %q", tc.name, got, tc.want)
		}
	}
}

func TestStaleSessionPollDoesNotOverwriteNewerPaneFocus(t *testing.T) {
	dir := t.TempDir()
	starter := &fakeAgentStarter{}
	_, client := uiSessionHost(t, dir, starter, sessions.Options{})
	m, _ := openSplitSessionModel(t, dir, starter, client)
	view, ok := m.currentSessionView()
	if !ok || view.Focus != sessions.PaneAgent {
		t.Fatalf("initial focus = %q ok=%v, want agent", view.Focus, ok)
	}
	staleSnapshot := *m.sessionSnapshot
	// A local focus request (for example ctrl+g on the way to typing "again")
	// updates the snapshot; a snapshot poll started earlier must not replace it.
	m.sessionRequest(sessions.Request{Op: "focus", Key: view.Key, Pane: sessions.PaneEditor})
	fresh, _ := m.currentSessionView()
	if fresh.Focus != sessions.PaneEditor {
		t.Fatalf("focus after local request = %q, want editor", fresh.Focus)
	}
	m.finishSessionPoll(sessionPollMsg{snapshot: staleSnapshot})
	after, _ := m.currentSessionView()
	if after.Focus != sessions.PaneEditor {
		t.Fatalf("stale session poll reverted pane focus to %q", after.Focus)
	}
}

func TestSessionLayoutResizesBothPanesToExactFrameCells(t *testing.T) {
	dir := t.TempDir()
	starter := &fakeAgentStarter{}
	_, client := uiSessionHost(t, dir, starter, sessions.Options{})
	m, _ := openSplitSessionModel(t, dir, starter, client)
	_ = m.View()
	if got := latestResize(starter.ProcessAt(0)); got != [2]int{60, 22} {
		t.Fatalf("wide editor PTY size = %v, want [60 22]", got)
	}
	if got := latestResize(starter.ProcessAt(1)); got != [2]int{57, 22} {
		t.Fatalf("wide agent PTY size = %v, want [57 22]", got)
	}
	if lines := strings.Count(m.View().Content, "\n") + 1; lines != m.height {
		t.Fatalf("wide frame lines = %d, want %d", lines, m.height)
	}
	m.Update(tea.WindowSizeMsg{Width: 100, Height: 24})
	_ = m.View()
	if got := latestResize(starter.ProcessAt(0)); got != [2]int{50, 16} {
		t.Fatalf("resized editor PTY size = %v, want [50 16]", got)
	}
	if got := latestResize(starter.ProcessAt(1)); got != [2]int{47, 16} {
		t.Fatalf("resized agent PTY size = %v, want [47 16]", got)
	}
	if lines := strings.Count(m.View().Content, "\n") + 1; lines != m.height {
		t.Fatalf("resized frame lines = %d, want %d", lines, m.height)
	}
	m.Update(tea.WindowSizeMsg{Width: 60, Height: 24})
	_ = m.View()
	if got := latestResize(starter.ProcessAt(0)); got != [2]int{60, 7} {
		t.Fatalf("narrow editor PTY size = %v, want [60 7]", got)
	}
	if got := latestResize(starter.ProcessAt(1)); got != [2]int{60, 8} {
		t.Fatalf("narrow agent PTY size = %v, want [60 8]", got)
	}
	if lines := strings.Count(m.View().Content, "\n") + 1; lines != m.height {
		t.Fatalf("narrow frame lines = %d, want %d", lines, m.height)
	}
}

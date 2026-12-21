package ui

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"

	"crow/tui/internal/agents"
	"crow/tui/internal/automation"
	"crow/tui/internal/display"
	"crow/tui/internal/host"
	"crow/tui/internal/safeio"
)

// scriptFocus is the input owner inside the split script editor. Tab and
// ctrl+g swap owners; the terminal only exists after an explicit ctrl+t.
type scriptFocus int

const (
	scriptEditorFocus scriptFocus = iota
	scriptTerminalFocus
)

type scriptTickMsg struct{}

// scriptEditorState owns one plaintext script buffer and, separately, an
// interactive shell. The buffer is reviewed and saved through the existing
// revision-checked host API. Opening, editing or typing into the shell never
// acknowledges a revision, dispatches an event or runs the script.
type scriptEditorState struct {
	view          host.RuleView
	path          string
	folder        string
	label         string
	baseline      string
	revision      string
	rulesRevision string
	creating      bool
	lines         []string
	row           int
	col           int
	scroll        int
	focus         scriptFocus
	terminal      *agents.Terminal
	terminalNote  string
}

// beginScriptSplit opens the selected rule's script beside an interactive
// terminal. It reads the exact source into memory, starts no process and
// records no acknowledgment.
func (m *Model) beginScriptSplit() tea.Cmd {
	if m.script != nil {
		m.stopScriptTerminal()
		m.script = nil
	}
	view, ok := m.selectedRuleView()
	if !ok {
		m.setMessage("Select a configured rule before opening its script.", true)
		return nil
	}
	if view.Rule.Action.Kind != automation.ActionScript {
		m.setMessage("This rule starts a T3 Code action and has no script source to edit.", false)
		return nil
	}
	if strings.TrimSpace(view.ScriptPath) == "" {
		m.setMessage("This rule has no script path configured.", true)
		return nil
	}
	if !view.ScriptExists && view.ScriptProblem != "" {
		m.setMessage("The configured script could not be read: "+display.SanitizeLine(view.ScriptProblem)+" at "+display.SanitizeLine(view.ScriptPath)+".", true)
		return nil
	}
	if !view.ScriptEditable {
		m.setMessage("The configured script is outside the automation folder: "+display.SanitizeLine(view.ScriptPath)+". It stays visible but is not editable from Crow.", true)
		return nil
	}
	folder := ""
	if m.rules != nil {
		folder = m.rules.catalog.Folder
	}
	state := &scriptEditorState{
		view: view, path: view.ScriptPath, folder: folder,
		label: filepath.Base(view.ScriptPath), rulesRevision: m.rules.catalog.RulesRevision,
		creating: !view.ScriptExists,
	}
	if view.ScriptExists {
		snapshot, err := safeio.Read(view.ScriptPath)
		if err != nil {
			m.setMessage("The configured script could not be read: "+err.Error(), true)
			return nil
		}
		state.baseline = snapshot.Text
		state.revision = snapshot.Revision.String()
		state.setText(snapshot.Text)
	} else {
		state.setText("")
	}
	m.script = state
	m.mode = ModeScriptSplit
	if state.creating {
		m.setMessage("The script is missing. Saving with ctrl+s creates it inside the automation folder; nothing runs and the new revision waits for acknowledgment.", false)
		return nil
	}
	m.setMessage("Opened "+state.label+" in the split editor. ctrl+s saves; ctrl+t starts a shell. Opening or typing runs no script.", false)
	return nil
}

func (s *scriptEditorState) text() string {
	return strings.Join(s.lines, "\n")
}

func (s *scriptEditorState) dirty() bool {
	if s.creating {
		return true
	}
	return !safeio.EquivalentEditorText(s.text(), s.baseline)
}

func (s *scriptEditorState) setText(value string) {
	value = strings.ReplaceAll(value, "\r\n", "\n")
	value = strings.ReplaceAll(value, "\r", "\n")
	s.lines = strings.Split(value, "\n")
	if len(s.lines) == 0 {
		s.lines = []string{""}
	}
	s.row = clamp(s.row, 0, len(s.lines)-1)
	s.col = clamp(s.col, 0, len([]rune(s.lines[s.row])))
}

func (s *scriptEditorState) insert(value string) {
	if value == "" {
		return
	}
	line := []rune(s.lines[s.row])
	col := clamp(s.col, 0, len(line))
	combined := string(line[:col]) + value + string(line[col:])
	parts := strings.Split(combined, "\n")
	updated := make([]string, 0, len(s.lines)+len(parts)-1)
	updated = append(updated, s.lines[:s.row]...)
	updated = append(updated, parts...)
	updated = append(updated, s.lines[s.row+1:]...)
	s.lines = updated
	if len(parts) == 1 {
		s.col = col + len([]rune(value))
	} else {
		s.row += len(parts) - 1
		s.col = len([]rune(parts[len(parts)-1]))
	}
}

func (s *scriptEditorState) backspace() {
	line := []rune(s.lines[s.row])
	if s.col > 0 {
		col := min(s.col, len(line))
		s.lines[s.row] = string(line[:col-1]) + string(line[col:])
		s.col = col - 1
		return
	}
	if s.row == 0 {
		return
	}
	previous := []rune(s.lines[s.row-1])
	s.col = len(previous)
	s.lines[s.row-1] = s.lines[s.row-1] + s.lines[s.row]
	s.lines = append(s.lines[:s.row], s.lines[s.row+1:]...)
	s.row--
}

func (s *scriptEditorState) deleteForward() {
	line := []rune(s.lines[s.row])
	if s.col < len(line) {
		s.lines[s.row] = string(line[:s.col]) + string(line[s.col+1:])
		return
	}
	if s.row >= len(s.lines)-1 {
		return
	}
	s.lines[s.row] = s.lines[s.row] + s.lines[s.row+1]
	s.lines = append(s.lines[:s.row+1], s.lines[s.row+2:]...)
}

func (s *scriptEditorState) move(deltaRow, deltaCol int) {
	s.row = clamp(s.row+deltaRow, 0, len(s.lines)-1)
	if deltaRow != 0 {
		s.col = clamp(s.col, 0, len([]rune(s.lines[s.row])))
	} else {
		s.col = clamp(s.col+deltaCol, 0, len([]rune(s.lines[s.row])))
	}
}

func (s *scriptEditorState) moveEnd()  { s.col = len([]rune(s.lines[s.row])) }
func (s *scriptEditorState) moveHome() { s.col = 0 }

// --- Keys -------------------------------------------------------------------

func (m *Model) handleScriptKey(msg tea.KeyPressMsg) tea.Cmd {
	state := m.script
	if state == nil {
		m.mode = ModeNormal
		return nil
	}
	if msg.Mod&tea.ModCtrl != 0 {
		switch msg.Code {
		case '\\':
			m.requestCloseScriptSplit()
			return nil
		case 's':
			m.saveScriptSplit()
			return nil
		case 't':
			return m.startScriptTerminal()
		case 'g':
			m.toggleScriptFocus()
			return nil
		}
		if state.focus == scriptTerminalFocus {
			m.writeScriptTerminal(agentKeyBytes(msg))
		}
		return nil
	}
	if state.focus == scriptTerminalFocus {
		if data := agentKeyBytes(msg); len(data) > 0 {
			m.writeScriptTerminal(data)
		}
		return nil
	}
	switch msg.Code {
	case tea.KeyEscape:
		m.requestCloseScriptSplit()
	case tea.KeyTab:
		m.toggleScriptFocus()
	case tea.KeyUp:
		state.move(-1, 0)
	case tea.KeyDown:
		state.move(1, 0)
	case tea.KeyLeft:
		state.move(0, -1)
	case tea.KeyRight:
		state.move(0, 1)
	case tea.KeyHome:
		state.moveHome()
	case tea.KeyEnd:
		state.moveEnd()
	case tea.KeyPgUp:
		state.move(-m.scriptPageRows(), 0)
	case tea.KeyPgDown:
		state.move(m.scriptPageRows(), 0)
	case tea.KeyEnter:
		state.insert("\n")
	case tea.KeyBackspace:
		state.backspace()
	case tea.KeyDelete:
		state.deleteForward()
	default:
		if msg.Mod&(tea.ModAlt|tea.ModSuper) == 0 && msg.Text != "" {
			state.insert(msg.Text)
		}
	}
	return nil
}

func (m *Model) scriptPageRows() int {
	rows := m.bodyHeight() - 8
	if rows < 2 {
		rows = 2
	}
	return rows
}

func (m *Model) toggleScriptFocus() {
	state := m.script
	if state == nil {
		return
	}
	if state.focus == scriptTerminalFocus {
		state.focus = scriptEditorFocus
		return
	}
	if !m.scriptTerminalLive() {
		m.setMessage("The shell is not running. ctrl+t starts an interactive shell; the script is never run automatically.", false)
		return
	}
	state.focus = scriptTerminalFocus
}

func (m *Model) scriptTerminalLive() bool {
	return m.script != nil && m.script.terminal != nil && m.script.terminal.State().Live()
}

func (m *Model) startScriptTerminal() tea.Cmd {
	state := m.script
	if state == nil {
		return nil
	}
	if m.scriptTerminalLive() {
		state.focus = scriptTerminalFocus
		return nil
	}
	shell := strings.TrimSpace(os.Getenv("SHELL"))
	if shell == "" {
		shell = "/bin/sh"
	}
	terminal := agents.NewTerminal(agents.TerminalOptions{
		Starter:          m.agentStarter,
		Width:            80,
		Height:           24,
		Now:              m.now,
		ReadyImmediately: true,
	})
	launch := agents.Launch{
		Executable: shell,
		Dir:        state.folder,
		Env:        os.Environ(),
		Columns:    80,
		Rows:       24,
	}
	if err := terminal.Start(launch); err != nil {
		state.terminal = nil
		state.terminalNote = "The shell could not start: " + err.Error()
		m.setMessage(state.terminalNote+". The script was not run.", true)
		return nil
	}
	state.terminal = terminal
	state.focus = scriptTerminalFocus
	state.terminalNote = "Shell ready — type commands. The configured script is not run."
	m.setMessage("Started an interactive shell in "+display.SanitizeLine(state.folder)+". Typed commands are your input and no automation runs.", false)
	return m.scriptTickCmd()
}

func (m *Model) scriptTickCmd() tea.Cmd {
	if m.scriptTicking {
		return nil
	}
	m.scriptTicking = true
	return tea.Tick(120*time.Millisecond, func(time.Time) tea.Msg { return scriptTickMsg{} })
}

func (m *Model) writeScriptTerminal(data []byte) {
	if len(data) == 0 || m.script == nil || m.script.terminal == nil {
		return
	}
	if _, err := m.script.terminal.Write(data); err != nil {
		m.script.terminalNote = "The shell did not accept input: " + err.Error()
	}
}

func (m *Model) stopScriptTerminal() {
	if m.script == nil || m.script.terminal == nil {
		return
	}
	m.script.terminal.Stop()
	m.script.terminal = nil
}

func (m *Model) saveScriptSplit() {
	state := m.script
	if state == nil {
		return
	}
	if !state.dirty() {
		m.setMessage("No changes to save. The file was not rewritten and nothing ran.", false)
		return
	}
	h, err := m.automationHost()
	if err != nil {
		m.setMessage("Automation is unavailable: "+err.Error()+". The edited buffer was kept.", true)
		return
	}
	text := safeio.PreservingLineEndings(state.text(), state.baseline)
	if state.creating {
		_, err = h.CreateAutomationScript(state.path, state.rulesRevision, text)
	} else {
		_, err = h.SaveAutomationScript(state.path, state.revision, state.rulesRevision, text)
	}
	if err != nil {
		if m.rules != nil {
			_ = m.reloadRuleCatalog()
		}
		switch {
		case errors.Is(err, safeio.ErrChanged):
			m.setMessage("The script or the rules changed after review. Your buffer is kept and no existing file was replaced or overwritten.", true)
		default:
			m.setMessage("The script was not saved: "+err.Error()+". The edited buffer was kept.", true)
		}
		return
	}
	state.creating = false
	if snapshot, readErr := safeio.Read(state.path); readErr == nil {
		state.baseline = snapshot.Text
		state.revision = snapshot.Revision.String()
	} else {
		state.baseline = text
	}
	if m.rules != nil {
		_ = m.reloadRuleCatalog()
	}
	m.setMessage("Saved "+state.label+". No automation ran and no revision was acknowledged. Acknowledge the new revision before affected rules launch.", false)
}

func (m *Model) closeScriptSplit() {
	stopped := m.scriptTerminalLive()
	m.stopScriptTerminal()
	m.script = nil
	m.mode = ModeRules
	if m.rules == nil {
		m.mode = ModeNormal
	}
	if m.rules != nil {
		_ = m.reloadRuleCatalog()
	}
	note := "Closed the split script editor. No script was run and no revision was acknowledged."
	if stopped {
		note = "Closed the split script editor and stopped its shell. No script was run and no revision was acknowledged."
	}
	m.setMessage(note, false)
}

// requestCloseScriptSplit keeps an unsaved buffer until the user explicitly
// discards it. The confirmation returns to the split on cancel.
func (m *Model) requestCloseScriptSplit() {
	state := m.script
	if state == nil {
		return
	}
	if state.dirty() {
		m.confirm = &confirmState{
			title: "Discard script changes",
			body: "The split editor has unsaved changes. Discarding keeps the script file on disk unchanged. " +
				"Saving is the only way to make the edited version available to later triggers.",
			action: "script-close-discard",
		}
		m.mode = ModeConfirm
		return
	}
	m.closeScriptSplit()
}

// --- Rendering --------------------------------------------------------------

func (m *Model) renderScriptSplit() string {
	state := m.script
	if state == nil {
		return m.frame("Crow · Script", "No script editor is open.", "", "esc close")
	}
	width := m.width
	if width <= 0 {
		width = 100
	}
	stateText := "matches the opened revision"
	if state.creating {
		stateText = "new file · not yet saved"
	} else if state.dirty() {
		stateText = "unsaved changes"
	}
	focus := "EDITOR"
	if state.focus == scriptTerminalFocus {
		focus = "TERMINAL"
	}
	terminalState := "not started"
	if state.terminal != nil {
		if state.terminal.State().Live() {
			terminalState = "running"
		} else {
			terminalState = "ended"
		}
	}
	header := []string{
		"✦ Script · " + display.SanitizeLine(state.label) + " · " + display.SanitizeLine(homePath(state.path)),
		"Rule: " + display.SanitizeLine(state.view.Rule.Name) + " · " + display.SanitizeLine(state.view.Rule.ColumnID) + " · " + string(state.view.Rule.Event),
		"Revision " + shortRevision(state.revision) + " · " + stateText + " · Focus: " + focus + " · Terminal: " + terminalState,
	}
	if state.terminalNote != "" {
		header = append(header, display.SanitizeLine(state.terminalNote))
	}
	available := max(4, m.bodyHeight()-len(header)-1)
	body := append([]string{}, header...)
	if width >= 92 {
		editorWidth := max(30, width/2)
		terminalWidth := max(20, width-editorWidth-3)
		rows := max(1, available-1)
		body = append(body, m.scriptPaneBand(" EDITOR", editorWidth, false)+" "+m.scriptPaneBand(" TERMINAL", terminalWidth, true))
		editorLines := state.renderEditor(rows, editorWidth)
		terminalLines := m.renderScriptTerminal(rows, terminalWidth)
		for row := 0; row < rows; row++ {
			left := ""
			if row < len(editorLines) {
				left = editorLines[row]
			}
			right := ""
			if row < len(terminalLines) {
				right = terminalLines[row]
			}
			body = append(body, padPlain(left, editorWidth)+" │ "+padPlain(right, terminalWidth))
		}
	} else {
		if m.scriptTerminalLive() {
			body = append(body, m.scriptPaneBand(" EDITOR", width, false))
			editorRows := max(2, (available-3)/2)
			for _, line := range state.renderEditor(editorRows, width) {
				body = append(body, line)
			}
			body = append(body, m.scriptPaneBand(" TERMINAL", width, true))
			terminalRows := max(1, available-2-editorRows)
			for _, line := range m.renderScriptTerminal(terminalRows, width) {
				body = append(body, line)
			}
		} else {
			body = append(body, m.scriptPaneBand(" EDITOR", width, false))
			editorRows := max(1, available-2)
			for _, line := range state.renderEditor(editorRows, width) {
				body = append(body, line)
			}
			body = append(body, "Terminal: not started · ctrl+t starts an interactive shell.")
		}
	}
	footer := "Editor: type · ctrl+s save · ctrl+t shell · ctrl+g/Tab terminal · esc close"
	if state.focus == scriptTerminalFocus {
		footer = "Terminal: type commands · enter runs in the shell · ctrl+g editor · ctrl+\\ stop & close"
	}
	status := m.message
	if strings.TrimSpace(status) == "" {
		status = "Editing or typing in the shell never acknowledges or runs the script."
	}
	return m.frame("Crow · Script · "+display.SanitizeLine(state.label), status, strings.Join(body, "\n"), footer)
}

func (m *Model) scriptPaneBand(label string, width int, terminal bool) string {
	symbol := "✎"
	if terminal {
		symbol = "▸"
	}
	text := " " + symbol + label
	active := m.script != nil &&
		((terminal && m.script.focus == scriptTerminalFocus) || (!terminal && m.script.focus == scriptEditorFocus))
	if active {
		return m.band(prismActiveLane, text, width)
	}
	return m.band(prismLane, text, width)
}

func (s *scriptEditorState) renderEditor(rows, width int) []string {
	if rows <= 0 {
		return nil
	}
	if s.row < s.scroll {
		s.scroll = s.row
	}
	if s.row >= s.scroll+rows {
		s.scroll = s.row - rows + 1
	}
	s.scroll = clamp(s.scroll, 0, max(0, len(s.lines)-rows))
	result := make([]string, 0, rows)
	for offset := 0; offset < rows; offset++ {
		index := s.scroll + offset
		if index >= len(s.lines) {
			result = append(result, "")
			continue
		}
		result = append(result, s.renderLine(index, width))
	}
	return result
}

func (s *scriptEditorState) renderLine(index, width int) string {
	gutter := ""
	textWidth := width
	if width >= 16 {
		gutter = fmt.Sprintf("%3d ", index+1)
		textWidth = max(1, width-len(gutter))
	}
	line := []rune(s.lines[index])
	cursor := -1
	if index == s.row {
		cursor = clamp(s.col, 0, len(line))
	}
	displayed := make([]rune, 0, len(line)+1)
	cursorAt := 0
	for character, value := range line {
		if cursor == character {
			cursorAt = len(displayed)
			displayed = append(displayed, '▏')
		}
		switch {
		case value == '\t':
			displayed = append(displayed, ' ', ' ', ' ', ' ')
		case value == 0x1b:
			displayed = append(displayed, ' ')
		case value < 0x20 || (value >= 0x7f && value <= 0x9f):
			displayed = append(displayed, ' ')
		default:
			displayed = append(displayed, value)
		}
	}
	if cursor >= len(line) {
		cursorAt = len(displayed)
		displayed = append(displayed, '▏')
	}
	if len(displayed) > textWidth {
		start := clamp(cursorAt-textWidth/2, 0, len(displayed)-textWidth)
		end := start + textWidth
		text := string(displayed[start:end])
		if start > 0 {
			text = "…" + strings.TrimPrefix(text, " ")
		}
		if end < len(displayed) {
			text = strings.TrimSuffix(text, " ") + "…"
		}
		return gutter + truncatePlain(text, textWidth)
	}
	return gutter + padPlain(string(displayed), textWidth)
}

func (m *Model) renderScriptTerminal(rows, width int) []string {
	if rows <= 0 {
		return nil
	}
	if m.script == nil || m.script.terminal == nil {
		hint := []string{
			"Shell not started.",
			"ctrl+t starts an interactive shell in the automation folder.",
			"The configured script is not run.",
		}
		result := make([]string, 0, rows)
		for index := 0; index < rows; index++ {
			line := ""
			if index < len(hint) {
				line = hint[index]
			}
			result = append(result, truncatePlain(line, width))
		}
		return result
	}
	_ = m.script.terminal.Resize(width, rows)
	plain := ansi.Strip(m.script.terminal.Render())
	lines := strings.Split(strings.TrimRight(plain, "\n"), "\n")
	result := make([]string, 0, rows)
	for index := 0; index < rows; index++ {
		line := ""
		if index < len(lines) {
			line = lines[index]
		}
		result = append(result, truncatePlain(line, width))
	}
	return result
}

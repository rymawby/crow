package ui

import (
	"strings"

	tea "charm.land/bubbletea/v2"

	"crow/tui/internal/display"
)

// handlePaste routes bracketed-paste text to the active text surface. Terminal
// paste arrives as tea.PasteMsg instead of synthetic key presses, so without
// this route prompt, palette, filter and script-editor fields silently ignore
// pasted text.
func (m *Model) handlePaste(content string) tea.Cmd {
	if content == "" {
		return nil
	}
	switch m.mode {
	case ModePrompt:
		if m.prompt == nil {
			return nil
		}
		if m.prompt.kind == "agent-intake" {
			m.insertPromptText(display.Sanitize(normalizePasteNewlines(content)))
			return nil
		}
		m.insertPromptText(display.SanitizeLine(content))
	case ModePalette:
		if m.palette == nil {
			return nil
		}
		inserted := display.SanitizeLine(content)
		if inserted == "" {
			return nil
		}
		m.palette.query += inserted
		m.palette.highlightID = ""
		m.palette.notice = ""
		m.palette.cursor = firstEnabledPaletteItem(m.rankedPaletteItems())
	case ModeFilter:
		inserted := display.SanitizeLine(content)
		if inserted == "" {
			return nil
		}
		if m.filterSelectAll {
			m.setActiveFilter(inserted)
			m.filterSelectAll = false
			m.selection = position{}
			m.boardSelectionReset()
			return nil
		}
		m.setActiveFilter(m.activeFilter() + inserted)
		m.selection = position{}
		m.boardSelectionReset()
	case ModeScriptSplit:
		if m.script == nil {
			return nil
		}
		if m.script.focus == scriptTerminalFocus {
			if m.script.terminal != nil {
				if ok, err := m.script.terminal.Paste(normalizePasteNewlines(content)); !ok || err != nil {
					if err != nil {
						m.script.terminalNote = "The shell did not accept paste: " + err.Error()
					}
				}
			}
			return nil
		}
		m.script.insert(normalizePasteNewlines(content))
	case ModeAgent:
		if m.agent == nil || m.agent.host == nil || m.agent.focus != agentFocusTerminal || !m.agent.host.State().Live() {
			return nil
		}
		if ok, err := m.agent.host.Paste(content); ok {
			m.agent.userTyped = true
		} else if err != nil {
			m.agent.status = "The provider did not accept paste: " + err.Error()
		}
	}
	return nil
}

func (m *Model) insertPromptText(text string) {
	if m.prompt == nil || text == "" {
		return
	}
	runes := []rune(m.prompt.value)
	cursor := clamp(m.prompt.cursor, 0, len(runes))
	inserted := []rune(text)
	updated := make([]rune, 0, len(runes)+len(inserted))
	updated = append(updated, runes[:cursor]...)
	updated = append(updated, inserted...)
	updated = append(updated, runes[cursor:]...)
	m.prompt.value = string(updated)
	m.prompt.cursor = cursor + len(inserted)
}

func normalizePasteNewlines(value string) string {
	value = strings.ReplaceAll(value, "\r\n", "\n")
	return strings.ReplaceAll(value, "\r", "\n")
}

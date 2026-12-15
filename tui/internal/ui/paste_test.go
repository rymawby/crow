package ui

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
)

func TestPromptAcceptsBracketedPasteAndSubmitsTheFolder(t *testing.T) {
	dir := t.TempDir()
	prompts := filepath.Join(dir, "prompts")
	if err := os.MkdirAll(prompts, 0o700); err != nil {
		t.Fatal(err)
	}
	m := newTestModel(t, Options{})
	m.dispatchPalette("cmd:agent-prompts-folder")
	if m.mode != ModePrompt || m.prompt == nil || m.prompt.kind != "agent-prompts-folder" {
		t.Fatalf("prompt did not open: mode=%v prompt=%#v", m.mode, m.prompt)
	}
	// Multi-line paste is flattened into a single-line field.
	m.Update(tea.PasteMsg{Content: prompts + "\n"})
	if m.prompt.value != prompts+" " {
		t.Fatalf("prompt value = %q, want pasted folder with flattened newline", m.prompt.value)
	}
	if m.prompt.cursor != len([]rune(prompts+" ")) {
		t.Fatalf("prompt cursor = %d, want end of pasted text", m.prompt.cursor)
	}
	press(m, tea.KeyPressMsg{Code: tea.KeyEnter})
	if m.mode != ModeNormal || m.prompt != nil {
		t.Fatalf("Enter after paste did not submit: mode=%v prompt=%#v message=%q", m.mode, m.prompt, m.message)
	}
	want, err := canonicalPath(prompts)
	if err != nil {
		t.Fatal(err)
	}
	if got := m.promptFolder(); got != want {
		t.Fatalf("prompt folder = %q, want %q (message=%q)", got, want, m.message)
	}
}

func TestPromptPasteInsertsAtTheCursorAndSanitizesControls(t *testing.T) {
	m := newTestModel(t, Options{})
	m.openPrompt("add-file", "Add Markdown file", "abcd", "Enter adds a membership.")
	m.prompt.cursor = 2
	m.Update(tea.PasteMsg{Content: "XY\x1b[31m\nZ"})
	if m.prompt.value != "abXY[31m Zcd" && m.prompt.value != "abXY Zcd" {
		t.Fatalf("prompt value after paste = %q", m.prompt.value)
	}
	if strings.ContainsAny(m.prompt.value, "\x1b\n") {
		t.Fatalf("paste left terminal control characters or newline in prompt: %q", m.prompt.value)
	}
	if m.prompt.cursor != 2+len([]rune(m.prompt.value))-4 {
		t.Fatalf("cursor = %d after inserting at position 2 into %q", m.prompt.cursor, m.prompt.value)
	}
}

func TestPaletteFilterAndScriptEditorAcceptPaste(t *testing.T) {
	t.Run("palette query", func(t *testing.T) {
		m := newTestModel(t, Options{})
		m.openPalette()
		m.Update(tea.PasteMsg{Content: "create new\nboard"})
		if m.palette == nil || m.palette.query != "create new board" {
			t.Fatalf("palette query = %#v, want pasted single-line query", m.palette)
		}
		if items := m.rankedPaletteItems(); len(items) == 0 || !strings.Contains(items[m.palette.cursor].Title, "Create New Board") {
			t.Fatalf("pasted palette query did not select Create New Board: %#v", items)
		}
	})

	t.Run("board filter", func(t *testing.T) {
		dir := t.TempDir()
		boardPath := writeNote(t, dir, "Board.md", "---\nkanban-plugin: board\n---\n## To do\n- [ ] Alpha\n- [ ] Beta\n")
		m := newTestModel(t, Options{Paths: []string{boardPath}})
		press(m, tea.KeyPressMsg{Code: '/', Text: "/"})
		if m.mode != ModeFilter {
			t.Fatalf("mode = %v, want filter", m.mode)
		}
		m.Update(tea.PasteMsg{Content: "Alpha\nBeta\n"})
		if got := m.activeFilter(); got != "Alpha Beta " {
			t.Fatalf("filter = %q, want flattened pasted query", got)
		}
	})

	t.Run("script split editor", func(t *testing.T) {
		dir := t.TempDir()
		folder := filepath.Join(dir, "automation")
		writeUIScript(t, folder, "inbox.sh", "#!/bin/sh\n")
		writeUIRules(t, folder, uiScriptRule)
		t.Setenv("CROW_AUTOMATION_FOLDER", folder)
		model := scriptSplitModel(t, dir, &uiScripts{}, &fakeAgentStarter{})
		openScriptSplit(t, model)
		if model.script == nil || model.script.focus != scriptEditorFocus {
			t.Fatalf("script editor did not open focused: %#v", model.script)
		}
		model.Update(tea.PasteMsg{Content: "echo one\r\necho two\n"})
		if got := model.script.text(); got != "echo one\necho two\n#!/bin/sh\n" {
			t.Fatalf("script text after paste = %q", got)
		}
	})
}

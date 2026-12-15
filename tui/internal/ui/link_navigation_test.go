package ui

import (
	"path/filepath"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
)

func openSourceLinks(t *testing.T, m *Model, source string) {
	t.Helper()
	m.selectCardByPath(source)
	press(m, tea.KeyPressMsg{Code: tea.KeyEnter})
	if m.mode != ModeDetail {
		t.Fatalf("mode = %v, want the source detail", m.mode)
	}
	press(m, tea.KeyPressMsg{Code: 'l', Text: "l"})
	if m.mode != ModeLinks {
		t.Fatalf("mode = %v, want the links list", m.mode)
	}
}

func TestAmbiguousLinkChooserOffersStableAuthorizedChoices(t *testing.T) {
	dir := t.TempDir()
	vault := filepath.Join(dir, "vault")
	first := writeNote(t, vault, "alpha/Note.md", "# Alpha note\n")
	second := writeNote(t, vault, "zeta/Note.md", "# Zeta note\n")
	writeNote(t, filepath.Join(dir, "outside"), "Note.md", "# Outside note\n")
	source := writeNote(t, vault, "Source.md", "# Source\nSee [[Note]].\n")
	sourceBefore := readFile(t, source)
	m := newLegacyTestModel(t, Options{Paths: []string{vault, source}})

	openSourceLinks(t, m, source)
	press(m, tea.KeyPressMsg{Code: tea.KeyEnter})
	view := m.View().Content
	if !strings.Contains(view, "Choose") {
		t.Fatalf("Enter did not open an ambiguity chooser:\n%s", view)
	}
	firstIndex := strings.Index(view, "alpha/Note.md")
	secondIndex := strings.Index(view, "zeta/Note.md")
	if firstIndex < 0 || secondIndex < 0 || firstIndex > secondIndex {
		t.Fatalf("choices are not the stable authorized paths alpha before zeta:\n%s", view)
	}
	if strings.Contains(view, "outside/Note.md") {
		t.Fatalf("the chooser included an unauthorized note:\n%s", view)
	}

	// Rebuilding the same chooser must keep the same order and first choice.
	press(m, tea.KeyPressMsg{Code: tea.KeyEscape})
	press(m, tea.KeyPressMsg{Code: tea.KeyEnter})
	if again := m.View().Content; strings.Index(again, "alpha/Note.md") > strings.Index(again, "zeta/Note.md") {
		t.Fatalf("choice order changed between openings:\n%s", again)
	}
	press(m, tea.KeyPressMsg{Code: tea.KeyEnter})
	if m.detail == nil || canonical(t, m.detail.path) != canonical(t, first) {
		t.Fatalf("selected detail = %#v, want the first stable choice", m.detail)
	}

	// Escape returns to the workspace detail, and a second chooser can pick zeta.
	press(m, tea.KeyPressMsg{Code: tea.KeyEscape})
	if m.mode != ModeNormal || m.detail != nil {
		t.Fatalf("after closing a linked note: mode=%v detail=%#v", m.mode, m.detail)
	}
	openSourceLinks(t, m, source)
	press(m, tea.KeyPressMsg{Code: tea.KeyEnter})
	press(m, tea.KeyPressMsg{Code: tea.KeyDown})
	press(m, tea.KeyPressMsg{Code: tea.KeyEnter})
	if m.detail == nil || canonical(t, m.detail.path) != canonical(t, second) {
		t.Fatalf("selected detail = %#v, want the second choice", m.detail)
	}
	if after := readFile(t, source); after != sourceBefore {
		t.Errorf("choosing a link rewrote the source note: %q", after)
	}
}

func TestAmbiguousLinkChooserCancelsWithoutOpening(t *testing.T) {
	dir := t.TempDir()
	vault := filepath.Join(dir, "vault")
	writeNote(t, vault, "a/Note.md", "# A\n")
	writeNote(t, vault, "b/Note.md", "# B\n")
	source := writeNote(t, vault, "Source.md", "# Source\nSee [[Note]].\n")
	sourceBefore := readFile(t, source)
	m := newLegacyTestModel(t, Options{Paths: []string{vault, source}})

	openSourceLinks(t, m, source)
	press(m, tea.KeyPressMsg{Code: tea.KeyEnter})
	press(m, tea.KeyPressMsg{Code: tea.KeyEscape})
	if m.mode != ModeLinks {
		t.Fatalf("escape closed the links list instead of cancelling the chooser: mode=%v", m.mode)
	}
	if m.detail == nil || canonical(t, m.detail.path) != canonical(t, source) {
		t.Fatalf("cancelling the chooser changed the detail: %#v", m.detail)
	}
	if !strings.Contains(strings.ToLower(m.message), "cancel") {
		t.Errorf("message = %q, want a cancellation notice", m.message)
	}
	if readFile(t, source) != sourceBefore {
		t.Error("cancelling the chooser rewrote the source note")
	}
}

func TestHeadingAndBlockFragmentsScrollTheFocusedNote(t *testing.T) {
	dir := t.TempDir()
	target := writeNote(t, dir, "Target.md", "# Target\n"+
		"intro 01\nintro 02\nintro 03\nintro 04\nintro 05\nintro 06\n"+
		"## Details\nDetails body\nMore details\n"+
		"## Later\nLater body\n"+
		"Block body ^anchor\n")
	source := writeNote(t, dir, "Source.md", "# Source\n[[Target#Details]] and [[Target#^anchor]]\n")
	sourceBefore := readFile(t, source)
	targetBefore := readFile(t, target)
	m := newLegacyTestModel(t, Options{Paths: []string{source, target}})
	m.Update(tea.WindowSizeMsg{Width: 120, Height: 14})

	openSourceLinks(t, m, source)
	press(m, tea.KeyPressMsg{Code: tea.KeyEnter})
	if m.detail == nil || canonical(t, m.detail.path) != canonical(t, target) {
		t.Fatalf("heading link detail = %#v, want the target note", m.detail)
	}
	if m.detail.scroll == 0 {
		t.Fatal("heading navigation left the target note at the top")
	}
	if content := m.View().Content; !strings.Contains(content, "Details") || strings.Contains(content, "intro 01") {
		t.Fatalf("heading navigation did not reveal the section:\n%s", content)
	}
	if !strings.Contains(strings.ToLower(m.message), "details") {
		t.Errorf("message = %q, want the fragment in the navigation result", m.message)
	}

	press(m, tea.KeyPressMsg{Code: tea.KeyEscape})
	openSourceLinks(t, m, source)
	press(m, tea.KeyPressMsg{Code: tea.KeyDown})
	press(m, tea.KeyPressMsg{Code: tea.KeyEnter})
	if m.detail == nil || canonical(t, m.detail.path) != canonical(t, target) {
		t.Fatalf("block link detail = %#v, want the target note", m.detail)
	}
	if m.detail.scroll == 0 {
		t.Fatal("block navigation left the target note at the top")
	}
	if content := m.View().Content; !strings.Contains(content, "Block body") {
		t.Fatalf("block navigation did not reveal the block:\n%s", content)
	}
	if !strings.Contains(m.message, "^anchor") {
		t.Errorf("message = %q, want the block fragment in the navigation result", m.message)
	}
	if readFile(t, source) != sourceBefore || readFile(t, target) != targetBefore {
		t.Error("fragment navigation rewrote a source note")
	}
}

func TestLinkedBoardFragmentsFocusTheHeadingAndBlock(t *testing.T) {
	dir := t.TempDir()
	vault := filepath.Join(dir, "vault")
	child := writeNote(t, vault, "Child.md", "---\nkanban-plugin: board\n---\n"+
		"## Later\n- [ ] First\n- [ ] Second ^card2\n"+
		"## Target\n- [ ] Wanted\n")
	source := writeNote(t, vault, "Source.md", "# Source\n[[Child#Target]] and [[Child#^card2]]\n")
	childBefore := readFile(t, child)
	sourceBefore := readFile(t, source)
	m := newLegacyTestModel(t, Options{Paths: []string{vault, source}})

	openSourceLinks(t, m, source)
	press(m, tea.KeyPressMsg{Code: tea.KeyEnter})
	if m.screen != ScreenBoard || m.board == nil || canonical(t, m.board.path) != canonical(t, child) {
		t.Fatalf("screen=%v board=%#v, want the linked board", m.screen, m.board)
	}
	if m.board.selection != (position{Col: 1, Row: 0}) {
		t.Fatalf("heading fragment selection = %+v, want the Target column", m.board.selection)
	}
	if !strings.Contains(strings.ToLower(m.message), "target") {
		t.Errorf("message = %q, want the heading fragment in the navigation result", m.message)
	}

	press(m, tea.KeyPressMsg{Code: tea.KeyEscape})
	openSourceLinks(t, m, source)
	press(m, tea.KeyPressMsg{Code: tea.KeyDown})
	press(m, tea.KeyPressMsg{Code: tea.KeyEnter})
	if m.screen != ScreenBoard || m.board == nil {
		t.Fatalf("screen=%v board=%#v, want the linked board", m.screen, m.board)
	}
	if m.board.selection != (position{Col: 0, Row: 1}) {
		t.Fatalf("block fragment selection = %+v, want the block card", m.board.selection)
	}
	if !strings.Contains(m.message, "^card2") {
		t.Errorf("message = %q, want the block fragment in the navigation result", m.message)
	}
	if readFile(t, child) != childBefore || readFile(t, source) != sourceBefore {
		t.Error("board fragment navigation rewrote a source file")
	}
}

func TestBackRestoresTheFocusedNoteAfterLinkNavigation(t *testing.T) {
	dir := t.TempDir()
	vault := filepath.Join(dir, "vault")
	writeNote(t, vault, "Child.md", "---\nkanban-plugin: board\n---\n## Target\n- [ ] Wanted\n")
	source := writeNote(t, vault, "Source.md", "---\nstatus: backlog\n---\n# Source\n[[Child#Target]]\n")
	m := newLegacyTestModel(t, Options{Paths: []string{vault, source}})
	m.selection = position{Col: 1, Row: 0}
	press(m, tea.KeyPressMsg{Code: tea.KeyEnter})
	press(m, tea.KeyPressMsg{Code: 'j', Text: "j"})
	press(m, tea.KeyPressMsg{Code: 'j', Text: "j"})
	scroll := m.detail.scroll
	if scroll == 0 {
		t.Fatal("the source note did not scroll before navigation")
	}
	press(m, tea.KeyPressMsg{Code: 'l', Text: "l"})
	press(m, tea.KeyPressMsg{Code: tea.KeyEnter})
	if m.screen != ScreenBoard {
		t.Fatalf("screen = %v, want the linked board", m.screen)
	}

	m.dispatchPalette("cmd:back")
	if m.screen != ScreenWorkspace || m.mode != ModeDetail {
		t.Fatalf("screen=%v mode=%v, want the focused source detail", m.screen, m.mode)
	}
	if m.detail == nil || canonical(t, m.detail.path) != canonical(t, source) {
		t.Fatalf("restored detail = %#v, want the source note", m.detail)
	}
	if m.selection != (position{Col: 1, Row: 0}) {
		t.Errorf("selection = %+v, want the source card", m.selection)
	}
	if m.detail.scroll != scroll {
		t.Errorf("detail scroll = %d, want %d", m.detail.scroll, scroll)
	}
	if !strings.Contains(strings.ToLower(m.message), "back") {
		t.Errorf("message = %q, want a Back result", m.message)
	}
}

func TestBackRestoresBoardFocusAfterLinkedBoardNavigation(t *testing.T) {
	dir := t.TempDir()
	vault := filepath.Join(dir, "vault")
	child := writeNote(t, vault, "Child.md", "---\nkanban-plugin: board\n---\n## Target\n- [ ] Wanted\n")
	source := writeNote(t, vault, "Source.md", "---\nkanban-plugin: board\n---\n## To do\n- [ ] Alpha\n- [ ] Linked [[Child#Target]]\n")
	m := newLegacyTestModel(t, Options{Paths: []string{vault, source}})
	if m.screen != ScreenBoard || canonical(t, m.board.path) != canonical(t, source) {
		t.Fatalf("screen=%v board=%#v, want the source board", m.screen, m.board)
	}
	m.board.selection = position{Col: 0, Row: 1}
	press(m, tea.KeyPressMsg{Code: tea.KeyEnter})
	press(m, tea.KeyPressMsg{Code: 'l', Text: "l"})
	press(m, tea.KeyPressMsg{Code: tea.KeyEnter})
	if m.screen != ScreenBoard || canonical(t, m.board.path) != canonical(t, child) {
		t.Fatalf("screen=%v board=%#v, want the linked board", m.screen, m.board)
	}

	m.dispatchPalette("cmd:back")
	if m.screen != ScreenBoard || canonical(t, m.board.path) != canonical(t, source) {
		t.Fatalf("screen=%v board=%#v, want the source board", m.screen, m.board)
	}
	if m.mode != ModeDetail || m.detail == nil || m.detail.kind != "board" {
		t.Fatalf("mode=%v detail=%#v, want the source card detail", m.mode, m.detail)
	}
	if m.board.selection != (position{Col: 0, Row: 1}) {
		t.Errorf("board selection = %+v, want the linked card", m.board.selection)
	}
}

func TestLocalNoteFragmentUsesTheFocusedNote(t *testing.T) {
	dir := t.TempDir()
	target := writeNote(t, dir, "Local.md", "# Local\n[[#Local section]]\n"+
		"intro 01\nintro 02\nintro 03\nintro 04\nintro 05\nintro 06\n"+
		"## Local section\nLocal body\n")
	before := readFile(t, target)
	m := newLegacyTestModel(t, Options{Paths: []string{target}})
	m.Update(tea.WindowSizeMsg{Width: 120, Height: 14})
	press(m, tea.KeyPressMsg{Code: tea.KeyEnter})
	press(m, tea.KeyPressMsg{Code: 'l', Text: "l"})
	press(m, tea.KeyPressMsg{Code: tea.KeyEnter})
	if m.detail == nil || canonical(t, m.detail.path) != canonical(t, target) {
		t.Fatalf("local fragment detail = %#v, want the focused note", m.detail)
	}
	if m.detail.scroll == 0 {
		t.Fatal("local fragment navigation left the focused note at the top")
	}
	if content := m.View().Content; !strings.Contains(content, "Local body") || strings.Contains(content, "intro 01") {
		t.Fatalf("local fragment did not reveal the section:\n%s", content)
	}
	if readFile(t, target) != before {
		t.Error("local fragment navigation rewrote the focused note")
	}
}

func TestBackRestoresBoardTaskAfterFollowingNoteLink(t *testing.T) {
	vault := t.TempDir()
	note := writeNote(t, vault, "Target.md", "# Linked note\n")
	board := writeNote(t, vault, "Board.md", "---\nkanban-plugin: board\n---\n## To do\n- [ ] Other card\n- [ ] Related [[Target]]\n")
	m := newLegacyTestModel(t, Options{Paths: []string{vault, board}})
	m.board.selection = position{Row: 1}
	press(m, tea.KeyPressMsg{Code: tea.KeyEnter})
	press(m, tea.KeyPressMsg{Code: 'l', Text: "l"})
	press(m, tea.KeyPressMsg{Code: tea.KeyEnter})
	if m.detail == nil || canonical(t, m.detail.path) != canonical(t, note) {
		t.Fatal("linked note did not open")
	}
	m.dispatchPalette("cmd:back")
	if m.detail == nil || m.detail.kind != "board" || m.board.selection.Row != 1 {
		t.Fatalf("Back did not restore the board task: detail=%#v selection=%+v", m.detail, m.board.selection)
	}
}

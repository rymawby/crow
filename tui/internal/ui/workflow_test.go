package ui

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"

	"crow/tui/internal/workspace"
)

func TestVerticalReorderAndViewPersistence(t *testing.T) {
	dir := t.TempDir()
	alpha := writeNote(t, dir, "alpha.md", "# Alpha\n")
	beta := writeNote(t, dir, "beta.md", "# Beta\n")
	gamma := writeNote(t, dir, "gamma.md", "# Gamma\n")
	m := newLegacyTestModel(t, Options{Paths: []string{alpha, beta, gamma}})
	before := readFile(t, alpha)
	press(m, tea.KeyPressMsg{Code: 'j', Text: "J", Mod: tea.ModShift})
	if got := m.ws.Files[0].ID; got == "" {
		t.Fatal("workspace order was not persisted")
	}
	if m.ws.Files[0].Path != canonical(t, beta) || m.ws.Files[1].Path != canonical(t, alpha) {
		t.Errorf("order = %#v, want Beta before Alpha", m.ws.Files)
	}
	if readFile(t, alpha) != before {
		t.Error("reordering changed a source note")
	}
	press(m, tea.KeyPressMsg{Code: 'v', Text: "v"})
	if m.view != "Triage" {
		t.Fatalf("view = %q, want Triage", m.view)
	}
	reloaded := newLegacyTestModelAt(t, m.workspacePath, Options{})
	if reloaded.view != "Triage" {
		t.Errorf("reloaded view = %q, want Triage", reloaded.view)
	}
	titles := make([]string, 0, 3)
	for _, card := range reloaded.columnCards(0) {
		titles = append(titles, card.Projection.Title)
	}
	if strings.Join(titles, ",") != "Beta,Alpha,Gamma" {
		t.Errorf("reloaded order = %v, want Beta,Alpha,Gamma", titles)
	}
}

func TestBoardCardEditPreservesCRLFAndOtherContent(t *testing.T) {
	dir := t.TempDir()
	boardPath := filepath.Join(dir, "Board.md")
	original := "---\r\nkanban-plugin: board\r\n---\r\n## To do\r\n- [ ] Alpha\r\n  alpha detail\r\n- [ ] Beta\r\n\r\n%% kanban:settings\r\n```\r\n```\r\n%%\r\n"
	if err := os.WriteFile(boardPath, []byte(original), 0o600); err != nil {
		t.Fatal(err)
	}
	m := newLegacyTestModel(t, Options{Paths: []string{boardPath}})
	press(m, tea.KeyPressMsg{Code: tea.KeyEnter})
	if m.mode != ModeDetail {
		t.Fatalf("mode = %v, want detail", m.mode)
	}
	m.editor = func(path string) tea.Cmd {
		return func() tea.Msg {
			if err := os.WriteFile(path, []byte("- [ ] Alpha edited\n  alpha detail\n"), 0o600); err != nil {
				t.Error(err)
			}
			return editorFinishedMsg{}
		}
	}
	m.Update(press(m, tea.KeyPressMsg{Code: 'e', Text: "e"})())
	want := "---\r\nkanban-plugin: board\r\n---\r\n## To do\r\n- [ ] Alpha edited\r\n  alpha detail\r\n- [ ] Beta\r\n\r\n%% kanban:settings\r\n```\r\n```\r\n%%\r\n"
	if got := readFile(t, boardPath); got != want {
		t.Errorf("board = %q, want %q", got, want)
	}
	if m.detail == nil || m.detail.title != "Alpha edited" {
		t.Errorf("detail did not refresh: %#v", m.detail)
	}
	if len(m.ws.Drafts) != 0 {
		t.Errorf("draft records = %#v, want none", m.ws.Drafts)
	}
}

func TestBoardCardConflictRetainsDraftAndDisk(t *testing.T) {
	dir := t.TempDir()
	boardPath := writeNote(t, dir, "Board.md", "---\nkanban-plugin: board\n---\n## To do\n- [ ] Alpha\n## Done\n")
	m := newLegacyTestModel(t, Options{Paths: []string{boardPath}})
	press(m, tea.KeyPressMsg{Code: tea.KeyEnter})
	m.editor = func(path string) tea.Cmd {
		return func() tea.Msg {
			if err := os.WriteFile(path, []byte("- [ ] Alpha draft\n"), 0o600); err != nil {
				t.Error(err)
			}
			external := "---\nkanban-plugin: board\n---\n## To do\n- [ ] Alpha\n- [ ] External\n## Done\n"
			if err := os.WriteFile(boardPath, []byte(external), 0o600); err != nil {
				t.Error(err)
			}
			return editorFinishedMsg{}
		}
	}
	m.Update(press(m, tea.KeyPressMsg{Code: 'e', Text: "e"})())
	disk := readFile(t, boardPath)
	if !strings.Contains(disk, "External") || strings.Contains(disk, "Alpha draft") {
		t.Errorf("disk = %q, want the external board", disk)
	}
	if len(m.ws.Drafts) != 1 || m.ws.Drafts[0].TargetKind != "board" {
		t.Errorf("drafts = %#v, want one board draft", m.ws.Drafts)
	}
	if m.detail == nil || m.detail.kind != "conflict" {
		t.Errorf("detail = %#v, want conflict", m.detail)
	}
}

func TestRecoverableDraftSurvivesRestart(t *testing.T) {
	dir := t.TempDir()
	note := writeNote(t, dir, "note.md", "# Note\noriginal\n")
	m := newLegacyTestModel(t, Options{Paths: []string{note}})
	press(m, tea.KeyPressMsg{Code: tea.KeyEnter})
	m.editor = func(path string) tea.Cmd {
		return func() tea.Msg {
			_ = os.WriteFile(path, []byte("# Note\ndraft\n"), 0o600)
			_ = os.WriteFile(note, []byte("# Note\nexternal\n"), 0o600)
			return editorFinishedMsg{}
		}
	}
	m.Update(press(m, tea.KeyPressMsg{Code: 'e', Text: "e"})())
	draftID := m.ws.Drafts[0].ID
	reloaded := newLegacyTestModelAt(t, m.workspacePath, Options{})
	if len(reloaded.ws.Drafts) != 1 {
		t.Fatalf("drafts after restart = %#v", reloaded.ws.Drafts)
	}
	reloaded.dispatchPalette("draft:" + draftID)
	if reloaded.mode != ModeDetail || reloaded.detail == nil || reloaded.detail.kind != "draft" {
		t.Fatalf("recovered detail = %#v mode=%v", reloaded.detail, reloaded.mode)
	}
	if !strings.Contains(reloaded.View().Content, "draft") {
		t.Error("recovered draft is not rendered")
	}
}

func TestMissingMembershipStaysVisibleAndCanBeRemoved(t *testing.T) {
	dir := t.TempDir()
	missing := filepath.Join(dir, "gone.md")
	ws := workspace.New()
	ws.AddFile("missing", missing, "")
	path := filepath.Join(dir, "workspace.json")
	if err := ws.Save(path); err != nil {
		t.Fatal(err)
	}
	m := newLegacyTestModelAt(t, path, Options{})
	content := m.View().Content
	if !strings.Contains(content, "missing") {
		t.Errorf("missing card is not visible:\n%s", content)
	}
	press(m, tea.KeyPressMsg{Code: tea.KeyEnter})
	if m.detail == nil || !strings.Contains(m.detail.text, "cannot be read") {
		t.Errorf("missing detail = %#v", m.detail)
	}
	press(m, tea.KeyPressMsg{Code: tea.KeyEscape})
	press(m, tea.KeyPressMsg{Code: 'm', Text: "m"})
	if !selectActionById(t, m, "remove-membership") {
		t.Fatal("remove-membership was unavailable for a missing note")
	}
	press(m, tea.KeyPressMsg{Code: tea.KeyEnter})
	press(m, tea.KeyPressMsg{Code: tea.KeyEnter})
	if len(m.ws.Files) != 0 || len(m.cards) != 0 {
		t.Errorf("membership was not removed: %#v", m.ws.Files)
	}
}

func TestEmptyWorkspaceShowsHelpfulState(t *testing.T) {
	m := newLegacyTestModel(t, Options{})
	content := m.View().Content
	if !strings.Contains(content, "Empty workspace") {
		t.Errorf("empty workspace state missing:\n%s", content)
	}
	if !strings.Contains(content, "Triage") || !strings.Contains(content, "Archive") {
		t.Error("empty workflow columns are not visible")
	}
}

func TestVaultRemovalThroughPaletteKeepsFiles(t *testing.T) {
	dir := t.TempDir()
	vault := filepath.Join(dir, "vault")
	note := writeNote(t, vault, "Note.md", "# Note\n")
	m := newLegacyTestModel(t, Options{Paths: []string{vault}})
	if len(m.ws.Vaults) != 1 {
		t.Fatalf("vaults = %#v", m.ws.Vaults)
	}
	vaultPath := m.ws.Vaults[0].Path
	if cmd := m.dispatchPalette("vault-remove:" + vaultPath); cmd != nil {
		t.Fatal("unexpected command from vault removal")
	}
	if m.mode != ModeConfirm {
		t.Fatalf("mode = %v, want confirmation", m.mode)
	}
	press(m, tea.KeyPressMsg{Code: tea.KeyEnter})
	if len(m.ws.Vaults) != 0 {
		t.Errorf("vaults = %#v, want none", m.ws.Vaults)
	}
	if _, err := os.Stat(note); err != nil {
		t.Fatalf("vault file disappeared: %v", err)
	}
}

func TestPaletteSearchesAuthorizedVaultNotes(t *testing.T) {
	dir := t.TempDir()
	vault := filepath.Join(dir, "vault")
	note := writeNote(t, vault, "Unique discovery note.md", "# Unique discovery note\n")
	m := newLegacyTestModel(t, Options{Paths: []string{vault}})
	press(m, tea.KeyPressMsg{Code: 'p', Mod: tea.ModCtrl})
	typeText(m, "unique discovery")
	press(m, tea.KeyPressMsg{Code: tea.KeyEnter})
	if m.mode != ModeDetail || m.detail == nil || canonical(t, note) != canonical(t, m.detail.path) {
		t.Fatalf("detail = %#v mode=%v, want the authorized note", m.detail, m.mode)
	}
	if m.detail.editable {
		t.Error("a vault-only note should be read-only until added to the workspace")
	}
}

func TestBoardBackAndReopenFromPalette(t *testing.T) {
	dir := t.TempDir()
	boardPath := writeNote(t, dir, "Board.md", "---\nkanban-plugin: board\n---\n## To do\n- [ ] Alpha\n")
	m := newLegacyTestModel(t, Options{Paths: []string{boardPath}})
	if m.screen != ScreenBoard {
		t.Fatalf("screen = %v, want board", m.screen)
	}
	press(m, tea.KeyPressMsg{Code: tea.KeyEscape})
	if m.screen != ScreenWorkspace {
		t.Fatalf("screen = %v, want workspace", m.screen)
	}
	press(m, tea.KeyPressMsg{Code: 'p', Mod: tea.ModCtrl})
	typeText(m, "Board")
	press(m, tea.KeyPressMsg{Code: tea.KeyEnter})
	if m.screen != ScreenBoard || m.board == nil || m.board.path != canonical(t, boardPath) {
		t.Fatalf("reopened board = %#v screen=%v", m.board, m.screen)
	}
}

func TestBoardCaptureAndDuplicateHeadings(t *testing.T) {
	dir := t.TempDir()
	boardPath := writeNote(t, dir, "Board.md", "---\nkanban-plugin: board\n---\n## To do\n- [ ] Alpha\n  - [ ] Nested\n## Archive\n- [x] Old\n## Archive\n- [ ] Later\n\n%% kanban:settings\n```\n```\n%%\n")
	m := newLegacyTestModel(t, Options{Paths: []string{boardPath}})
	press(m, tea.KeyPressMsg{Code: 'n', Text: "n"})
	if m.mode != ModePrompt {
		t.Fatalf("mode = %v, want prompt", m.mode)
	}
	typeText(m, "Captured")
	press(m, tea.KeyPressMsg{Code: tea.KeyEnter})
	text := readFile(t, boardPath)
	if !strings.Contains(text, "## To do\n- [ ] Captured\n- [ ] Alpha\n  - [ ] Nested") {
		t.Errorf("captured card not inserted at the top of the focused column:\n%s", text)
	}
	if !strings.Contains(text, "%% kanban:settings") {
		t.Error("settings block was lost")
	}
	// Move to the second duplicate Archive heading and render its distinct label.
	press(m, tea.KeyPressMsg{Code: tea.KeyRight})
	press(m, tea.KeyPressMsg{Code: tea.KeyRight})
	content := m.View().Content
	if !strings.Contains(content, "Archive · 2") {
		t.Errorf("duplicate headings are not distinguished:\n%s", content)
	}
}

func TestLockedCardCannotMove(t *testing.T) {
	dir := t.TempDir()
	note := writeNote(t, dir, "note.md", "# Note\n")
	lockPath := filepath.Join(dir, "locks.json")
	if err := os.WriteFile(lockPath, []byte(`[{"path":"`+note+`","owner":"Agent","updated":"now"}]`), 0o600); err != nil {
		t.Fatal(err)
	}
	m := newLegacyTestModel(t, Options{Paths: []string{note}, LockPath: lockPath})
	press(m, tea.KeyPressMsg{Code: 'l', Text: "L", Mod: tea.ModShift})
	if len(m.ws.Files) != 1 || m.ws.Files[0].Override != "" {
		t.Errorf("locked card was moved: %#v", m.ws.Files)
	}
	if !strings.Contains(m.message, "Agent") {
		t.Errorf("message = %q, want lock owner", m.message)
	}
}

func TestNoColorOutputHasNoEscapeSequences(t *testing.T) {
	dir := t.TempDir()
	alpha := writeNote(t, dir, "alpha.md", "# Alpha\nBody\n")
	m := newLegacyTestModel(t, Options{Paths: []string{alpha}})
	if strings.Contains(m.View().Content, "\x1b") {
		t.Error("no-color view contains ANSI escapes")
	}
	press(m, tea.KeyPressMsg{Code: tea.KeyEnter})
	if strings.Contains(m.View().Content, "\x1b") {
		t.Error("no-color detail contains ANSI escapes")
	}
}

func canonical(t *testing.T, path string) string {
	t.Helper()
	value, err := canonicalPath(path)
	if err != nil {
		t.Fatal(err)
	}
	return value
}

func TestBoardFilterNarrowsAndEscapeRestores(t *testing.T) {
	dir := t.TempDir()
	boardPath := writeNote(t, dir, "Board.md", "---\nkanban-plugin: board\n---\n## To do\n- [ ] Alpha\n- [ ] Beta\n")
	m := newLegacyTestModel(t, Options{Paths: []string{boardPath}})
	m.Update(tea.WindowSizeMsg{Width: 100, Height: 24})
	press(m, tea.KeyPressMsg{Code: '/', Text: "/"})
	typeText(m, "Beta")
	press(m, tea.KeyPressMsg{Code: tea.KeyEnter})
	content := m.View().Content
	if !strings.Contains(content, "Beta") || strings.Contains(content, "Alpha") {
		t.Errorf("filtered board contains the wrong cards:\n%s", content)
	}
	press(m, tea.KeyPressMsg{Code: tea.KeyEscape})
	if !strings.Contains(m.View().Content, "Alpha") {
		t.Error("escape did not restore the board filter")
	}
}

func TestBoardDraftRecoveryFindsCardAfterLineShift(t *testing.T) {
	dir := t.TempDir()
	boardPath := writeNote(t, dir, "Board.md", "---\nkanban-plugin: board\n---\n## To do\n- [ ] Alpha\n- [ ] Other\n")
	m := newLegacyTestModel(t, Options{Paths: []string{boardPath}})
	press(m, tea.KeyPressMsg{Code: tea.KeyEnter})
	m.editor = func(path string) tea.Cmd {
		return func() tea.Msg {
			_ = os.WriteFile(path, []byte("- [ ] Alpha draft\n"), 0o600)
			external := "---\nkanban-plugin: board\n---\n## To do\n- [ ] New\n- [ ] Alpha\n- [ ] Other\n"
			_ = os.WriteFile(boardPath, []byte(external), 0o600)
			return editorFinishedMsg{}
		}
	}
	m.Update(press(m, tea.KeyPressMsg{Code: 'e', Text: "e"})())
	if m.detail == nil || m.detail.kind != "conflict" {
		t.Fatalf("detail = %#v, want conflict", m.detail)
	}
	record := *m.detail.draft
	m.editor = func(path string) tea.Cmd {
		return func() tea.Msg {
			_ = os.WriteFile(path, []byte("- [ ] Alpha recovered\n"), 0o600)
			return editorFinishedMsg{}
		}
	}
	m.Update(m.startDraftRecovery(record)())
	text := readFile(t, boardPath)
	if !strings.Contains(text, "- [ ] New\n- [ ] Alpha recovered\n- [ ] Other") {
		t.Errorf("recovery replaced the wrong card:\n%s", text)
	}
	if strings.Contains(text, "Alpha draft") || strings.Contains(text, "Alpha\n") {
		t.Errorf("draft or original card remained:\n%s", text)
	}
}

func TestActionMenuScrollsToKeepCursorVisible(t *testing.T) {
	dir := t.TempDir()
	note := writeNote(t, dir, "note.md", "# Note\n")
	m := newLegacyTestModel(t, Options{Paths: []string{note}})
	m.Update(tea.WindowSizeMsg{Width: 60, Height: 12})
	press(m, tea.KeyPressMsg{Code: 'm', Text: "m"})
	if m.actionMenu == nil {
		t.Fatal("action menu did not open")
	}
	m.actionMenu.cursor = len(m.actionMenu.items) - 1
	if !strings.Contains(m.View().Content, "Keyboard help") {
		t.Errorf("last action is not visible at a small size:\n%s", m.View().Content)
	}
}

func TestHardLinkAliasesDoNotDuplicateMemberships(t *testing.T) {
	dir := t.TempDir()
	note := writeNote(t, dir, "note.md", "# Note\n")
	alias := filepath.Join(dir, "alias.md")
	if err := os.Link(note, alias); err != nil {
		t.Skipf("hard links unavailable: %v", err)
	}
	m := newLegacyTestModel(t, Options{Paths: []string{note, alias}})
	if len(m.ws.Files) != 1 || len(m.cards) != 1 {
		t.Fatalf("memberships = %#v, cards = %#v; want one canonical file", m.ws.Files, m.cards)
	}
	if err := m.addPath(alias); err != nil {
		t.Fatal(err)
	}
	if len(m.ws.Files) != 1 {
		t.Errorf("re-adding a hard-link alias created a duplicate: %#v", m.ws.Files)
	}
}

func TestNoteEditPreservesCRLFAndUnrelatedText(t *testing.T) {
	dir := t.TempDir()
	note := filepath.Join(dir, "note.md")
	original := "---\r\ntitle: Preserved\r\nstatus: work\r\n---\r\n# Preserved\r\n\r\nFirst line\r\nSecond line\r\n"
	if err := os.WriteFile(note, []byte(original), 0o640); err != nil {
		t.Fatal(err)
	}
	m := newLegacyTestModel(t, Options{Paths: []string{note}})
	press(m, tea.KeyPressMsg{Code: tea.KeyEnter})
	m.editor = func(path string) tea.Cmd {
		return func() tea.Msg {
			edited := "---\ntitle: Preserved\nstatus: work\n---\n# Preserved\n\nChanged line\nSecond line\n"
			if err := os.WriteFile(path, []byte(edited), 0o600); err != nil {
				t.Error(err)
			}
			return editorFinishedMsg{}
		}
	}
	m.Update(press(m, tea.KeyPressMsg{Code: 'e', Text: "e"})())
	want := "---\r\ntitle: Preserved\r\nstatus: work\r\n---\r\n# Preserved\r\n\r\nChanged line\r\nSecond line\r\n"
	if got := readFile(t, note); got != want {
		t.Errorf("disk = %q, want %q", got, want)
	}
	info, err := os.Stat(note)
	if err != nil {
		t.Fatal(err)
	}
	if info.Mode().Perm() != 0o640 {
		t.Errorf("permissions = %o, want 640", info.Mode().Perm())
	}
}

func TestWorkspaceCrossColumnMoveEntersAtTop(t *testing.T) {
	dir := t.TempDir()
	first := writeNote(t, dir, "first.md", "# Moving card\n")
	second := writeNote(t, dir, "second.md", "---\nstatus: backlog\n---\n# Existing card\n")
	m := newLegacyTestModel(t, Options{Paths: []string{first, second}})
	press(m, tea.KeyPressMsg{Code: 'l', Text: "L", Mod: tea.ModShift})
	cards := m.columnCards(1)
	if len(cards) != 2 || cards[0].Projection.Title != "Moving card" || m.selection.Row != 0 {
		t.Fatalf("expected the moved card to be first and selected, got %v, %+v", cards, m.selection)
	}
}

func TestCommandArrowChordsAreLeftToTheTerminalWithoutMovingOrChangingFocus(t *testing.T) {
	for name, modifier := range map[string]tea.KeyMod{"Super": tea.ModSuper, "Meta": tea.ModMeta} {
		t.Run(name, func(t *testing.T) {
			note := writeNote(t, t.TempDir(), "note.md", "# Move me\n")
			m := newLegacyTestModel(t, Options{Paths: []string{note}})
			selection := m.selection
			press(m, tea.KeyPressMsg{Code: tea.KeyRight, Mod: modifier})
			if got := m.focusedCard(); got == nil || got.Projection.Title != "Move me" || got.Status.Label() != "Triage" {
				t.Fatalf("Command-Right should leave the card in Triage: %+v", got)
			}
			if m.selection != selection {
				t.Fatalf("Command-Right changed focus from %+v to %+v", selection, m.selection)
			}
			if readFile(t, note) != "# Move me\n" {
				t.Fatal("movement rewrote the source")
			}
		})
	}
}

func TestMidnightAviaryBoardStylesTheSelectedCardAtNarrowAndWideWidths(t *testing.T) {
	note := writeNote(t, t.TempDir(), "note.md", "# Focus me\n")
	m := newLegacyTestModel(t, Options{Paths: []string{note}})
	m.color = true
	for _, width := range []int{32, 120} {
		m.Update(tea.WindowSizeMsg{Width: width, Height: 18})
		view := m.View().Content
		if !strings.Contains(view, "▶ Focus me") || !strings.Contains(view, "38;2;247;244;255;48;2;32;42;70") {
			t.Errorf("width %d: expected a visible selected neutral card with Paper on Elevated", width)
		}
		if strings.Contains(view, "48;2;99;230;226") {
			t.Errorf("width %d: selected neutral card still uses the superseded Cyan surface", width)
		}
	}
}

func TestEmptyWorkspaceShowsAllThreeStartingActions(t *testing.T) {
	m := newLegacyTestModel(t, Options{NoColor: true})
	m.Update(tea.WindowSizeMsg{Width: 32, Height: 14})
	view := m.View().Content
	for _, action := range []string{"a   Add a Markdown note", "o   Open a Kanban board", "n   Create a card"} {
		if !strings.Contains(view, action) {
			t.Errorf("empty workspace does not show %q", action)
		}
	}
}

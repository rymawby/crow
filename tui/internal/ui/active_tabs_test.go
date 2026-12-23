package ui

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"

	"crow/tui/internal/agents"
	"crow/tui/internal/sessions"
)

func startFixtureAgent(t *testing.T, starter *fakeAgentStarter, client *sessions.Client, dir, notePath, title string) sessions.SessionView {
	t.Helper()
	canonical, err := canonicalPath(notePath)
	if err != nil {
		t.Fatal(err)
	}
	startsBefore := starter.StartCount()
	resp, err := client.Do(sessions.Request{
		Op: "open-agent", Key: sessions.NoteKey(canonical), CardKey: "board:test#" + title,
		Title: title, NotePath: canonical, WorkingFolder: dir, Provider: agents.ProviderPi,
	})
	if err != nil {
		t.Fatal(err)
	}
	if resp.Error != "" {
		t.Fatalf("open-agent fixture failed: %s", resp.Error)
	}
	for _, view := range resp.Snapshot.Sessions {
		if view.Key == sessions.NoteKey(canonical) {
			// Fixture providers must declare bracketed-paste readiness like real
			// providers do, so long-running tests do not expire them at the host
			// readiness timeout.
			for index := startsBefore; index < starter.StartCount(); index++ {
				if starter.StartAt(index).Executable != agents.NvimExecutableName {
					starter.ProcessAt(index).FeedAndWaitRead("\x1b[?2004h")
				}
			}
			return view
		}
	}
	t.Fatalf("fixture session %s missing from snapshot: %+v", canonical, resp.Snapshot.Sessions)
	return sessions.SessionView{}
}

func fixtureBoardWithActiveSessions(t *testing.T, dir string) (boardPath string, notes map[string]string, starter *fakeAgentStarter, client *sessions.Client) {
	t.Helper()
	boardPath = writeNote(t, dir, "Board.md", "---\nkanban-plugin: board\n---\n## Do\n- [ ] Launch [[Alpha]]\n- [ ] Unlinked task\n- [ ] Duplicate [[Alpha]]\n- [ ] Missing [[Missing]]\n- [ ] Waiting [[Waiting]]\n## In Progress\n- [ ] Launch [[Beta]]\n## Doing\n- [ ] Excluded [[Gamma]]\n## Work\n- [ ] Excluded [[Delta]]\n## do\n- [ ] Second Do [[Tenth]]\n")
	claims := map[string]string{
		"Alpha":   "---\ntitle: Launch\n---\n# Alpha\n\nAlpha body.\n",
		"Waiting": "---\ntitle: Waiting for you\n---\n# Waiting\n",
		"Beta":    "---\ntitle: Launch\n---\n# Beta\n\nBeta body.\n",
		"Gamma":   "---\ntitle: Excluded\n---\n# Gamma\n",
		"Delta":   "---\ntitle: Excluded\n---\n# Delta\n",
		"Tenth":   "---\ntitle: Tenth\n---\n# Tenth\n",
	}
	notes = map[string]string{}
	for name, content := range claims {
		notes[name] = writeNote(t, dir, name+".md", content)
	}
	starter = &fakeAgentStarter{}
	_, client = uiSessionHost(t, dir, starter, sessions.Options{})
	titles := map[string]string{"Alpha": "Launch", "Waiting": "Waiting for you", "Beta": "Launch", "Gamma": "Excluded", "Delta": "Excluded", "Tenth": "Tenth"}
	for _, name := range []string{"Alpha", "Waiting", "Beta", "Gamma", "Delta", "Tenth"} {
		startFixtureAgent(t, starter, client, dir, notes[name], titles[name])
	}
	// Waiting for input is still an eligible live agent session.
	starter.ProcessAt(1).Feed("\x1b]7501;state=waiting\x07")
	return boardPath, notes, starter, client
}

func TestActiveTabsMatchEligibleColumnsOrderDedupIdentityAndNoSideEffects(t *testing.T) {
	dir := t.TempDir()
	boardPath, notes, starter, client := fixtureBoardWithActiveSessions(t, dir)
	boardBefore := readFile(t, boardPath)
	noteBefore := map[string]string{}
	for name, path := range notes {
		noteBefore[name] = readFile(t, path)
	}
	startsBefore := starter.StartCount()

	m := newLegacyTestModel(t, Options{
		Paths: []string{boardPath}, SessionHost: client,
		AgentExecutable: func(string) bool { return true }, AgentDefaultProvider: agents.ProviderPi,
	})
	if m.screen != ScreenBoard || m.board == nil {
		t.Fatalf("fixture board not open: screen=%v board=%#v", m.screen, m.board)
	}
	if _, err := client.Do(sessions.Request{Op: "snapshot"}); err != nil {
		t.Fatal(err)
	}
	m.sessionRequest(sessions.Request{Op: "snapshot"})
	settleActiveTabs(t, m)
	tabs := m.activeTabs
	if len(tabs) != 4 {
		t.Fatalf("active tabs = %#v, want Alpha, Waiting, Beta, Tenth", tabs)
	}
	want := []struct {
		name   string
		title  string
		number int
		column string
	}{
		{"Alpha", "Launch", 1, "Do"},
		{"Waiting", "Waiting for you", 2, "Do"},
		{"Beta", "Launch", 3, "In Progress"},
		{"Tenth", "Tenth", 4, "do"},
	}
	for index, item := range want {
		tab := tabs[index]
		canonical, _ := canonicalPath(notes[item.name])
		if tab.Key != sessions.NoteKey(canonical) || tab.NotePath != canonical {
			t.Errorf("tab %d identity = %q/%q, want %s", index, tab.Key, tab.NotePath, canonical)
		}
		if tab.Title != item.title || tab.Number != item.number || tab.Column != item.column {
			t.Errorf("tab %d = title=%q number=%d column=%q, want %+v", index, tab.Title, tab.Number, tab.Column, item)
		}
	}
	// Different notes with the same title remain distinct; repeated Alpha link is deduped.
	if tabs[0].Key == tabs[2].Key {
		t.Fatal("same-title notes were merged into one tab")
	}
	if strings.Count(strings.Join([]string{tabs[0].Key, tabs[1].Key, tabs[2].Key, tabs[3].Key}, "\n"), tabs[0].Key) != 1 {
		t.Fatal("repeated link produced duplicate session tab")
	}
	// Unlinked, missing, ambiguous/hostless and out-of-column cards are explained.
	joinedIssues := strings.Join(m.activeTabsIssues, "\n")
	for _, wantIssue := range []string{"Unlinked task", "Missing", "Gamma", "Delta"} {
		if !strings.Contains(joinedIssues, wantIssue) {
			t.Errorf("active tab issues missing %q: %q", wantIssue, joinedIssues)
		}
	}
	if starter.StartCount() != startsBefore {
		t.Fatalf("rendering/refresh started providers: %d -> %d", startsBefore, starter.StartCount())
	}
	if got := readFile(t, boardPath); got != boardBefore {
		t.Fatalf("active tabs display changed board:\n%s", got)
	}
	for name, path := range notes {
		if got := readFile(t, path); got != noteBefore[name] {
			t.Fatalf("active tabs display changed note %s: %q", name, got)
		}
	}
}

func TestActiveTabsNoBoardEmptyAndDiscoveryNeverStartsHost(t *testing.T) {
	t.Run("no board selected", func(t *testing.T) {
		m := newTestModel(t, Options{})
		view := m.View().Content
		if !strings.Contains(view, "Active: none") {
			t.Fatalf("strip missing none state:\n%s", view)
		}
		if !strings.Contains(strings.ToLower(view), "no board selected") {
			t.Fatalf("strip does not explain no board selected:\n%s", view)
		}
		if len(m.activeTabs) != 0 {
			t.Fatalf("tabs without a selected board: %#v", m.activeTabs)
		}
	})
	t.Run("board without host", func(t *testing.T) {
		dir := t.TempDir()
		board := writeNote(t, dir, "Board.md", "---\nkanban-plugin: board\n---\n## Do\n- [ ] [[Alpha]]\n")
		writeNote(t, dir, "Alpha.md", "# Alpha\n")
		root := filepath.Join(dir, "sessions")
		m := newTestModel(t, Options{Paths: []string{board}, SessionRoot: root})
		_ = m.View()
		if len(m.activeTabs) != 0 {
			t.Fatalf("tabs without live host: %#v", m.activeTabs)
		}
		if _, err := os.Stat(filepath.Join(root, "state.json")); !errors.Is(err, os.ErrNotExist) {
			t.Fatalf("passive active-tab discovery created host state: %v", err)
		}
		if m.sessionClient != nil && !m.opts.SessionInProcess {
			// A client may only exist if an injected host was supplied; this fixture supplied none.
			if _, err := os.Stat(sessions.HostSocketPath(root)); !errors.Is(err, os.ErrNotExist) {
				t.Fatalf("passive active-tab discovery started host socket: %v", err)
			}
		}
	})
}

func TestActiveTabsExcludeInterruptedExitedProvisionalAmbiguousAndExposeIssues(t *testing.T) {
	dir := t.TempDir()
	board := writeNote(t, dir, "Board.md", "---\nkanban-plugin: board\n---\n## Do\n- [ ] Interrupted [[Interrupted]]\n- [ ] Exited [[Exited]]\n- [ ] Ambiguous [[Ambiguous]]\n- [ ] Provisional [[Provisional]]\n")
	notes := map[string]string{}
	for _, name := range []string{"Interrupted", "Exited", "Ambiguous", "Provisional"} {
		notes[name] = writeNote(t, dir, name+".md", "# "+name+"\n")
	}
	m := newLegacyTestModel(t, Options{Paths: []string{board}})
	canonical := func(name string) string {
		path, _ := canonicalPath(notes[name])
		return path
	}
	views := []sessions.SessionView{
		{Key: sessions.NoteKey(canonical("Interrupted")), NotePath: canonical("Interrupted"), Title: "Interrupted", AgentLive: true, EditorLive: true, Interrupted: true},
		{Key: sessions.NoteKey(canonical("Exited")), NotePath: canonical("Exited"), Title: "Exited", AgentLive: false, EditorLive: true},
		{Key: sessions.NoteKey(canonical("Ambiguous")), NotePath: canonical("Ambiguous"), Title: "Ambiguous one", AgentLive: true, EditorLive: true},
		{Key: "note:" + filepath.Join(dir, "other-ambiguous.md"), NotePath: canonical("Ambiguous"), Title: "Ambiguous two", AgentLive: true, EditorLive: true},
		{Key: "provisional:abc", Kind: sessions.SessionKindProvisional, Title: "Provisional", AgentLive: true},
	}
	m.updateSessionSnapshot(sessions.Snapshot{Sessions: views})
	settleActiveTabs(t, m)
	if len(m.activeTabs) != 0 {
		t.Fatalf("ineligible sessions became tabs: %#v", m.activeTabs)
	}
	issues := strings.Join(m.activeTabsIssues, "\n")
	for _, want := range []string{"Interrupted", "Exited", "Ambiguous", "Provisional"} {
		if !strings.Contains(issues, want) {
			t.Errorf("issues missing %q: %q", want, issues)
		}
	}
	if view := m.View().Content; !strings.Contains(view, "Active: none") {
		t.Fatalf("strip not none for excluded sessions:\n%s", view)
	}
}

func TestActiveTabsStripEveryScreenModalNarrowOverflowAndNoColor(t *testing.T) {
	dir := t.TempDir()
	var board strings.Builder
	board.WriteString("---\nkanban-plugin: board\n---\n## Do\n")
	noteNames := []string{"One", "Two", "Three", "Four", "Five", "Six", "Seven", "Eight", "Nine", "Ten", "Eleven"}
	notePaths := map[string]string{}
	for _, name := range noteNames {
		board.WriteString("- [ ] [[ " + name + " ]]\n")
		// Write without surrounding spaces in the actual wiki target:
		_ = name
	}
	boardPath := filepath.Join(dir, "Board.md")
	boardText := strings.ReplaceAll(board.String(), "[[ ", "[[")
	boardText = strings.ReplaceAll(boardText, " ]]", "]]")
	if err := os.WriteFile(boardPath, []byte(boardText), 0o600); err != nil {
		t.Fatal(err)
	}
	for _, name := range noteNames {
		notePaths[name] = writeNote(t, dir, name+".md", "# "+name+"\n")
	}
	m := newLegacyTestModel(t, Options{Paths: []string{boardPath}, NoColor: true})
	views := make([]sessions.SessionView, 0, len(noteNames))
	for _, name := range noteNames {
		canonical, _ := canonicalPath(notePaths[name])
		views = append(views, sessions.SessionView{Key: sessions.NoteKey(canonical), NotePath: canonical, Title: name, AgentLive: true, EditorLive: true, Provider: "pi"})
	}
	m.updateSessionSnapshot(sessions.Snapshot{Sessions: views})
	settleActiveTabs(t, m)
	if len(m.activeTabs) != 11 {
		t.Fatalf("tabs = %d, want 11", len(m.activeTabs))
	}
	for index, tab := range m.activeTabs {
		if index < 9 {
			if tab.Number != index+1 {
				t.Errorf("tab %d number = %d, want %d", index, tab.Number, index+1)
			}
		} else if tab.Number != 0 {
			t.Errorf("tab %d should not claim number shortcut: %d", index, tab.Number)
		}
	}
	screens := []struct {
		name  string
		setup func()
	}{
		{"board", func() {}},
		{"inbox", func() { m.screen = ScreenInbox; m.mode = ModeNormal }},
		{"detail", func() {
			m.screen = ScreenBoard
			m.mode = ModeNormal
			m.openSelectedDetail()
			if m.mode != ModeDetail {
				t.Fatalf("detail setup failed: mode=%v", m.mode)
			}
		}},
		{"help", func() { m.mode = ModeHelp }},
		{"prompt", func() { m.mode = ModeNormal; m.openPrompt("open-board", "Open", "", "hint") }},
		{"confirm", func() { m.mode = ModeConfirm; m.confirm = &confirmState{title: "Confirm", body: "Body"} }},
		{"active list", func() { m.mode = ModeActiveTabs }},
	}
	for _, screen := range screens {
		t.Run(screen.name, func(t *testing.T) {
			m.mode = ModeNormal
			m.detail = nil
			m.prompt = nil
			m.confirm = nil
			m.screen = ScreenBoard
			screen.setup()
			for _, width := range []int{120, 60, 32} {
				m.Update(tea.WindowSizeMsg{Width: width, Height: 24})
				view := m.View().Content
				if strings.Contains(view, "\x1b") {
					t.Fatalf("%s width %d contains ANSI in NO_COLOR mode", screen.name, width)
				}
				if !strings.Contains(view, "Active:") {
					t.Fatalf("%s width %d missing Active strip:\n%s", screen.name, width, view)
				}
				for _, line := range strings.Split(view, "\n") {
					if got := ansi.StringWidth(line); got > width {
						t.Errorf("%s width %d line over width (%d): %q", screen.name, width, got, line)
					}
				}
				if width <= 60 && len(m.activeTabs) > 0 {
					lines := strings.Split(view, "\n")
					stripLine := ""
					if len(lines) > 1 {
						stripLine = lines[1]
					}
					if !strings.Contains(stripLine, "Active:") || !strings.Contains(stripLine, "+") && !strings.Contains(stripLine, "1/11") {
						t.Errorf("%s width %d lacks overflow/count cue in strip: %q", screen.name, width, stripLine)
					}
				}
			}
			// Current session marker is textual, not colour-only.
			m.mode = ModeSession
			m.screen = ScreenBoard
			m.sessionKey = m.activeTabs[0].Key
			m.Update(tea.WindowSizeMsg{Width: 120, Height: 24})
			lines := strings.Split(m.View().Content, "\n")
			stripLine := ""
			if len(lines) > 1 {
				stripLine = lines[1]
			}
			if !strings.Contains(stripLine, "▶") || !strings.Contains(stripLine, "One") {
				t.Errorf("current tab lacks textual marker/title: %q", stripLine)
			}
		})
	}
	// The active list exposes every tab, including tabs beyond shortcut 9, and issues.
	m.mode = ModeActiveTabs
	m.Update(tea.WindowSizeMsg{Width: 90, Height: 30})
	list := m.View().Content
	for _, name := range noteNames {
		if !strings.Contains(list, name) {
			t.Errorf("active list missing %q:\n%s", name, list)
		}
	}
	if strings.Contains(list, "10. Ten") || strings.Contains(list, "11. Eleven") {
		t.Errorf("active list presented a misleading number shortcut for tabs beyond 9:\n%s", list)
	}
}

func TestActiveTabsShortcutsCycleNumbersRevalidateAndPreserveSessionState(t *testing.T) {
	dir := t.TempDir()
	board := writeNote(t, dir, "Board.md", "---\nkanban-plugin: board\n---\n## Do\n- [ ] [[Alpha]]\n- [ ] [[Beta]]\n- [ ] [[Gamma]]\n")
	notes := map[string]string{}
	for _, name := range []string{"Alpha", "Beta", "Gamma"} {
		notes[name] = writeNote(t, dir, name+".md", "# "+name+"\n")
	}
	starter := &fakeAgentStarter{}
	_, client := uiSessionHost(t, dir, starter, sessions.Options{})
	sessionsByNote := map[string]sessions.SessionView{}
	for _, name := range []string{"Alpha", "Beta", "Gamma"} {
		sessionsByNote[name] = startFixtureAgent(t, starter, client, dir, notes[name], name)
	}
	m := newLegacyTestModel(t, Options{
		Paths: []string{board}, SessionHost: client,
		AgentExecutable: func(string) bool { return true }, AgentDefaultProvider: agents.ProviderPi,
	})
	m.sessionRequest(sessions.Request{Op: "snapshot"})
	settleActiveTabs(t, m)
	if len(m.activeTabs) != 3 {
		t.Fatalf("tabs = %#v, want 3", m.activeTabs)
	}
	startsAfterStart := starter.StartCount()

	// From a non-tab screen, right selects first and left selects last.
	pressActiveTabKey(t, m, tea.KeyPressMsg{Code: ']', Text: "]", Mod: tea.ModSuper | tea.ModShift})
	if m.mode != ModeSession || m.sessionKey != sessionsByNote["Alpha"].Key {
		t.Fatalf("right from board = mode=%v key=%q message=%q", m.mode, m.sessionKey, m.message)
	}
	// Activating the currently viewed tab is a no-op.
	viewBefore, _ := m.currentSessionView()
	pressActiveTabKey(t, m, tea.KeyPressMsg{Code: '1', Text: "!", Mod: tea.ModSuper | tea.ModShift})
	viewAfter, _ := m.currentSessionView()
	if m.mode != ModeSession || m.sessionKey != viewBefore.Key || starter.StartCount() != startsAfterStart {
		t.Fatalf("current-tab activation changed state: %+v -> %+v starts=%d", viewBefore, viewAfter, starter.StartCount())
	}
	// Right cycles Alpha -> Beta -> Gamma -> Alpha. Left wraps Alpha -> Gamma.
	pressActiveTabKey(t, m, tea.KeyPressMsg{Code: ']', Mod: tea.ModSuper | tea.ModShift})
	if m.sessionKey != sessionsByNote["Beta"].Key {
		t.Fatalf("right from Alpha key=%q, want Beta", m.sessionKey)
	}
	pressActiveTabKey(t, m, tea.KeyPressMsg{Code: ']', Text: "}", Mod: tea.ModSuper | tea.ModShift})
	if m.sessionKey != sessionsByNote["Gamma"].Key {
		t.Fatalf("right (shifted bracket variant) from Beta key=%q, want Gamma", m.sessionKey)
	}
	pressActiveTabKey(t, m, tea.KeyPressMsg{Code: ']', Mod: tea.ModSuper | tea.ModShift})
	if m.sessionKey != sessionsByNote["Alpha"].Key {
		t.Fatalf("cycle wrap key=%q, want Alpha", m.sessionKey)
	}
	pressActiveTabKey(t, m, tea.KeyPressMsg{Code: '[', Mod: tea.ModSuper | tea.ModShift})
	if m.sessionKey != sessionsByNote["Gamma"].Key {
		t.Fatalf("left wrap key=%q, want Gamma", m.sessionKey)
	}
	// Direct number selects exact target; unassigned number explains and stays.
	pressActiveTabKey(t, m, tea.KeyPressMsg{Code: '2', Text: "@", Mod: tea.ModSuper | tea.ModShift})
	if m.sessionKey != sessionsByNote["Beta"].Key {
		t.Fatalf("number 2 key=%q, want Beta", m.sessionKey)
	}
	pressActiveTabKey(t, m, tea.KeyPressMsg{Code: '9', Text: "(", Mod: tea.ModSuper | tea.ModShift})
	if m.sessionKey != sessionsByNote["Beta"].Key || !strings.Contains(strings.ToLower(m.message), "numbered") && !strings.Contains(strings.ToLower(m.message), "no active tab") {
		t.Fatalf("unassigned number result key=%q message=%q", m.sessionKey, m.message)
	}
	// Type into Beta; switch to Alpha, focus editor and type; return to Beta; input stayed isolated.
	typeText(m, "BETA_ONLY")
	pressActiveTabKey(t, m, tea.KeyPressMsg{Code: '1', Mod: tea.ModSuper | tea.ModShift})
	if m.sessionKey != sessionsByNote["Alpha"].Key {
		t.Fatalf("number 1 key=%q, want Alpha", m.sessionKey)
	}
	press(m, tea.KeyPressMsg{Code: 'g', Mod: tea.ModCtrl})
	typeText(m, "ALPHA_EDIT")
	pressActiveTabKey(t, m, tea.KeyPressMsg{Code: '2', Mod: tea.ModSuper | tea.ModShift})
	if m.sessionKey != sessionsByNote["Beta"].Key {
		t.Fatalf("number 2 key=%q, want Beta", m.sessionKey)
	}
	pressActiveTabKey(t, m, tea.KeyPressMsg{Code: '1', Mod: tea.ModSuper | tea.ModShift})
	view, _ := m.currentSessionView()
	if view.Focus != sessions.PaneEditor || m.sessionKey != sessionsByNote["Alpha"].Key {
		t.Fatalf("switching lost last focused pane: %+v", view)
	}
	if starter.StartCount() != startsAfterStart {
		t.Fatalf("switching started/stopped processes: starts=%d want=%d", starter.StartCount(), startsAfterStart)
	}
	allWritten := ""
	for index := 0; index < starter.StartCount(); index++ {
		allWritten += starter.ProcessAt(index).Written()
	}
	if !strings.Contains(allWritten, "BETA_ONLY") || !strings.Contains(allWritten, "ALPHA_EDIT") {
		t.Fatalf("pane input was not retained across switches: %q", allWritten)
	}
	// Ordinary child typing and paste are not interpreted as tab shortcuts.
	press(m, tea.KeyPressMsg{Code: '3', Text: "3"})
	if m.sessionKey != sessionsByNote["Alpha"].Key {
		t.Fatal("ordinary digit typing switched tabs")
	}
	currentBefore := m.sessionKey
	m.Update(tea.PasteMsg{Content: "shift+super+] 2"})
	if m.sessionKey != currentBefore {
		t.Fatal("paste was interpreted as a tab shortcut")
	}
	// Modal guard: shortcut is consumed, does not dismiss/submit prompt, and does not switch.
	press(m, tea.KeyPressMsg{Code: 'b', Mod: tea.ModCtrl})
	press(m, tea.KeyPressMsg{Code: 'a', Text: "a"})
	if m.mode != ModePrompt {
		t.Fatalf("prompt setup failed: mode=%v", m.mode)
	}
	m.prompt.value = "keep"
	m.prompt.cursor = len([]rune("keep"))
	press(m, tea.KeyPressMsg{Code: ']', Mod: tea.ModSuper | tea.ModShift})
	if m.mode != ModePrompt || m.prompt == nil || m.prompt.value != "keep" {
		t.Fatalf("modal guard failed: mode=%v prompt=%#v message=%q", m.mode, m.prompt, m.message)
	}
}

func TestActiveTabsConfigurableAlternativeBindingsListAndZeroTabs(t *testing.T) {
	dir := t.TempDir()
	board := writeNote(t, dir, "Board.md", "---\nkanban-plugin: board\n---\n## Do\n- [ ] [[Alpha]]\n- [ ] [[Beta]]\n")
	alpha := writeNote(t, dir, "Alpha.md", "# Alpha\n")
	beta := writeNote(t, dir, "Beta.md", "# Beta\n")
	starter := &fakeAgentStarter{}
	_, client := uiSessionHost(t, dir, starter, sessions.Options{})
	alphaView := startFixtureAgent(t, starter, client, dir, alpha, "Alpha")
	betaView := startFixtureAgent(t, starter, client, dir, beta, "Beta")
	bindingsPath := filepath.Join(dir, "keybindings.json")
	if err := os.WriteFile(bindingsPath, []byte(`{"previousTab":"ctrl+alt+p","nextTab":"ctrl+alt+n","tabList":"ctrl+alt+a"}`), 0o600); err != nil {
		t.Fatal(err)
	}
	m := newLegacyTestModel(t, Options{
		Paths: []string{board}, SessionHost: client, KeybindingsPath: bindingsPath,
		AgentExecutable: func(string) bool { return true }, AgentDefaultProvider: agents.ProviderPi,
	})
	m.sessionRequest(sessions.Request{Op: "snapshot"})
	settleActiveTabs(t, m)
	if len(m.activeTabs) != 2 {
		t.Fatalf("tabs = %#v", m.activeTabs)
	}
	// The active list opens with the configurable binding and exposes every tab with context.
	press(m, tea.KeyPressMsg{Code: 'a', Mod: tea.ModCtrl | tea.ModAlt})
	if m.mode != ModeActiveTabs {
		t.Fatalf("configurable tab list binding did not open list: mode=%v", m.mode)
	}
	list := m.View().Content
	for _, want := range []string{"Alpha", "Beta", "Alpha.md", "Beta.md"} {
		if !strings.Contains(list, want) {
			t.Errorf("active list missing %q:\n%s", want, list)
		}
	}
	// Enter opens the selected tab; escape closes.
	pressActiveTabKey(t, m, tea.KeyPressMsg{Code: tea.KeyEnter})
	if m.mode != ModeSession || m.sessionKey != alphaView.Key {
		t.Fatalf("active list enter result mode=%v key=%q message=%q", m.mode, m.sessionKey, m.message)
	}
	// Configurable next/previous cycle the live sessions.
	pressActiveTabKey(t, m, tea.KeyPressMsg{Code: 'n', Mod: tea.ModCtrl | tea.ModAlt})
	if m.sessionKey != betaView.Key {
		t.Fatalf("configurable nextTab key=%q, want Beta", m.sessionKey)
	}
	pressActiveTabKey(t, m, tea.KeyPressMsg{Code: 'p', Mod: tea.ModCtrl | tea.ModAlt})
	if m.sessionKey != alphaView.Key {
		t.Fatalf("configurable previousTab key=%q, want Alpha", m.sessionKey)
	}
	// Zero/empty explanation: a non-tab screen with no selected board does nothing with a brief notice.
	empty := newTestModel(t, Options{NoColor: true})
	press(empty, tea.KeyPressMsg{Code: ']', Text: "]", Mod: tea.ModSuper | tea.ModShift})
	if empty.mode == ModeSession || !strings.Contains(strings.ToLower(empty.message), "no active") {
		t.Fatalf("zero-tab cycle mode=%v message=%q", empty.mode, empty.message)
	}
}

func TestActiveTabsHostStaleRecoveryAndBoardMoveRefresh(t *testing.T) {
	dir := t.TempDir()
	board := writeNote(t, dir, "Board.md", "---\nkanban-plugin: board\n---\n## Do\n- [ ] [[Alpha]]\n- [ ] [[Beta]]\n")
	alpha := writeNote(t, dir, "Alpha.md", "# Alpha\n")
	beta := writeNote(t, dir, "Beta.md", "# Beta\n")
	starter := &fakeAgentStarter{}
	server, client := uiSessionHost(t, dir, starter, sessions.Options{})
	startFixtureAgent(t, starter, client, dir, alpha, "Alpha")
	betaView := startFixtureAgent(t, starter, client, dir, beta, "Beta")
	m := newLegacyTestModel(t, Options{
		Paths: []string{board}, SessionHost: client,
		AgentExecutable: func(string) bool { return true }, AgentDefaultProvider: agents.ProviderPi,
	})
	m.sessionRequest(sessions.Request{Op: "snapshot"})
	settleActiveTabs(t, m)
	if len(m.activeTabs) != 2 {
		t.Fatalf("initial tabs = %#v", m.activeTabs)
	}
	starts := starter.StartCount()

	// Move Beta out of Do on disk and refresh source: tab disappears, process stays alive.
	if err := os.WriteFile(board, []byte("---\nkanban-plugin: board\n---\n## Do\n- [ ] [[Alpha]]\n## Done\n- [ ] [[Beta]]\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	reloadAndSettleActiveBoard(t, m)
	if len(m.activeTabs) != 1 || m.activeTabs[0].Title != "Alpha" {
		t.Fatalf("tabs after move = %#v", m.activeTabs)
	}
	still, ok := m.currentSessionViewForKey(betaView.Key)
	if !ok || !still.AgentLive {
		t.Fatalf("moving card out removed tab but stopped session: %+v ok=%v", still, ok)
	}
	// Host disconnect marks strip stale/unavailable and disables activation.
	server.Shutdown()
	m.finishSessionPoll(sessionPollMsg{err: errors.New("connection refused"), snapshotVersion: m.sessionSnapshotVersion})
	settleActiveTabs(t, m)
	view := m.View().Content
	if !strings.Contains(strings.ToLower(view), "unavailable") && !strings.Contains(strings.ToLower(view), "stale") {
		t.Fatalf("disconnected host strip not marked unavailable/stale:\n%s", view)
	}
	pressActiveTabKey(t, m, tea.KeyPressMsg{Code: '1', Mod: tea.ModSuper | tea.ModShift})
	if m.mode == ModeSession || !strings.Contains(strings.ToLower(m.message), "unavailable") && !strings.Contains(strings.ToLower(m.message), "stale") {
		t.Fatalf("stale activation result mode=%v message=%q", m.mode, m.message)
	}
	// A fresh authoritative snapshot plus board restore recovers automatically.
	if err := writeFileForReloadTest(t, board, "---\nkanban-plugin: board\n---\n## Do\n- [ ] [[Alpha]]\n- [ ] [[Beta]]\n"); err != nil {
		t.Fatal(err)
	}
	reloadAndSettleActiveBoard(t, m)
	m.finishSessionPoll(sessionPollMsg{snapshot: sessions.Snapshot{Sessions: []sessions.SessionView{
		{Key: sessions.NoteKey(func() string { p, _ := canonicalPath(alpha); return p }()), NotePath: func() string { p, _ := canonicalPath(alpha); return p }(), Title: "Alpha", AgentLive: true, EditorLive: true},
		{Key: betaView.Key, NotePath: betaView.NotePath, Title: "Beta", AgentLive: true, EditorLive: true},
	}}, snapshotVersion: m.sessionSnapshotVersion})
	settleActiveTabs(t, m)
	if m.activeTabsStale || len(m.activeTabs) != 2 {
		t.Fatalf("host recovery did not clear stale tabs: stale=%v tabs=%#v msg=%q", m.activeTabsStale, m.activeTabs, m.activeTabsStaleReason)
	}
	if starter.StartCount() != starts {
		t.Fatalf("refresh/recovery started processes: %d -> %d", starts, starter.StartCount())
	}
}

func TestActiveTabsStaleBoardPollCannotRestoreOlderProjection(t *testing.T) {
	dir := t.TempDir()
	board := writeNote(t, dir, "Board.md", "---\nkanban-plugin: board\n---\n## Do\n- [ ] [[Alpha]]\n- [ ] [[Beta]]\n")
	alpha := writeNote(t, dir, "Alpha.md", "# Alpha\n")
	beta := writeNote(t, dir, "Beta.md", "# Beta\n")
	starter := &fakeAgentStarter{}
	_, client := uiSessionHost(t, dir, starter, sessions.Options{})
	alphaView := startFixtureAgent(t, starter, client, dir, alpha, "Alpha")
	betaView := startFixtureAgent(t, starter, client, dir, beta, "Beta")
	m := newLegacyTestModel(t, Options{
		Paths: []string{board}, SessionHost: client,
		AgentExecutable: func(string) bool { return true }, AgentDefaultProvider: agents.ProviderPi,
	})
	m.sessionRequest(sessions.Request{Op: "snapshot"})
	settleActiveTabs(t, m)
	if len(m.activeTabs) != 2 || m.activeTabs[0].Key != alphaView.Key || m.activeTabs[1].Key != betaView.Key ||
		m.activeTabs[0].Number != 1 || m.activeTabs[1].Number != 2 {
		t.Fatalf("initial tabs = %#v", m.activeTabs)
	}

	// Start a poll and let it read the old board before the board edit is applied.
	poll := m.sessionPollCmd()
	if poll == nil {
		t.Fatal("expected an in-flight session poll command")
	}
	rawMsg := poll()
	staleMsg, ok := rawMsg.(sessionPollMsg)
	if !ok {
		t.Fatalf("poll returned %T, want sessionPollMsg", rawMsg)
	}
	if staleMsg.activeBoard == nil || staleMsg.activeBoard.err != nil {
		t.Fatalf("poll did not capture the old board read: %#v", staleMsg.activeBoard)
	}
	if staleMsg.snapshotVersion != m.sessionSnapshotVersion {
		t.Fatalf("poll snapshot version = %d, want %d", staleMsg.snapshotVersion, m.sessionSnapshotVersion)
	}

	// Edit the board while the poll is in flight. This changes the active board
	// projection without changing the session snapshot version.
	updated := "---\nkanban-plugin: board\n---\n## Do\n- [ ] [[Beta]]\n- [ ] [[Alpha]]\n"
	if err := m.commitBoard(updated); err != nil {
		t.Fatalf("commitBoard: %v", err)
	}
	settleActiveTabs(t, m)
	if len(m.activeTabs) != 2 || m.activeTabs[0].Key != betaView.Key || m.activeTabs[1].Key != alphaView.Key ||
		m.activeTabs[0].Number != 1 || m.activeTabs[1].Number != 2 {
		t.Fatalf("tabs after board edit = %#v, want Beta#1 Alpha#2", m.activeTabs)
	}
	if staleMsg.snapshotVersion != m.sessionSnapshotVersion {
		t.Fatalf("board edit unexpectedly changed session snapshot version: poll=%d current=%d", staleMsg.snapshotVersion, m.sessionSnapshotVersion)
	}

	// Applying the older in-flight poll must not restore the previous board
	// projection or its obsolete order/numbers.
	m.finishSessionPoll(staleMsg)
	settleActiveTabs(t, m)
	if len(m.activeTabs) != 2 || m.activeTabs[0].Key != betaView.Key || m.activeTabs[1].Key != alphaView.Key ||
		m.activeTabs[0].Number != 1 || m.activeTabs[1].Number != 2 {
		t.Fatalf("stale poll restored older tabs = %#v, want Beta#1 Alpha#2", m.activeTabs)
	}
	strip := m.View().Content
	if !strings.Contains(strip, "Active: 1:Beta  2:Alpha") {
		t.Fatalf("stale poll restored older strip projection:\n%s", strip)
	}
}

func TestActiveTabsMetaAlternativeBindingsMatchOrdinaryAltEvents(t *testing.T) {
	dir := t.TempDir()
	board := writeNote(t, dir, "Board.md", "---\nkanban-plugin: board\n---\n## Do\n- [ ] [[Alpha]]\n- [ ] [[Beta]]\n")
	alpha := writeNote(t, dir, "Alpha.md", "# Alpha\n")
	beta := writeNote(t, dir, "Beta.md", "# Beta\n")
	starter := &fakeAgentStarter{}
	_, client := uiSessionHost(t, dir, starter, sessions.Options{})
	alphaView := startFixtureAgent(t, starter, client, dir, alpha, "Alpha")
	betaView := startFixtureAgent(t, starter, client, dir, beta, "Beta")
	bindingsPath := filepath.Join(dir, "keybindings.json")
	if err := os.WriteFile(bindingsPath, []byte(`{"previousTab":"meta+p","nextTab":"meta+n","tabList":"meta+a"}`), 0o600); err != nil {
		t.Fatal(err)
	}
	m := newLegacyTestModel(t, Options{
		Paths: []string{board}, SessionHost: client, KeybindingsPath: bindingsPath,
		AgentExecutable: func(string) bool { return true }, AgentDefaultProvider: agents.ProviderPi,
	})
	m.sessionRequest(sessions.Request{Op: "snapshot"})
	settleActiveTabs(t, m)
	if len(m.activeTabs) != 2 {
		t.Fatalf("tabs = %#v", m.activeTabs)
	}
	// Existing meta+... bindings must still work for ordinary Alt events.
	press(m, tea.KeyPressMsg{Code: 'a', Mod: tea.ModAlt})
	if m.mode != ModeActiveTabs {
		t.Fatalf("meta+alt ordinary Alt tab list binding did not open list: mode=%v message=%q", m.mode, m.message)
	}
	press(m, tea.KeyPressMsg{Code: tea.KeyEscape})
	pressActiveTabKey(t, m, tea.KeyPressMsg{Code: 'n', Mod: tea.ModAlt})
	if m.mode != ModeSession || m.sessionKey != alphaView.Key {
		t.Fatalf("ordinary Alt meta+n result mode=%v key=%q message=%q", m.mode, m.sessionKey, m.message)
	}
	pressActiveTabKey(t, m, tea.KeyPressMsg{Code: 'p', Mod: tea.ModAlt})
	if m.sessionKey != betaView.Key {
		t.Fatalf("ordinary Alt meta+p key=%q, want Beta", m.sessionKey)
	}
}

func TestActiveTabsMetaAltCompatibilityAndDistinctModifiers(t *testing.T) {
	m := &Model{}
	cases := []struct {
		name    string
		binding string
		msg     tea.KeyPressMsg
		want    bool
	}{
		{"meta legacy ordinary alt", "meta+p", tea.KeyPressMsg{Code: 'p', Mod: tea.ModAlt}, true},
		{"meta explicit ModMeta", "meta+p", tea.KeyPressMsg{Code: 'p', Mod: tea.ModMeta}, true},
		{"meta plain rejected", "meta+p", tea.KeyPressMsg{Code: 'p', Text: "p"}, false},
		{"alt ordinary alt", "alt+p", tea.KeyPressMsg{Code: 'p', Mod: tea.ModAlt}, true},
		{"alt not ModMeta", "alt+p", tea.KeyPressMsg{Code: 'p', Mod: tea.ModMeta}, false},
		{"ctrl meta legacy ordinary alt", "ctrl+meta+p", tea.KeyPressMsg{Code: 'p', Mod: tea.ModCtrl | tea.ModAlt}, true},
		{"ctrl meta explicit ModMeta", "ctrl+meta+p", tea.KeyPressMsg{Code: 'p', Mod: tea.ModCtrl | tea.ModMeta}, true},
		{"ctrl alt not ModMeta", "ctrl+alt+p", tea.KeyPressMsg{Code: 'p', Mod: tea.ModCtrl | tea.ModMeta}, false},
		{"super distinct", "super+p", tea.KeyPressMsg{Code: 'p', Mod: tea.ModSuper}, true},
		{"super not alt", "super+p", tea.KeyPressMsg{Code: 'p', Mod: tea.ModAlt}, false},
		{"cmd alias distinct", "cmd+p", tea.KeyPressMsg{Code: 'p', Mod: tea.ModSuper}, true},
		{"command alias not meta", "command+p", tea.KeyPressMsg{Code: 'p', Mod: tea.ModMeta}, false},
		{"hyper distinct", "hyper+p", tea.KeyPressMsg{Code: 'p', Mod: tea.ModHyper}, true},
		{"hyper not meta", "hyper+p", tea.KeyPressMsg{Code: 'p', Mod: tea.ModMeta}, false},
		{"unmodified not alt", "p", tea.KeyPressMsg{Code: 'p', Mod: tea.ModAlt}, false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := m.sessionBindingMatches(tc.binding, tc.msg); got != tc.want {
				t.Fatalf("sessionBindingMatches(%q, %+v) = %v, want %v", tc.binding, tc.msg, got, tc.want)
			}
		})
	}
}

func TestActiveTabsBoardScopeNavigationMouseAndConflictGuard(t *testing.T) {
	dir := t.TempDir()
	board := writeNote(t, dir, "Board.md", "---\nkanban-plugin: board\n---\n## Do\n- [ ] [[Alpha]]\n- [ ] [[Beta]]\n")
	other := writeNote(t, dir, "Other.md", "---\nkanban-plugin: board\n---\n## Do\n- [ ] [[Gamma]]\n")
	alpha := writeNote(t, dir, "Alpha.md", "# Alpha\n")
	beta := writeNote(t, dir, "Beta.md", "# Beta\n")
	gamma := writeNote(t, dir, "Gamma.md", "# Gamma\n")
	starter := &fakeAgentStarter{}
	_, client := uiSessionHost(t, dir, starter, sessions.Options{})
	alphaView := startFixtureAgent(t, starter, client, dir, alpha, "Alpha")
	betaView := startFixtureAgent(t, starter, client, dir, beta, "Beta")
	gammaView := startFixtureAgent(t, starter, client, dir, gamma, "Gamma")
	m := newLegacyTestModel(t, Options{
		Paths: []string{board}, SessionHost: client,
		AgentExecutable: func(string) bool { return true }, AgentDefaultProvider: agents.ProviderPi,
	})
	m.sessionRequest(sessions.Request{Op: "snapshot"})
	settleActiveTabs(t, m)
	if len(m.activeTabs) != 2 {
		t.Fatalf("tabs = %#v, want Alpha/Beta", m.activeTabs)
	}
	// Returning to Inbox/detail/settings keeps the selected board as the tab source.
	press(m, tea.KeyPressMsg{Code: 'b', Mod: tea.ModCtrl})
	press(m, tea.KeyPressMsg{Code: 'i', Text: "i"})
	if m.screen != ScreenInbox {
		t.Fatalf("did not reach Inbox: screen=%v", m.screen)
	}
	// Navigate to active strip on Inbox and click Alpha's tab region.
	m.Update(tea.WindowSizeMsg{Width: 120, Height: 30})
	view := m.View().Content
	lines := strings.Split(view, "\n")
	if len(lines) < 2 || !strings.Contains(lines[1], "Active:") {
		t.Fatalf("Inbox strip missing:\n%s", view)
	}
	hitX := strings.Index(lines[1], "1:Alpha")
	if hitX < 0 {
		t.Fatalf("Alpha tab not visible in strip: %q", lines[1])
	}
	hits := m.activeStripHits
	var hit *activeStripHit
	for index := range hits {
		if hitX >= hits[index].start && hitX < hits[index].end {
			hit = &hits[index]
			break
		}
	}
	if hit == nil {
		t.Fatalf("Alpha strip hit region missing: hits=%+v line=%q", hits, lines[1])
	}
	clickActiveStrip(t, m, tea.MouseClickMsg{X: hit.start + 1, Y: 1, Button: tea.MouseLeft})
	if m.mode != ModeSession || m.sessionKey != alphaView.Key {
		t.Fatalf("mouse click did not open Alpha: mode=%v key=%q message=%q", m.mode, m.sessionKey, m.message)
	}
	// Conflict guard blocks switching and consumes the shortcut while the
	// session screen owns focus.
	m.sessionRequest(sessions.Request{Op: "focus", Key: alphaView.Key, Pane: sessions.PaneEditor})
	// Use a synthetic conflict snapshot to exercise the guard deterministically.
	viewAlpha, _ := m.currentSessionView()
	viewAlpha.Conflict = &sessions.Conflict{Path: alpha, DiskText: "disk", LocalText: "local"}
	m.updateSessionSnapshot(sessions.Snapshot{Sessions: []sessions.SessionView{viewAlpha}})
	settleActiveTabs(t, m)
	pressActiveTabKey(t, m, tea.KeyPressMsg{Code: '2', Mod: tea.ModSuper | tea.ModShift})
	if m.mode != ModeSession || m.sessionKey != alphaView.Key || !strings.Contains(strings.ToLower(m.message), "conflict") {
		t.Fatalf("conflict guard failed: mode=%v key=%q message=%q", m.mode, m.sessionKey, m.message)
	}
	// Restore clean snapshot, then open another board: selected source changes.
	m.sessionRequest(sessions.Request{Op: "snapshot"})
	settleActiveTabs(t, m)
	if err := m.openBoard(other, true); err != nil {
		t.Fatal(err)
	}
	m.sessionRequest(sessions.Request{Op: "snapshot"})
	settleActiveTabs(t, m)
	if len(m.activeTabs) != 1 || m.activeTabs[0].Key != gammaView.Key {
		t.Fatalf("opening another board did not change tab source: %#v", m.activeTabs)
	}
	// Returning to Inbox retains the newly selected board.
	press(m, tea.KeyPressMsg{Code: 'i', Text: "i"})
	m.sessionRequest(sessions.Request{Op: "snapshot"})
	settleActiveTabs(t, m)
	if len(m.activeTabs) != 1 || m.activeTabs[0].Key != gammaView.Key {
		t.Fatalf("navigating to Inbox lost selected board tabs: %#v", m.activeTabs)
	}
	if betaView.Key == gammaView.Key {
		t.Fatal("fixture identity collision")
	}
}

func TestActiveTabsFollowBoardMovesAndExternalEditsWithoutStoppingSessions(t *testing.T) {
	dir := t.TempDir()
	board := writeNote(t, dir, "Board.md", "---\nkanban-plugin: board\n---\n## Do\n- [ ] [[Alpha]]\n## Done\n")
	alpha := writeNote(t, dir, "Alpha.md", "# Alpha\n")
	starter := &fakeAgentStarter{}
	_, client := uiSessionHost(t, dir, starter, sessions.Options{})
	alphaView := startFixtureAgent(t, starter, client, dir, alpha, "Alpha")
	m := newLegacyTestModel(t, Options{
		Paths: []string{board}, SessionHost: client,
		AgentExecutable: func(string) bool { return true }, AgentDefaultProvider: agents.ProviderPi,
	})
	m.sessionRequest(sessions.Request{Op: "snapshot"})
	settleActiveTabs(t, m)
	if len(m.activeTabs) != 1 {
		t.Fatalf("initial tabs = %#v", m.activeTabs)
	}
	// UI move from Do to Done removes the tab but leaves the host process alive.
	pressAndSettleActiveTabs(t, m, tea.KeyPressMsg{Code: tea.KeyRight, Mod: tea.ModShift})
	if len(m.activeTabs) != 0 {
		t.Fatalf("moving card out left tabs: %#v", m.activeTabs)
	}
	if view, ok := m.currentSessionViewForKey(alphaView.Key); !ok || !view.AgentLive {
		t.Fatalf("moving card out stopped/changed session: %+v ok=%v", view, ok)
	}
	// External move back into Do refreshes through observation without stealing
	// focus or starting anything.
	if err := os.WriteFile(board, []byte("---\nkanban-plugin: board\n---\n## Do\n- [ ] [[Alpha]]\n## Done\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	starts := starter.StartCount()
	refreshObservedPathsAndSettle(t, m, []string{board})
	if len(m.activeTabs) != 1 || m.activeTabs[0].Key != alphaView.Key {
		t.Fatalf("external move back did not restore tab: %#v", m.activeTabs)
	}
	if m.mode != ModeNormal || m.screen != ScreenBoard || starter.StartCount() != starts {
		t.Fatalf("refresh changed focus/started providers: mode=%v screen=%v starts=%d->%d", m.mode, m.screen, starts, starter.StartCount())
	}
}

func TestActiveTabsRevalidatesTargetBeforeAttaching(t *testing.T) {
	dir := t.TempDir()
	board := writeNote(t, dir, "Board.md", "---\nkanban-plugin: board\n---\n## Do\n- [ ] [[Alpha]]\n- [ ] [[Beta]]\n")
	alpha := writeNote(t, dir, "Alpha.md", "# Alpha\n")
	beta := writeNote(t, dir, "Beta.md", "# Beta\n")
	starter := &fakeAgentStarter{}
	_, client := uiSessionHost(t, dir, starter, sessions.Options{})
	startFixtureAgent(t, starter, client, dir, alpha, "Alpha")
	betaView := startFixtureAgent(t, starter, client, dir, beta, "Beta")
	m := newLegacyTestModel(t, Options{
		Paths: []string{board}, SessionHost: client,
		AgentExecutable: func(string) bool { return true }, AgentDefaultProvider: agents.ProviderPi,
	})
	m.sessionRequest(sessions.Request{Op: "snapshot"})
	settleActiveTabs(t, m)
	if len(m.activeTabs) != 2 {
		t.Fatalf("tabs = %#v", m.activeTabs)
	}
	// Fixture launch order: Alpha editor, Alpha agent, Beta editor, Beta agent.
	starter.ProcessAt(3).Exit(0)
	starts := starter.StartCount()
	// Refresh host snapshot so revalidation sees Beta dead; pressing 2 stays put with notice.
	pressActiveTabKey(t, m, tea.KeyPressMsg{Code: '2', Mod: tea.ModSuper | tea.ModShift})
	if m.mode == ModeSession && m.sessionKey == betaView.Key {
		t.Fatalf("attached to exited Beta session: mode=%v key=%q", m.mode, m.sessionKey)
	}
	if m.mode != ModeNormal {
		t.Fatalf("unexpected mode after failed activation: %v", m.mode)
	}
	if starter.StartCount() != starts {
		t.Fatalf("failed activation launched a replacement: %d -> %d", starts, starter.StartCount())
	}
	if !strings.Contains(strings.ToLower(m.message), "no longer") && !strings.Contains(strings.ToLower(m.message), "unavailable") && !strings.Contains(strings.ToLower(m.message), "exit") {
		t.Fatalf("failed activation message not actionable: %q", m.message)
	}
}

func TestActiveTabsFixtureAgentsDeclareReadiness(t *testing.T) {
	dir := t.TempDir()
	alpha := writeNote(t, dir, "Alpha.md", "# Alpha\n")
	starter := &fakeAgentStarter{}
	now := time.Unix(1000, 0)
	_, client := uiSessionHost(t, dir, starter, sessions.Options{Now: func() time.Time { return now }})
	startFixtureAgent(t, starter, client, dir, alpha, "Alpha")
	now = now.Add(9 * time.Second)
	resp, err := client.Do(sessions.Request{Op: "snapshot"})
	if err != nil || resp.Error != "" {
		t.Fatalf("snapshot: err=%v resp=%q", err, resp.Error)
	}
	if len(resp.Snapshot.Sessions) != 1 {
		t.Fatalf("fixture sessions = %+v", resp.Snapshot.Sessions)
	}
	view := resp.Snapshot.Sessions[0]
	if !view.AgentLive {
		t.Fatalf("fixture provider never declared readiness; after 9s live=%v activity=%s detail=%q", view.AgentLive, view.Activity, view.ActivityDetail)
	}
}

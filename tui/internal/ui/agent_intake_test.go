package ui

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"

	"crow/tui/internal/agents"
	"crow/tui/internal/sessions"
)

// newRealIntakeHost starts a real sessions.Server in-process and returns a
// LocalClient attached to it. All model requests and snapshots therefore cross
// the production host protocol without launching a detached host or provider.
func newRealIntakeHost(t *testing.T, starter *fakeAgentStarter, opts ...sessions.Options) (*sessions.Server, *sessions.Client, string) {
	t.Helper()
	hostDir := t.TempDir()
	var hostOpts sessions.Options
	if len(opts) > 0 {
		hostOpts = opts[0]
	}
	server, client := uiSessionHost(t, hostDir, starter, hostOpts)
	return server, client, hostDir
}

func intakeBoard(t *testing.T, dir, columns string) string {
	t.Helper()
	return writeNote(t, dir, "Board.md", "---\nkanban-plugin: board\n---\n"+columns)
}

func submitIntake(t *testing.T, m *Model, request string) {
	t.Helper()
	m.dispatchPalette("cmd:agent-intake")
	expectPromptKind(t, m, "agent-intake")
	m.Update(tea.PasteMsg{Content: request})
	cmd := press(m, tea.KeyPressMsg{Code: tea.KeyEnter})
	if cmd == nil {
		return
	}
	msg := cmd()
	if batch, ok := msg.(tea.BatchMsg); ok {
		for _, nested := range batch {
			nestedMsg := nested()
			switch nestedMsg := nestedMsg.(type) {
			case sessionPollMsg:
				m.finishSessionPoll(nestedMsg)
			case activeTabProjectionMsg:
				_, _ = m.Update(nestedMsg)
			}
		}
		return
	}
	if poll, ok := msg.(sessionPollMsg); ok {
		m.finishSessionPoll(poll)
	}
}

func waitForDeliveredIntake(t *testing.T, m *Model) sessions.SessionView {
	t.Helper()
	var delivered sessions.SessionView
	eventuallyUI(t, func() bool {
		m.sessionRequest(sessions.Request{Op: "snapshot"})
		view, ok := m.currentSessionView()
		if !ok || view.Intake == nil || view.Intake.PromptState != sessions.PromptDelivered {
			return false
		}
		delivered = view
		return true
	}, "intake prompt was not delivered")
	return delivered
}

func dirEntries(t *testing.T, dir string) []string {
	t.Helper()
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	names := make([]string, 0, len(entries))
	for _, entry := range entries {
		names = append(names, entry.Name())
	}
	return names
}

func TestBoardIntakeEntryAvailableWithoutSelectedCardFromLeaderAndPalette(t *testing.T) {
	dir := t.TempDir()
	boardPath := intakeBoard(t, dir, "## Doing\n")
	before := readFile(t, boardPath)
	m := newTestModel(t, Options{Paths: []string{boardPath}})
	if m.screen != ScreenBoard || m.board == nil {
		t.Fatalf("screen=%v board=%#v, want the standalone board", m.screen, m.board)
	}
	if m.selectedBoardItem() != nil {
		t.Fatalf("fixture has a selected card: %#v", m.selectedBoardItem())
	}

	m.openPalette()
	intake := paletteItemByID(m, "cmd:agent-intake")
	if intake == nil {
		t.Fatal("palette has no board-level New card with agent command")
	}
	if !intake.Enabled || intake.Title != "New card with agent" {
		t.Fatalf("intake palette item = %#v, want an enabled New card with agent command", intake)
	}
	if !strings.Contains(intake.Detail, "Board") {
		t.Errorf("intake palette detail = %q, want the board target", intake.Detail)
	}
	if manual := paletteItemByID(m, "cmd:agent-new"); manual == nil || manual.Title != "New agent session" {
		t.Fatalf("manual agent session command = %#v, want the separate existing entry point", manual)
	}
	press(m, tea.KeyPressMsg{Code: tea.KeyEscape})

	// The leader New group must offer the separate action without a selected
	// card and open the natural-language composer rather than the title prompt.
	press(m, tea.KeyPressMsg{Code: tea.KeySpace, Text: " "})
	typeText(m, "n")
	if view := m.View().Content; !strings.Contains(view, "Card with agent") {
		t.Fatalf("leader New group has no Card with agent action:\n%s", view)
	}
	typeText(m, "w")
	expectPromptKind(t, m, "agent-intake")
	composer := m.View().Content
	if !strings.Contains(composer, "Board.md") || !strings.Contains(composer, "New card with agent") {
		t.Fatalf("composer does not show the board target:\n%s", composer)
	}
	press(m, tea.KeyPressMsg{Code: tea.KeyEscape})

	m.dispatchPalette("cmd:agent-intake")
	expectPromptKind(t, m, "agent-intake")
	press(m, tea.KeyPressMsg{Code: tea.KeyEscape})
	if m.mode != ModeNormal || m.prompt != nil {
		t.Fatalf("mode=%v prompt=%#v, want a clean cancel", m.mode, m.prompt)
	}
	if got := readFile(t, boardPath); got != before {
		t.Fatalf("entry and cancel rewrote the board:\n%s", got)
	}
	if names := dirEntries(t, dir); len(names) != 1 || names[0] != "Board.md" {
		t.Fatalf("entry and cancel created files: %v", names)
	}
}

func TestBoardIntakeRejectsBlankAndCancellationWithoutSideEffects(t *testing.T) {
	dir := t.TempDir()
	boardPath := intakeBoard(t, dir, "## Doing\n")
	before := readFile(t, boardPath)
	starter := &fakeAgentStarter{}
	server, client, _ := newRealIntakeHost(t, starter)
	m := newTestModel(t, Options{Paths: []string{boardPath}, SessionHost: client})

	m.dispatchPalette("cmd:agent-intake")
	expectPromptKind(t, m, "agent-intake")
	press(m, tea.KeyPressMsg{Code: tea.KeyEnter})
	if m.mode != ModePrompt || m.prompt == nil || strings.TrimSpace(m.prompt.err) == "" {
		t.Fatalf("blank request was not rejected with a retained composer: mode=%v prompt=%#v", m.mode, m.prompt)
	}
	m.Update(tea.PasteMsg{Content: "  \n\t  "})
	press(m, tea.KeyPressMsg{Code: tea.KeyEnter})
	if m.mode != ModePrompt || m.prompt == nil || strings.TrimSpace(m.prompt.err) == "" {
		t.Fatalf("whitespace request was not rejected with a retained composer: mode=%v prompt=%#v", m.mode, m.prompt)
	}

	m.Update(tea.PasteMsg{Content: "Fix the login redirect\nwhen the session expires"})
	press(m, tea.KeyPressMsg{Code: tea.KeyEscape})
	if m.mode != ModeNormal || m.prompt != nil {
		t.Fatalf("mode=%v prompt=%#v, want a clean cancel", m.mode, m.prompt)
	}
	if snap := server.Handle(sessions.Request{Op: "snapshot"}).Snapshot; len(snap.Sessions) != 0 {
		t.Fatalf("blank or cancelled intake created sessions: %+v", snap.Sessions)
	}
	if starter.StartCount() != 0 {
		t.Fatalf("provider starts = %d, want none", starter.StartCount())
	}
	if got := readFile(t, boardPath); got != before {
		t.Fatalf("blank or cancelled intake rewrote the board:\n%s", got)
	}
	if names := dirEntries(t, dir); len(names) != 1 || names[0] != "Board.md" {
		t.Fatalf("blank or cancelled intake created files: %v", names)
	}
}

func TestBoardIntakeUsesExactConfiguredProviderAndBoardWorkingFolder(t *testing.T) {
	cases := []struct {
		name     string
		provider agents.ProviderID
		wantExec string
	}{
		{name: "default pi", provider: "", wantExec: "pi"},
		{name: "configured codex", provider: agents.ProviderCodex, wantExec: "codex"},
		{name: "configured opencode", provider: agents.ProviderOpenCode, wantExec: "opencode"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			root := t.TempDir()
			boardDir := filepath.Join(root, "Board Folder")
			if err := os.MkdirAll(boardDir, 0o700); err != nil {
				t.Fatal(err)
			}
			boardPath := intakeBoard(t, boardDir, "## Doing\n")
			starter := &fakeAgentStarter{}
			_, client, _ := newRealIntakeHost(t, starter)
			m := newTestModel(t, Options{
				Paths:                []string{boardPath},
				SessionHost:          client,
				AgentDefaultProvider: tc.provider,
			})
			request := "Fix login redirect after session expiry"
			submitIntake(t, m, request)
			if m.mode != ModeSession || m.prompt != nil {
				t.Fatalf("mode=%v prompt=%#v message=%q, want the live intake session", m.mode, m.prompt, m.message)
			}
			if starter.StartCount() != 1 {
				t.Fatalf("host provider starts = %d, want exactly one", starter.StartCount())
			}
			launch := starter.StartAt(0)
			if launch.Executable != tc.wantExec {
				t.Fatalf("provider executable = %q, want exact %q (no substitution)", launch.Executable, tc.wantExec)
			}
			if canonical(t, launch.Dir) != canonical(t, boardDir) {
				t.Fatalf("working folder = %q, want board folder %q", launch.Dir, boardDir)
			}
			view, ok := m.currentSessionView()
			if !ok {
				t.Fatal("submitted intake is not the current session view")
			}
			if view.Kind != sessions.SessionKindProvisional || view.NotePath != "" {
				t.Fatalf("provisional view = %+v, want no note path", view)
			}
			if view.Provider != tc.wantExec {
				t.Fatalf("view provider = %q, want %q", view.Provider, tc.wantExec)
			}
			if canonical(t, view.WorkingFolder) != canonical(t, boardDir) {
				t.Fatalf("view working folder = %q, want %q", view.WorkingFolder, boardDir)
			}
			if view.Intake == nil || view.Intake.InitialPrompt != request || view.Intake.PromptState != sessions.PromptPending {
				t.Fatalf("intake state = %+v, want pending initial prompt %q", view.Intake, request)
			}
		})
	}
}

func TestBoardIntakeUnavailableConfiguredProviderIsNotSubstituted(t *testing.T) {
	dir := t.TempDir()
	boardPath := intakeBoard(t, dir, "## Doing\n")
	starter := &fakeAgentStarter{}
	_, client, _ := newRealIntakeHost(t, starter, sessions.Options{
		ExecutableExists: func(name string) bool { return name != "claude" },
	})
	m := newTestModel(t, Options{
		Paths:                []string{boardPath},
		SessionHost:          client,
		AgentDefaultProvider: agents.ProviderClaude,
	})
	request := "Investigate the broken redirect"
	submitIntake(t, m, request)
	if m.mode != ModePrompt || m.prompt == nil {
		t.Fatalf("unavailable provider did not retain the composer: mode=%v prompt=%#v message=%q", m.mode, m.prompt, m.message)
	}
	if !strings.Contains(strings.ToLower(m.prompt.err), "claude") ||
		!strings.Contains(strings.ToLower(m.prompt.err), "not installed") {
		t.Fatalf("composer error = %q, want the exact configured Claude failure", m.prompt.err)
	}
	if m.prompt.value != request {
		t.Fatalf("failed provider start lost the request: %q", m.prompt.value)
	}
	if starter.StartCount() != 0 {
		t.Fatalf("unavailable configured provider launched %d fallback provider(s)", starter.StartCount())
	}
}

func TestBoardIntakeSubmitDoesNotTouchSelectedCard(t *testing.T) {
	dir := t.TempDir()
	existingNote := writeNote(t, dir, "Existing.md", "# Existing\n")
	boardPath := intakeBoard(t, dir, "## Doing\n- [ ] [[Existing]]\n")
	beforeBoard := readFile(t, boardPath)
	beforeNote := readFile(t, existingNote)
	starter := &fakeAgentStarter{}
	_, client, _ := newRealIntakeHost(t, starter)
	m := newTestModel(t, Options{Paths: []string{boardPath}, SessionHost: client})
	if item := m.selectedBoardItem(); item == nil {
		t.Fatal("fixture did not select the existing board card")
	}
	selectedColumn := m.board.selection.Col

	request := "Fix the login redirect after session expiry"
	submitIntake(t, m, request)

	if m.mode != ModeSession {
		t.Fatalf("mode=%v message=%q, want the live intake session", m.mode, m.message)
	}
	if m.prompt != nil {
		t.Fatalf("composer stayed open after submission: %#v", m.prompt)
	}
	view, ok := m.currentSessionView()
	if !ok {
		t.Fatal("intake session is not in the returned snapshot")
	}
	if !strings.HasPrefix(view.Key, "intake:") || view.Key == sessions.NoteKey(existingNote) {
		t.Fatalf("intake key = %q, want a fresh provisional identity", view.Key)
	}
	if canonical(t, view.BoardPath) != canonical(t, boardPath) {
		t.Fatalf("board path = %q, want %q", view.BoardPath, boardPath)
	}
	if view.Intake == nil || view.Intake.InitialPrompt != request {
		t.Fatalf("initial request = %+v, want %q", view.Intake, request)
	}
	if view.CardKey != "" || view.Title != "" || view.NotePath != "" || view.ColumnKey != "" || view.BoardColumn != 0 {
		t.Fatalf("intake session acted on the selected card: %+v", view)
	}
	if m.sessionKey != view.Key {
		t.Fatalf("session key = %q, want %q", m.sessionKey, view.Key)
	}
	if m.board == nil || m.board.selection.Col != selectedColumn {
		t.Fatalf("selection changed while opening intake: %#v", m.board)
	}
	if starter.StartCount() != 1 {
		t.Fatalf("host provider starts = %d, want exactly one", starter.StartCount())
	}
	if got := readFile(t, boardPath); got != beforeBoard {
		t.Fatalf("intake rewrote the board:\n%s", got)
	}
	if got := readFile(t, existingNote); got != beforeNote {
		t.Fatalf("selected card note changed:\n%s", got)
	}
	if names := dirEntries(t, dir); len(names) != 2 {
		t.Fatalf("intake created unexpected files beside the board: %v", names)
	}
}

func TestBoardIntakePastePreservesLongBriefAndResizeKeepsDraft(t *testing.T) {
	dir := t.TempDir()
	boardPath := intakeBoard(t, dir, "## Backlog\n")
	before := readFile(t, boardPath)
	starter := &fakeAgentStarter{}
	_, client, _ := newRealIntakeHost(t, starter)
	m := newTestModel(t, Options{Paths: []string{boardPath}, SessionHost: client})

	m.dispatchPalette("cmd:agent-intake")
	expectPromptKind(t, m, "agent-intake")
	brief := "Write a spec for session intake.\n\nContext:\n- start from the board\n- keep the note durable"
	m.Update(tea.PasteMsg{Content: "\x1b[31m" + brief + "\x1b[0m\n"})
	if strings.ContainsAny(m.prompt.value, "\x1b") {
		t.Fatalf("pasted brief retained terminal escapes: %q", m.prompt.value)
	}
	if !strings.Contains(m.prompt.value, "Write a spec for session intake.\n\nContext:\n- start from the board") {
		t.Fatalf("pasted brief lost line breaks: %q", m.prompt.value)
	}
	beforeResize := m.prompt.value
	m.Update(tea.WindowSizeMsg{Width: 48, Height: 12})
	if m.prompt.value != beforeResize {
		t.Fatalf("resize changed the composer draft: %q -> %q", beforeResize, m.prompt.value)
	}
	view := m.View().Content
	if !strings.Contains(view, "Board.md") || !strings.Contains(view, "Write a spec for session intake") {
		t.Fatalf("narrow composer lost target or draft:\n%s", view)
	}
	if lines := len(strings.Split(view, "\n")); lines > 12 {
		t.Fatalf("narrow composer rendered %d lines at height 12", lines)
	}
	press(m, tea.KeyPressMsg{Code: tea.KeyEnter})
	if m.mode != ModeSession {
		t.Fatalf("mode=%v message=%q, want session after submitting pasted brief", m.mode, m.message)
	}
	sessionView, ok := m.currentSessionView()
	if !ok || sessionView.Intake == nil {
		t.Fatalf("session view = %+v ok=%v, want provisional intake", sessionView, ok)
	}
	want := strings.TrimSpace(brief)
	if got := sessionView.Intake.InitialPrompt; got != want {
		t.Fatalf("delivered brief = %q, want %q", got, want)
	}
	if got := readFile(t, boardPath); got != before {
		t.Fatalf("submitting intake rewrote the board:\n%s", got)
	}
	if names := dirEntries(t, dir); len(names) != 1 || names[0] != "Board.md" {
		t.Fatalf("submitting intake created files in the board folder: %v", names)
	}
}

func TestBoardIntakeHostFailureRetainsDraftAndRetryUsesSameKey(t *testing.T) {
	dir := t.TempDir()
	boardPath := intakeBoard(t, dir, "## Doing\n")
	before := readFile(t, boardPath)
	starter := &fakeAgentStarter{}
	server, client, hostDir := newRealIntakeHost(t, starter)
	statePath := filepath.Join(hostDir, "sessions", "state.json")
	if err := os.MkdirAll(filepath.Dir(statePath), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(statePath, 0o700); err != nil {
		t.Fatal(err)
	}
	m := newTestModel(t, Options{Paths: []string{boardPath}, SessionHost: client})

	request := "Draft a spec for board intake"
	m.dispatchPalette("cmd:agent-intake")
	expectPromptKind(t, m, "agent-intake")
	initialKey := m.intake.key
	if initialKey == "" {
		t.Fatal("composer did not allocate a provisional key")
	}
	m.Update(tea.PasteMsg{Content: request})
	press(m, tea.KeyPressMsg{Code: tea.KeyEnter})
	if m.mode != ModePrompt || m.prompt == nil {
		t.Fatalf("failed intake did not retain the composer: mode=%v prompt=%#v", m.mode, m.prompt)
	}
	if !strings.Contains(strings.ToLower(m.prompt.err), "durably") &&
		!strings.Contains(strings.ToLower(m.prompt.err), "state") {
		t.Fatalf("composer error = %q, want the host persistence failure", m.prompt.err)
	}
	if m.prompt.value != request {
		t.Fatalf("failed intake lost the draft: %q", m.prompt.value)
	}
	if m.intake == nil || m.intake.key != initialKey {
		t.Fatalf("failed intake changed the provisional key: %#v, want %q", m.intake, initialKey)
	}
	if starter.StartCount() != 0 {
		t.Fatalf("failed persistence started %d provider(s)", starter.StartCount())
	}
	if snap := server.Handle(sessions.Request{Op: "snapshot"}).Snapshot; len(snap.Sessions) != 0 {
		t.Fatalf("failed persistence left sessions: %+v", snap.Sessions)
	}
	if got := readFile(t, boardPath); got != before {
		t.Fatalf("failed intake rewrote the board:\n%s", got)
	}
	if names := dirEntries(t, dir); len(names) != 1 || names[0] != "Board.md" {
		t.Fatalf("failed intake created files: %v", names)
	}

	if err := os.Remove(statePath); err != nil {
		t.Fatal(err)
	}
	press(m, tea.KeyPressMsg{Code: tea.KeyEnter})
	if m.mode != ModeSession || m.prompt != nil {
		t.Fatalf("retry mode=%v prompt=%#v message=%q, want the session", m.mode, m.prompt, m.message)
	}
	if starter.StartCount() != 1 {
		t.Fatalf("successful retry starts = %d, want one", starter.StartCount())
	}
	view, ok := m.currentSessionView()
	if !ok {
		t.Fatal("retried intake is not in the session snapshot")
	}
	if view.Key != initialKey {
		t.Fatalf("retry changed the provisional key: %q -> %q", initialKey, view.Key)
	}
	if view.Intake == nil || view.Intake.InitialPrompt != request || view.Intake.PromptState != sessions.PromptPending {
		t.Fatalf("retry intake = %+v, want the preserved pending prompt", view.Intake)
	}
	if got := readFile(t, boardPath); got != before {
		t.Fatalf("successful retry rewrote the board:\n%s", got)
	}

	proc := starter.ProcessAt(0)
	if proc.Written() != "" {
		t.Fatalf("prompt was written before provider readiness: %q", proc.Written())
	}
	proc.Feed("\x1b[?2004h")
	view = waitForDeliveredIntake(t, m)
	if view.Intake.PromptAttempts != 1 {
		t.Fatalf("prompt attempts = %d, want exactly one delivery", view.Intake.PromptAttempts)
	}
	wantWrite := "\x1b[200~" + request + "\x1b[201~\r"
	if got := proc.Written(); got != wantWrite {
		t.Fatalf("delivered prompt = %q, want %q", got, wantWrite)
	}
}

func TestBoardIntakeRendersAgentOnlyWithFocusAndStatus(t *testing.T) {
	dir := t.TempDir()
	boardPath := intakeBoard(t, dir, "## Doing\n")
	starter := &fakeAgentStarter{}
	_, client, _ := newRealIntakeHost(t, starter)
	m := newTestModel(t, Options{
		Paths:                []string{boardPath},
		SessionHost:          client,
		AgentDefaultProvider: agents.ProviderCodex,
	})
	request := "Fix login redirect"
	submitIntake(t, m, request)
	if m.mode != ModeSession {
		t.Fatalf("mode=%v message=%q, want the live intake session", m.mode, m.message)
	}
	view, ok := m.currentSessionView()
	if !ok {
		t.Fatal("missing intake session view")
	}
	if view.Mode != sessions.ModeAgent || view.Focus != sessions.PaneAgent ||
		view.EditorLive || !view.AgentLive || view.Kind != sessions.SessionKindProvisional {
		t.Fatalf("provisional view = %+v, want a live agent-only session focused on the agent", view)
	}
	rendered := m.View().Content
	if strings.Contains(rendered, "NVIM") {
		t.Fatalf("provisional agent-only session rendered a Neovim pane:\n%s", rendered)
	}
	for _, want := range []string{
		"Intake conversation",
		"Board.md",
		"Mode: agent",
		"Focus: AGENT",
		"Provider: codex",
		"Intake: pending",
		" AGENT · codex",
		"reset agent",
		"history",
	} {
		if !strings.Contains(rendered, want) {
			t.Fatalf("agent-only session missing %q:\n%s", want, rendered)
		}
	}
	for _, unwanted := range []string{"reset editor", "split", "switch pane"} {
		if strings.Contains(rendered, unwanted) {
			t.Fatalf("agent-only session offered editor control %q:\n%s", unwanted, rendered)
		}
	}

	proc := starter.ProcessAt(0)
	proc.Feed("\x1b[?2004h")
	view = waitForDeliveredIntake(t, m)
	if view.Focus != sessions.PaneAgent || view.Mode != sessions.ModeAgent {
		t.Fatalf("delivery changed focus/mode: %+v", view)
	}
	if view.Intake.PromptState != sessions.PromptDelivered {
		t.Fatalf("prompt state = %q, want delivered", view.Intake.PromptState)
	}
	rendered = m.View().Content
	if strings.Contains(rendered, "NVIM") {
		t.Fatalf("delivered agent-only session rendered a Neovim pane:\n%s", rendered)
	}
	for _, want := range []string{"Mode: agent", "Focus: AGENT", "Intake: delivered"} {
		if !strings.Contains(rendered, want) {
			t.Fatalf("delivered session missing %q:\n%s", want, rendered)
		}
	}
	wantWrite := "\x1b[200~" + request + "\x1b[201~\r"
	if got := proc.Written(); got != wantWrite {
		t.Fatalf("delivered prompt = %q, want %q", got, wantWrite)
	}
	press(m, tea.KeyPressMsg{Code: 'x', Text: "x"})
	if got := proc.Written(); got != wantWrite+"x" {
		t.Fatalf("focused agent did not receive input: %q", got)
	}
}

func TestBoardIntakeSafeAliasAfterNoteAssociation(t *testing.T) {
	dir := t.TempDir()
	boardPath := intakeBoard(t, dir, "## Doing\n- [ ] Existing work\n")
	starter := &fakeAgentStarter{}
	server, client, _ := newRealIntakeHost(t, starter)
	m := newTestModel(t, Options{
		Paths:                []string{boardPath},
		SessionHost:          client,
		AgentDefaultProvider: agents.ProviderOpenCode,
	})
	request := "Fix logout redirect"
	submitIntake(t, m, request)
	if m.mode != ModeSession {
		t.Fatalf("mode=%v message=%q, want the live intake session", m.mode, m.message)
	}
	initialKey := m.sessionKey
	if !strings.HasPrefix(initialKey, "intake:") {
		t.Fatalf("initial session key = %q, want an intake provisional key", initialKey)
	}
	originalView, ok := m.currentSessionView()
	if !ok || originalView.Intake == nil {
		t.Fatalf("original intake view = %+v ok=%v", originalView, ok)
	}
	conversationID := originalView.ConversationID
	if conversationID == "" {
		t.Fatal("provisional provider has no conversation id")
	}
	proc := starter.ProcessAt(0)
	proc.Feed("\x1b[?2004h")
	waitForDeliveredIntake(t, m)

	note := writeNote(t, dir, "Supporting note.md", "# Supporting\r\n\r\nKeep these bytes.\r\n")
	beforeNote := readFile(t, note)
	associated := server.Handle(sessions.Request{
		Op: "associate-note", Key: initialKey, NotePath: note,
		Title: "Logout redirect fix", CardKey: "board:" + boardPath + "#9",
		ColumnKey: "board:" + boardPath + "#2", BoardColumn: 2, Project: "PopScreen",
	})
	if associated.Error != "" {
		t.Fatal(associated.Error)
	}
	if starter.StartCount() != 1 {
		t.Fatalf("association changed provider starts to %d", starter.StartCount())
	}

	// A decoy provisional session with the same title/card/board context must
	// never capture the old provisional alias.
	decoyKey := "intake:decoy-other"
	decoy := server.Handle(sessions.Request{
		Op: "open-provisional-agent", Key: decoyKey, InitialPrompt: "Other work",
		Title: "Logout redirect fix", CardKey: "board:" + boardPath + "#9",
		ColumnKey: "board:" + boardPath + "#2", BoardColumn: 2,
		BoardPath: boardPath, WorkingFolder: dir, Provider: agents.ProviderOpenCode,
	})
	if decoy.Error != "" {
		t.Fatal(decoy.Error)
	}
	if starter.StartCount() != 2 {
		t.Fatalf("decoy open starts = %d, want two total providers", starter.StartCount())
	}
	decoyProc := starter.ProcessAt(1)

	// Drive the real polling path while the UI still holds the provisional key.
	cmd := m.sessionPollCmd()
	if cmd == nil {
		t.Fatal("poll did not schedule a session snapshot request")
	}
	msg, ok := cmd().(sessionPollMsg)
	if !ok {
		t.Fatalf("poll returned %T, want sessionPollMsg", msg)
	}
	m.finishSessionPoll(msg)
	if m.mode != ModeSession {
		t.Fatalf("association dropped the session UI: mode=%v message=%q", m.mode, m.message)
	}
	view, ok := m.currentSessionView()
	if !ok {
		t.Fatal("associated session was not resolved through the safe provisional alias")
	}
	wantKey := sessions.NoteKey(note)
	if view.Key != wantKey {
		t.Fatalf("associated session key = %q, want %q", view.Key, wantKey)
	}
	if m.sessionKey != wantKey {
		t.Fatalf("UI session key = %q, want canonical %q", m.sessionKey, wantKey)
	}
	if view.Intake == nil || !view.Intake.Associated || view.Intake.ProvisionalKey != initialKey ||
		view.Intake.PromptState != sessions.PromptDelivered || view.Intake.InitialPrompt != request {
		t.Fatalf("associated intake = %+v, want preserved delivered prompt and explicit alias", view.Intake)
	}
	if view.ConversationID != conversationID || view.Mode != sessions.ModeAgent || view.Focus != sessions.PaneAgent ||
		!view.AgentLive || view.EditorLive || view.Kind != sessions.SessionKindProvisional {
		t.Fatalf("association changed the live provisional conversation: %+v", view)
	}
	if view.Title != "Logout redirect fix" || view.Project != "PopScreen" ||
		view.CardKey != "board:"+boardPath+"#9" || view.BoardColumn != 2 {
		t.Fatalf("association metadata = %+v", view)
	}
	if got := readFile(t, note); got != beforeNote {
		t.Fatalf("association rewrote the supporting note: %q", got)
	}
	rendered := m.View().Content
	if strings.Contains(rendered, "NVIM") {
		t.Fatalf("associated agent session rendered Neovim:\n%s", rendered)
	}
	for _, want := range []string{"Logout redirect fix", "Supporting note.md", "Mode: agent", "Focus: AGENT", "Intake: delivered"} {
		if !strings.Contains(rendered, want) {
			t.Fatalf("associated session missing %q:\n%s", want, rendered)
		}
	}
	if strings.Contains(rendered, decoyKey) {
		t.Fatalf("associated session rendered the decoy identity:\n%s", rendered)
	}

	// Input continues to the associated provider, never to the decoy session.
	press(m, tea.KeyPressMsg{Code: 'z', Text: "z"})
	eventuallyUI(t, func() bool {
		return strings.HasSuffix(proc.Written(), "z")
	}, "associated provider did not receive focused input")
	if got := decoyProc.Written(); got != "" {
		t.Fatalf("decoy provider received unrelated input: %q", got)
	}
}

func TestBoardIntakeLockedBoardBlockedAtEntryAndSubmit(t *testing.T) {
	t.Run("entry", func(t *testing.T) {
		dir := t.TempDir()
		boardPath := intakeBoard(t, dir, "## Doing\n")
		lockPath := writeNote(t, dir, "locks.json", `[{"path":"`+boardPath+`","owner":"Fixture agent","updated":"now"}]`)
		starter := &fakeAgentStarter{}
		server, client, _ := newRealIntakeHost(t, starter)
		m := newTestModel(t, Options{Paths: []string{boardPath}, LockPath: lockPath, SessionHost: client})
		before := readFile(t, boardPath)

		m.openPalette()
		item := paletteItemByID(m, "cmd:agent-intake")
		if item == nil || item.Enabled || !strings.Contains(item.Reason, "Fixture agent") {
			t.Fatalf("locked palette item = %#v, want disabled with the lock owner", item)
		}
		press(m, tea.KeyPressMsg{Code: tea.KeyEscape})
		m.dispatchPalette("cmd:agent-intake")
		if m.mode == ModePrompt {
			t.Fatal("locked board opened the intake composer")
		}
		if !strings.Contains(m.message, "Fixture agent") {
			t.Fatalf("message = %q, want the lock owner", m.message)
		}
		if snap := server.Handle(sessions.Request{Op: "snapshot"}).Snapshot; len(snap.Sessions) != 0 {
			t.Fatalf("locked entry created sessions: %+v", snap.Sessions)
		}
		if starter.StartCount() != 0 {
			t.Fatalf("locked entry started %d provider(s)", starter.StartCount())
		}
		if got := readFile(t, boardPath); got != before {
			t.Fatalf("locked entry rewrote the board:\n%s", got)
		}
	})

	t.Run("lock arrives while composing", func(t *testing.T) {
		dir := t.TempDir()
		boardPath := intakeBoard(t, dir, "## Doing\n")
		lockPath := writeNote(t, dir, "locks.json", "[]")
		starter := &fakeAgentStarter{}
		server, client, _ := newRealIntakeHost(t, starter)
		m := newTestModel(t, Options{Paths: []string{boardPath}, LockPath: lockPath, SessionHost: client})
		m.dispatchPalette("cmd:agent-intake")
		expectPromptKind(t, m, "agent-intake")
		m.Update(tea.PasteMsg{Content: "Fix the locked board flow"})
		if err := os.WriteFile(lockPath, []byte(`[{"path":"`+boardPath+`","owner":"Late agent","updated":"now"}]`), 0o600); err != nil {
			t.Fatal(err)
		}
		press(m, tea.KeyPressMsg{Code: tea.KeyEnter})
		if m.mode != ModePrompt || m.prompt == nil {
			t.Fatalf("locked submit did not retain the composer: mode=%v prompt=%#v", m.mode, m.prompt)
		}
		if !strings.Contains(m.prompt.err, "Late agent") {
			t.Fatalf("composer error = %q, want the lock owner", m.prompt.err)
		}
		if m.prompt.value != "Fix the locked board flow" {
			t.Fatalf("locked submit lost the draft: %q", m.prompt.value)
		}
		if snap := server.Handle(sessions.Request{Op: "snapshot"}).Snapshot; len(snap.Sessions) != 0 {
			t.Fatalf("locked submit created sessions: %+v", snap.Sessions)
		}
		if starter.StartCount() != 0 {
			t.Fatalf("locked submit started %d provider(s)", starter.StartCount())
		}
	})
}

func TestBoardIntakePaletteDisabledOutsideBoard(t *testing.T) {
	dir := t.TempDir()
	note := writeNote(t, dir, "Note.md", "# Note\n")
	m := newTestModel(t, Options{Paths: []string{note}})
	m.openPalette()
	item := paletteItemByID(m, "cmd:agent-intake")
	if item == nil {
		t.Fatal("palette has no New card with agent command")
	}
	if item.Enabled || !strings.Contains(item.Reason, "board") {
		t.Fatalf("non-board palette item = %#v, want disabled with a board explanation", item)
	}
	press(m, tea.KeyPressMsg{Code: tea.KeyEscape})
	m.dispatchPalette("cmd:agent-intake")
	if m.mode == ModePrompt {
		t.Fatal("non-board screen opened the intake composer")
	}
}

func TestBoardIntakeComposerKeepsBoardFileNameWholeAtNarrowWidth(t *testing.T) {
	dir, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	boardPath := ""
	for count := 0; count < 80; count++ {
		parts := []string{dir}
		for i := 0; i < count; i++ {
			parts = append(parts, "pad")
		}
		parts = append(parts, "Board.md")
		candidate := filepath.Join(parts...)
		if remainder := len("Board: "+candidate) % 44; remainder >= 1 && remainder <= 7 {
			boardPath = candidate
			break
		}
	}
	if boardPath == "" {
		t.Fatal("could not construct a path that hard-wraps through Board.md at 48 columns")
	}
	if err := os.MkdirAll(filepath.Dir(boardPath), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(boardPath, []byte("---\nkanban-plugin: board\n---\n## Doing\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	m := newTestModel(t, Options{Paths: []string{boardPath}})
	m.Update(tea.WindowSizeMsg{Width: 48, Height: 20})
	m.dispatchPalette("cmd:agent-intake")
	expectPromptKind(t, m, "agent-intake")
	view := m.View().Content
	if !strings.Contains(view, "Board:") || !strings.Contains(view, "Board.md") {
		t.Fatalf("narrow composer split or hid the board target:\n%s", view)
	}
}

package ui

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"

	"crow/tui/internal/agents"
	"crow/tui/internal/capture"
	"crow/tui/internal/projects"
	"crow/tui/internal/safeio"
	"crow/tui/internal/sessions"
	"crow/tui/internal/workspace"
)

func uiSessionHost(t *testing.T, dir string, starter *fakeAgentStarter, opts sessions.Options) (*sessions.Server, *sessions.Client) {
	t.Helper()
	if opts.Root == "" {
		opts.Root = filepath.Join(dir, "sessions")
	}
	opts.WorkspacePath = filepath.Join(dir, "workspace.json")
	opts.Starter = starter
	if opts.ExecutableExists == nil {
		opts.ExecutableExists = func(string) bool { return true }
	}
	if opts.NvimExecutable == "" {
		opts.NvimExecutable = "nvim"
	}
	if opts.Now == nil {
		opts.Now = time.Now
	}
	server := sessions.NewServer(opts)
	t.Cleanup(server.Shutdown)
	client := sessions.LocalClient(server, opts.Root)
	return server, client
}

func TestCardActionRestartsAgentWithCurrentDefault(t *testing.T) {
	dir := t.TempDir()
	writeNote(t, dir, "Card.md", "# Card\n")
	board := writeNote(t, dir, "Board.md", "---\nkanban-plugin: board\n---\n## Backlog\n- [ ] [[Card]]\n")
	starter := &fakeAgentStarter{}
	server, client := uiSessionHost(t, dir, starter, sessions.Options{})
	m := newLegacyTestModel(t, Options{Paths: []string{board}, SessionHost: client, AgentDefaultProvider: agents.ProviderOpenCode})
	press(m, tea.KeyPressMsg{Code: tea.KeySpace, Text: " "})
	press(m, tea.KeyPressMsg{Code: 'A', Text: "A", Mod: tea.ModShift})
	if view, ok := m.currentSessionView(); !ok || view.Provider != "opencode" {
		t.Fatalf("initial session = %+v", view)
	}
	m.agentDefaultProvider = agents.ProviderPi
	press(m, tea.KeyPressMsg{Code: 'b', Mod: tea.ModCtrl})
	press(m, tea.KeyPressMsg{Code: 'm', Text: "m"})
	if m.actionMenu == nil {
		t.Fatal("card actions did not open")
	}
	for range m.actionMenu.items {
		item := m.actionMenu.items[m.actionMenu.cursor]
		if item.Title == "Restart agent with default provider (Pi)" {
			press(m, tea.KeyPressMsg{Code: tea.KeyEnter})
			view := server.Handle(sessions.Request{Op: "snapshot"}).Snapshot.Sessions[0]
			if starter.StartCount() != 3 || view.Provider != "pi" || !view.EditorLive || !view.AgentLive {
				t.Fatalf("restart did not replace only the agent: %+v", view)
			}
			return
		}
		press(m, tea.KeyPressMsg{Code: tea.KeyDown})
	}
	t.Fatal("restart with default provider was not offered")
}

func TestDoubleLeaderConvertsUnlinkedBoardCardAndOpensNeovimFullScreen(t *testing.T) {
	dir := t.TempDir()
	boardPath := writeNote(t, dir, "Board.md", "---\nkanban-plugin: board\n---\n## To do\n- [x] Plan the launch\n  Launch description.\n  Origin: Slack\n  Custom: kept\n- [ ] Other\n")
	starter := &fakeAgentStarter{}
	_, client := uiSessionHost(t, dir, starter, sessions.Options{})
	m := newLegacyTestModel(t, Options{Paths: []string{boardPath}, SessionHost: client, AgentExecutable: func(string) bool { return true }})
	press(m, tea.KeyPressMsg{Code: tea.KeySpace, Text: " "})
	if m.mode != ModeLeader {
		t.Fatalf("first leader mode = %v", m.mode)
	}
	press(m, tea.KeyPressMsg{Code: tea.KeySpace, Text: " "})
	if m.mode != ModeSession {
		t.Fatalf("double leader mode = %v message=%q", m.mode, m.message)
	}
	view, ok := m.currentSessionView()
	if !ok || view.Mode != sessions.ModeEditorFull || view.Focus != sessions.PaneEditor || !view.EditorLive {
		t.Fatalf("session view = %+v ok=%v", view, ok)
	}
	canonicalDir, _ := canonicalPath(dir)
	if filepath.Dir(view.NotePath) != canonicalDir || !strings.HasSuffix(view.NotePath, "Plan the launch.md") {
		t.Fatalf("converted note path = %q", view.NotePath)
	}
	note := readFile(t, view.NotePath)
	for _, want := range []string{"title: Plan the launch", "Launch description.", "origin: Slack", "Custom: kept", "# Plan the launch"} {
		if !strings.Contains(note, want) {
			t.Errorf("converted note missing %q:\n%s", want, note)
		}
	}
	board := readFile(t, boardPath)
	if !strings.Contains(board, "- [x] [[Plan the launch]]\n- [ ] Other") {
		t.Fatalf("board after conversion = %q", board)
	}
	if starter.StartCount() != 1 {
		t.Fatalf("nvim starts = %d", starter.StartCount())
	}
	launch := starter.StartAt(0)
	if launch.Args[len(launch.Args)-1] != view.NotePath {
		t.Fatalf("nvim launch did not open converted note: %#v", launch.Args)
	}
	// Return to the board without quitting Neovim; double leader again reuses it.
	press(m, tea.KeyPressMsg{Code: 'b', Mod: tea.ModCtrl})
	if m.mode != ModeNormal || m.screen != ScreenBoard {
		t.Fatalf("return to board mode/screen = %v/%v", m.mode, m.screen)
	}
	press(m, tea.KeyPressMsg{Code: tea.KeySpace, Text: " "})
	press(m, tea.KeyPressMsg{Code: tea.KeySpace, Text: " "})
	if m.mode != ModeSession || starter.StartCount() != 1 {
		t.Fatalf("reopen mode=%v starts=%d", m.mode, starter.StartCount())
	}
}

func TestDoubleLeaderOnMissingLinkedBoardNoteReportsErrorWithoutConversion(t *testing.T) {
	dir := t.TempDir()
	boardPath := writeNote(t, dir, "Board.md", "---\nkanban-plugin: board\n---\n## To do\n- [ ] [[Missing Note]]\n")
	starter := &fakeAgentStarter{}
	_, client := uiSessionHost(t, dir, starter, sessions.Options{})
	m := newLegacyTestModel(t, Options{Paths: []string{boardPath}, SessionHost: client})
	press(m, tea.KeyPressMsg{Code: tea.KeySpace, Text: " "})
	press(m, tea.KeyPressMsg{Code: tea.KeySpace, Text: " "})
	if m.mode == ModeSession || starter.StartCount() != 0 {
		t.Fatalf("missing link opened a session or converted: mode=%v starts=%d", m.mode, starter.StartCount())
	}
	if !strings.Contains(strings.ToLower(m.message), "missing") {
		t.Fatalf("message = %q, want recoverable missing-link error", m.message)
	}
	if got := readFile(t, boardPath); !strings.Contains(got, "- [ ] [[Missing Note]]") {
		t.Fatalf("board was changed: %q", got)
	}
	entries, _ := os.ReadDir(dir)
	if len(entries) != 1 {
		t.Fatalf("conversion created unrelated files: %v", entries)
	}
}

func TestAgentEntryOpensPersistentSplitReattachesAfterRelaunchAndIsolatesCards(t *testing.T) {
	dir := t.TempDir()
	firstNote := writeNote(t, dir, "First.md", "# First\n")
	secondNote := writeNote(t, dir, "Second.md", "# Second\n")
	starter := &fakeAgentStarter{}
	_, client := uiSessionHost(t, dir, starter, sessions.Options{})
	opts := Options{Paths: []string{firstNote, secondNote}, SessionHost: client, AgentExecutable: func(string) bool { return true }, AgentDefaultProvider: agents.ProviderCodex}
	m := newLegacyTestModel(t, opts)
	press(m, tea.KeyPressMsg{Code: tea.KeySpace, Text: " "})
	press(m, tea.KeyPressMsg{Code: 'A', Text: "A", Mod: tea.ModShift})
	if m.mode != ModeSession {
		t.Fatalf("agent entry mode = %v message=%q", m.mode, m.message)
	}
	view, _ := m.currentSessionView()
	if view.Mode != sessions.ModeSplit || !view.EditorLive || !view.AgentLive || view.Focus != sessions.PaneAgent {
		t.Fatalf("initial split = %+v", view)
	}
	if starter.StartCount() != 2 {
		t.Fatalf("starts = %d, want nvim+agent", starter.StartCount())
	}
	canonicalDir, _ := canonicalPath(dir)
	if starter.StartAt(1).Dir != canonicalDir {
		t.Fatalf("agent cwd = %q, want note folder", starter.StartAt(1).Dir)
	}
	// Agent owns focus; typing goes to the agent CLI.
	typeText(m, "hi")
	if got := starter.ProcessAt(1).Written(); got != "hi" {
		t.Fatalf("agent wrote %q", got)
	}
	// Configurable pane switch moves focus to Neovim.
	press(m, tea.KeyPressMsg{Code: 'g', Mod: tea.ModCtrl})
	view, _ = m.currentSessionView()
	if view.Focus != sessions.PaneEditor {
		t.Fatalf("focus after ctrl+g = %q", view.Focus)
	}
	typeText(m, "i")
	if got := starter.ProcessAt(0).Written(); got != "i" {
		t.Fatalf("editor wrote %q", got)
	}
	// Return to board keeps both live; select another card and run a second session.
	press(m, tea.KeyPressMsg{Code: 'b', Mod: tea.ModCtrl})
	if m.mode != ModeNormal {
		t.Fatalf("mode after return = %v", m.mode)
	}
	if starter.ProcessAt(0).closed || starter.ProcessAt(1).closed {
		t.Fatal("returning to board stopped session processes")
	}
	press(m, tea.KeyPressMsg{Code: 'j', Text: "j"})
	if card := m.focusedCard(); card == nil || card.Projection.Title != "Second" {
		t.Fatalf("second card focus = %#v", card)
	}
	// Open second card within same model by changing selection screen workspace; host session distinct.
	press(m, tea.KeyPressMsg{Code: tea.KeySpace, Text: " "})
	press(m, tea.KeyPressMsg{Code: 'A', Text: "A", Mod: tea.ModShift})
	if m.mode != ModeSession {
		t.Fatalf("second session mode = %v message=%q", m.mode, m.message)
	}
	if starter.StartCount() != 4 {
		t.Fatalf("second session did not start both panes: %d", starter.StartCount())
	}
	secondView, _ := m.currentSessionView()
	canonicalSecond, _ := canonicalPath(secondNote)
	if secondView.Key == view.Key || secondView.NotePath != canonicalSecond {
		t.Fatalf("second session attached to wrong card: %+v", secondView)
	}
	// Relaunch a fresh Model against the same workspace/host and reattach the first card.
	// First card is selected again in a fresh model.
	reloaded := newLegacyTestModelAt(t, m.workspacePath, Options{Paths: []string{firstNote}, SessionHost: client, AgentExecutable: func(string) bool { return true }, AgentDefaultProvider: agents.ProviderCodex})
	// Paths re-add existing file focuses membership; ensure first card selected.
	if card := reloaded.focusedCard(); card == nil || card.Projection.Title != "First" {
		reloaded.selectCardByPath(firstNote)
	}
	startsBefore := starter.StartCount()
	press(reloaded, tea.KeyPressMsg{Code: tea.KeySpace, Text: " "})
	press(reloaded, tea.KeyPressMsg{Code: 'A', Text: "A", Mod: tea.ModShift})
	if reloaded.mode != ModeSession || starter.StartCount() != startsBefore {
		t.Fatalf("reattach mode=%v starts=%d->%d message=%q", reloaded.mode, startsBefore, starter.StartCount(), reloaded.message)
	}
	reattached, _ := reloaded.currentSessionView()
	if reattached.Focus != sessions.PaneEditor || reattached.Mode != sessions.ModeSplit {
		t.Fatalf("reattached pane state = %+v, want restored editor focus in split", reattached)
	}
	if reattached.Key != view.Key {
		t.Fatalf("reattach key = %q, want %q", reattached.Key, view.Key)
	}
}

func TestProjectMappingPromptsSavesAndPassesNoteContextWhenExternal(t *testing.T) {
	dir := t.TempDir()
	note := writeNote(t, dir, "Card.md", "---\nproject: PopScreen\n---\n# Card\n")
	projectFolder := filepath.Join(dir, "ProjectRoot")
	if err := os.MkdirAll(projectFolder, 0o700); err != nil {
		t.Fatal(err)
	}
	starter := &fakeAgentStarter{}
	_, client := uiSessionHost(t, dir, starter, sessions.Options{})
	projectPath := filepath.Join(dir, "project-folders.json")
	m := newLegacyTestModel(t, Options{Paths: []string{note}, SessionHost: client, ProjectsPath: projectPath, AgentExecutable: func(string) bool { return true }, AgentDefaultProvider: agents.ProviderCodex})
	press(m, tea.KeyPressMsg{Code: tea.KeySpace, Text: " "})
	press(m, tea.KeyPressMsg{Code: 'A', Text: "A", Mod: tea.ModShift})
	if m.mode != ModePrompt || m.prompt == nil || m.prompt.kind != "project-folder" {
		t.Fatalf("missing mapping did not prompt: mode=%v prompt=%#v message=%q", m.mode, m.prompt, m.message)
	}
	m.prompt.value = projectFolder
	press(m, tea.KeyPressMsg{Code: tea.KeyEnter})
	if m.mode != ModeSession {
		t.Fatalf("after project folder mode = %v message=%q", m.mode, m.message)
	}
	mapping, err := projects.Load(projectPath)
	canonicalProject, _ := canonicalPath(projectFolder)
	if err != nil || mapping["PopScreen"] != canonicalProject {
		t.Fatalf("saved mapping = %#v err=%v", mapping, err)
	}
	if starter.StartCount() != 2 {
		t.Fatalf("starts = %d", starter.StartCount())
	}
	agentLaunch := starter.StartAt(1)
	if agentLaunch.Dir != canonicalProject {
		t.Fatalf("agent folder = %q, want %q", agentLaunch.Dir, projectFolder)
	}
	joined := strings.Join(agentLaunch.Args, " ")
	if !strings.Contains(joined, note) {
		t.Fatalf("external project launch did not pass note path as context: %#v", agentLaunch.Args)
	}
	// Existing valid mapping is used without a prompt on a fresh session.
	secondNote := writeNote(t, dir, "Card2.md", "---\nproject: PopScreen\n---\n# Card 2\n")
	m2 := newLegacyTestModelAt(t, m.workspacePath, Options{Paths: []string{secondNote}, SessionHost: client, ProjectsPath: projectPath, AgentExecutable: func(string) bool { return true }, AgentDefaultProvider: agents.ProviderCodex})
	if card := m2.focusedCard(); card == nil || card.Path != secondNote {
		m2.selectCardByPath(secondNote)
	}
	press(m2, tea.KeyPressMsg{Code: tea.KeySpace, Text: " "})
	press(m2, tea.KeyPressMsg{Code: 'A', Text: "A", Mod: tea.ModShift})
	if m2.mode != ModeSession {
		t.Fatalf("valid mapping prompted or failed: mode=%v message=%q", m2.mode, m2.message)
	}
	// Invalid configured folder is a recoverable error, never a silent fallback.
	badNote := writeNote(t, dir, "Broken.md", "---\nproject: Broken\n---\n# Broken\n")
	if err := projects.Set(projectPath, "Broken", filepath.Join(dir, "missing-folder")); err != nil {
		t.Fatal(err)
	}
	before := starter.StartCount()
	m3 := newLegacyTestModelAt(t, m.workspacePath, Options{Paths: []string{badNote}, SessionHost: client, ProjectsPath: projectPath, AgentExecutable: func(string) bool { return true }, AgentDefaultProvider: agents.ProviderCodex})
	m3.selectCardByPath(badNote)
	press(m3, tea.KeyPressMsg{Code: tea.KeySpace, Text: " "})
	press(m3, tea.KeyPressMsg{Code: 'A', Text: "A", Mod: tea.ModShift})
	if m3.mode == ModeSession || starter.StartCount() != before || !strings.Contains(strings.ToLower(m3.message), "folder") {
		t.Fatalf("invalid mapping result mode=%v starts=%d->%d message=%q", m3.mode, before, starter.StartCount(), m3.message)
	}
}

func TestSessionConflictUIAndResetActions(t *testing.T) {
	dir := t.TempDir()
	note := writeNote(t, dir, "Card.md", "# Card\n\noriginal\n")
	starter := &fakeAgentStarter{}
	_, client := uiSessionHost(t, dir, starter, sessions.Options{
		NvimRemote: func(socket, expression string) (string, error) {
			if strings.Contains(expression, "modified") {
				return "1", nil
			}
			return "# Card\n\nunsaved neovim\n", nil
		},
	})
	m := newLegacyTestModel(t, Options{Paths: []string{note}, SessionHost: client, AgentExecutable: func(string) bool { return true }, AgentDefaultProvider: agents.ProviderCodex})
	press(m, tea.KeyPressMsg{Code: tea.KeySpace, Text: " "})
	press(m, tea.KeyPressMsg{Code: tea.KeySpace, Text: " "})
	if m.mode != ModeSession {
		t.Fatalf("editor mode = %v message=%q", m.mode, m.message)
	}
	if err := os.WriteFile(note, []byte("# Card\n\nagent change\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	m.sessionRequest(sessions.Request{Op: "snapshot"})
	view, _ := m.currentSessionView()
	if view.Conflict == nil {
		t.Fatalf("UI snapshot did not expose conflict: %+v", view)
	}
	rendered := m.View().Content
	for _, want := range []string{"CONFLICT", "agent change", "unsaved neovim", "1 keep Neovim", "keep disk", "keep both"} {
		if !strings.Contains(rendered, want) {
			t.Errorf("conflict UI missing %q:\n%s", want, rendered)
		}
	}
	press(m, tea.KeyPressMsg{Code: '3', Text: "3"})
	view, _ = m.currentSessionView()
	if view.Conflict != nil {
		t.Fatalf("conflict still present after keep both: %+v", view.Conflict)
	}
	if got := readFile(t, note); got != "# Card\n\nagent change\n" {
		t.Fatalf("disk note changed by keep-both: %q", got)
	}
	entries, _ := os.ReadDir(dir)
	found := false
	for _, entry := range entries {
		if strings.Contains(entry.Name(), "conflict") {
			found = true
		}
	}
	if !found {
		t.Fatalf("keep-both did not write a local conflict copy: %v", entries)
	}
	// Reset editor is immediate even with unsaved changes; reset agent retains history.
	press(m, tea.KeyPressMsg{Code: 'r', Mod: tea.ModCtrl})
	if starter.StartCount() != 2 {
		t.Fatalf("editor reset starts = %d, want 2", starter.StartCount())
	}
	// Open agent split, reset agent, inspect history via ctrl+t.
	press(m, tea.KeyPressMsg{Code: 'b', Mod: tea.ModCtrl})
	press(m, tea.KeyPressMsg{Code: tea.KeySpace, Text: " "})
	press(m, tea.KeyPressMsg{Code: 'A', Text: "A", Mod: tea.ModShift})
	if m.mode != ModeSession {
		t.Fatalf("split mode = %v message=%q", m.mode, m.message)
	}
	press(m, tea.KeyPressMsg{Code: 'n', Mod: tea.ModCtrl})
	view, _ = m.currentSessionView()
	if len(view.History) != 1 || view.History[0].TranscriptPath == "" {
		t.Fatalf("agent reset history = %+v", view.History)
	}
	press(m, tea.KeyPressMsg{Code: 't', Mod: tea.ModCtrl})
	if !m.sessionHistoryOpen || !strings.Contains(m.View().Content, "Session history") {
		t.Fatalf("history view did not open: %q", m.View().Content)
	}
}

func TestInboxMoveCollisionMergeAndCancelUI(t *testing.T) {
	dir := t.TempDir()
	vault := filepath.Join(dir, "vault")
	inbox := filepath.Join(vault, "Inbox")
	if err := os.MkdirAll(inbox, 0o700); err != nil {
		t.Fatal(err)
	}
	boardPath := filepath.Join(vault, "Board.md")
	if err := os.WriteFile(boardPath, []byte("---\nkanban-plugin: board\n---\n## To do\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	dest := filepath.Join(vault, "Note.md")
	if err := os.WriteFile(dest, []byte("---\ntitle: Existing\nstatus: work\n---\n# Existing\n\nExisting body.\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	m := newLegacyTestModel(t, Options{})
	m.ws.CaptureFolder = inbox
	m.ws.AddVault("v", vault)
	if err := m.ws.Save(m.workspacePath); err != nil {
		t.Fatal(err)
	}
	captured, err := m.inboxService().CaptureRequest(captureRequest("Note", "Incoming body."))
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(captured.Outcome.Item.NotePath, []byte("---\ntitle: Note\nstatus: done\n---\n# Note\n\nIncoming body.\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	m.reloadWorkspaceFromDisk()
	snapshot, _ := safeio.Read(boardPath)
	m.screen = ScreenInbox
	m.commitInboxTransfer("move", captured.Outcome.Item.ID, boardPath, 0, snapshot.Revision)
	if m.mode != ModeNoteCollision || m.noteCollision == nil {
		t.Fatalf("collision mode = %v state=%#v message=%q", m.mode, m.noteCollision, m.message)
	}
	view := m.View().Content
	for _, want := range []string{"Note collision", "Replace", "Merge", "Create new", "Cancel"} {
		if !strings.Contains(view, want) {
			t.Errorf("collision UI missing %q:\n%s", want, view)
		}
	}
	// Merge prompts for differing values; choose existing title and incoming status.
	press(m, tea.KeyPressMsg{Code: 'm', Text: "m"})
	if m.mode != ModePrompt || m.prompt == nil || m.prompt.kind != "merge-key" {
		t.Fatalf("merge did not open key prompt: mode=%v prompt=%#v", m.mode, m.prompt)
	}
	press(m, tea.KeyPressMsg{Code: '1', Text: "1"})
	press(m, tea.KeyPressMsg{Code: tea.KeyEnter})
	if m.mode != ModePrompt || m.prompt == nil || m.prompt.kind != "merge-key" {
		t.Fatalf("merge did not advance to next key: mode=%v prompt=%#v", m.mode, m.prompt)
	}
	press(m, tea.KeyPressMsg{Code: '2', Text: "2"})
	press(m, tea.KeyPressMsg{Code: tea.KeyEnter})
	if m.mode != ModeNormal {
		t.Fatalf("after merge mode = %v message=%q", m.mode, m.message)
	}
	merged := readFile(t, dest)
	for _, want := range []string{"status: done", "Existing body.", "\n---\n", "Incoming body."} {
		if !strings.Contains(merged, want) {
			t.Errorf("merged destination missing %q:\n%s", want, merged)
		}
	}
	if board := readFile(t, boardPath); !strings.Contains(board, "- [ ] [[Note]]") {
		t.Fatalf("board after merge = %q", board)
	}
	if _, err := os.Stat(filepath.Join(inbox, "Note.md")); !os.IsNotExist(err) {
		t.Fatalf("source owned note was not moved: %v", err)
	}

	// Cancel leaves source and existing destination unchanged.
	captured2, err := m.inboxService().CaptureRequest(captureRequest("Note", "Second incoming."))
	if err != nil {
		t.Fatal(err)
	}
	m.reloadWorkspaceFromDisk()
	_ = os.WriteFile(dest, []byte("---\ntitle: Existing\n---\n# Existing\n\nExisting body.\n"), 0o600)
	snapshot, _ = safeio.Read(boardPath)
	m.commitInboxTransfer("move", captured2.Outcome.Item.ID, boardPath, 0, snapshot.Revision)
	if m.mode != ModeNoteCollision {
		t.Fatalf("second collision mode = %v message=%q", m.mode, m.message)
	}
	sourceBefore := readFile(t, dest)
	press(m, tea.KeyPressMsg{Code: tea.KeyEscape})
	if m.mode != ModeNormal {
		t.Fatalf("cancel mode = %v", m.mode)
	}
	if got := readFile(t, dest); got != sourceBefore {
		t.Fatalf("cancel changed destination: %q", got)
	}
	item, _ := m.ws.InboxItem(captured2.Outcome.Item.ID)
	if item.IsFiled() || item.NotePath == "" {
		t.Fatalf("cancel changed Inbox item: %#v", item)
	}
}

func captureRequest(title, body string) capture.Request {
	return capture.Request{Title: title, Origin: "Test", Body: body}
}

func TestInboxRetryNoteAndLinkExistingVaultNoteActions(t *testing.T) {
	dir := t.TempDir()
	blocker := filepath.Join(dir, "not-a-folder")
	if err := os.WriteFile(blocker, []byte("file"), 0o600); err != nil {
		t.Fatal(err)
	}
	m := newTestModel(t, Options{})
	m.ws.CaptureFolder = blocker
	if err := m.ws.Save(m.workspacePath); err != nil {
		t.Fatal(err)
	}
	captured, err := m.inboxService().CaptureRequest(captureRequest("Retry note", "Keep this body"))
	if err != nil {
		t.Fatal(err)
	}
	item := captured.Outcome.Item
	if item.NotePath != "" || item.NoteError == "" {
		t.Fatalf("expected failed note creation item, got %#v", item)
	}
	fixed := filepath.Join(dir, "Inbox")
	if err := workspace.Mutate(m.workspacePath, func(ws *workspace.Workspace) error {
		ws.CaptureFolder = fixed
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	m.reloadWorkspaceFromDisk()
	m.inboxTarget = &item
	m.runInboxAction("inbox-retry-note")
	reloaded, ok := m.ws.InboxItem(item.ID)
	if !ok || reloaded.NotePath == "" || reloaded.NoteError != "" {
		t.Fatalf("retry action item = %#v", reloaded)
	}
	if _, err := os.Stat(reloaded.NotePath); err != nil {
		t.Fatalf("retry note missing: %v", err)
	}
	// Link an existing authorized vault note instead; the original is edited in place.
	vault := filepath.Join(dir, "vault")
	if err := os.MkdirAll(vault, 0o700); err != nil {
		t.Fatal(err)
	}
	existing := writeNote(t, vault, "Existing.md", "# Existing\n\nOriginal body\n")
	m.ws.AddVault(newID(), vault)
	if err := m.ws.Save(m.workspacePath); err != nil {
		t.Fatal(err)
	}
	m.reloadWorkspaceFromDisk()
	m.inboxTarget = &reloaded
	m.runInboxAction("inbox-link-note")
	if m.mode != ModePrompt || m.prompt == nil || m.prompt.kind != "inbox-link-note" {
		t.Fatalf("link existing prompt = %#v mode=%v", m.prompt, m.mode)
	}
	m.prompt.value = existing
	press(m, tea.KeyPressMsg{Code: tea.KeyEnter})
	linked, _ := m.ws.InboxItem(item.ID)
	canonicalExisting, _ := canonicalPath(existing)
	if linked.NoteKind != "existing" || linked.NotePath != canonicalExisting {
		t.Fatalf("linked item = %#v", linked)
	}
	if got := readFile(t, existing); !strings.Contains(got, "Original body") {
		t.Fatalf("link action changed existing note: %q", got)
	}
}

func TestSessionCustomBoardReturnAndCombinedResetBindings(t *testing.T) {
	dir := t.TempDir()
	note := writeNote(t, dir, "Card.md", "# Card\n")
	starter := &fakeAgentStarter{}
	_, client := uiSessionHost(t, dir, starter, sessions.Options{})
	bindingsPath := filepath.Join(dir, "keybindings.json")
	if err := os.WriteFile(bindingsPath, []byte(`{"paneSwitch":"ctrl+y","returnBoard":"ctrl+x","returnSplit":"ctrl+u","resetBoth":"ctrl+shift+z"}`), 0o600); err != nil {
		t.Fatal(err)
	}
	m := newLegacyTestModel(t, Options{Paths: []string{note}, SessionHost: client, KeybindingsPath: bindingsPath, AgentExecutable: func(string) bool { return true }, AgentDefaultProvider: agents.ProviderCodex})
	press(m, tea.KeyPressMsg{Code: tea.KeySpace, Text: " "})
	press(m, tea.KeyPressMsg{Code: 'A', Text: "A", Mod: tea.ModShift})
	if m.mode != ModeSession {
		t.Fatalf("mode = %v message=%q", m.mode, m.message)
	}
	press(m, tea.KeyPressMsg{Code: 'z', Text: "Z", Mod: tea.ModCtrl | tea.ModShift})
	if starter.StartCount() != 4 {
		t.Fatalf("combined reset starts = %d, want editor+agent reset to start two more", starter.StartCount())
	}
	press(m, tea.KeyPressMsg{Code: 'x', Mod: tea.ModCtrl})
	if m.mode != ModeNormal {
		t.Fatalf("custom returnBoard did not return to board: mode=%v", m.mode)
	}
	// Reattach split, then custom returnSplit from full-screen editor.
	press(m, tea.KeyPressMsg{Code: tea.KeySpace, Text: " "})
	press(m, tea.KeyPressMsg{Code: tea.KeySpace, Text: " "})
	if m.mode != ModeSession {
		t.Fatalf("editor mode = %v message=%q", m.mode, m.message)
	}
	view, _ := m.currentSessionView()
	if view.Mode != sessions.ModeEditorFull {
		t.Fatalf("double leader did not switch to full-screen editor: %+v", view)
	}
	press(m, tea.KeyPressMsg{Code: 'u', Mod: tea.ModCtrl})
	view, _ = m.currentSessionView()
	if view.Mode != sessions.ModeSplit {
		t.Fatalf("custom returnSplit did not return to split: %+v", view)
	}
}

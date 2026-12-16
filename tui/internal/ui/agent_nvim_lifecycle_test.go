package ui

import (
	"os"
	"strings"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"

	"crow/tui/internal/agents"
)

// startNvimForLifecycleTest opens the agent panel, starts the fake embedded
// editor and returns the original runtime/editor for lifecycle assertions.
func startNvimForLifecycleTest(t *testing.T, note string) (*Model, *fakeAgentStarter, *agentRuntime, *fakeAgentProcess) {
	t.Helper()
	m, starter := newAgentEditorTestModel(t, note, true)
	openAgentKey(t, m)
	if m.agent == nil {
		t.Fatalf("agent panel did not open: %q", m.message)
	}
	press(m, tea.KeyPressMsg{Code: 'e', Mod: tea.ModCtrl})
	if !m.nvimLive(m.agent) {
		t.Fatalf("Neovim did not start: %q", m.agent.nvimNote)
	}
	return m, starter, m.agent, starter.ProcessAt(1)
}

func TestAgentQuitFailsClosedWhenNvimSyncUnconfirmed(t *testing.T) {
	dir := t.TempDir()
	note := writeNote(t, dir, "alpha.md", "# Alpha\nOriginal.\n")
	m, _, runtime, editor := startNvimForLifecycleTest(t, note)
	setNvimSyncTimeout(t, 30*time.Millisecond)

	press(m, tea.KeyPressMsg{Code: 'c', Mod: tea.ModCtrl})
	if m.mode != ModeConfirm {
		t.Fatalf("mode = %v, want the active-run confirmation", m.mode)
	}
	press(m, tea.KeyPressMsg{Code: tea.KeyEnter})

	if m.quit {
		t.Fatal("quit proceeded despite an unconfirmed Neovim write")
	}
	if m.agent != runtime || m.agentRuntimes[runtime.record.ID] != runtime {
		t.Fatal("the runtime became unreachable after a failed quit")
	}
	if m.mode != ModeAgent {
		t.Fatalf("mode = %v, want the kept agent panel", m.mode)
	}
	if editor.closed || !m.nvimLive(runtime) {
		t.Fatal("quit killed the editor despite an unconfirmed write")
	}
	if got := readFile(t, note); got != "# Alpha\nOriginal.\n" {
		t.Fatalf("failed quit changed the source note: %q", got)
	}
	if !strings.Contains(strings.ToLower(m.message+runtime.status+runtime.nvimNote), "kept") &&
		!strings.Contains(strings.ToLower(m.message+runtime.status+runtime.nvimNote), "confirm") {
		t.Fatalf("failed quit did not inform the user: message=%q status=%q note=%q", m.message, runtime.status, runtime.nvimNote)
	}
}

func TestAgentQuitWithLiveNvimAfterProviderExitedFailsClosed(t *testing.T) {
	dir := t.TempDir()
	note := writeNote(t, dir, "alpha.md", "# Alpha\nOriginal.\n")
	m, starter, runtime, editor := startNvimForLifecycleTest(t, note)
	provider := starter.ProcessAt(0)
	provider.Exit(0)
	eventuallyUI(t, func() bool {
		m.pollAgents()
		return m.agentRuntimesLive() == 0
	}, "provider never exited")
	setNvimSyncTimeout(t, 30*time.Millisecond)

	press(m, tea.KeyPressMsg{Code: 'c', Mod: tea.ModCtrl})
	if m.quit {
		t.Fatal("quit bypassed the live Neovim editor when no provider process was live")
	}
	if m.agent != runtime || m.agentRuntimes[runtime.record.ID] != runtime {
		t.Fatal("the runtime became unreachable after a failed quit")
	}
	if editor.closed || !m.nvimLive(runtime) {
		t.Fatal("quit killed the editor despite an unconfirmed write")
	}
	if got := readFile(t, note); got != "# Alpha\nOriginal.\n" {
		t.Fatalf("failed quit changed the source note: %q", got)
	}
}

func TestAgentQuitFlushesLiveNvimAfterProviderExited(t *testing.T) {
	dir := t.TempDir()
	note := writeNote(t, dir, "alpha.md", "# Alpha\nOriginal.\n")
	m, starter, runtime, editor := startNvimForLifecycleTest(t, note)
	target := runtime.spec.Target
	provider := starter.ProcessAt(0)
	provider.Exit(0)
	eventuallyUI(t, func() bool {
		m.pollAgents()
		return m.agentRuntimesLive() == 0
	}, "provider never exited")
	ackNvimSync(t, runtime.nvimPath, editor, "# Alpha\nQuit edit.\n")

	press(m, tea.KeyPressMsg{Code: 'c', Mod: tea.ModCtrl})
	if !m.quit {
		t.Fatalf("quit did not complete after flushing Neovim: message=%q note=%q", m.message, runtime.nvimNote)
	}
	if !editor.closed {
		t.Fatal("quit left the editor process running")
	}
	if got := readFile(t, note); got != "# Alpha\nOriginal.\n" {
		t.Fatalf("quit wrote the source note: %q", got)
	}
	record := m.ws.AgentState.Draft(target)
	if record == nil {
		t.Fatal("quit lost the flushed Neovim edit")
	}
	data, err := os.ReadFile(record.Path)
	if err != nil || !strings.Contains(string(data), "Quit edit.") {
		t.Fatalf("durable draft after quit = %q, err=%v", string(data), err)
	}
}

func TestAgentNewSessionFailsClosedWhenNvimSyncUnconfirmed(t *testing.T) {
	dir := t.TempDir()
	note := writeNote(t, dir, "alpha.md", "# Alpha\nOriginal.\n")
	m, starter, runtime, editor := startNvimForLifecycleTest(t, note)
	setNvimSyncTimeout(t, 30*time.Millisecond)
	target := runtime.spec.Target

	press(m, tea.KeyPressMsg{Code: 'n', Mod: tea.ModCtrl})

	if m.agent != runtime || m.agentRuntimes[runtime.record.ID] != runtime {
		t.Fatal("the original runtime became unreachable after a failed session switch")
	}
	if editor.closed || !m.nvimLive(runtime) {
		t.Fatal("session switch killed the editor despite an unconfirmed write")
	}
	if starter.StartCount() != 2 {
		t.Fatalf("process starts = %d, want no replacement session process", starter.StartCount())
	}
	if sessions := m.ws.AgentState.Sessions(target); len(sessions) != 1 {
		t.Fatalf("session history = %d, want only the original session", len(sessions))
	}
	if got := readFile(t, note); got != "# Alpha\nOriginal.\n" {
		t.Fatalf("failed session switch changed the source note: %q", got)
	}
}

func TestAgentShowAgentRecordFailsClosedWhenNvimSyncUnconfirmed(t *testing.T) {
	dir := t.TempDir()
	note := writeNote(t, dir, "alpha.md", "# Alpha\nOriginal.\n")
	m, _, runtime, editor := startNvimForLifecycleTest(t, note)
	setNvimSyncTimeout(t, 30*time.Millisecond)
	target := runtime.spec.Target
	second := m.ws.AgentState.NewSession(target, agents.ProviderCodex, "", "Second session")
	if !m.ws.AgentState.SetActiveSession(target, runtime.record.ID) {
		t.Fatal("could not restore the original active session")
	}

	m.showAgentRecord(second, runtime.spec)

	if m.agent != runtime || m.agentRuntimes[runtime.record.ID] != runtime {
		t.Fatal("the original runtime became unreachable after a failed record switch")
	}
	if editor.closed || !m.nvimLive(runtime) {
		t.Fatal("record switch killed the editor despite an unconfirmed write")
	}
	if active := m.ws.AgentState.ActiveSession(target); active == nil || active.ID != runtime.record.ID {
		t.Fatalf("active session changed despite a failed switch: %#v", active)
	}
	if starterCount := len(m.agentRuntimes); starterCount != 1 {
		t.Fatalf("runtimes = %d, want only the original runtime", starterCount)
	}
	if got := readFile(t, note); got != "# Alpha\nOriginal.\n" {
		t.Fatalf("failed record switch changed the source note: %q", got)
	}
}

func TestAgentRestartFailsClosedWhenNvimSyncUnconfirmed(t *testing.T) {
	dir := t.TempDir()
	note := writeNote(t, dir, "alpha.md", "# Alpha\nOriginal.\n")
	m, starter, runtime, editor := startNvimForLifecycleTest(t, note)
	setNvimSyncTimeout(t, 30*time.Millisecond)

	press(m, tea.KeyPressMsg{Code: 'r', Mod: tea.ModCtrl})

	if m.agent != runtime || m.agentRuntimes[runtime.record.ID] != runtime {
		t.Fatal("the original runtime became unreachable after a failed restart")
	}
	if editor.closed || !m.nvimLive(runtime) {
		t.Fatal("restart killed the editor despite an unconfirmed write")
	}
	if runtime.host == nil || !runtime.host.State().Live() {
		t.Fatal("restart stopped the original provider despite an unconfirmed editor write")
	}
	if starter.StartCount() != 2 {
		t.Fatalf("process starts = %d, want no replacement process", starter.StartCount())
	}
	if got := readFile(t, note); got != "# Alpha\nOriginal.\n" {
		t.Fatalf("failed restart changed the source note: %q", got)
	}
}

func TestAgentRemoveMembershipFailsClosedWhenNvimSyncUnconfirmed(t *testing.T) {
	dir := t.TempDir()
	note := writeNote(t, dir, "alpha.md", "# Alpha\nOriginal.\n")
	m, _, runtime, editor := startNvimForLifecycleTest(t, note)
	setNvimSyncTimeout(t, 30*time.Millisecond)
	target := runtime.spec.Target

	m.removeMembership()

	if len(m.ws.Files) != 1 || m.ws.Files[0].ID != target.CardID {
		t.Fatalf("membership was removed despite an unconfirmed editor write: %#v", m.ws.Files)
	}
	if m.agent != runtime || m.agentRuntimes[runtime.record.ID] != runtime {
		t.Fatal("the original runtime became unreachable after a failed removal")
	}
	if editor.closed || !m.nvimLive(runtime) {
		t.Fatal("removal killed the editor despite an unconfirmed write")
	}
	if got := readFile(t, note); got != "# Alpha\nOriginal.\n" {
		t.Fatalf("failed removal changed the source note: %q", got)
	}
}

func TestAgentRemoveBoardCardFailsClosedWhenNvimSyncUnconfirmed(t *testing.T) {
	dir := t.TempDir()
	board := writeNote(t, dir, "Board.md", "---\nkanban-plugin: board\n---\n## To do\n- [ ] Alpha task\n- [ ] Beta task\n")
	starter := &fakeAgentStarter{}
	m := newLegacyTestModel(t, Options{
		Paths:                 []string{board},
		AgentStarter:          starter,
		AgentExecutable:       func(string) bool { return true },
		AgentIsolationEnv:     testAgentIsolationEnv(),
		AgentEditorExecutable: func(name string) bool { return name == "nvim" },
	})
	if m.screen != ScreenBoard || m.board == nil {
		t.Fatalf("screen = %v board=%#v, want the board", m.screen, m.board)
	}
	openAgentKey(t, m)
	if m.agent == nil {
		t.Fatalf("agent panel did not open: %q", m.message)
	}
	press(m, tea.KeyPressMsg{Code: 'e', Mod: tea.ModCtrl})
	if !m.nvimLive(m.agent) {
		t.Fatalf("Neovim did not start: %q", m.agent.nvimNote)
	}
	runtime := m.agent
	editor := starter.ProcessAt(1)
	setNvimSyncTimeout(t, 30*time.Millisecond)
	before := readFile(t, board)

	m.removeSelectedBoardCard()

	if got := readFile(t, board); got != before {
		t.Fatalf("removal rewrote the board despite an unconfirmed editor write: %q", got)
	}
	if m.agent != runtime || m.agentRuntimes[runtime.record.ID] != runtime {
		t.Fatal("the original runtime became unreachable after a failed board removal")
	}
	if editor.closed || !m.nvimLive(runtime) {
		t.Fatal("board removal killed the editor despite an unconfirmed write")
	}
}

func TestAgentExitedNvimFailsClosedForSaveAndLifecycle(t *testing.T) {
	dir := t.TempDir()
	note := writeNote(t, dir, "alpha.md", "# Alpha\nOriginal.\n")
	m, starter, runtime, editor := startNvimForLifecycleTest(t, note)
	target := runtime.spec.Target
	editor.Exit(0)
	eventuallyUI(t, func() bool {
		m.pollAgents()
		return !m.nvimLive(runtime)
	}, "fake Neovim never exited")
	if !strings.Contains(runtime.nvimNote, "exited") {
		t.Fatalf("nvimNote = %q, want the exited-editor warning", runtime.nvimNote)
	}

	runtime.draft = "# Alpha\nUnsaved draft.\n"
	press(m, tea.KeyPressMsg{Code: 's', Mod: tea.ModCtrl})
	if got := readFile(t, note); got != "# Alpha\nOriginal.\n" {
		t.Fatalf("save proceeded after the editor exited without confirming its buffer: %q", got)
	}
	if !strings.Contains(strings.ToLower(runtime.status), "blocked") {
		t.Fatalf("status = %q, want the save blocked", runtime.status)
	}
	if runtime.nvim == nil {
		t.Fatal("the exited editor reference was discarded silently")
	}

	m.stopAgentRuntimesForTargetPreservingDraft(target)
	if m.agentRuntimes[runtime.record.ID] != runtime || m.agent != runtime {
		t.Fatal("teardown discarded the runtime after the editor exited without confirmation")
	}
	if got := readFile(t, note); got != "# Alpha\nOriginal.\n" {
		t.Fatalf("teardown changed the source note: %q", got)
	}

	// An explicit restart replaces the dead editor on the draft.
	press(m, tea.KeyPressMsg{Code: 'e', Mod: tea.ModCtrl})
	if starter.StartCount() != 3 || !m.nvimLive(runtime) {
		t.Fatalf("ctrl+e did not restart Neovim after exit: starts=%d live=%v note=%q", starter.StartCount(), m.nvimLive(runtime), runtime.nvimNote)
	}
}

func TestAgentFlushFailsClosedWhenPollCannotReadEditorFile(t *testing.T) {
	dir := t.TempDir()
	note := writeNote(t, dir, "alpha.md", "# Alpha\nOriginal.\n")
	m, _, runtime, editor := startNvimForLifecycleTest(t, note)
	target := runtime.spec.Target
	runtime.draft = "# Alpha\nUnsaved draft.\n"
	editor.onWrite = func(data []byte) {
		match := nvimSyncAckPattern.FindSubmatch(data)
		if match == nil {
			return
		}
		_ = os.Remove(runtime.nvimPath)
		_ = os.WriteFile(nvimSyncAckPath(runtime.nvimPath, string(match[1])), []byte("OK\n"), 0o600)
	}

	press(m, tea.KeyPressMsg{Code: 's', Mod: tea.ModCtrl})
	if got := readFile(t, note); got != "# Alpha\nOriginal.\n" {
		t.Fatalf("save proceeded after the editor file could not be polled: %q", got)
	}
	if !strings.Contains(strings.ToLower(runtime.status), "blocked") {
		t.Fatalf("status = %q, want the save blocked", runtime.status)
	}
	if !m.nvimLive(runtime) || runtime.nvim == nil {
		t.Fatal("the editor was discarded after a poll read failure")
	}

	m.stopAgentRuntimesForTargetPreservingDraft(target)
	if m.agentRuntimes[runtime.record.ID] != runtime || m.agent != runtime {
		t.Fatal("teardown discarded the runtime after a poll read failure")
	}
	if editor.closed || !m.nvimLive(runtime) {
		t.Fatal("teardown killed the editor after a poll read failure")
	}
}

func TestAgentFlushFailsClosedWhenDraftPersistenceFails(t *testing.T) {
	dir := t.TempDir()
	note := writeNote(t, dir, "alpha.md", "# Alpha\nOriginal.\n")
	m, _, runtime, editor := startNvimForLifecycleTest(t, note)
	ackNvimSync(t, runtime.nvimPath, editor, "# Alpha\nPersisted? no.\n")
	originalWorkspace := m.workspacePath
	m.workspacePath = t.TempDir() // a directory makes the workspace save fail
	defer func() { m.workspacePath = originalWorkspace }()

	if m.flushAgentNvim(runtime) {
		t.Fatal("flush reported success when the recovered draft could not be persisted")
	}
	if runtime.draft != "# Alpha\nOriginal.\n" {
		t.Fatalf("draft = %q, want the unpersisted merge rolled back for retry", runtime.draft)
	}
	if !m.nvimLive(runtime) {
		t.Fatal("failed persistence killed the editor")
	}
	if m.flushAgentNvim(runtime) {
		t.Fatal("a retry reported success while persistence was still failing")
	}
	if got := readFile(t, note); got != "# Alpha\nOriginal.\n" {
		t.Fatalf("failed persistence changed the source note: %q", got)
	}

	m.workspacePath = originalWorkspace
	if !m.flushAgentNvim(runtime) {
		t.Fatalf("flush did not succeed after persistence was restored: %q", runtime.nvimNote)
	}
	if !strings.Contains(runtime.draft, "Persisted? no.") {
		t.Fatalf("confirmed draft = %q", runtime.draft)
	}
	if got := readFile(t, note); got != "# Alpha\nOriginal.\n" {
		t.Fatalf("flush wrote the source note: %q", got)
	}
}

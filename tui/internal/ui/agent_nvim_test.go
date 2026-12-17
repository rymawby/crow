package ui

import (
	"os"
	"regexp"
	"strings"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"
)

// newAgentEditorTestModel builds an agent test model whose embedded-editor
// probe is deterministic, independent of the developer's installed Neovim.
func newAgentEditorTestModel(t *testing.T, note string, editorAvailable bool) (*Model, *fakeAgentStarter) {
	t.Helper()
	starter := &fakeAgentStarter{}
	m := newLegacyTestModel(t, Options{
		Paths:                 []string{note},
		AgentStarter:          starter,
		AgentExecutable:       func(string) bool { return true },
		AgentIsolationEnv:     testAgentIsolationEnv(),
		AgentEditorExecutable: func(name string) bool { return editorAvailable && name == "nvim" },
	})
	return m, starter
}

// nvimSyncAckPattern extracts the per-flush nonce from the forced-write command
// Crow sends, so a fake editor can acknowledge exactly the ack file Crow waits
// for. Real Neovim writes the same sidecar itself; the fake mirrors that
// contract.
var nvimSyncAckPattern = regexp.MustCompile(`\.sync-([0-9a-f]{32})`)

// ackNvimSync makes a fake Neovim process acknowledge Crow's forced-write
// command the way real Neovim does: parse the nonce, write the buffer to
// edit.md when updateEdit is non-empty, and drop the OK ack sidecar. An empty
// updateEdit means the buffer was already written.
func ackNvimSync(t *testing.T, nvimPath string, editor *fakeAgentProcess, updateEdit string) {
	t.Helper()
	editor.onWrite = func(data []byte) {
		match := nvimSyncAckPattern.FindSubmatch(data)
		if match == nil {
			return
		}
		nonce := string(match[1])
		if updateEdit != "" {
			_ = os.WriteFile(nvimPath, []byte(updateEdit), 0o600)
		}
		_ = os.WriteFile(nvimSyncAckPath(nvimPath, nonce), []byte("OK\n"), 0o600)
	}
}

// failNvimSync makes the fake editor report a write failure (for example a
// read-only file) through the ack sidecar, without touching edit.md.
func failNvimSync(t *testing.T, nvimPath string, editor *fakeAgentProcess, reason string) {
	t.Helper()
	editor.onWrite = func(data []byte) {
		match := nvimSyncAckPattern.FindSubmatch(data)
		if match == nil {
			return
		}
		_ = os.WriteFile(nvimSyncAckPath(nvimPath, string(match[1])), []byte("FAIL: "+reason+"\n"), 0o600)
	}
}

// ackNvimSyncAfter makes the fake editor acknowledge the write only after a
// delay, modelling a slow editor that still completes inside the timeout.
func ackNvimSyncAfter(nvimPath string, editor *fakeAgentProcess, updateEdit string, delay time.Duration) {
	editor.onWrite = func(data []byte) {
		match := nvimSyncAckPattern.FindSubmatch(data)
		if match == nil {
			return
		}
		nonce := string(match[1])
		go func() {
			time.Sleep(delay)
			if updateEdit != "" {
				_ = os.WriteFile(nvimPath, []byte(updateEdit), 0o600)
			}
			_ = os.WriteFile(nvimSyncAckPath(nvimPath, nonce), []byte("OK\n"), 0o600)
		}()
	}
}

func TestAgentEditorFallbackWhenNvimMissing(t *testing.T) {
	dir := t.TempDir()
	note := writeNote(t, dir, "alpha.md", "# Alpha\nBody stays.\n")
	m, starter := newAgentEditorTestModel(t, note, false)
	openAgentKey(t, m)
	if m.agent == nil {
		t.Fatalf("agent panel did not open: %q", m.message)
	}
	defer m.stopAllAgentRuntimes()

	press(m, tea.KeyPressMsg{Code: 'e', Mod: tea.ModCtrl})
	if m.nvimLive(m.agent) {
		t.Fatal("Neovim started despite being unavailable")
	}
	if starter.StartCount() != 1 {
		t.Fatalf("process starts = %d, want only the provider", starter.StartCount())
	}
	if !strings.Contains(m.agent.nvimNote, "not installed") {
		t.Fatalf("nvimNote = %q, want the unavailable reason", m.agent.nvimNote)
	}
	view := m.renderAgent()
	if !strings.Contains(view, "not installed") {
		t.Fatalf("render missing the fallback hint: %q", view)
	}
}

func TestAgentEditorEditsPollIntoCrowDraft(t *testing.T) {
	dir := t.TempDir()
	note := writeNote(t, dir, "alpha.md", "# Alpha\nOriginal.\n")
	m, starter := newAgentEditorTestModel(t, note, true)
	openAgentKey(t, m)
	if m.agent == nil {
		t.Fatalf("agent panel did not open: %q", m.message)
	}
	defer m.stopAllAgentRuntimes()

	press(m, tea.KeyPressMsg{Code: 'e', Mod: tea.ModCtrl})
	if !m.nvimLive(m.agent) {
		t.Fatalf("Neovim did not start: %q", m.agent.nvimNote)
	}
	if starter.StartCount() != 2 {
		t.Fatalf("process starts = %d, want provider + Neovim", starter.StartCount())
	}
	if m.agent.nvimPath == "" {
		t.Fatal("no editor file path was prepared")
	}
	if launch := starter.StartAt(1); launch.Executable != "nvim" {
		t.Fatalf("second start executable = %q, want nvim", launch.Executable)
	}

	// Simulate a Neovim :w by writing the editor file directly.
	if err := os.WriteFile(m.agent.nvimPath, []byte("# Alpha\nEdited in Neovim.\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	m.pollAgentNvim(m.agent)
	if !strings.Contains(m.agent.draft, "Edited in Neovim.") {
		t.Fatalf("the editor change was not merged into the draft: %q", m.agent.draft)
	}
	if got := readFile(t, note); got != "# Alpha\nOriginal.\n" {
		t.Fatalf("the source note changed before Save: %q", got)
	}

	ackNvimSync(t, m.agent.nvimPath, starter.ProcessAt(1), "")
	press(m, tea.KeyPressMsg{Code: 's', Mod: tea.ModCtrl})
	if got := readFile(t, note); got != "# Alpha\nEdited in Neovim.\n" {
		t.Fatalf("explicit Save after an editor change = %q", got)
	}
}

func TestAgentEditorFocusForwardsKeysToNvim(t *testing.T) {
	dir := t.TempDir()
	note := writeNote(t, dir, "alpha.md", "# Alpha\nBody.\n")
	m, starter := newAgentEditorTestModel(t, note, true)
	openAgentKey(t, m)
	if m.agent == nil {
		t.Fatalf("agent panel did not open: %q", m.message)
	}
	defer m.stopAllAgentRuntimes()

	press(m, tea.KeyPressMsg{Code: 'e', Mod: tea.ModCtrl})
	if !m.nvimLive(m.agent) {
		t.Fatalf("Neovim did not start: %q", m.agent.nvimNote)
	}
	press(m, tea.KeyPressMsg{Code: tea.KeyTab})
	if m.agent.focus != agentFocusDraft {
		t.Fatalf("focus = %v, want the editor pane", m.agent.focus)
	}

	press(m, tea.KeyPressMsg{Code: 'x', Text: "x"})
	editor := starter.ProcessAt(1)
	if !strings.Contains(editor.Written(), "x") {
		t.Fatalf("the editor did not receive the typed key: %q", editor.Written())
	}

	// Escape belongs to Neovim (return to normal mode), not the panel.
	press(m, tea.KeyPressMsg{Code: tea.KeyEscape})
	if m.mode != ModeAgent || m.agent == nil {
		t.Fatal("Escape closed the panel while Neovim owned focus")
	}
	if !strings.Contains(editor.Written(), "\x1b") {
		t.Fatalf("Escape was not forwarded to Neovim: %q", editor.Written())
	}
}

func TestAgentEditorAndProviderMergeCoexist(t *testing.T) {
	dir := t.TempDir()
	note := writeNote(t, dir, "alpha.md", "# Alpha\nOriginal.\n")
	m, _ := newAgentEditorTestModel(t, note, true)
	openAgentKey(t, m)
	if m.agent == nil {
		t.Fatalf("agent panel did not open: %q", m.message)
	}
	defer m.stopAllAgentRuntimes()

	press(m, tea.KeyPressMsg{Code: 'e', Mod: tea.ModCtrl})
	if !m.nvimLive(m.agent) {
		t.Fatalf("Neovim did not start: %q", m.agent.nvimNote)
	}

	// Non-overlapping edits: the provider changes the title, Neovim changes the
	// body. Both must apply without either one being lost.
	if err := os.WriteFile(m.agent.draftPath, []byte("# Alpha (p)\nOriginal.\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(m.agent.nvimPath, []byte("# Alpha\nOriginal. (n)\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	m.pollAgentNvim(m.agent)
	m.pollAgentDraft(m.agent)

	if !strings.Contains(m.agent.draft, "# Alpha (p)") {
		t.Fatalf("the provider edit was lost: %q", m.agent.draft)
	}
	if !strings.Contains(m.agent.draft, "Original. (n)") {
		t.Fatalf("the Neovim edit was lost: %q", m.agent.draft)
	}
	if got := readFile(t, note); got != "# Alpha\nOriginal.\n" {
		t.Fatalf("the source note changed before Save: %q", got)
	}
}

func TestAgentEditorOverlappingEditBecomesAConflictNotALoss(t *testing.T) {
	dir := t.TempDir()
	note := writeNote(t, dir, "alpha.md", "# Alpha\nOriginal.\n")
	m, _ := newAgentEditorTestModel(t, note, true)
	openAgentKey(t, m)
	if m.agent == nil {
		t.Fatalf("agent panel did not open: %q", m.message)
	}
	defer m.stopAllAgentRuntimes()

	press(m, tea.KeyPressMsg{Code: 'e', Mod: tea.ModCtrl})
	if !m.nvimLive(m.agent) {
		t.Fatalf("Neovim did not start: %q", m.agent.nvimNote)
	}

	// Both writers append a different line at the same spot. The second writer's
	// text must be kept as a conflict, never silently dropped.
	if err := os.WriteFile(m.agent.draftPath, []byte("# Alpha\nOriginal.\nProvider.\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(m.agent.nvimPath, []byte("# Alpha\nOriginal.\nNvim.\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	m.pollAgentNvim(m.agent)
	m.pollAgentDraft(m.agent)

	found := func(text string) bool {
		if strings.Contains(m.agent.draft, text) {
			return true
		}
		for _, conflict := range m.agent.conflicts {
			if strings.Contains(conflict.ProposedText, text) {
				return true
			}
		}
		return false
	}
	if !found("Nvim.") {
		t.Fatalf("the Neovim edit was dropped (draft=%q conflicts=%+v)", m.agent.draft, m.agent.conflicts)
	}
	if !found("Provider.") {
		t.Fatalf("the provider edit was dropped (draft=%q conflicts=%+v)", m.agent.draft, m.agent.conflicts)
	}
	if got := readFile(t, note); got != "# Alpha\nOriginal.\n" {
		t.Fatalf("the source note changed before Save: %q", got)
	}
}

func TestAgentRenderShowsCursorOnFocusedTerminal(t *testing.T) {
	dir := t.TempDir()
	note := writeNote(t, dir, "alpha.md", "# Alpha\nBody.\n")
	m, starter := newAgentEditorTestModel(t, note, true)
	openAgentKey(t, m)
	if m.agent == nil {
		t.Fatalf("agent panel did not open: %q", m.message)
	}
	defer m.stopAllAgentRuntimes()

	readyAgent(t, m, starter.ProcessAt(0))
	if !strings.Contains(m.renderAgent(), "▌") {
		t.Fatalf("the focused terminal pane shows no cursor: %q", m.renderAgent())
	}

	press(m, tea.KeyPressMsg{Code: tea.KeyTab})
	view := m.renderAgent()
	if strings.Contains(view, "▌") {
		t.Fatalf("the terminal cursor stayed after focus moved away: %q", view)
	}
	if !strings.Contains(view, "Focus: DRAFT") {
		t.Fatalf("the focus cue did not follow the editor pane: %q", view)
	}
}

func TestAgentSplitStacksAtNarrowWidth(t *testing.T) {
	dir := t.TempDir()
	note := writeNote(t, dir, "alpha.md", "# Alpha\nBody.\n")
	m, starter := newAgentEditorTestModel(t, note, true)
	m.Update(tea.WindowSizeMsg{Width: 40, Height: 24})
	openAgentKey(t, m)
	if m.agent == nil {
		t.Fatalf("agent panel did not open: %q", m.message)
	}
	defer m.stopAllAgentRuntimes()

	readyAgent(t, m, starter.ProcessAt(0))
	view := m.renderAgent()
	if !strings.Contains(view, "TERMINAL") || !strings.Contains(view, "DRAFT") {
		t.Fatalf("narrow split is missing a pane label:\n%s", view)
	}

	// Toggling the embedded Neovim and rendering at narrow width must not crash.
	press(m, tea.KeyPressMsg{Code: 'e', Mod: tea.ModCtrl})
	_ = m.renderAgent()
}

func TestAgentTabReachesNvimWhenFocused(t *testing.T) {
	dir := t.TempDir()
	note := writeNote(t, dir, "alpha.md", "# Alpha\nBody.\n")
	m, starter := newAgentEditorTestModel(t, note, true)
	openAgentKey(t, m)
	if m.agent == nil {
		t.Fatalf("agent panel did not open: %q", m.message)
	}
	defer m.stopAllAgentRuntimes()

	press(m, tea.KeyPressMsg{Code: 'e', Mod: tea.ModCtrl})
	if !m.nvimLive(m.agent) {
		t.Fatalf("Neovim did not start: %q", m.agent.nvimNote)
	}
	press(m, tea.KeyPressMsg{Code: tea.KeyTab})
	if m.agent.focus != agentFocusDraft {
		t.Fatalf("focus = %v, want the editor pane", m.agent.focus)
	}

	editor := starter.ProcessAt(1)
	// Tab must reach Neovim for normal editing, not yank focus back.
	press(m, tea.KeyPressMsg{Code: tea.KeyTab})
	if m.agent.focus != agentFocusDraft {
		t.Fatal("Tab moved focus away from Neovim instead of reaching the editor")
	}
	if !strings.Contains(editor.Written(), "\t") {
		t.Fatalf("Tab was not forwarded to Neovim: %q", editor.Written())
	}

	// ctrl+g still returns focus to the terminal.
	press(m, tea.KeyPressMsg{Code: 'g', Mod: tea.ModCtrl})
	if m.agent.focus != agentFocusTerminal {
		t.Fatalf("ctrl+g did not return focus to the terminal: %v", m.agent.focus)
	}
}

func TestAgentSaveFlushesUnwrittenNvimBuffer(t *testing.T) {
	dir := t.TempDir()
	note := writeNote(t, dir, "alpha.md", "# Alpha\nOriginal.\n")
	m, starter := newAgentEditorTestModel(t, note, true)
	openAgentKey(t, m)
	if m.agent == nil {
		t.Fatalf("agent panel did not open: %q", m.message)
	}
	defer m.stopAllAgentRuntimes()

	press(m, tea.KeyPressMsg{Code: 'e', Mod: tea.ModCtrl})
	if !m.nvimLive(m.agent) {
		t.Fatalf("Neovim did not start: %q", m.agent.nvimNote)
	}
	// The user typed in Neovim but did not :w; the buffer is only written back
	// to edit.md when Neovim receives Crow's forced-write command.
	editor := starter.ProcessAt(1)
	ackNvimSync(t, m.agent.nvimPath, editor, "# Alpha\nNvim unsaved edit.\n")

	press(m, tea.KeyPressMsg{Code: 's', Mod: tea.ModCtrl})
	if got := readFile(t, note); got != "# Alpha\nNvim unsaved edit.\n" {
		t.Fatalf("explicit Save after an unwritten Neovim edit = %q", got)
	}
	if !strings.Contains(editor.Written(), "silent! write") {
		t.Fatalf("ctrl+s did not force Neovim to write its buffer: %q", editor.Written())
	}
}

func TestAgentTeardownFlushesUnwrittenNvimBuffer(t *testing.T) {
	dir := t.TempDir()
	note := writeNote(t, dir, "alpha.md", "# Alpha\nOriginal.\n")
	m, starter := newAgentEditorTestModel(t, note, true)
	openAgentKey(t, m)
	if m.agent == nil {
		t.Fatalf("agent panel did not open: %q", m.message)
	}

	press(m, tea.KeyPressMsg{Code: 'e', Mod: tea.ModCtrl})
	if !m.nvimLive(m.agent) {
		t.Fatalf("Neovim did not start: %q", m.agent.nvimNote)
	}
	editor := starter.ProcessAt(1)
	ackNvimSync(t, m.agent.nvimPath, editor, "# Alpha\nNvim teardown edit.\n")
	target := m.agent.spec.Target

	m.stopAgentRuntimesForTargetPreservingDraft(target)
	if !strings.Contains(editor.Written(), "silent! write") {
		t.Fatalf("teardown did not force Neovim to write its buffer: %q", editor.Written())
	}
	if !editor.closed {
		t.Fatal("teardown left the Neovim process running")
	}
	record := m.ws.AgentState.Draft(target)
	if record == nil {
		t.Fatal("teardown lost the unwritten Neovim edit")
	}
	if got := readFile(t, note); got != "# Alpha\nOriginal.\n" {
		t.Fatalf("teardown changed the source note: %q", got)
	}
}

func TestAgentProviderMergeRefreshesTheEditor(t *testing.T) {
	dir := t.TempDir()
	note := writeNote(t, dir, "alpha.md", "# Alpha\nOriginal.\n")
	m, starter := newAgentEditorTestModel(t, note, true)
	openAgentKey(t, m)
	if m.agent == nil {
		t.Fatalf("agent panel did not open: %q", m.message)
	}
	defer m.stopAllAgentRuntimes()

	press(m, tea.KeyPressMsg{Code: 'e', Mod: tea.ModCtrl})
	if !m.nvimLive(m.agent) {
		t.Fatalf("Neovim did not start: %q", m.agent.nvimNote)
	}

	// The provider edits draft.md; its change merges into the Crow draft and
	// must be reflected in the editor file (and reloaded into Neovim).
	if err := os.WriteFile(m.agent.draftPath, []byte("# Alpha\nProvider edit.\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	m.pollAgentDraft(m.agent)
	ackNvimSync(t, m.agent.nvimPath, starter.ProcessAt(1), "")
	m.refreshAgentNvim(m.agent)

	if !strings.Contains(m.agent.draft, "Provider edit.") {
		t.Fatalf("the provider edit was not merged into the draft: %q", m.agent.draft)
	}
	if got := readFile(t, m.agent.nvimPath); !strings.Contains(got, "Provider edit.") {
		t.Fatalf("the merged draft was not written back to the editor file: %q", got)
	}
	editor := starter.ProcessAt(1)
	if !strings.Contains(editor.Written(), ":e!") {
		t.Fatalf("the editor was not told to reload after the provider merge: %q", editor.Written())
	}
	if got := readFile(t, note); got != "# Alpha\nOriginal.\n" {
		t.Fatalf("the provider merge changed the source note: %q", got)
	}
}

func TestAgentRemovalFlushesNvimBeforeStopping(t *testing.T) {
	dir := t.TempDir()
	note := writeNote(t, dir, "alpha.md", "# Alpha\nOriginal.\n")
	m, starter := newAgentEditorTestModel(t, note, true)
	openAgentKey(t, m)
	if m.agent == nil {
		t.Fatalf("agent panel did not open: %q", m.message)
	}

	press(m, tea.KeyPressMsg{Code: 'e', Mod: tea.ModCtrl})
	if !m.nvimLive(m.agent) {
		t.Fatalf("Neovim did not start: %q", m.agent.nvimNote)
	}
	editor := starter.ProcessAt(1)
	target := m.agent.spec.Target
	ackNvimSync(t, m.agent.nvimPath, editor, "# Alpha\nNvim removal edit.\n")

	m.stopAgentRuntimesForTarget(target)
	if !editor.closed {
		t.Fatal("removal left the Neovim process running")
	}
	if !strings.Contains(editor.Written(), "silent! write") {
		t.Fatalf("removal did not flush the editor before stopping: %q", editor.Written())
	}
	record := m.ws.AgentState.Draft(target)
	if record == nil {
		t.Fatal("removal lost the flushed Neovim edit")
	}
	if got := readFile(t, note); got != "# Alpha\nOriginal.\n" {
		t.Fatalf("removal changed the source note: %q", got)
	}
	_ = record
}

func TestAgentFlushWaitsForCompleteNvimAcknowledgement(t *testing.T) {
	dir := t.TempDir()
	note := writeNote(t, dir, "alpha.md", "# Alpha\nOriginal.\n")
	m, starter := newAgentEditorTestModel(t, note, true)
	openAgentKey(t, m)
	if m.agent == nil {
		t.Fatalf("agent panel did not open: %q", m.message)
	}
	defer m.stopAllAgentRuntimes()

	press(m, tea.KeyPressMsg{Code: 'e', Mod: tea.ModCtrl})
	if !m.nvimLive(m.agent) {
		t.Fatalf("Neovim did not start: %q", m.agent.nvimNote)
	}
	runtime := m.agent
	editor := starter.ProcessAt(1)
	editor.onWrite = func(data []byte) {
		match := nvimSyncAckPattern.FindSubmatch(data)
		if match == nil {
			return
		}
		_ = os.WriteFile(runtime.nvimPath, []byte("# Alpha\nPartially acknowledged edit.\n"), 0o600)
		ackPath := nvimSyncAckPath(runtime.nvimPath, string(match[1]))
		// A direct file write exposes the path before its bytes are complete.
		// The flusher must wait for a complete acknowledgment line rather than
		// treating the empty/partial observation as a write failure.
		_ = os.WriteFile(ackPath, []byte(""), 0o600)
		go func() {
			time.Sleep(40 * time.Millisecond)
			_ = os.WriteFile(ackPath, []byte("OK\n"), 0o600)
		}()
	}

	if !m.flushAgentNvim(runtime) {
		t.Fatalf("flush rejected an acknowledgement that was still being written: %q", runtime.nvimNote)
	}
	if !strings.Contains(runtime.draft, "Partially acknowledged edit.") {
		t.Fatalf("confirmed draft = %q", runtime.draft)
	}
	if got := readFile(t, note); got != "# Alpha\nOriginal.\n" {
		t.Fatalf("flush changed the source note: %q", got)
	}
}

// setNvimSyncTimeout shrinks the editor-write confirmation deadline for a test
// and restores it afterwards.
func setNvimSyncTimeout(t *testing.T, d time.Duration) {
	t.Helper()
	previous := nvimSyncTimeout
	nvimSyncTimeout = d
	t.Cleanup(func() { nvimSyncTimeout = previous })
}

func TestAgentSaveFailsClosedWhenNvimSyncUnconfirmed(t *testing.T) {
	dir := t.TempDir()
	note := writeNote(t, dir, "alpha.md", "# Alpha\nOriginal.\n")
	m, starter := newAgentEditorTestModel(t, note, true)
	openAgentKey(t, m)
	if m.agent == nil {
		t.Fatalf("agent panel did not open: %q", m.message)
	}
	defer m.stopAllAgentRuntimes()

	press(m, tea.KeyPressMsg{Code: 'e', Mod: tea.ModCtrl})
	if !m.nvimLive(m.agent) {
		t.Fatalf("Neovim did not start: %q", m.agent.nvimNote)
	}
	_ = starter.ProcessAt(1)
	// No ack is ever written: the editor never confirms the write (it could be
	// in a modal prompt, hung, or in command mode). Save must fail closed.
	setNvimSyncTimeout(t, 30*time.Millisecond)
	press(m, tea.KeyPressMsg{Code: 's', Mod: tea.ModCtrl})
	if got := readFile(t, note); got != "# Alpha\nOriginal.\n" {
		t.Fatalf("an unconfirmed editor write still saved the note: %q", got)
	}
	if !strings.Contains(m.agent.status, "blocked") {
		t.Fatalf("status = %q, want the save to be blocked", m.agent.status)
	}
}

func TestAgentSaveFailsClosedOnNvimWriteFailure(t *testing.T) {
	dir := t.TempDir()
	note := writeNote(t, dir, "alpha.md", "# Alpha\nOriginal.\n")
	m, starter := newAgentEditorTestModel(t, note, true)
	openAgentKey(t, m)
	if m.agent == nil {
		t.Fatalf("agent panel did not open: %q", m.message)
	}
	defer m.stopAllAgentRuntimes()

	press(m, tea.KeyPressMsg{Code: 'e', Mod: tea.ModCtrl})
	if !m.nvimLive(m.agent) {
		t.Fatalf("Neovim did not start: %q", m.agent.nvimNote)
	}
	editor := starter.ProcessAt(1)
	failNvimSync(t, m.agent.nvimPath, editor, "E45: 'readonly' option is set")

	press(m, tea.KeyPressMsg{Code: 's', Mod: tea.ModCtrl})
	if got := readFile(t, note); got != "# Alpha\nOriginal.\n" {
		t.Fatalf("a failed editor write still saved the note: %q", got)
	}
	if !strings.Contains(m.agent.nvimNote, "could not write") {
		t.Fatalf("nvimNote = %q, want a write-failure note", m.agent.nvimNote)
	}
}

func TestAgentToggleKeepsNvimAliveWhenSyncUnconfirmed(t *testing.T) {
	dir := t.TempDir()
	note := writeNote(t, dir, "alpha.md", "# Alpha\nOriginal.\n")
	m, starter := newAgentEditorTestModel(t, note, true)
	openAgentKey(t, m)
	if m.agent == nil {
		t.Fatalf("agent panel did not open: %q", m.message)
	}

	press(m, tea.KeyPressMsg{Code: 'e', Mod: tea.ModCtrl})
	if !m.nvimLive(m.agent) {
		t.Fatalf("Neovim did not start: %q", m.agent.nvimNote)
	}
	editor := starter.ProcessAt(1)
	setNvimSyncTimeout(t, 30*time.Millisecond)

	press(m, tea.KeyPressMsg{Code: 'e', Mod: tea.ModCtrl}) // toggle off
	if editor.closed {
		t.Fatal("toggling off killed the editor despite an unconfirmed write")
	}
	if !m.nvimLive(m.agent) {
		t.Fatal("toggling off discarded the live editor despite an unconfirmed write")
	}
}

func TestAgentTeardownKeepsNvimAliveWhenSyncUnconfirmed(t *testing.T) {
	dir := t.TempDir()
	note := writeNote(t, dir, "alpha.md", "# Alpha\nOriginal.\n")
	m, starter := newAgentEditorTestModel(t, note, true)
	openAgentKey(t, m)
	if m.agent == nil {
		t.Fatalf("agent panel did not open: %q", m.message)
	}

	press(m, tea.KeyPressMsg{Code: 'e', Mod: tea.ModCtrl})
	if !m.nvimLive(m.agent) {
		t.Fatalf("Neovim did not start: %q", m.agent.nvimNote)
	}
	editor := starter.ProcessAt(1)
	setNvimSyncTimeout(t, 30*time.Millisecond)
	target := m.agent.spec.Target

	m.stopAgentRuntimesForTargetPreservingDraft(target)
	if editor.closed {
		t.Fatal("teardown killed the editor despite an unconfirmed write")
	}
	if got := readFile(t, note); got != "# Alpha\nOriginal.\n" {
		t.Fatalf("teardown changed the source note: %q", got)
	}
}

func TestAgentProviderMergeDoesNotReloadWhenSyncUnconfirmed(t *testing.T) {
	dir := t.TempDir()
	note := writeNote(t, dir, "alpha.md", "# Alpha\nOriginal.\n")
	m, starter := newAgentEditorTestModel(t, note, true)
	openAgentKey(t, m)
	if m.agent == nil {
		t.Fatalf("agent panel did not open: %q", m.message)
	}
	defer m.stopAllAgentRuntimes()

	press(m, tea.KeyPressMsg{Code: 'e', Mod: tea.ModCtrl})
	if !m.nvimLive(m.agent) {
		t.Fatalf("Neovim did not start: %q", m.agent.nvimNote)
	}
	editor := starter.ProcessAt(1)
	if err := os.WriteFile(m.agent.draftPath, []byte("# Alpha\nProvider edit.\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	m.pollAgentDraft(m.agent)
	setNvimSyncTimeout(t, 30*time.Millisecond)
	m.refreshAgentNvim(m.agent)

	if got := readFile(t, m.agent.nvimPath); got != "# Alpha\nOriginal.\n" {
		t.Fatalf("the editor file was overwritten despite an unconfirmed write: %q", got)
	}
	if strings.Contains(editor.Written(), ":e!") {
		t.Fatalf("the editor was told to reload despite an unconfirmed write: %q", editor.Written())
	}
}

func TestAgentNvimSyncSlowEditorStillConfirms(t *testing.T) {
	dir := t.TempDir()
	note := writeNote(t, dir, "alpha.md", "# Alpha\nOriginal.\n")
	m, starter := newAgentEditorTestModel(t, note, true)
	openAgentKey(t, m)
	if m.agent == nil {
		t.Fatalf("agent panel did not open: %q", m.message)
	}
	defer m.stopAllAgentRuntimes()

	press(m, tea.KeyPressMsg{Code: 'e', Mod: tea.ModCtrl})
	if !m.nvimLive(m.agent) {
		t.Fatalf("Neovim did not start: %q", m.agent.nvimNote)
	}
	editor := starter.ProcessAt(1)
	// The write lands after a delay but still inside the confirmation window.
	ackNvimSyncAfter(m.agent.nvimPath, editor, "# Alpha\nSlow editor edit.\n", 40*time.Millisecond)

	press(m, tea.KeyPressMsg{Code: 's', Mod: tea.ModCtrl})
	if got := readFile(t, note); got != "# Alpha\nSlow editor edit.\n" {
		t.Fatalf("a slow-but-confirmed editor write was not saved: %q", got)
	}
}

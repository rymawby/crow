package ui

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"
)

func stopRealNvimForTest(runtime *agentRuntime) {
	if runtime == nil || runtime.nvim == nil {
		return
	}
	if runtime.nvim.State().Live() {
		_, _ = runtime.nvim.Write([]byte("\x1b:qa!\r"))
		deadline := time.Now().Add(time.Second)
		for time.Now().Before(deadline) && runtime.nvim.State().Live() {
			time.Sleep(10 * time.Millisecond)
		}
	}
	runtime.nvim.Stop()
	runtime.nvim = nil
}

func typeIntoRealNvim(t *testing.T, m *Model, parts ...string) {
	t.Helper()
	for _, part := range parts {
		if _, err := m.agent.nvim.Write([]byte(part)); err != nil {
			t.Fatalf("writing %q to nvim: %v", part, err)
		}
		time.Sleep(60 * time.Millisecond)
	}
}

func TestEmbeddedNvimSessionSwitchFlushesInARealPTY(t *testing.T) {
	dir := t.TempDir()
	note := writeNote(t, dir, "alpha.md", "# Alpha\nOriginal.\n")
	m := realNvimPTYTestModel(t, note)
	runtime := m.agent
	target := runtime.spec.Target
	typeIntoRealNvim(t, m, "i", "switch edit", "\x1b")

	press(m, tea.KeyPressMsg{Code: 'n', Mod: tea.ModCtrl})

	if m.agent == nil || m.agent == runtime {
		t.Fatalf("session switch did not start a replacement session: message=%q status=%q nvimNote=%q", m.message, runtime.status, runtime.nvimNote)
	}
	if runtime.nvim != nil && m.nvimLive(runtime) {
		t.Fatal("session switch left the old Neovim running")
	}
	if !strings.Contains(m.agent.draft, "switch edit") {
		t.Fatalf("the flushed Neovim edit was not carried into the new session: %q status=%q note=%q", m.agent.draft, m.agent.status, runtime.nvimNote)
	}
	if got := readFile(t, note); got != "# Alpha\nOriginal.\n" {
		t.Fatalf("session switch changed the source note: %q", got)
	}
	if sessions := m.ws.AgentState.Sessions(target); len(sessions) != 2 {
		t.Fatalf("session history = %d, want the original and replacement", len(sessions))
	}
}

func TestEmbeddedNvimQuitFlushesInARealPTY(t *testing.T) {
	dir := t.TempDir()
	note := writeNote(t, dir, "alpha.md", "# Alpha\nOriginal.\n")
	m := realNvimPTYTestModel(t, note)
	runtime := m.agent
	target := runtime.spec.Target
	typeIntoRealNvim(t, m, "i", "quit edit", "\x1b")

	press(m, tea.KeyPressMsg{Code: 'c', Mod: tea.ModCtrl})
	if m.mode == ModeConfirm {
		press(m, tea.KeyPressMsg{Code: tea.KeyEnter})
	}
	if !m.quit {
		t.Fatalf("quit did not complete after flushing Neovim: message=%q status=%q note=%q", m.message, runtime.status, runtime.nvimNote)
	}
	if runtime.nvim != nil && m.nvimLive(runtime) {
		t.Fatal("quit left Neovim running")
	}
	if got := readFile(t, note); got != "# Alpha\nOriginal.\n" {
		t.Fatalf("quit wrote the source note: %q", got)
	}
	record := m.ws.AgentState.Draft(target)
	if record == nil {
		t.Fatal("quit lost the flushed Neovim edit")
	}
	data, err := os.ReadFile(record.Path)
	if err != nil || !strings.Contains(string(data), "quit edit") {
		t.Fatalf("durable draft after quit = %q err=%v", string(data), err)
	}
}

func TestEmbeddedNvimQuitFailsClosedOnReadonlyInARealPTY(t *testing.T) {
	dir := t.TempDir()
	note := writeNote(t, dir, "alpha.md", "# Alpha\nOriginal.\n")
	m := realNvimPTYTestModel(t, note)
	runtime := m.agent
	typeIntoRealNvim(t, m, "i", "unsaved readonly quit", "\x1b")
	if err := os.Chmod(runtime.nvimPath, 0o444); err != nil {
		t.Fatal(err)
	}
	defer func() {
		_ = os.Chmod(runtime.nvimPath, 0o600)
		stopRealNvimForTest(runtime)
		if runtime.host != nil {
			runtime.host.Stop()
		}
	}()

	press(m, tea.KeyPressMsg{Code: 'c', Mod: tea.ModCtrl})
	if m.mode == ModeConfirm {
		press(m, tea.KeyPressMsg{Code: tea.KeyEnter})
	}
	if m.quit {
		t.Fatal("quit proceeded despite an unconfirmed real Neovim write")
	}
	if m.agent != runtime || m.agentRuntimes[runtime.record.ID] != runtime {
		t.Fatal("the runtime became unreachable after a failed real-PTY quit")
	}
	if !m.nvimLive(runtime) {
		t.Fatal("failed quit killed the real Neovim editor")
	}
	if got := readFile(t, note); got != "# Alpha\nOriginal.\n" {
		t.Fatalf("failed quit changed the source note: %q", got)
	}
	if !strings.Contains(strings.ToLower(m.message+runtime.status+runtime.nvimNote), "could not write") &&
		!strings.Contains(strings.ToLower(m.message+runtime.status+runtime.nvimNote), "kept") {
		t.Fatalf("failed quit did not inform the user: message=%q status=%q note=%q", m.message, runtime.status, runtime.nvimNote)
	}
}

func TestEmbeddedNvimSyncDoesNotWriteAnotherBufferInARealPTY(t *testing.T) {
	dir := t.TempDir()
	note := writeNote(t, dir, "alpha.md", "# Alpha\nOriginal.\n")
	otherDir := t.TempDir()
	otherPath := writeNote(t, otherDir, "other.md", "# Other\nOther body.\n")
	m := realNvimPTYTestModel(t, note)
	runtime := m.agent
	setNvimSyncTimeout(t, 500*time.Millisecond)
	defer func() {
		stopRealNvimForTest(runtime)
		if runtime.host != nil {
			runtime.host.Stop()
		}
	}()

	typeIntoRealNvim(t, m, "\x1b:e "+otherPath+"\r")
	waitForNvimRender(t, m, "Other body.")
	typeIntoRealNvim(t, m, "i", " changed other", "\x1b")

	press(m, tea.KeyPressMsg{Code: 's', Mod: tea.ModCtrl})

	if got := readFile(t, otherPath); got != "# Other\nOther body.\n" {
		t.Fatalf("sync wrote a different current buffer: %q", got)
	}
	if got := readFile(t, note); got != "# Alpha\nOriginal.\n" {
		t.Fatalf("sync wrote the source note: %q", got)
	}
	if !m.nvimLive(runtime) {
		t.Fatal("failed sync killed the editor")
	}
	if !strings.Contains(strings.ToLower(runtime.status), "blocked") {
		t.Fatalf("status = %q, want the save blocked", runtime.status)
	}
	entries, err := os.ReadDir(otherDir)
	if err != nil {
		t.Fatal(err)
	}
	for _, entry := range entries {
		if strings.Contains(entry.Name(), ".sync-") {
			t.Fatalf("sync left an acknowledgment next to the wrong buffer: %s", filepath.Join(otherDir, entry.Name()))
		}
	}
}

func TestEmbeddedNvimExitedEditorFailsClosedInARealPTY(t *testing.T) {
	dir := t.TempDir()
	note := writeNote(t, dir, "alpha.md", "# Alpha\nOriginal.\n")
	m := realNvimPTYTestModel(t, note)
	runtime := m.agent
	defer func() {
		stopRealNvimForTest(runtime)
		if runtime.host != nil {
			runtime.host.Stop()
		}
	}()
	typeIntoRealNvim(t, m, "i", "unsaved before exit", "\x1b")
	typeIntoRealNvim(t, m, ":qa!\r")
	eventuallyUI(t, func() bool {
		m.pollAgents()
		return !m.nvimLive(runtime)
	}, "real nvim never exited")
	if !strings.Contains(runtime.nvimNote, "exited") {
		t.Fatalf("nvimNote = %q, want exited warning", runtime.nvimNote)
	}

	press(m, tea.KeyPressMsg{Code: 'c', Mod: tea.ModCtrl})
	if m.mode == ModeConfirm {
		press(m, tea.KeyPressMsg{Code: tea.KeyEnter})
	}
	if m.quit {
		t.Fatal("quit proceeded after the editor exited without confirming its buffer")
	}
	if m.agent != runtime || m.agentRuntimes[runtime.record.ID] != runtime {
		t.Fatal("the runtime became unreachable after the editor exited")
	}
	if got := readFile(t, note); got != "# Alpha\nOriginal.\n" {
		t.Fatalf("failed quit changed the source note: %q", got)
	}
}

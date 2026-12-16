package ui

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"

	"crow/tui/internal/agents"
)

// TestEmbeddedNvimEditsInARealPTY drives a real nvim process inside the agent
// panel's editor pane and confirms its :w is polled into the Crow draft and
// ctrl+s writes only the selected note. It uses an isolated XDG config so the
// run is deterministic regardless of the developer's plugin setup, and skips
// when nvim is not installed.
func TestEmbeddedNvimEditsInARealPTY(t *testing.T) {
	if _, err := exec.LookPath("nvim"); err != nil {
		t.Skip("nvim is not installed; skipping the real-editor PTY check")
	}
	config := t.TempDir()
	for _, key := range []string{"XDG_CONFIG_HOME", "XDG_DATA_HOME", "XDG_STATE_HOME", "XDG_CACHE_HOME"} {
		t.Setenv(key, config)
	}
	// Neovim's TUI depends on terminfo capabilities; the test process may run
	// under TERM=dumb/vt100 (for example a non-interactive verifier), where
	// Neovim emits non-cursor-addressed output the emulator cannot reconstruct.
	t.Setenv("TERM", "xterm-256color")
	if err := os.MkdirAll(filepath.Join(config, "nvim"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(config, "nvim", "init.lua"), []byte("vim.opt.mouse = ''\n"), 0o600); err != nil {
		t.Fatal(err)
	}

	dir := t.TempDir()
	note := writeNote(t, dir, "alpha.md", "# Alpha\nOriginal.\n")
	probeStaging := filepath.Join(t.TempDir(), "probe-staging")
	if err := os.MkdirAll(probeStaging, 0o700); err != nil {
		t.Fatal(err)
	}
	probe := agents.PlanIsolation(agents.IsolationRequest{
		Originals:   []string{note},
		WritableDir: probeStaging,
		ProfilePath: filepath.Join(probeStaging, "isolation.sb"),
	}, agents.DefaultIsolationEnv())
	if !probe.Enforced {
		t.Skipf("this host cannot enforce agent process isolation: %s", probe.Reason)
	}

	m := newLegacyTestModel(t, Options{
		Paths:                 []string{note},
		AgentStarter:          agents.PTYStarter{},
		AgentExecutable:       func(string) bool { return true },
		AgentIsolationEnv:     testAgentIsolationEnv(),
		AgentEditorExecutable: func(name string) bool { return name == "nvim" },
		AgentLauncher:         launchUIAgentPTYFixture,
	})
	openAgentKey(t, m)
	if m.agent == nil {
		t.Fatalf("agent panel did not open: %q", m.message)
	}
	defer m.stopAllAgentRuntimes()

	press(m, tea.KeyPressMsg{Code: 'e', Mod: tea.ModCtrl})
	if !m.nvimLive(m.agent) {
		t.Fatalf("real nvim did not start: %q", m.agent.nvimNote)
	}

	// Drive nvim: enter insert mode, type, leave insert, write. Keep the
	// editor alive for the explicit Save; an exited editor is covered by the
	// fail-closed lifecycle tests.
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		if strings.Contains(m.agent.nvim.Render(), "Original.") {
			break
		}
		time.Sleep(25 * time.Millisecond)
	}
	for _, part := range []string{"i", "hello from nvim", "\x1b", ":w\r"} {
		if _, err := m.agent.nvim.Write([]byte(part)); err != nil {
			t.Fatalf("writing %q to nvim: %v", part, err)
		}
		time.Sleep(80 * time.Millisecond)
	}

	eventuallyUI(t, func() bool {
		m.pollAgentNvim(m.agent)
		return strings.Contains(m.agent.draft, "hello from nvim")
	}, "nvim's :w was not polled into the draft")

	if got := readFile(t, note); got != "# Alpha\nOriginal.\n" {
		t.Fatalf("the source note changed before Save: %q", got)
	}
	press(m, tea.KeyPressMsg{Code: 's', Mod: tea.ModCtrl})
	if !strings.Contains(readFile(t, note), "hello from nvim") {
		t.Fatalf("explicit Save did not write the nvim edit: %q", readFile(t, note))
	}
}

// realNvimPTYTestModel builds the model, opens a real nvim editor and returns it
// ready for driving, skipping when nvim or the isolation boundary is absent.
func realNvimPTYTestModel(t *testing.T, note string) *Model {
	t.Helper()
	if _, err := exec.LookPath("nvim"); err != nil {
		t.Skip("nvim is not installed; skipping the real-editor PTY check")
	}
	config := t.TempDir()
	for _, key := range []string{"XDG_CONFIG_HOME", "XDG_DATA_HOME", "XDG_STATE_HOME", "XDG_CACHE_HOME"} {
		t.Setenv(key, config)
	}
	// Neovim's TUI depends on terminfo capabilities; the test process may run
	// under TERM=dumb/vt100 (for example a non-interactive verifier), where
	// Neovim emits non-cursor-addressed output the emulator cannot reconstruct.
	t.Setenv("TERM", "xterm-256color")
	if err := os.MkdirAll(filepath.Join(config, "nvim"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(config, "nvim", "init.lua"), []byte("vim.opt.mouse = ''\n"), 0o600); err != nil {
		t.Fatal(err)
	}

	probeStaging := filepath.Join(t.TempDir(), "probe-staging")
	if err := os.MkdirAll(probeStaging, 0o700); err != nil {
		t.Fatal(err)
	}
	probe := agents.PlanIsolation(agents.IsolationRequest{
		Originals:   []string{note},
		WritableDir: probeStaging,
		ProfilePath: filepath.Join(probeStaging, "isolation.sb"),
	}, agents.DefaultIsolationEnv())
	if !probe.Enforced {
		t.Skipf("this host cannot enforce agent process isolation: %s", probe.Reason)
	}

	m := newLegacyTestModel(t, Options{
		Paths:                 []string{note},
		AgentStarter:          agents.PTYStarter{},
		AgentExecutable:       func(string) bool { return true },
		AgentIsolationEnv:     testAgentIsolationEnv(),
		AgentEditorExecutable: func(name string) bool { return name == "nvim" },
		AgentLauncher:         launchUIAgentPTYFixture,
	})
	openAgentKey(t, m)
	if m.agent == nil {
		t.Fatalf("agent panel did not open: %q", m.message)
	}
	t.Cleanup(func() {
		if m.agent != nil {
			m.stopAllAgentRuntimes()
		}
	})
	press(m, tea.KeyPressMsg{Code: 'e', Mod: tea.ModCtrl})
	if !m.nvimLive(m.agent) {
		t.Fatalf("real nvim did not start: %q", m.agent.nvimNote)
	}
	waitForNvimRender(t, m, "Original.")
	return m
}

func waitForNvimRender(t *testing.T, m *Model, text string) {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		if strings.Contains(m.agent.nvim.Render(), text) {
			return
		}
		time.Sleep(25 * time.Millisecond)
	}
	t.Fatalf("real nvim never rendered %q", text)
}

// TestEmbeddedNvimFlushConfirmsBufferWriteInARealPTY drives a real nvim, types
// in insert mode without :w, then asks Crow to flush the buffer. The flush must
// be confirmed by the ack sidecar (not an mtime guess) and the note must only
// change on the explicit save.
func TestEmbeddedNvimFlushConfirmsBufferWriteInARealPTY(t *testing.T) {
	dir := t.TempDir()
	note := writeNote(t, dir, "alpha.md", "# Alpha\nOriginal.\n")
	m := realNvimPTYTestModel(t, note)

	for _, part := range []string{"i", "flushed by sync", "\x1b"} {
		if _, err := m.agent.nvim.Write([]byte(part)); err != nil {
			t.Fatalf("writing %q to nvim: %v", part, err)
		}
		time.Sleep(60 * time.Millisecond)
	}

	if !m.flushAgentNvim(m.agent) {
		t.Fatalf("real nvim did not confirm the buffer write: %q", m.agent.nvimNote)
	}
	if !strings.Contains(m.agent.draft, "flushed by sync") {
		t.Fatalf("the confirmed buffer was not merged into the draft: %q", m.agent.draft)
	}
	if got := readFile(t, note); got != "# Alpha\nOriginal.\n" {
		t.Fatalf("the source note changed before Save: %q", got)
	}
	press(m, tea.KeyPressMsg{Code: 's', Mod: tea.ModCtrl})
	if !strings.Contains(readFile(t, note), "flushed by sync") {
		t.Fatalf("explicit Save did not write the confirmed edit: %q", readFile(t, note))
	}
}

// TestEmbeddedNvimFlushFailsClosedOnReadonlyInARealPTY makes edit.md read-only
// and confirms a flush reports failure, leaves the editor alive and never
// touches the note.
func TestEmbeddedNvimFlushFailsClosedOnReadonlyInARealPTY(t *testing.T) {
	dir := t.TempDir()
	note := writeNote(t, dir, "alpha.md", "# Alpha\nOriginal.\n")
	m := realNvimPTYTestModel(t, note)

	for _, part := range []string{"i", "unsaved readonly", "\x1b"} {
		if _, err := m.agent.nvim.Write([]byte(part)); err != nil {
			t.Fatalf("writing %q to nvim: %v", part, err)
		}
		time.Sleep(60 * time.Millisecond)
	}
	if err := os.Chmod(m.agent.nvimPath, 0o444); err != nil {
		t.Fatal(err)
	}

	if m.flushAgentNvim(m.agent) {
		t.Fatal("flush confirmed a write to a read-only file")
	}
	if !m.nvimLive(m.agent) {
		t.Fatal("a failed flush killed the editor")
	}
	if got := readFile(t, note); got != "# Alpha\nOriginal.\n" {
		t.Fatalf("a failed flush changed the source note: %q", got)
	}
	_ = os.Chmod(m.agent.nvimPath, 0o600)
}

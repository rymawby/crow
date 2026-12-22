package sessions

import (
	"os"
	"path/filepath"
	"testing"
	"time"

	"crow/tui/internal/agents"
)

func TestActiveTabKeybindingDefaultsAndConfigurableOverrides(t *testing.T) {
	defaults := DefaultKeybindings()
	if defaults.PreviousTab == "" || defaults.NextTab == "" || defaults.TabList == "" {
		t.Fatalf("active tab defaults missing: %+v", defaults)
	}
	dir := t.TempDir()
	path := filepath.Join(dir, "keybindings.json")
	if err := os.WriteFile(path, []byte(`{"previousTab":"ctrl+alt+p","nextTab":"ctrl+alt+n","tabList":"ctrl+alt+a"}`), 0o600); err != nil {
		t.Fatal(err)
	}
	loaded, err := LoadKeybindings(path)
	if err != nil {
		t.Fatal(err)
	}
	if loaded.PreviousTab != "ctrl+alt+p" || loaded.NextTab != "ctrl+alt+n" || loaded.TabList != "ctrl+alt+a" {
		t.Fatalf("loaded active tab bindings = %+v", loaded)
	}
	if loaded.PaneSwitch != defaults.PaneSwitch {
		t.Fatalf("unrelated binding changed: %+v", loaded)
	}
}

func TestAttachAgentOpPreservesLiveSessionWithoutStartingProcesses(t *testing.T) {
	dir := t.TempDir()
	note := filepath.Join(dir, "Card.md")
	if err := os.WriteFile(note, []byte("# Card\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	starter := &testStarter{}
	root := filepath.Join(dir, "sessions")
	server := NewServer(Options{
		Root: root, WorkspacePath: filepath.Join(dir, "workspace.json"),
		Starter: starter, NvimExecutable: "nvim",
		ExecutableExists: func(string) bool { return true },
		Now:              time.Now,
	})
	t.Cleanup(server.Shutdown)
	key := NoteKey(note)
	open := server.Handle(Request{Op: "open-agent", Key: key, NotePath: note, Title: "Card", WorkingFolder: dir, Provider: agents.ProviderPi})
	if open.Error != "" {
		t.Fatalf("open-agent: %s", open.Error)
	}
	// Focus editor and type, then attach must preserve focus/buffer and start nothing.
	if resp := server.Handle(Request{Op: "focus", Key: key, Pane: PaneEditor}); resp.Error != "" {
		t.Fatal(resp.Error)
	}
	if resp := server.Handle(Request{Op: "input", Key: key, Pane: PaneEditor, Data: []byte("KEEP")}); resp.Error != "" {
		t.Fatal(resp.Error)
	}
	starts := starter.count()
	attach := server.Handle(Request{Op: "attach-agent", Key: key})
	if attach.Error != "" {
		t.Fatalf("attach-agent: %s", attach.Error)
	}
	if starter.count() != starts {
		t.Fatalf("attach-agent started processes: %d -> %d", starts, starter.count())
	}
	view := FindSessionForTest(t, attach.Snapshot, key)
	if view.Mode != ModeSplit || view.Focus != PaneEditor || !view.AgentLive || !view.EditorLive {
		t.Fatalf("attach changed session screen: %+v", view)
	}
	if got := starter.proc(0).Written(); got != "KEEP" {
		t.Fatalf("attach reset editor buffer: %q", got)
	}
	// Missing, interrupted and agent-dead targets fail closed and never create sessions.
	if resp := server.Handle(Request{Op: "attach-agent", Key: NoteKey(filepath.Join(dir, "Missing.md"))}); resp.Error == "" {
		t.Fatal("attach-agent created or accepted a missing session")
	}
	if len(server.Handle(Request{Op: "snapshot"}).Snapshot.Sessions) != 1 {
		t.Fatal("attach-agent created an extra session")
	}
	// Agent exit makes the session ineligible for attach.
	starter.proc(1).Exit(0)
	eventually(t, func() bool {
		return !FindSessionForTest(t, server.Handle(Request{Op: "snapshot"}).Snapshot, key).AgentLive
	}, "exited agent was still reported live")
	if resp := server.Handle(Request{Op: "attach-agent", Key: key}); resp.Error == "" {
		t.Fatal("attach-agent accepted an exited agent")
	}
}

func FindSessionForTest(t *testing.T, snap Snapshot, key string) SessionView {
	t.Helper()
	for _, view := range snap.Sessions {
		if view.Key == key {
			return view
		}
	}
	t.Fatalf("session %q missing from snapshot: %+v", key, snap.Sessions)
	return SessionView{}
}

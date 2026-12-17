package sessions

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"crow/tui/internal/agents"
)

func TestRealNeovimConflictPreservesUnsavedBuffer(t *testing.T) {
	if _, err := exec.LookPath("nvim"); err != nil {
		t.Skip("nvim is not installed")
	}
	dir := t.TempDir()
	config := filepath.Join(dir, "config")
	if err := os.MkdirAll(filepath.Join(config, "nvim"), 0o700); err != nil {
		t.Fatal(err)
	}
	_ = os.WriteFile(filepath.Join(config, "nvim", "init.lua"), []byte("vim.opt.mouse = ''\n"), 0o600)
	t.Setenv("XDG_CONFIG_HOME", config)
	t.Setenv("XDG_DATA_HOME", filepath.Join(dir, "data"))
	t.Setenv("XDG_STATE_HOME", filepath.Join(dir, "state"))
	note := filepath.Join(dir, "Card.md")
	if err := os.WriteFile(note, []byte("# Card\n\noriginal\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	server := NewServer(Options{
		Root: filepath.Join(dir, "sessions"), WorkspacePath: filepath.Join(dir, "workspace.json"),
		Starter: agents.PTYStarter{}, ExecutableExists: func(string) bool { return true }, Now: time.Now,
	})
	defer func() {
		server.Shutdown()
		time.Sleep(150 * time.Millisecond)
	}()
	key := NoteKey(note)
	resp := server.Handle(Request{Op: "open-editor", Key: key, NotePath: note, Title: "Card"})
	if resp.Error != "" {
		t.Fatal(resp.Error)
	}
	eventually(t, func() bool {
		for _, line := range server.Handle(Request{Op: "snapshot"}).Snapshot.Sessions[0].EditorLines {
			if strings.Contains(line, "original") {
				return true
			}
		}
		return false
	}, "nvim did not render note")
	server.Handle(Request{Op: "input", Key: key, Data: []byte("iUNSAVED_LOCAL")})
	eventually(t, func() bool {
		for _, line := range server.Handle(Request{Op: "snapshot"}).Snapshot.Sessions[0].EditorLines {
			if strings.Contains(line, "UNSAVED_LOCAL") {
				return true
			}
		}
		return false
	}, "nvim did not render typed edit")
	if err := os.WriteFile(note, []byte("# Card\n\nexternal disk\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	eventually(t, func() bool {
		return server.Handle(Request{Op: "snapshot"}).Snapshot.Sessions[0].Conflict != nil
	}, "conflict was not detected")
	conflict := server.Handle(Request{Op: "snapshot"}).Snapshot.Sessions[0].Conflict
	t.Logf("conflict disk=%q local=%q queryErr=%q", conflict.DiskText, conflict.LocalText, conflict.QueryError)
	if !strings.Contains(conflict.LocalText, "UNSAVED_LOCAL") {
		t.Fatalf("local conflict version lost unsaved edit: %q", conflict.LocalText)
	}
	if conflict.DiskText != "# Card\n\nexternal disk\n" {
		t.Fatalf("disk conflict version = %q", conflict.DiskText)
	}
}

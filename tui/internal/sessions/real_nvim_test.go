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

func TestRealNeovimEditorStateReportsUnsavedBuffer(t *testing.T) {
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
	if resp := server.Handle(Request{Op: "open-editor", Key: key, NotePath: note, Title: "Card"}); resp.Error != "" {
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
	state := server.Handle(Request{Op: "editor-state", NotePath: note})
	if state.Error != "" || state.Editor == nil || !state.Editor.Live || state.Editor.Modified {
		t.Fatalf("clean real editor-state = %+v err=%q", state.Editor, state.Error)
	}
	server.Handle(Request{Op: "input", Key: key, Data: []byte("iUNSAVED_EDITOR_STATE")})
	eventually(t, func() bool {
		resp := server.Handle(Request{Op: "editor-state", NotePath: note})
		return resp.Error == "" && resp.Editor != nil && resp.Editor.Modified
	}, "real nvim unsaved edit was not reported as modified")
	if disk, _ := os.ReadFile(note); string(disk) != "# Card\n\noriginal\n" {
		t.Fatalf("unsaved buffer changed disk: %q", disk)
	}
	server.Handle(Request{Op: "input", Key: key, Data: []byte("\x1b:w\r")})
	eventually(t, func() bool {
		resp := server.Handle(Request{Op: "editor-state", NotePath: note})
		return resp.Error == "" && resp.Editor != nil && resp.Editor.Live && !resp.Editor.Modified
	}, "real nvim saved buffer still reported as modified")
	if disk, _ := os.ReadFile(note); !strings.Contains(string(disk), "UNSAVED_EDITOR_STATE") {
		t.Fatalf("real nvim save did not write note: %q", disk)
	}
}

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

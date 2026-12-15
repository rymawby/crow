package main

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/charmbracelet/x/vt"
	"github.com/creack/pty"

	"crow/tui/internal/workspace"
)

// TestCrowPastePTYHelperProcess runs the real terminal UI inside a PTY for
// TestBracketedPasteIntoPromptInARealPTY.
func TestCrowPastePTYHelperProcess(t *testing.T) {
	if os.Getenv("CROW_PASTE_PTY_HELPER") != "1" {
		return
	}
	os.Exit(run(nil, os.Stdout, os.Stderr))
}

// TestBracketedPasteIntoPromptInARealPTY drives the real binary through the
// palette's Agent prompt folder prompt and sends bracketed-paste bytes, proving
// terminal paste fills the prompt and submits the folder.
func TestBracketedPasteIntoPromptInARealPTY(t *testing.T) {
	if os.Getenv("CROW_PASTE_PTY_HELPER") == "1" {
		t.Skip("helper process")
	}
	dir := t.TempDir()
	prompts := filepath.Join(dir, "Prompt Library")
	if err := os.MkdirAll(prompts, 0o700); err != nil {
		t.Fatal(err)
	}
	ws := workspace.New()
	workspacePath := filepath.Join(dir, "workspace.json")
	if err := ws.Save(workspacePath); err != nil {
		t.Fatal(err)
	}
	t.Setenv("CROW_WORKSPACE_PATH", workspacePath)

	command := exec.Command(os.Args[0], "-test.run=^TestCrowPastePTYHelperProcess$")
	command.Env = append(os.Environ(),
		"CROW_PASTE_PTY_HELPER=1",
		"CROW_WORKSPACE_PATH="+workspacePath,
		"TERM=xterm-256color",
		"NO_COLOR=1",
		"EDITOR=true",
	)
	terminal, err := pty.Start(command)
	if err != nil {
		t.Fatal(err)
	}
	defer func() {
		_ = terminal.Close()
		_ = command.Process.Kill()
		_, _ = command.Process.Wait()
	}()
	if err := pty.Setsize(terminal, &pty.Winsize{Rows: 30, Cols: 120}); err != nil {
		t.Fatal(err)
	}
	var mu sync.Mutex
	emulator := vt.NewSafeEmulator(120, 30)
	go func() {
		buffer := make([]byte, 1024)
		for {
			if _, err := emulator.Read(buffer); err != nil {
				return
			}
		}
	}()
	go func() {
		buffer := make([]byte, 8192)
		for {
			count, readErr := terminal.Read(buffer)
			if count > 0 {
				mu.Lock()
				_, _ = emulator.Write(buffer[:count])
				mu.Unlock()
			}
			if readErr != nil {
				return
			}
		}
	}()
	screen := func() string {
		mu.Lock()
		defer mu.Unlock()
		return emulator.Render()
	}
	waitFor := func(fragment string, timeout time.Duration) bool {
		deadline := time.Now().Add(timeout)
		for time.Now().Before(deadline) {
			if strings.Contains(screen(), fragment) {
				return true
			}
			time.Sleep(25 * time.Millisecond)
		}
		return false
	}
	expect := func(fragment string) {
		t.Helper()
		if !waitFor(fragment, 10*time.Second) {
			t.Fatalf("never rendered %q: %q", fragment, screen())
		}
	}
	send := func(value string) {
		t.Helper()
		if _, err := terminal.Write([]byte(value)); err != nil {
			t.Fatal(err)
		}
	}

	expect("Crow · Inbox · Active")
	send("\x10") // Ctrl+P
	expect("Crow · Command palette")
	send("agent prompt folder")
	expect("Set agent prompt folder")
	send("\r")
	expect("Agent prompt folder")
	send("\x1b[200~" + prompts + "\x1b[201~")
	expect("Prompt Library")
	send("\r")
	expect("Agent prompt folder set to")

	saved, err := workspace.Load(workspacePath)
	if err != nil {
		t.Fatal(err)
	}
	if saved.AgentPromptFolder == "" || !strings.HasSuffix(saved.AgentPromptFolder, "Prompt Library") {
		t.Fatalf("saved prompt folder = %q, want Prompt Library", saved.AgentPromptFolder)
	}

	send("q")
	done := make(chan error, 1)
	go func() { done <- command.Wait() }()
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		_ = command.Process.Kill()
		t.Fatal("the terminal did not exit after q")
	}
}

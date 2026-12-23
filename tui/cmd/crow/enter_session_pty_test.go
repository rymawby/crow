package main

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// TestEnterReconnectsLiveCardSessionInARealPTY drives the compiled terminal
// binary at normal and narrow widths against a disposable board, notes,
// workspace and session host with a fake provider. Enter on a card with a live
// attached session reconnects the existing Neovim + agent split without
// starting another provider; Enter on a session-less card keeps the detail
// behavior.
func TestEnterReconnectsLiveCardSessionInARealPTY(t *testing.T) {
	if _, err := exec.LookPath("nvim"); err != nil {
		t.Skip("nvim is not installed")
	}
	binary := buildCrowBinary(t)
	dir := t.TempDir()
	config := filepath.Join(dir, "xdg-config")
	if err := os.MkdirAll(filepath.Join(config, "nvim"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(config, "nvim", "init.lua"), []byte("vim.opt.mouse = ''\nvim.opt.swapfile = false\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	boardPath := filepath.Join(dir, "Board.md")
	if err := os.WriteFile(boardPath, []byte("---\nkanban-plugin: board\n---\n## Do\n- [ ] Launch [[Alpha]]\n- [ ] Launch [[Beta]]\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "Alpha.md"), []byte("---\ntitle: Launch\n---\n# Alpha\n\nAlpha body.\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "Beta.md"), []byte("---\ntitle: Launch\n---\n# Beta\n\nBeta body.\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	binDir := filepath.Join(dir, "bin")
	if err := os.MkdirAll(binDir, 0o700); err != nil {
		t.Fatal(err)
	}
	agentLog := filepath.Join(dir, "agent.log")
	fakePi := `#!/bin/sh
echo "FAKE_START pid=$$ note=$CROW_CARD_NOTE" >> "$CROW_TEST_AGENT_LOG"
printf '\033[?2004h'
printf '\033]7501;state=waiting\007'
printf 'FAKE_READY\n'
while IFS= read -r line; do echo "AGENT_GOT:$line"; done
`
	if err := os.WriteFile(filepath.Join(binDir, "pi"), []byte(fakePi), 0o755); err != nil {
		t.Fatal(err)
	}
	workspacePath := filepath.Join(dir, "workspace.json")
	sessionRoot := filepath.Join(dir, "sessions")
	env := []string{
		"PATH=" + binDir + ":" + os.Getenv("PATH"),
		"XDG_CONFIG_HOME=" + config,
		"XDG_DATA_HOME=" + filepath.Join(dir, "xdg-data"),
		"XDG_STATE_HOME=" + filepath.Join(dir, "xdg-state"),
		"CROW_TEST_AGENT_LOG=" + agentLog,
	}
	h := startCrowPTY(t, binary, workspacePath, sessionRoot, env, boardPath)
	defer h.cleanupHost()
	h.expect("Crow · Board · Board", 10*time.Second)
	h.expect("[[Alpha]]", 5*time.Second)

	// Start the live split with existing Space + Shift+A.
	h.send(" ")
	h.expect("Space  ·  Leader", 5*time.Second)
	h.send("A")
	h.expect("Crow · Session", 10*time.Second)
	h.expect("FAKE_READY", 10*time.Second)
	// Focus Neovim, type state we expect to keep, and return to the board.
	h.send("\x07")
	h.expect("Focus: EDITOR", 5*time.Second)
	h.send("i")
	h.expect("INSERT", 5*time.Second)
	h.send("PTY_KEEP")
	h.expect("PTY_KEEP", 5*time.Second)
	h.send("\x1b")
	time.Sleep(200 * time.Millisecond)
	h.send("\x02")
	h.expect("Crow · Board · Board", 5*time.Second)

	// Enter reconnects the same split, preserving editor focus/state, with no
	// duplicate provider process and while the agent is waiting for input.
	h.send("\r")
	h.expect("Crow · Session", 10*time.Second)
	h.expect("Focus: EDITOR", 5*time.Second)
	h.expect("PTY_KEEP", 5*time.Second)
	logData, _ := os.ReadFile(agentLog)
	if strings.Count(string(logData), "FAKE_START") != 1 {
		t.Fatalf("Enter started a duplicate provider: %q", logData)
	}
	h.send("\x02")
	h.expect("Crow · Board · Board", 5*time.Second)

	// Narrow width: Enter still reconnects the live session.
	h.resize(60, 20)
	time.Sleep(200 * time.Millisecond)
	h.send("\r")
	h.expect("Crow · Session", 10*time.Second)
	h.expect("Focus: EDITOR", 5*time.Second)
	h.send("\x02")
	h.expect("Crow · Board · Board", 5*time.Second)
	h.resize(100, 28)
	time.Sleep(200 * time.Millisecond)

	// The similar-title, session-less card keeps existing Enter behavior.
	h.send("\x1b[B")
	time.Sleep(100 * time.Millisecond)
	h.send("\r")
	h.expect("[[Beta]]", 5*time.Second)
	if strings.Contains(h.screen(), "Crow · Session") {
		t.Fatalf("Enter on session-less Beta attached a session:\n%s", h.screen())
	}
	logData, _ = os.ReadFile(agentLog)
	if strings.Count(string(logData), "FAKE_START") != 1 {
		t.Fatalf("Enter on session-less card started a provider: %q", logData)
	}
	h.send("\x1b")
	h.expect("Crow · Board · Board", 5*time.Second)
	time.Sleep(350 * time.Millisecond)
	h.quitUI()
}

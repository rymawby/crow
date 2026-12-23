package main

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// TestActiveAgentTabsSwitchInARealPTY drives the compiled terminal with real
// Neovim and a fake Pi provider against disposable board/notes/workspace/session
// roots. It exercises the top Active strip, configurable alternative bindings,
// numbered and cycling navigation, preserved pane/buffer state, no duplicate
// provider starts, the active list, modal guard, NO_COLOR, and narrow resize.
func TestActiveAgentTabsSwitchInARealPTY(t *testing.T) {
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
	if err := os.WriteFile(boardPath, []byte("---\nkanban-plugin: board\n---\n## Do\n- [ ] [[Alpha]]\n- [ ] [[Beta]]\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "Alpha.md"), []byte("# Alpha\n\nAlpha body.\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "Beta.md"), []byte("# Beta\n\nBeta body.\n"), 0o600); err != nil {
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
	keybindings := filepath.Join(dir, "keybindings.json")
	if err := os.WriteFile(keybindings, []byte(`{"previousTab":"alt+p","nextTab":"alt+n","tabList":"alt+a"}`), 0o600); err != nil {
		t.Fatal(err)
	}
	workspacePath := filepath.Join(dir, "workspace.json")
	sessionRoot := filepath.Join(dir, "sessions")
	env := []string{
		"PATH=" + binDir + ":" + os.Getenv("PATH"),
		"XDG_CONFIG_HOME=" + config,
		"XDG_DATA_HOME=" + filepath.Join(dir, "xdg-data"),
		"XDG_STATE_HOME=" + filepath.Join(dir, "xdg-state"),
		"CROW_KEYBINDINGS_PATH=" + keybindings,
		"CROW_TEST_AGENT_LOG=" + agentLog,
	}
	h := startCrowPTY(t, binary, workspacePath, sessionRoot, env, boardPath)
	defer h.cleanupHost()
	h.expect("Crow · Board · Board", 10*time.Second)
	h.expect("Active: none", 5*time.Second)

	// Start Alpha's real split and return to the board.
	h.send(" ")
	h.expect("Space  ·  Leader", 5*time.Second)
	h.send("A")
	h.expect("Crow · Session", 10*time.Second)
	h.expect("FAKE_READY", 10*time.Second)
	h.expect("Active: ▶1:Alpha", 5*time.Second)
	h.send("\x02")
	h.expect("Crow · Board · Board", 5*time.Second)
	h.expect("Active: 1:Alpha", 5*time.Second)

	// Start Beta's split as a second distinct process.
	h.send("\x1b[B")
	time.Sleep(150 * time.Millisecond)
	h.send(" ")
	h.expect("Space  ·  Leader", 5*time.Second)
	h.send("A")
	h.expect("Crow · Session", 10*time.Second)
	h.expect("Beta.md", 5*time.Second)
	h.expect("FAKE_READY", 10*time.Second)
	h.expect("Active: 1:Alpha  ▶2:Beta", 5*time.Second)
	h.send("\x02")
	h.expect("Crow · Board · Board", 5*time.Second)
	h.expect("Active: 1:Alpha  2:Beta", 5*time.Second)

	// Configurable alternatives cycle and wrap without starting providers.
	h.send("\x1bn") // alt+n -> first tab Alpha from a non-tab board screen
	h.expect("Crow · Session", 10*time.Second)
	h.expect("Alpha.md", 10*time.Second)
	h.expect("Active: ▶1:Alpha", 5*time.Second)
	h.send("\x1bn")
	h.expect("Beta.md", 5*time.Second)
	h.expect("▶2:Beta", 5*time.Second)
	// Input reaches only the selected Beta process.
	h.send("ONLY_BETA\r")
	h.expect("AGENT_GOT:ONLY_BETA", 5*time.Second)
	// Preserve an unsaved Neovim buffer in Beta, switch to Alpha and back.
	h.send("\x07")
	h.expect("Focus: EDITOR", 5*time.Second)
	h.send("i")
	h.expect("INSERT", 5*time.Second)
	h.send("PTY_KEEP_BUFFER")
	h.expect("PTY_KEEP_BUFFER", 5*time.Second)
	h.send("\x1b")
	time.Sleep(200 * time.Millisecond)
	h.send("\x1bp") // alt+p -> Alpha
	h.expect("Alpha.md", 5*time.Second)
	h.expect("▶1:Alpha", 5*time.Second)
	h.send("ONLY_ALPHA\r")
	h.expect("AGENT_GOT:ONLY_ALPHA", 5*time.Second)
	h.send("\x1bn") // alt+n -> Beta, buffer preserved
	h.expect("Beta.md", 5*time.Second)
	h.expect("PTY_KEEP_BUFFER", 5*time.Second)
	// Shift+Super+] protocol form (kitty CSI-u) also switches when delivered.
	h.send("\x1b[93;10u")
	h.expect("Alpha.md", 5*time.Second)
	h.expect("▶1:Alpha", 5*time.Second)

	// Keyboard-accessible Active list exposes both tabs with note context.
	h.send("\x1ba") // alt+a
	h.expect("Crow · Active tabs", 5*time.Second)
	h.expect("Alpha.md", 5*time.Second)
	h.expect("Beta.md", 5*time.Second)
	h.send("\r")
	h.expect("Crow · Session", 5*time.Second)
	h.expect("Alpha.md", 5*time.Second)

	// Clicking a tab on the strip row opens that exact live session.
	h.send("\x02")
	h.expect("Crow · Board · Board", 5*time.Second)
	h.expect("Active: 1:Alpha  2:Beta", 5*time.Second)
	x, y, found := h.findText("2:Beta")
	if !found {
		t.Fatalf("Beta tab hit region missing from strip:\n%s", h.screen())
	}
	h.send(fmt.Sprintf("\x1b[<0;%d;%dM", x+1, y+1))
	h.expect("Beta.md", 10*time.Second)
	h.expect("▶2:Beta", 5*time.Second)
	// Numbered Shift+Super+1 protocol form opens tab 1 exactly.
	h.send("\x1b[49;10u")
	h.expect("Alpha.md", 10*time.Second)
	h.expect("▶1:Alpha", 5*time.Second)

	// Modal guard: the shortcut is consumed, does not switch, and does not
	// dismiss the prompt/modal.
	h.send("\x02")
	h.expect("Crow · Board · Board", 5*time.Second)
	h.send("?")
	h.expect("Crow · Help", 5*time.Second)
	h.send("\x1bn")
	time.Sleep(250 * time.Millisecond)
	help := h.screen()
	if !strings.Contains(help, "Crow · Help") || strings.Contains(help, "Crow · Session") {
		t.Fatalf("tab shortcut dismissed or bypassed help modal:\n%s", help)
	}
	h.send("\x1b")
	h.expect("Crow · Board · Board", 5*time.Second)

	// Narrow resize keeps the strip and session reachable; cycling still works.
	h.resize(60, 20)
	time.Sleep(250 * time.Millisecond)
	h.expect("Active:", 5*time.Second)
	h.send("\x1bn")
	h.expect("Crow · Session", 10*time.Second)
	h.expect("Alpha.md", 5*time.Second)
	h.resize(34, 14)
	time.Sleep(250 * time.Millisecond)
	strip := strings.Split(h.screen(), "\n")
	if len(strip) < 2 || !strings.Contains(strip[1], "Active:") {
		t.Fatalf("narrow session lost Active strip:\n%s", h.screen())
	}
	h.send("\x02")
	h.expect("Crow · Board · Board", 5*time.Second)
	h.send("\x1bn")
	h.expect("Crow · Session", 10*time.Second)
	h.expect("Alpha.md", 5*time.Second)

	logData, _ := os.ReadFile(agentLog)
	if starts := strings.Count(string(logData), "FAKE_START"); starts != 2 {
		t.Fatalf("tab switching started duplicate providers (%d): %q", starts, logData)
	}
	h.send("\x02")
	h.expect("Crow · Board · Board", 10*time.Second)
	time.Sleep(200 * time.Millisecond)
	h.quitUI()
}

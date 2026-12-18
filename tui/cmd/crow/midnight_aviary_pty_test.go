package main

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func expectMidnightAbsent(t *testing.T, h *ptyHarness, fragment string) {
	t.Helper()
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		if !strings.Contains(h.screen(), fragment) {
			return
		}
		time.Sleep(25 * time.Millisecond)
	}
	t.Fatalf("screen still renders %q:\n%s", fragment, h.screen())
}

func requireMidnightAviaryColor(t *testing.T, h *ptyHarness) {
	t.Helper()
	for y := 0; y < 30; y++ {
		for x := 0; x < 120; x++ {
			cell := h.cell(x, y)
			if cell == nil {
				continue
			}
			r, g, b := ptyCellRGB(cell.Style.Fg)
			if r == 0x63 && g == 0xe6 && b == 0xe2 {
				return
			}
			r, g, b = ptyCellRGB(cell.Style.Bg)
			if r == 0x63 && g == 0xe6 && b == 0xe2 {
				return
			}
		}
	}
	t.Fatalf("no electric-cyan #63E6E2 cell in the real terminal:\n%s", h.screen())
}

func TestMidnightAviaryBoardTourInRealPTY(t *testing.T) {
	binary := buildCrowBinary(t)
	dir := t.TempDir()
	boardPath := filepath.Join(dir, "Flight plan.md")
	original := []byte("---\nkanban-plugin: board\n---\n## To do\n- [ ] Plan the launch\n  Launch description.\n- [ ] 準備をする\n  Wide characters stay inside the card.\n## Done\n- [x] Celebrate\n")
	if err := os.WriteFile(boardPath, original, 0o600); err != nil {
		t.Fatal(err)
	}
	workspacePath := filepath.Join(dir, "workspace.json")
	sessionRoot := filepath.Join(dir, "sessions")
	h := startCrowPTYColored(t, binary, workspacePath, sessionRoot, nil, boardPath)
	defer h.cleanupHost()

	h.expect("✦ Crow", 5*time.Second)
	h.expect("Plan the launch", 2*time.Second)
	h.expect("▶", 2*time.Second)
	requireMidnightAviaryColor(t, h)

	h.send("\r")
	h.expect("Launch description.", 2*time.Second)
	h.expect("✦ Crow", 2*time.Second)
	h.send("q")
	h.expect("✦ Crow · Board · Flight plan", 2*time.Second)
	h.expect("Shift+←↑↓→ move", 2*time.Second)

	h.send("\x10")
	h.expect("Command palette", 2*time.Second)
	h.send("\x1b")
	h.expect("Plan the launch", 2*time.Second)
	h.send(" ")
	h.expect("Leader", 2*time.Second)
	h.send("\x1b")
	expectMidnightAbsent(t, h, "Leader")

	h.resize(80, 30)
	h.expect("Plan the launch", 2*time.Second)
	h.resize(32, 14)
	h.expect("✦ Crow", 2*time.Second)
	h.expect("Plan the launch", 2*time.Second)
	h.quitUI()

	after, err := os.ReadFile(boardPath)
	if err != nil {
		t.Fatal(err)
	}
	if string(after) != string(original) {
		t.Fatalf("visual tour changed the source board\nbefore:\n%s\nafter:\n%s", original, after)
	}
}

func TestMidnightAviaryInboxResizeTourInRealPTY(t *testing.T) {
	binary := buildCrowBinary(t)
	dir := t.TempDir()
	workspacePath := filepath.Join(dir, "workspace.json")
	sessionRoot := filepath.Join(dir, "sessions")
	capture := exec.Command(binary, "capture", "--title", "Water the rooftop garden", "--origin", "Terminal", "--body", "Basil first, then the tomatoes.")
	capture.Env = ptyEnvironment(false, workspacePath, sessionRoot, nil)
	if output, err := capture.CombinedOutput(); err != nil {
		t.Fatalf("seed capture: %v: %s", err, output)
	}

	h := startCrowPTYColored(t, binary, workspacePath, sessionRoot, nil)
	defer h.cleanupHost()
	h.expect("✦ Crow", 5*time.Second)
	h.expect("Water the rooftop garden", 2*time.Second)
	h.expect("Captures", 2*time.Second)
	h.expect("Working", 2*time.Second)
	h.expect("Recent boards", 2*time.Second)
	h.expect("▶", 2*time.Second)
	requireMidnightAviaryColor(t, h)

	h.resize(80, 30)
	h.expect("Water the rooftop garden", 2*time.Second)
	h.resize(32, 14)
	h.expect("✦ Crow", 2*time.Second)
	h.expect("▶", 2*time.Second)
	h.resize(120, 30)
	h.expect("Water the rooftop garden", 2*time.Second)
	h.send("\r")
	h.expect("Basil first, then the tomatoes.", 2*time.Second)
	h.send("q")
	h.expect("Captures", 2*time.Second)
	h.quitUI()
}

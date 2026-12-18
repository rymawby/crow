package main

import (
	"os"
	"os/exec"
	"path/filepath"
	"testing"
	"time"
)

func TestRealPiOpensInCrowPTY(t *testing.T) {
	pi := os.Getenv("CROW_TEST_PI")
	if pi == "" {
		t.Skip("set CROW_TEST_PI to an installed Pi executable for the isolated PTY check")
	}
	if _, err := exec.LookPath("nvim"); err != nil {
		t.Skip("nvim is not installed")
	}
	dir := t.TempDir()
	bin := filepath.Join(dir, "bin")
	if err := os.Mkdir(bin, 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(pi, filepath.Join(bin, "pi")); err != nil {
		t.Fatal(err)
	}
	board := filepath.Join(dir, "Board.md")
	if err := os.WriteFile(board, []byte("---\nkanban-plugin: board\n---\n## To do\n- [ ] [[Card]]\n"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "Card.md"), []byte("# Card\n"), 0600); err != nil {
		t.Fatal(err)
	}
	env := []string{"PATH=" + bin + ":" + os.Getenv("PATH"), "PI_CODING_AGENT_DIR=" + filepath.Join(dir, "pi-config"), "XDG_CONFIG_HOME=" + filepath.Join(dir, "config"), "XDG_STATE_HOME=" + filepath.Join(dir, "state")}
	h := startCrowPTY(t, buildCrowBinary(t), filepath.Join(dir, "workspace.json"), filepath.Join(dir, "sessions"), env, board)
	defer h.cleanupHost()
	h.expect("Crow · Board · Board", 10*time.Second)
	h.send(" ")
	h.expect("Space  ·  Leader", 5*time.Second)
	h.send("A")
	h.expect("Crow · Session", 10*time.Second)
	h.expect("/login", 15*time.Second)
	h.send("\x02")
	h.expect("Crow · Board · Board", 5*time.Second)
	h.quitUI()
}

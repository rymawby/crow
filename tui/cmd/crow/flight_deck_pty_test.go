package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestFlightDeckBoardAndJumpToBoardInRealPTY(t *testing.T) {
	binary := buildCrowBinary(t)
	dir := t.TempDir()
	boardPath := filepath.Join(dir, "Guitar Kanban.md")
	original := []byte("---\nkanban-plugin: board\n---\n## To do\n- [ ] Choose a pedal\n  Compare three options.\n## Done\n- [x] Tune the guitar\n")
	if err := os.WriteFile(boardPath, original, 0o600); err != nil {
		t.Fatal(err)
	}
	workspacePath := filepath.Join(dir, "workspace.json")
	sessionRoot := filepath.Join(dir, "sessions")
	h := startCrowPTYColored(t, binary, workspacePath, sessionRoot, nil, boardPath)
	defer h.cleanupHost()

	h.expect("✦ Crow · Board · Guitar Kanban", 5*time.Second)
	h.expect("Choose a pedal", 2*time.Second)
	// Frame rows: title 0, Active strip 1, status 2, lane heading 3, blank 4, card 5.
	lane := h.cell(2, 3)
	card := h.cell(2, 5)
	if lane == nil || card == nil {
		t.Fatalf("missing lane/card cells:\n%s", h.screen())
	}
	lr, lg, lb := ptyCellRGB(lane.Style.Bg)
	cr, cg, cb := ptyCellRGB(card.Style.Bg)
	if lr == cr && lg == cg && lb == cb {
		t.Fatalf("lane heading and selected card still share one background rgb(%d,%d,%d):\n%s", lr, lg, lb, h.screen())
	}

	h.send("b")
	h.expect("Crow · Inbox · Active", 2*time.Second)
	h.send("b")
	h.expect("Crow · Jump to board", 2*time.Second)
	h.expect("▤ Guitar Kanban", 2*time.Second)
	h.expect("[Board]", 2*time.Second)
	if strings.Contains(h.screen(), boardPath) {
		t.Fatalf("Jump to board exposes the full long path instead of compact context:\n%s", h.screen())
	}

	h.resize(80, 30)
	h.expect("▤ Guitar Kanban", 2*time.Second)
	h.resize(32, 14)
	h.expect("▤ Guitar Kanban", 2*time.Second)
	h.expect("[Board]", 2*time.Second)
	h.resize(120, 30)
	h.expect("▤ Guitar Kanban", 2*time.Second)
	for _, r := range "Guitar" {
		h.send(string(r))
	}
	h.send("\r")
	h.expect("✦ Crow · Board · Guitar Kanban", 3*time.Second)
	h.quitUI()

	after, err := os.ReadFile(boardPath)
	if err != nil {
		t.Fatal(err)
	}
	if string(after) != string(original) {
		t.Fatalf("visual board/palette tour changed source bytes\nbefore:\n%s\nafter:\n%s", original, after)
	}
}

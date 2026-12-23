package main

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestBoardLevelAgentCreationAndStatusInARealPTY(t *testing.T) {
	if _, err := exec.LookPath("nvim"); err != nil {
		t.Skip("nvim is not installed")
	}
	binary := buildCrowBinary(t)
	dir := t.TempDir()
	config := filepath.Join(dir, "xdg-config")
	_ = os.MkdirAll(filepath.Join(config, "nvim"), 0o700)
	_ = os.WriteFile(filepath.Join(config, "nvim", "init.lua"), []byte("vim.opt.mouse = ''\n"), 0o600)
	boardPath := filepath.Join(dir, "Board.md")
	if err := os.WriteFile(boardPath, []byte("---\nkanban-plugin: board\n---\n## Doing\n- [ ] Existing\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	binDir := filepath.Join(dir, "bin")
	_ = os.MkdirAll(binDir, 0o700)
	agentLog := filepath.Join(dir, "agent.log")
	fakeAgent := `#!/bin/sh
{
  echo "FAKE_START dir=$PWD"
  echo "note=$CROW_CARD_NOTE"
  echo "board=$CROW_BOARD_PATH"
  echo "card=$CROW_CARD_KEY"
  echo "column=$CROW_COLUMN_KEY"
  echo "ordinal=$CROW_BOARD_COLUMN"
  echo "session=$CROW_SESSION_KEY"
  echo "skill=$CROW_AGENT_SKILL"
} >> "$CROW_TEST_AGENT_LOG"
printf '\033[?2004h'
if "$CROW_CLI_PATH" card status --status input_required --detail "Ready for a task" >> "$CROW_TEST_AGENT_LOG" 2>&1; then
  echo STATUS_OK >> "$CROW_TEST_AGENT_LOG"
else
  echo STATUS_FAILED >> "$CROW_TEST_AGENT_LOG"
fi
printf '\033]7501;state=waiting\007'
printf 'FAKE_READY\n'
while IFS= read -r line; do echo "AGENT_GOT:$line"; done
`
	if err := os.WriteFile(filepath.Join(binDir, "pi"), []byte(fakeAgent), 0o755); err != nil {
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
	h.resize(82, 24)
	h.send(" ")
	h.expect("Space  ·  Leader", 5*time.Second)
	h.send("n")
	h.expect("Agent session", 5*time.Second)
	h.send("a")
	h.expect("New agent session", 5*time.Second)
	h.send("Track terminal work\r")
	h.expect("Crow · Session", 10*time.Second)
	readyDeadline := time.Now().Add(10 * time.Second)
	for time.Now().Before(readyDeadline) && !strings.Contains(h.screen(), "FAKE_READY") {
		time.Sleep(50 * time.Millisecond)
	}
	if !strings.Contains(h.screen(), "FAKE_READY") {
		log, _ := os.ReadFile(agentLog)
		t.Fatalf("fake agent did not become ready: log=%s screen=%s", log, h.screen())
	}

	notePath := filepath.Join(dir, "Track terminal work.md")
	deadline := time.Now().Add(8 * time.Second)
	for time.Now().Before(deadline) {
		note, noteErr := os.ReadFile(notePath)
		log, _ := os.ReadFile(agentLog)
		if noteErr == nil && strings.Contains(string(note), "agent_status_detail: Ready for a task") && strings.Contains(string(log), "STATUS_OK") {
			board, boardErr := os.ReadFile(boardPath)
			if boardErr != nil || !strings.Contains(string(board), "- [ ] [[Track terminal work]]\n- [ ] Existing") {
				t.Fatalf("board after agent creation = %q, err=%v", board, boardErr)
			}
			for _, want := range []string{
				"agent_status: input_required", "agent_board: ", "agent_card: board:",
				"agent_column: board:", "agent_session: note:", "agent_status_detail: Ready for a task",
			} {
				if !strings.Contains(string(note), want) {
					t.Errorf("agent note missing %q:\n%s", want, note)
				}
			}
			for _, want := range []string{"board=", "card=board:", "column=board:", "ordinal=1", "session=note:", "skill=crow-board"} {
				if !strings.Contains(string(log), want) {
					t.Errorf("agent launch log missing %q:\n%s", want, log)
				}
			}
			h.send("\x02")
			h.expect("Crow · Board · Board", 5*time.Second)
			h.quitUI()
			return
		}
		time.Sleep(50 * time.Millisecond)
	}
	note, noteErr := os.ReadFile(notePath)
	log, _ := os.ReadFile(agentLog)
	t.Fatalf("agent status did not settle: note err=%v note=%s log=%s screen=%s", noteErr, note, log, h.screen())
}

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

	"crow/tui/internal/capture"
	"crow/tui/internal/workspace"
)

// TestCrowInboxKanbanPTYHelperProcess runs the real terminal UI inside a PTY
// for the wide and narrow Inbox transfer fixtures.
func TestCrowInboxKanbanPTYHelperProcess(t *testing.T) {
	if os.Getenv("CROW_INBOX_KANBAN_PTY_HELPER") != "1" {
		return
	}
	os.Exit(run(nil, os.Stdout, os.Stderr))
}

func TestInboxKanbanTransfersInARealPTYAtWideAndNarrowWidths(t *testing.T) {
	if os.Getenv("CROW_INBOX_KANBAN_PTY_HELPER") == "1" {
		t.Skip("helper process")
	}
	for _, size := range []struct {
		name string
		cols int
		rows int
	}{
		{name: "wide", cols: 120, rows: 30},
		{name: "narrow", cols: 32, rows: 14},
	} {
		t.Run(size.name, func(t *testing.T) {
			dir := t.TempDir()
			boardPath := filepath.Join(dir, "Board.md")
			boardOriginal := "---\nkanban-plugin: board\n---\n## To do\n## Done\n\n%% kanban:settings\n```\n{}\n```\n%%\n"
			if err := os.WriteFile(boardPath, []byte(boardOriginal), 0o600); err != nil {
				t.Fatal(err)
			}
			recentPath := filepath.Join(dir, "Recent.md")
			if err := os.WriteFile(recentPath, []byte("---\nkanban-plugin: board\n---\n## Backlog\n"), 0o600); err != nil {
				t.Fatal(err)
			}
			attachment := filepath.Join(dir, "proof.png")
			if err := os.WriteFile(attachment, []byte("original attachment bytes"), 0o600); err != nil {
				t.Fatal(err)
			}
			ws := workspace.New()
			ws.RecordOpenBoard(boardPath, "Board")
			ws.CurrentBoardPath = boardPath
			ws.RecordRecentBoard(boardPath, "Board")
			ws.RecordRecentBoard(recentPath, "Recent")
			newer := ws.CommitCapture(capture.Request{
				Title: "PTY capture", Origin: "Alfred", Body: "Selected body",
				SourceURL: "https://example.test/pty",
			}, "PTY capture", "", nil, []capture.Attachment{{
				ID: "proof", Name: "proof.png", Path: attachment, ByteCount: 25, IsImage: true,
			}}, time.Unix(10, 0))
			ws.CommitCapture(capture.Request{Title: "Older capture", Origin: "CLI", Body: "Older body"}, "Older capture", "", nil, nil, time.Unix(5, 0))
			workspacePath := filepath.Join(dir, "workspace.json")
			if err := ws.Save(workspacePath); err != nil {
				t.Fatal(err)
			}

			command := exec.Command(os.Args[0], "-test.run=^TestCrowInboxKanbanPTYHelperProcess$")
			command.Env = append(os.Environ(),
				"CROW_INBOX_KANBAN_PTY_HELPER=1",
				"CROW_WORKSPACE_PATH="+workspacePath,
				"CROW_DISABLE_CAPTURE_URL=1",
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
			if err := pty.Setsize(terminal, &pty.Winsize{Rows: uint16(size.rows), Cols: uint16(size.cols)}); err != nil {
				t.Fatal(err)
			}
			var mu sync.Mutex
			emulator := vt.NewSafeEmulator(size.cols, size.rows)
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
				if !waitFor(fragment, 8*time.Second) {
					t.Fatalf("never rendered %q at %dx%d: %q", fragment, size.cols, size.rows, screen())
				}
			}
			send := func(value string) {
				t.Helper()
				if _, err := terminal.Write([]byte(value)); err != nil {
					t.Fatal(err)
				}
			}

			expect("Crow · Board")
			send("i")
			expect("Crow · Inbox · Active")
			expect("PTY capture")
			expect("Older capture")
			wall := screen()
			if size.cols >= 100 {
				sameRow := false
				for _, line := range strings.Split(wall, "\n") {
					if strings.Contains(line, "PTY capture") && strings.Contains(line, "Older capture") {
						sameRow = true
					}
				}
				if !sameRow {
					t.Fatalf("wide PTY card wall did not place cards side by side:\n%s", wall)
				}
			} else {
				for _, line := range strings.Split(wall, "\n") {
					if strings.Contains(line, "PTY capture") && strings.Contains(line, "Older capture") {
						t.Fatalf("narrow PTY card wall was not a single stack:\n%s", wall)
					}
				}
			}

			// Space opens the shared bottom-right leader; Copy to board uses the
			// board chooser and exact column selection.
			send(" ")
			expect("Copy to board")
			expect("Move to board")
			expect("Esc close")
			send("c")
			expect("Board · Current")
			expect("Recent · Recent")
			send("1")
			expect("Choose column")
			expect("To do")
			expect("Done")
			send("2")
			expect("Copied")
			boardAfterCopy := mustReadFile(t, boardPath)
			if !strings.Contains(boardAfterCopy, "## Done\n- [ ] PTY capture\n  Selected body\n  [example.test](https://example.test/pty)\n  ![proof.png](<file://"+attachment+">)\n  Origin: Alfred\n") {
				t.Fatalf("PTY copy did not write the capture representation at the top of Done:\n%s", boardAfterCopy)
			}
			if !strings.Contains(boardAfterCopy, "%% kanban:settings") {
				t.Fatalf("PTY copy lost unrelated board settings:\n%s", boardAfterCopy)
			}
			persisted, err := workspace.Load(workspacePath)
			if err != nil {
				t.Fatal(err)
			}
			if len(persisted.ActiveInbox()) != 2 || len(persisted.FiledInbox()) != 0 {
				t.Fatalf("PTY copy changed Active/Filed: active=%d filed=%d", len(persisted.ActiveInbox()), len(persisted.FiledInbox()))
			}
			copied, _ := persisted.InboxItem(newer.ID)
			if copied.IsFiled() || len(copied.Copies) != 1 || copied.Copies[0].ColumnTitle != "Done" {
				t.Fatalf("PTY copy metadata = %#v", copied)
			}
			if mustReadFile(t, attachment) != "original attachment bytes" {
				t.Fatal("PTY copy changed the durable attachment")
			}

			// Repeating the same copy does not duplicate the task.
			send(" ")
			expect("Copy to board")
			send("c")
			expect("Board · Current")
			send("1")
			expect("Choose column")
			send("2")
			expect("Already copied")
			if got := mustReadFile(t, boardPath); got != boardAfterCopy {
				t.Fatalf("repeated PTY copy rewrote the board:\n%s", got)
			}

			// Move uses the same chooser, leaves Active, and records Filed history.
			send(" ")
			expect("Move to board")
			send("m")
			expect("Board · Current")
			send("1")
			expect("Choose column")
			send("1")
			expect("Moved")
			boardAfterMove := mustReadFile(t, boardPath)
			if !strings.Contains(boardAfterMove, "## To do\n- [ ] PTY capture\n  Selected body\n") {
				t.Fatalf("PTY move did not insert at the top of To do:\n%s", boardAfterMove)
			}
			persisted, err = workspace.Load(workspacePath)
			if err != nil {
				t.Fatal(err)
			}
			if len(persisted.ActiveInbox()) != 1 || len(persisted.FiledInbox()) != 1 {
				t.Fatalf("PTY move Active/Filed = %d/%d", len(persisted.ActiveInbox()), len(persisted.FiledInbox()))
			}
			filed := persisted.FiledInbox()[0]
			if !filed.DestinationIsBoard || filed.DestinationLabel != "Board · To do" || filed.ID != newer.ID {
				t.Fatalf("PTY move filed history = %#v", filed)
			}
			if mustReadFile(t, attachment) != "original attachment bytes" {
				t.Fatal("PTY move changed the durable attachment")
			}
			if got := mustReadFile(t, recentPath); !strings.Contains(got, "## Backlog") {
				t.Fatalf("PTY transfer changed an unrelated board:\n%s", got)
			}

			_, _ = terminal.Write([]byte{0x03})
			done := make(chan error, 1)
			go func() { done <- command.Wait() }()
			select {
			case <-done:
			case <-time.After(5 * time.Second):
				t.Fatalf("the PTY did not exit after ctrl+c: %q", screen())
			}
		})
	}
}

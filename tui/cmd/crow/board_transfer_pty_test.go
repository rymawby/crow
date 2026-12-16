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

func TestCrowBoardTransferPTYHelperProcess(t *testing.T) {
	if os.Getenv("CROW_BOARD_TRANSFER_PTY_HELPER") != "1" {
		return
	}
	os.Exit(run(nil, os.Stdout, os.Stderr))
}

func TestBoardCardTransfersInARealPTYAtWideAndNarrowWidths(t *testing.T) {
	if os.Getenv("CROW_BOARD_TRANSFER_PTY_HELPER") == "1" {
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
			linkedPath := filepath.Join(dir, "Linked.md")
			linkedText := "# Linked\n\nUnchanged linked note.\n"
			if err := os.WriteFile(linkedPath, []byte(linkedText), 0o600); err != nil {
				t.Fatal(err)
			}
			sourcePath := filepath.Join(dir, "Source.md")
			sourceText := "---\nkanban-plugin: board\n---\n## To do\n- [x] PTY inbox task\n  Body [[Linked]]\n- [ ] PTY board task\n  board detail\n## Later\n"
			if err := os.WriteFile(sourcePath, []byte(sourceText), 0o600); err != nil {
				t.Fatal(err)
			}
			destinationPath := filepath.Join(dir, "Destination.md")
			destinationText := "---\nkanban-plugin: board\n---\n## Queue\n- [ ] Existing\n## Empty\n## Queue\n"
			if err := os.WriteFile(destinationPath, []byte(destinationText), 0o600); err != nil {
				t.Fatal(err)
			}
			workspacePath := filepath.Join(dir, "workspace.json")
			ws := workspace.New()
			ws.CurrentBoardPath = sourcePath
			ws.RecordOpenBoard(sourcePath, "Source")
			ws.RecordOpenBoard(destinationPath, "Destination")
			ws.RecordRecentBoard(sourcePath, "Source")
			ws.RecordRecentBoard(destinationPath, "Destination")
			if err := ws.Save(workspacePath); err != nil {
				t.Fatal(err)
			}

			command := exec.Command(os.Args[0], "-test.run=^TestCrowBoardTransferPTYHelperProcess$")
			command.Env = append(os.Environ(),
				"CROW_BOARD_TRANSFER_PTY_HELPER=1",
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

			expect("Crow · Board · Source")
			expect("PTY inbox task")
			// Space leader offers both board transfer actions.
			send(" ")
			expect("Move to Inbox")
			expect("Move to board")
			expect("Esc close")
			// Move the checked multiline task to Inbox.
			send("i")
			expect("Moved")
			if got := mustReadFile(t, sourcePath); strings.Contains(got, "PTY inbox task") || strings.Contains(got, "Body [[Linked]]") {
				t.Fatalf("PTY Move to Inbox left source block:\n%s", got)
			}
			if got := mustReadFile(t, sourcePath); !strings.Contains(got, "- [ ] PTY board task\n  board detail\n") || !strings.Contains(got, "## Later\n") {
				t.Fatalf("PTY Move to Inbox damaged source:\n%s", got)
			}
			persisted, err := workspace.Load(workspacePath)
			if err != nil {
				t.Fatal(err)
			}
			if active := persisted.ActiveInbox(); len(active) != 1 || active[0].Title != "PTY inbox task" ||
				active[0].TaskSource == nil || !active[0].TaskSource.Checked || len(active[0].TaskSource.Details) != 1 {
				t.Fatalf("PTY Inbox capture = %#v", active)
			}
			// Inbox presents readable title and body.
			send("i")
			expect("Crow · Inbox · Active")
			expect("PTY inbox task")
			expect("Body [[Linked]]")
			if strings.Contains(screen(), "- [x] PTY inbox task") {
				t.Fatalf("PTY Inbox exposed raw checkbox syntax:\n%s", screen())
			}
			// Move the Inbox capture into the second duplicate Queue column;
			// the full structured block is reconstructed.
			send(" ")
			expect("Move to board")
			send("m")
			expect("Destination")
			send("2")
			expect("Choose column")
			expect("Queue · 1")
			expect("Empty")
			expect("Queue · 2")
			send("3")
			expect("Moved")
			destinationAfterInbox := mustReadFile(t, destinationPath)
			wantBlock := "- [x] PTY inbox task\n  Body [[Linked]]\n"
			if !strings.HasSuffix(destinationAfterInbox, "## Empty\n## Queue\n"+wantBlock) {
				t.Fatalf("PTY Inbox-to-board did not reconstruct block in second Queue:\n%q", destinationAfterInbox)
			}
			// Return to the source board and move its remaining card directly to
			// the first Queue column with Move to board.
			send("\x1b")
			expect("Crow · Board · Source")
			expect("PTY board task")
			send(" ")
			expect("Move to board")
			send("t")
			expect("Destination")
			send("1")
			expect("Choose column")
			send("1")
			deadline := time.Now().Add(8 * time.Second)
			for time.Now().Before(deadline) {
				latest, loadErr := workspace.Load(workspacePath)
				if loadErr == nil && len(latest.PendingBoardTransfers) == 0 &&
					strings.Contains(mustReadFile(t, destinationPath), "PTY board task") &&
					!strings.Contains(mustReadFile(t, sourcePath), "PTY board task") {
					break
				}
				time.Sleep(25 * time.Millisecond)
			}
			destinationAfterBoard := mustReadFile(t, destinationPath)
			if !strings.Contains(destinationAfterBoard, "## Queue\n- [ ] PTY board task\n  board detail\n- [ ] Existing\n") {
				t.Fatalf("PTY Move to board did not insert at top of first Queue:\n%q", destinationAfterBoard)
			}
			if strings.Count(destinationAfterBoard, "PTY board task") != 1 || strings.Count(destinationAfterBoard, "PTY inbox task") != 1 {
				t.Fatalf("PTY board transfer duplicated or lost a task:\n%q", destinationAfterBoard)
			}
			if got := mustReadFile(t, linkedPath); got != linkedText {
				t.Fatalf("PTY board transfer changed linked note: %q", got)
			}
			final, err := workspace.Load(workspacePath)
			if err != nil {
				t.Fatal(err)
			}
			if len(final.PendingBoardTransfers) != 0 || len(final.ActiveInbox()) != 0 || len(final.FiledInbox()) != 1 {
				t.Fatalf("PTY final workspace journal=%#v active=%d filed=%d", final.PendingBoardTransfers, len(final.ActiveInbox()), len(final.FiledInbox()))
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

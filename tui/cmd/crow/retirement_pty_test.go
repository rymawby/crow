package main

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/charmbracelet/x/vt"
	"github.com/creack/pty"

	"crow/tui/internal/filters"
	"crow/tui/internal/workspace"
)

// TestCrowRetirementPTYHelperProcess runs the real terminal UI inside a PTY for
// TestInboxDefaultAndWideBoardColumnsInARealPTY.
func TestCrowRetirementPTYHelperProcess(t *testing.T) {
	if os.Getenv("CROW_RETIREMENT_PTY_HELPER") != "1" {
		return
	}
	os.Exit(run(nil, os.Stdout, os.Stderr))
}

// TestInboxDefaultAndWideBoardColumnsInARealPTY drives the real binary at wide
// and narrow widths with disposable data to observe Inbox startup, palette
// discovery/opening of a 10-column marked board, width-aware visible columns,
// focused-column navigation, and board/Inbox Escape behavior.
func TestInboxDefaultAndWideBoardColumnsInARealPTY(t *testing.T) {
	if os.Getenv("CROW_RETIREMENT_PTY_HELPER") == "1" {
		t.Skip("helper process")
	}
	for _, size := range []struct {
		name      string
		cols      int
		rows      int
		wide      bool
		navigate  int
		focusedAt string
	}{
		{name: "wide", cols: 240, rows: 30, wide: true, navigate: 7, focusedAt: "Lane 08"},
		{name: "narrow", cols: 32, rows: 14, wide: false, navigate: 7, focusedAt: "Lane 08"},
	} {
		t.Run(size.name, func(t *testing.T) {
			dir := t.TempDir()
			note := filepath.Join(dir, "Member.md")
			if err := os.WriteFile(note, []byte("---\nstatus: work\n---\n# Member note\n"), 0o600); err != nil {
				t.Fatal(err)
			}
			var boardText strings.Builder
			boardText.WriteString("---\nkanban-plugin: board\n---\n")
			for index := 1; index <= 10; index++ {
				boardText.WriteString("## Lane ")
				boardText.WriteString(string(rune('0' + index/10)))
				boardText.WriteString(string(rune('0' + index%10)))
				boardText.WriteString(fmt.Sprintf("\n- [ ] Card %02d\n", index))
			}
			board := filepath.Join(dir, "Wide Board.md")
			if err := os.WriteFile(board, []byte(boardText.String()), 0o600); err != nil {
				t.Fatal(err)
			}
			ws := workspace.New()
			ws.AddFile("member-1", note, "")
			ws.LastView = "Done"
			if _, err := ws.Filters.Add(filters.Filter{Name: "Legacy filter", Text: "member"}); err != nil {
				t.Fatal(err)
			}
			ws.RecordRecentBoard(board, "Wide Board")
			workspacePath := filepath.Join(dir, "workspace.json")
			if err := ws.Save(workspacePath); err != nil {
				t.Fatal(err)
			}

			command := exec.Command(os.Args[0], "-test.run=^TestCrowRetirementPTYHelperProcess$")
			command.Env = append(os.Environ(),
				"CROW_RETIREMENT_PTY_HELPER=1",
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

			expect("Crow · Inbox · Active")
			if strings.Contains(screen(), "All work") || strings.Contains(screen(), "Lane 01") {
				t.Fatalf("startup exposed the retired aggregate board: %q", screen())
			}
			// Palette discovery/open returns the standalone 10-column board.
			send("\x10")
			expect("Command palette")
			if strings.Contains(screen(), "Legacy filter") || strings.Contains(screen(), "All work") {
				t.Fatalf("palette exposed retired aggregate routes: %q", screen())
			}
			send("Wide Board")
			expect("Wide Board")
			send("\r")
			expect("Crow · Board · Wide Board")
			if size.wide {
				for index := 1; index <= 10; index++ {
					expect(fmt.Sprintf("Lane %02d", index))
				}
			} else {
				expect("Lane 01")
				if strings.Contains(screen(), "Lane 02") {
					t.Fatalf("narrow board rendered multiple columns: %q", screen())
				}
				// 32-cell width shows one readable lane; Right moves through all
				// ten columns and follows focus horizontally.
				for step := 0; step < size.navigate; step++ {
					send("\x1b[C")
					time.Sleep(60 * time.Millisecond)
				}
				expect(size.focusedAt)
				if strings.Contains(screen(), "Lane 01") {
					t.Fatalf("narrow horizontal navigation kept the old lane: %q", screen())
				}
			}
			if size.wide {
				// Navigate to lane 8 while all lanes are visible, then resize
				// the real PTY narrow and back: focus and visible columns follow.
				for step := 0; step < size.navigate; step++ {
					send("l")
					expect(fmt.Sprintf("● Lane %02d", step+2))
				}
				expect("▶ [ ] Card 08")
				if err := pty.Setsize(terminal, &pty.Winsize{Rows: 16, Cols: 40}); err != nil {
					t.Fatal(err)
				}
				emulator.Resize(40, 16)
				expect("Lane 08")
				if strings.Contains(screen(), "Lane 01") {
					t.Fatalf("narrow resize did not follow the focused lane: %q", screen())
				}
				if err := pty.Setsize(terminal, &pty.Winsize{Rows: uint16(size.rows), Cols: uint16(size.cols)}); err != nil {
					t.Fatal(err)
				}
				emulator.Resize(size.cols, size.rows)
				for index := 1; index <= 10; index++ {
					expect(fmt.Sprintf("Lane %02d", index))
				}
			}

			// Escape from the last board returns to Inbox; Escape at root Inbox
			// stays on Inbox and never reveals the aggregate fixed board.
			send("\x1b")
			expect("Crow · Inbox · Active")
			send("\x1b")
			time.Sleep(150 * time.Millisecond)
			if view := screen(); !strings.Contains(view, "Crow · Inbox · Active") || strings.Contains(view, "All work") {
				t.Fatalf("root Inbox Escape exposed the retired board: %q", view)
			}

			_, _ = terminal.Write([]byte{0x03})
			done := make(chan error, 1)
			go func() { done <- command.Wait() }()
			select {
			case <-done:
			case <-time.After(5 * time.Second):
				t.Fatalf("the terminal did not exit after ctrl+c: %q", screen())
			}

			persisted, err := workspace.Load(workspacePath)
			if err != nil {
				t.Fatal(err)
			}
			if len(persisted.Files) != 1 || persisted.Files[0].ID != "member-1" ||
				persisted.LastView != "Done" || len(persisted.Filters) != 1 ||
				persisted.Filters[0].Name != "Legacy filter" {
				t.Fatalf("legacy workspace records changed: %#v", persisted)
			}
			if persisted.CurrentBoardPath != "" {
				t.Fatalf("closing the last board left currentBoardPath set: %q", persisted.CurrentBoardPath)
			}
			if _, err := os.Stat(board); err != nil {
				t.Fatalf("closing the board deleted its file: %v", err)
			}
			if got, err := os.ReadFile(note); err != nil || !strings.Contains(string(got), "# Member note") {
				t.Fatalf("source note changed: %q err=%v", got, err)
			}
		})
	}
}

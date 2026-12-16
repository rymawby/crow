package agents

import (
	"testing"
	"time"
)

// TestTerminalCursorReportsTheEmulatorPosition covers the visible-cursor feed.
// A live process's emulator cursor must be exposed, an idle terminal must not
// fabricate one, and a hidden cursor must be reported rather than guessed at.
func TestTerminalCursorReportsTheEmulatorPosition(t *testing.T) {
	terminal := NewTerminal(TerminalOptions{Starter: PTYStarter{}, Width: 80, Height: 24})
	if _, _, _, ok := terminal.Cursor(); ok {
		t.Fatal("an idle terminal reported a cursor")
	}
	if err := terminal.Start(fixtureLaunch(t)); err != nil {
		t.Fatalf("start: %v", err)
	}
	defer terminal.Stop()
	eventually(t, 3*time.Second, func() bool {
		terminal.Check(time.Now())
		return terminal.State().Kind == ProcessReady
	}, "fixture never became ready")

	// The fixture prints text, then waits on a line; the cursor sits after the
	// echo on its input line. It must be a real position inside the emulator.
	column, row, hidden, ok := terminal.Cursor()
	if !ok {
		t.Fatal("a live terminal reported no cursor")
	}
	if row < 0 || row >= 24 || column < 0 || column >= 80 {
		t.Fatalf("cursor %d,%d outside the 80x24 emulator", column, row)
	}
	if hidden {
		t.Fatal("the fixture cursor is reported hidden while it should be visible")
	}
}

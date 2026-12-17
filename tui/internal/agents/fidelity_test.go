package agents

import (
	"bytes"
	"io"
	"strings"
	"sync"
	"testing"
	"time"

	uv "github.com/charmbracelet/ultraviolet"
)

type fidelityProcess struct {
	mu     sync.Mutex
	out    bytes.Buffer
	writes bytes.Buffer
	notify chan struct{}
	done   chan struct{}
	closed bool
}

func newFidelityProcess() *fidelityProcess {
	return &fidelityProcess{notify: make(chan struct{}), done: make(chan struct{})}
}

func (p *fidelityProcess) Read(buffer []byte) (int, error) {
	for {
		p.mu.Lock()
		if p.out.Len() > 0 {
			n, _ := p.out.Read(buffer)
			p.mu.Unlock()
			return n, nil
		}
		if p.closed {
			p.mu.Unlock()
			return 0, io.EOF
		}
		ch := p.notify
		p.mu.Unlock()
		<-ch
	}
}

func (p *fidelityProcess) Write(buffer []byte) (int, error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.closed {
		return 0, io.ErrClosedPipe
	}
	return p.writes.Write(buffer)
}

func (p *fidelityProcess) Resize(int, int) error { return nil }

func (p *fidelityProcess) Wait() (int32, error) {
	<-p.done
	return 0, nil
}

func (p *fidelityProcess) Close() error {
	p.mu.Lock()
	defer p.mu.Unlock()
	if !p.closed {
		p.closed = true
		close(p.done)
		close(p.notify)
	}
	return nil
}

func (p *fidelityProcess) Feed(value string) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.closed {
		return
	}
	p.out.WriteString(value)
	close(p.notify)
	p.notify = make(chan struct{})
}

func (p *fidelityProcess) Written() string {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.writes.String()
}

type fidelityStarter struct{ process *fidelityProcess }

func (s fidelityStarter) Start(Launch) (Process, error) { return s.process, nil }

func newFidelityTerminal(t *testing.T) (*Terminal, *fidelityProcess) {
	t.Helper()
	process := newFidelityProcess()
	terminal := NewTerminal(TerminalOptions{
		Starter:          fidelityStarter{process: process},
		Width:            80,
		Height:           24,
		ReadyImmediately: true,
	})
	t.Cleanup(terminal.Stop)
	if err := terminal.Start(Launch{Columns: 80, Rows: 24}); err != nil {
		t.Fatalf("start: %v", err)
	}
	return terminal, process
}

func TestTerminalRenderPreservesStylesBackgroundAndCursorState(t *testing.T) {
	terminal, process := newFidelityTerminal(t)
	process.Feed("\x1b[1;1H\x1b[38;2;1;2;3;48;2;4;5;6;1mX\x1b[0m\x1b[48;2;4;5;6m   \x1b[0m\x1b[6 q")
	eventually(t, 3*time.Second, func() bool {
		return strings.Contains(terminal.Render(), "X") && terminal.CursorState().OK
	}, "emulator never rendered styled content")
	rendered := terminal.Render()
	for _, want := range []string{"38;2;1;2;3", "48;2;4;5;6", "X"} {
		if !strings.Contains(rendered, want) {
			t.Errorf("render lost %q: %q", want, rendered)
		}
	}
	state := terminal.CursorState()
	if state.Shape != "bar" || state.Blink {
		t.Fatalf("cursor state = %+v, want steady bar", state)
	}
	process.Feed("\x1b[?25l")
	eventually(t, 3*time.Second, func() bool { return terminal.CursorState().Hidden }, "hidden cursor was not reported")
}

func TestTerminalRenderAppliesExplicitTerminalDefaultBackground(t *testing.T) {
	terminal, process := newFidelityTerminal(t)
	// Neovim/LazyVim can set the terminal's default background with OSC 11 and
	// then rely on default-styled trailing cells. Render must apply that
	// explicit background to cells without their own SGR background.
	process.Feed("\x1b]11;rgb:2222/2424/3636\x07HELLO\x1b[0m")
	eventually(t, 3*time.Second, func() bool {
		return strings.Contains(terminal.Render(), "HELLO")
	}, "fixture did not render")
	rendered := terminal.Render()
	if !strings.Contains(rendered, "48;2;34;36;54") {
		t.Fatalf("explicit OSC 11 background was not applied to default cells: %q", rendered)
	}
}

func TestTerminalRenderEraseLineKeepsCurrentBackground(t *testing.T) {
	terminal, process := newFidelityTerminal(t)
	// Neovim writes SGR Normal background then EL (CSI K) for the rest of the
	// line; erased trailing cells must retain that background.
	process.Feed("\x1b[1;1H\x1b[38;2;200;211;245m\x1b[48;2;34;36;54mABC\x1b[K")
	eventually(t, 3*time.Second, func() bool {
		return strings.Contains(terminal.Render(), "ABC")
	}, "fixture did not render")
	line := strings.Split(terminal.Render(), "\n")[0]
	lines := uv.NewStyledString(line).Lines(0)
	if len(lines) == 0 {
		t.Fatal("rendered line had no cells")
	}
	cells := lines[0]
	for x := 0; x < 10; x++ {
		if x >= len(cells) {
			t.Fatalf("rendered line %q has %d cells, want at least 10", line, len(cells))
		}
		cell := cells[x]
		if cell.Style.Bg == nil {
			t.Fatalf("cell %d %q lost erased-line background in %q", x, cell.Content, line)
		}
		r, g, b, _ := cell.Style.Bg.RGBA()
		if uint8(r>>8) != 34 || uint8(g>>8) != 36 || uint8(b>>8) != 54 {
			t.Fatalf("cell %d background = %d,%d,%d, want 34,36,54", x, r>>8, g>>8, b>>8)
		}
	}
}

func TestTerminalRenderEraseDisplayKeepsCurrentBackground(t *testing.T) {
	terminal, process := newFidelityTerminal(t)
	// Neovim's full redraw sets the Normal background, homes the cursor, sends
	// ED 2 (CSI 2 J) and then relies on background erase for trailing cells.
	process.Feed("\x1b[1;1H\x1b[38;2;200;211;245m\x1b[48;2;34;36;54m\x1b[H\x1b[2JHELLO")
	eventually(t, 3*time.Second, func() bool {
		return strings.Contains(terminal.Render(), "HELLO")
	}, "fixture did not render after ED 2")
	lines := strings.Split(terminal.Render(), "\n")
	cells := uv.NewStyledString(lines[0]).Lines(0)[0]
	for x := 10; x < 70; x++ {
		cell := cells[x]
		if cell.Style.Bg == nil {
			t.Fatalf("cell %d %q lost ED 2 background in line %q", x, cell.Content, lines[0])
		}
		r, g, b, _ := cell.Style.Bg.RGBA()
		if uint8(r>>8) != 34 || uint8(g>>8) != 36 || uint8(b>>8) != 54 {
			t.Fatalf("cell %d background = %d,%d,%d, want 34,36,54", x, r>>8, g>>8, b>>8)
		}
	}
}

func TestBackgroundEraseRewriterHandlesSplitSequences(t *testing.T) {
	var rewriter backgroundEraseRewriter
	var got []byte
	for _, chunk := range [][]byte{[]byte("a\x1b["), []byte("2"), []byte("Jb\x1b[3J")} {
		got = append(got, rewriter.Feed(chunk)...)
	}
	want := "a" + string(eraseDisplayReplacement) + "b\x1b[3J"
	if string(got) != want {
		t.Fatalf("rewritten output = %q, want %q", got, want)
	}
}

func TestTerminalTracksMouseModeAndSendsModeAwareMouseEvents(t *testing.T) {
	terminal, process := newFidelityTerminal(t)
	if terminal.MouseEnabled() {
		t.Fatal("mouse reported enabled before child enabled it")
	}
	if err := terminal.SendMouse(uv.MouseClickEvent{X: 1, Y: 1, Button: uv.MouseLeft}); err != nil {
		t.Fatalf("send mouse while disabled: %v", err)
	}
	time.Sleep(30 * time.Millisecond)
	if got := process.Written(); got != "" {
		t.Fatalf("mouse event reached child while mouse was disabled: %q", got)
	}
	process.Feed("\x1b[?1002h\x1b[?1006h")
	eventually(t, 3*time.Second, terminal.MouseEnabled, "mouse mode was not tracked")
	for _, send := range []struct {
		event uv.MouseEvent
		want  string
	}{
		{uv.MouseClickEvent{X: 4, Y: 2, Button: uv.MouseLeft, Mod: uv.ModShift}, "\x1b[<4;5;3M"},
		{uv.MouseMotionEvent{X: 6, Y: 2, Button: uv.MouseLeft}, "\x1b[<32;7;3M"},
		{uv.MouseReleaseEvent{X: 4, Y: 2, Button: uv.MouseLeft}, "\x1b[<0;5;3m"},
		{uv.MouseWheelEvent{X: 1, Y: 1, Button: uv.MouseWheelUp}, "\x1b[<64;2;2M"},
	} {
		if err := terminal.SendMouse(send.event); err != nil {
			t.Fatalf("send mouse: %v", err)
		}
		eventually(t, 3*time.Second, func() bool { return strings.Contains(process.Written(), send.want) },
			"mouse event "+send.want+" was not delivered")
	}
	process.Feed("\x1b[?1002l")
	eventually(t, 3*time.Second, func() bool { return !terminal.MouseEnabled() }, "mouse mode disable was not tracked")
}

func TestTerminalSendPasteRespectsBracketedPasteMode(t *testing.T) {
	terminal, process := newFidelityTerminal(t)
	process.Feed("\x1b[?2004h")
	time.Sleep(30 * time.Millisecond)
	if err := terminal.SendPaste("a\nb"); err != nil {
		t.Fatalf("send bracketed paste: %v", err)
	}
	eventually(t, 3*time.Second, func() bool {
		return strings.Contains(process.Written(), "\x1b[200~a\nb\x1b[201~")
	}, "bracketed paste was not sent")

	plainTerminal, plainProcess := newFidelityTerminal(t)
	if err := plainTerminal.SendPaste("raw"); err != nil {
		t.Fatalf("send raw paste: %v", err)
	}
	eventually(t, 3*time.Second, func() bool { return plainProcess.Written() == "raw" },
		"raw paste was not sent without bracketed paste mode")
}

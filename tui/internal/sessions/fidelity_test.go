package sessions

import (
	"strings"
	"testing"
	"time"
)

func TestSnapshotPreservesStyledLinesBackgroundAndCursorShape(t *testing.T) {
	server, starter, note, _ := testHost(t)
	key := NoteKey(note)
	resp := server.Handle(Request{Op: "open-editor", Key: key, NotePath: note, Title: "Card"})
	if resp.Error != "" {
		t.Fatal(resp.Error)
	}
	starter.proc(0).Feed("\x1b[1;1H\x1b[38;2;11;22;33;48;2;44;55;66;1mSNAP_STYLE\x1b[0m" +
		"\x1b[48;2;44;55;66m   \x1b[0m\x1b[6 q")
	eventually(t, func() bool {
		view := server.Handle(Request{Op: "snapshot"}).Snapshot.Sessions[0]
		joined := strings.Join(view.EditorLines, "\n")
		return strings.Contains(joined, "SNAP_STYLE") &&
			strings.Contains(joined, "38;2;11;22;33") &&
			strings.Contains(joined, "48;2;44;55;66") &&
			view.EditorCursor.Shape == "bar" && !view.EditorCursor.Blink
	}, "snapshot lost styles/background/cursor shape")
}

func TestMouseRequestEncodesEventsGatedByChildModes(t *testing.T) {
	server, starter, note, _ := testHost(t)
	key := NoteKey(note)
	server.Handle(Request{Op: "open-editor", Key: key, NotePath: note, Title: "Card"})
	proc := starter.proc(0)
	proc.Feed("\x1b[?1002h\x1b[?1006hREADY_MOUSE")
	eventually(t, func() bool {
		view := server.Handle(Request{Op: "snapshot"}).Snapshot.Sessions[0]
		return view.EditorMouse && strings.Contains(strings.Join(view.EditorLines, "\n"), "READY_MOUSE")
	}, "host did not report child mouse mode")
	for _, req := range []struct {
		mouse MouseInput
		want  string
	}{
		{MouseInput{X: 4, Y: 2, Action: "press", Button: "left", Mods: []string{"shift"}}, "\x1b[<4;5;3M"},
		{MouseInput{X: 6, Y: 2, Action: "motion", Button: "left"}, "\x1b[<32;7;3M"},
		{MouseInput{X: 4, Y: 2, Action: "release", Button: "left"}, "\x1b[<0;5;3m"},
		{MouseInput{X: 1, Y: 1, Action: "wheel", Button: "wheel-up"}, "\x1b[<64;2;2M"},
	} {
		resp := server.Handle(Request{Op: "mouse", Key: key, Pane: PaneEditor, Mouse: &req.mouse})
		if resp.Error != "" {
			t.Fatalf("mouse request failed: %s", resp.Error)
		}
		eventually(t, func() bool { return strings.Contains(proc.Written(), req.want) },
			"mouse output missing "+req.want+": "+proc.Written())
	}
	proc.Feed("\x1b[?1002l")
	eventually(t, func() bool {
		view := server.Handle(Request{Op: "snapshot"}).Snapshot.Sessions[0]
		return !view.EditorMouse
	}, "host did not clear child mouse mode")
}

func TestMouseRequestWithoutChildMouseModeWritesNothing(t *testing.T) {
	server, starter, note, _ := testHost(t)
	key := NoteKey(note)
	server.Handle(Request{Op: "open-editor", Key: key, NotePath: note, Title: "Card"})
	proc := starter.proc(0)
	proc.Feed("NO_MOUSE_MODE")
	eventually(t, func() bool {
		view := server.Handle(Request{Op: "snapshot"}).Snapshot.Sessions[0]
		return strings.Contains(strings.Join(view.EditorLines, "\n"), "NO_MOUSE_MODE") && !view.EditorMouse
	}, "fixture did not render")
	resp := server.Handle(Request{Op: "mouse", Key: key, Pane: PaneEditor, Mouse: &MouseInput{X: 1, Y: 1, Action: "press", Button: "left"}})
	if resp.Error != "" {
		t.Fatalf("disabled mouse request returned error: %s", resp.Error)
	}
	time.Sleep(40 * time.Millisecond)
	if got := proc.Written(); got != "" {
		t.Fatalf("disabled mouse reach child: %q", got)
	}
}

func TestPasteUsesChildBracketedPasteMode(t *testing.T) {
	server, starter, note, _ := testHost(t)
	key := NoteKey(note)
	server.Handle(Request{Op: "open-editor", Key: key, NotePath: note, Title: "Card"})
	proc := starter.proc(0)
	proc.Feed("\x1b[?2004hBRACKETED")
	eventually(t, func() bool {
		view := server.Handle(Request{Op: "snapshot"}).Snapshot.Sessions[0]
		return strings.Contains(strings.Join(view.EditorLines, "\n"), "BRACKETED")
	}, "fixture did not render bracketed marker")
	resp := server.Handle(Request{Op: "paste", Key: key, Pane: PaneEditor, Data: []byte("a\nb")})
	if resp.Error != "" {
		t.Fatalf("paste request failed: %s", resp.Error)
	}
	eventually(t, func() bool { return strings.Contains(proc.Written(), "\x1b[200~a\nb\x1b[201~") },
		"bracketed paste not sent: "+proc.Written())

	proc.Feed("\x1b[?2004lPLAIN")
	eventually(t, func() bool {
		view := server.Handle(Request{Op: "snapshot"}).Snapshot.Sessions[0]
		return strings.Contains(strings.Join(view.EditorLines, "\n"), "PLAIN")
	}, "fixture did not render plain marker")
	before := proc.Written()
	resp = server.Handle(Request{Op: "paste", Key: key, Pane: PaneEditor, Data: []byte("raw")})
	if resp.Error != "" {
		t.Fatalf("raw paste request failed: %s", resp.Error)
	}
	eventually(t, func() bool { return strings.HasPrefix(proc.Written()[len(before):], "raw") },
		"raw paste not sent: "+proc.Written()[len(before):])
}

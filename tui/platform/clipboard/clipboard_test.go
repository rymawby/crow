package clipboard

import (
	"errors"
	"strings"
	"testing"
)

type fakeRunner struct {
	available map[string]string
	runs      []string
	stdin     []string
}

func (f *fakeRunner) LookPath(name string) (string, error) {
	if path, ok := f.available[name]; ok {
		return path, nil
	}
	return "", errors.New("not found")
}

func (f *fakeRunner) Run(name string, args []string, stdin string) (string, error) {
	f.runs = append(f.runs, name+" "+strings.Join(args, " "))
	f.stdin = append(f.stdin, stdin)
	if name == "pbpaste" || name == "wl-paste" {
		return "clipboard text", nil
	}
	return "", nil
}

func TestMacUsesPbcopyAndPbpaste(t *testing.T) {
	runner := &fakeRunner{available: map[string]string{"pbcopy": "/usr/bin/pbcopy", "pbpaste": "/usr/bin/pbpaste"}}
	system := NewWithRunner("darwin", runner)
	if err := system.WriteText("hello\nworld"); err != nil {
		t.Fatal(err)
	}
	if got := runner.stdin[0]; got != "hello\nworld" {
		t.Errorf("stdin = %q, want exact text", got)
	}
	if text, err := system.ReadText(); err != nil || text != "clipboard text" {
		t.Errorf("read = %q, %v", text, err)
	}
	if runner.runs[0] != "pbcopy " {
		t.Errorf("runs = %v", runner.runs)
	}
}

func TestLinuxUsesWaylandThenXclip(t *testing.T) {
	wayland := &fakeRunner{available: map[string]string{"wl-copy": "/usr/bin/wl-copy", "wl-paste": "/usr/bin/wl-paste"}}
	if err := NewWithRunner("linux", wayland).WriteText("text"); err != nil {
		t.Fatal(err)
	}
	if len(wayland.runs) != 1 || !strings.HasPrefix(wayland.runs[0], "wl-copy") {
		t.Errorf("wayland runs = %v", wayland.runs)
	}

	x11 := &fakeRunner{available: map[string]string{"xclip": "/usr/bin/xclip"}}
	if err := NewWithRunner("linux", x11).WriteText("text"); err != nil {
		t.Fatal(err)
	}
	if len(x11.runs) != 1 || !strings.Contains(x11.runs[0], "xclip") || !strings.Contains(x11.runs[0], "-selection clipboard") {
		t.Errorf("xclip runs = %v", x11.runs)
	}
}

func TestMissingClipboardToolIsActionable(t *testing.T) {
	system := NewWithRunner("linux", &fakeRunner{})
	if _, err := system.ReadText(); err == nil || !strings.Contains(strings.ToLower(err.Error()), "clipboard") {
		t.Errorf("read error = %v", err)
	}
	if err := system.WriteText("x"); err == nil {
		t.Error("write without a tool succeeded")
	}
}

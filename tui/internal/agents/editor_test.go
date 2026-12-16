package agents

import (
	"testing"
)

func TestNvimAvailableUsesOnlyTheNvimProbe(t *testing.T) {
	if NvimAvailable(nil) {
		t.Fatal("a nil probe must not report Neovim available")
	}
	if NvimAvailable(func(string) bool { return false }) {
		t.Fatal("a missing nvim must not report Neovim available")
	}
	seen := ""
	available := NvimAvailable(func(name string) bool {
		seen = name
		return name == "nvim"
	})
	if !available {
		t.Fatal("an installed nvim must report Neovim available")
	}
	if seen != "nvim" {
		t.Fatalf("probe asked for %q, want nvim", seen)
	}
}

func TestNvimLaunchOpensTheDraftWithHostConfiguration(t *testing.T) {
	launch := NvimLaunch("/staging/edit.md", 96, 32)
	if launch.Executable != "nvim" {
		t.Fatalf("executable = %q, want nvim", launch.Executable)
	}
	if len(launch.Args) != 1 || launch.Args[0] != "/staging/edit.md" {
		t.Fatalf("args = %v, want exactly the draft path", launch.Args)
	}
	for _, arg := range launch.Args {
		if arg == "--clean" || arg == "-u" || arg == "NONE" {
			t.Fatalf("arg %q disables the host configuration", arg)
		}
	}
	if launch.Columns != 96 || launch.Rows != 32 {
		t.Fatalf("size = %dx%d, want 96x32", launch.Columns, launch.Rows)
	}
	if zero := NvimLaunch("", 0, 0); zero.Columns <= 0 || zero.Rows <= 0 {
		t.Fatalf("zero sizes were not normalized: %+v", zero)
	}
}

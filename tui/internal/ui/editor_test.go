package ui

import (
	"strings"
	"testing"
)

func TestEditorCommandPassesNotePathAsOneArgument(t *testing.T) {
	path := "/tmp/notes/a b; $(touch evil).md"
	command := editorCommand("vim -f", path)
	if len(command.Args) != 3 {
		t.Fatalf("args = %#v, want editor, flag and one path", command.Args)
	}
	if command.Args[0] != "vim" || command.Args[1] != "-f" || command.Args[2] != path {
		t.Errorf("args = %#v, want the path untouched as one argument", command.Args)
	}
	for _, arg := range command.Args {
		if strings.Contains(arg, "sh -c") {
			t.Errorf("editor command uses a shell: %#v", command.Args)
		}
	}
	fallback := editorCommand("", path)
	if !strings.HasSuffix(fallback.Path, "vi") {
		t.Errorf("fallback editor = %q, want vi", fallback.Path)
	}
}

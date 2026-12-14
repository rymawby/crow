package workspace

import (
	"errors"
	"os"
	"path/filepath"
	"testing"

	"crow/tui/internal/markdown"
)

func TestRoundTripsPlacementOrderingAndLastView(t *testing.T) {
	path := filepath.Join(t.TempDir(), "workspace.json")
	w := New()
	w.AddFile("a", "/tmp/b.md", markdown.Work)
	w.AddFile("b", "/tmp/a.md", markdown.Triage)
	w.LastView = "Backlog"
	w.NewNoteFolder = "/tmp/notes"
	w.RecordOpenBoard("/tmp/Board.md", "Board")
	w.CurrentBoardPath = "/tmp/Board.md"
	w.AddVault("v", "/tmp/vault")
	w.AddDraft(Draft{ID: "d", TargetPath: "/tmp/a.md", DraftPath: "/tmp/draft.md", TargetKind: "note"})
	if err := w.Save(path); err != nil {
		t.Fatal(err)
	}
	got, err := Load(path)
	if err != nil {
		t.Fatal(err)
	}
	if len(got.Files) != 2 || got.Files[0].ID != "a" || got.Files[0].Override != markdown.Work || got.Files[1].ID != "b" {
		t.Errorf("files = %#v, want original order and overrides", got.Files)
	}
	if got.LastView != "Backlog" || got.NewNoteFolder != "/tmp/notes" {
		t.Errorf("last view/folder = %q/%q", got.LastView, got.NewNoteFolder)
	}
	if len(got.OpenBoards) != 1 || got.CurrentBoardPath != "/tmp/Board.md" {
		t.Errorf("boards = %#v, current %q", got.OpenBoards, got.CurrentBoardPath)
	}
	if len(got.Vaults) != 1 || got.Vaults[0].Path != "/tmp/vault" {
		t.Errorf("vaults = %#v", got.Vaults)
	}
	if len(got.Drafts) != 1 || got.Drafts[0].DraftPath != "/tmp/draft.md" {
		t.Errorf("drafts = %#v", got.Drafts)
	}
}

func TestNativeWorkspaceIsRejectedAndLeftUntouched(t *testing.T) {
	path := filepath.Join(t.TempDir(), "workspace.json")
	native := `{"files":[{"id":"7B8C9E42-2C75-4C2A-9340-9C4E4D0C0A11","bookmark":"AQID","path":"/tmp/note.md","override":"work"}],"filters":[],"activeView":"All work"}`
	if err := os.WriteFile(path, []byte(native), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := Load(path); !errors.Is(err, ErrNativeWorkspace) {
		t.Fatalf("error = %v, want ErrNativeWorkspace", err)
	}
	after, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if string(after) != native {
		t.Error("the native workspace was modified")
	}
}

func TestUnrecognizedJSONIsNotReplaced(t *testing.T) {
	path := filepath.Join(t.TempDir(), "workspace.json")
	original := `{"schema":"something.else","files":[]}`
	if err := os.WriteFile(path, []byte(original), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := Load(path); !errors.Is(err, ErrUnrecognizedWorkspace) {
		t.Fatalf("error = %v, want ErrUnrecognizedWorkspace", err)
	}
	after, _ := os.ReadFile(path)
	if string(after) != original {
		t.Error("unrecognized workspace was modified")
	}
}

func TestMissingOrEmptyWorkspaceStartsFresh(t *testing.T) {
	dir := t.TempDir()
	for _, name := range []string{"missing.json", "empty.json"} {
		path := filepath.Join(dir, name)
		if name == "empty.json" {
			if err := os.WriteFile(path, nil, 0o600); err != nil {
				t.Fatal(err)
			}
		}
		got, err := Load(path)
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		if got.Schema != Schema || got.LastView != "All work" {
			t.Errorf("%s: %#v", name, got)
		}
	}
}

func TestDuplicateMembershipIdentifiersAreRejected(t *testing.T) {
	path := filepath.Join(t.TempDir(), "workspace.json")
	data := `{"schema":"crow.terminal.workspace.v1","files":[{"id":"same","path":"/tmp/a.md"},{"id":"same","path":"/tmp/b.md"}]}`
	if err := os.WriteFile(path, []byte(data), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := Load(path); !errors.Is(err, ErrUnrecognizedWorkspace) {
		t.Fatalf("error = %v, want ErrUnrecognizedWorkspace", err)
	}
}

func TestDefaultPathSeparatesTerminalAndNativeWorkspaces(t *testing.T) {
	env := func(values map[string]string) func(string) string {
		return func(key string) string { return values[key] }
	}
	got, err := DefaultPath(env(map[string]string{"CROW_WORKSPACE_PATH": "/tmp/fixture/workspace.json"}), "darwin")
	if err != nil || got != "/tmp/fixture/workspace.json" {
		t.Errorf("override path = %q, %v", got, err)
	}
	darwin, err := DefaultPath(env(nil), "darwin")
	if err != nil {
		t.Fatal(err)
	}
	if filepath.Base(filepath.Dir(darwin)) != "CrowTerminal" {
		t.Errorf("darwin default = %q, want a CrowTerminal directory", darwin)
	}
	linux, err := DefaultPath(env(map[string]string{"XDG_STATE_HOME": "/tmp/state"}), "linux")
	if err != nil || linux != "/tmp/state/crow/workspace.json" {
		t.Errorf("linux default = %q, %v", linux, err)
	}
}

func TestRemovingMembershipNeverTouchesTheSourceNote(t *testing.T) {
	dir := t.TempDir()
	note := filepath.Join(dir, "note.md")
	if err := os.WriteFile(note, []byte("# Note"), 0o600); err != nil {
		t.Fatal(err)
	}
	w := New()
	file, added := w.AddFile("a", note, "")
	if !added {
		t.Fatal("expected the file to be added")
	}
	if !w.RemoveFile(file.ID) {
		t.Fatal("expected the membership to be removed")
	}
	if _, err := os.Stat(note); err != nil {
		t.Fatalf("source note disappeared: %v", err)
	}
}

func TestAddFileIsIdempotentByPath(t *testing.T) {
	w := New()
	if _, added := w.AddFile("a", "/tmp/note.md", ""); !added {
		t.Fatal("first add failed")
	}
	file, added := w.AddFile("b", "/tmp/./note.md", "")
	if added || file.ID != "a" {
		t.Errorf("second add = %#v, %v; want existing a, false", file, added)
	}
}

func TestStaleWorkspaceSavePreservesOtherSessionChanges(t *testing.T) {
	path := filepath.Join(t.TempDir(), "workspace.json")
	first, err := Load(path)
	if err != nil {
		t.Fatal(err)
	}
	second, err := Load(path)
	if err != nil {
		t.Fatal(err)
	}
	first.AddFile("first", "/fixture/a.md", "")
	if err := first.Save(path); err != nil {
		t.Fatal(err)
	}
	second.AddFile("second", "/fixture/b.md", "")
	if err := second.Save(path); err == nil {
		t.Fatal("a stale workspace save succeeded")
	}
	current, err := Load(path)
	if err != nil {
		t.Fatal(err)
	}
	if len(current.Files) != 1 || current.Files[0].ID != "first" {
		t.Fatalf("first session's changes were lost: %+v", current.Files)
	}
}

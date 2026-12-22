package inboxattr

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func writeFixture(t *testing.T, path, content string) string {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
	return path
}

func TestResolvePrecedenceAndBoardProvenance(t *testing.T) {
	dir := t.TempDir()
	board := writeFixture(t, filepath.Join(dir, "Roadmap Board.md"),
		"---\nkanban-plugin: board\nproject: Board Project\n---\n## Doing\n")
	note := writeFixture(t, filepath.Join(dir, "Note.md"),
		"---\nproject: Note Project\nagent_board: "+board+"\n---\n# Note\n")

	cases := []struct {
		name   string
		source Source
		want   string
		kind   Kind
	}{
		{
			name:   "explicit note project wins over recorded board project",
			source: Source{NotePath: note, RecordedBoardPath: board},
			want:   "Project: Note Project",
			kind:   KindNoteProject,
		},
		{
			name:   "recorded board project is attributed with provenance when note has no project",
			source: Source{NotePath: writeFixture(t, filepath.Join(dir, "No Project.md"), "---\ntitle: Work\n---\n# Work\n"), RecordedBoardPath: board},
			want:   "Board project: Board Project",
			kind:   KindBoardProject,
		},
		{
			name:   "missing note still uses readable recorded board project",
			source: Source{NotePath: filepath.Join(dir, "Missing.md"), RecordedBoardPath: board},
			want:   "Board project: Board Project",
			kind:   KindBoardProject,
		},
		{
			name:   "board name fallback when board has no project",
			source: Source{NotePath: writeFixture(t, filepath.Join(dir, "Plain Note.md"), "# Plain\n"), RecordedBoardPath: writeFixture(t, filepath.Join(dir, "Plain Board.md"), "---\nkanban-plugin: board\n---\n## Doing\n")},
			want:   "Board: Plain Board",
			kind:   KindBoard,
		},
		{
			name:   "board name derived from recorded path when board is unavailable",
			source: Source{NotePath: filepath.Join(dir, "No Note.md"), RecordedBoardPath: filepath.Join(dir, "Offline Board.md")},
			want:   "Board: Offline Board",
			kind:   KindBoard,
		},
		{
			name:   "no note or board is unassigned",
			source: Source{},
			want:   "No project",
			kind:   KindNone,
		},
		{
			name:   "note without project and without board is unassigned",
			source: Source{NotePath: writeFixture(t, filepath.Join(dir, "Unassigned.md"), "# Unassigned\n")},
			want:   "No project",
			kind:   KindNone,
		},
		{
			name:   "note agent_board supplies origin history when recorded board is absent",
			source: Source{NotePath: note},
			want:   "Project: Note Project",
			kind:   KindNoteProject,
		},
		{
			name:   "authorized note agent_board supplies origin project when note has no project",
			source: Source{NotePath: writeFixture(t, filepath.Join(dir, "Agent Linked.md"), "---\nagent_board: "+board+"\n---\n# Agent\n"), AuthorizedBoardPaths: []string{board}},
			want:   "Board project: Board Project",
			kind:   KindBoardProject,
		},
		{
			name:   "unicode project and board name remain intact",
			source: Source{NotePath: writeFixture(t, filepath.Join(dir, "Unicode.md"), "---\nproject: Проект 🚀\n---\n"), RecordedBoardPath: board},
			want:   "Project: Проект 🚀",
			kind:   KindNoteProject,
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := Resolve(tc.source)
			if got.Label() != tc.want {
				t.Fatalf("Label() = %q, want %q (context %#v)", got.Label(), tc.want, got)
			}
			if got.Kind != tc.kind {
				t.Fatalf("Kind = %q, want %q (context %#v)", got.Kind, tc.kind, got)
			}
		})
	}
}

func TestResolveRejectsInvalidProjectMetadataAndFallsBack(t *testing.T) {
	dir := t.TempDir()
	board := writeFixture(t, filepath.Join(dir, "Board.md"),
		"---\nkanban-plugin: board\nproject: Board Project\n---\n## Doing\n")
	cases := []struct {
		name        string
		frontmatter string
		want        string
	}{
		{name: "blank", frontmatter: "project:   \n", want: "Board project: Board Project"},
		{name: "null", frontmatter: "project:\n", want: "Board project: Board Project"},
		{name: "non-string numeric", frontmatter: "project: 123\n", want: "Board project: Board Project"},
		{name: "non-string list", frontmatter: "project: [One]\n", want: "Board project: Board Project"},
		{name: "duplicate project", frontmatter: "project: One\nproject: Two\n", want: "Board project: Board Project"},
		{name: "literal multiline", frontmatter: "project: |\n  One\n", want: "Board project: Board Project"},
		{name: "malformed yaml", frontmatter: "project: [broken\n", want: "Board project: Board Project"},
		{name: "unclosed frontmatter", frontmatter: "project: One\n# Body\n", want: "Board project: Board Project"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			text := "---\n" + tc.frontmatter
			if tc.name != "unclosed frontmatter" {
				text += "---\n# Note\n"
			}
			note := writeFixture(t, filepath.Join(dir, strings.ReplaceAll(tc.name, " ", "-")+".md"), text)
			got := Resolve(Source{NotePath: note, RecordedBoardPath: board})
			if got.Label() != tc.want {
				t.Fatalf("Label() = %q, want %q", got.Label(), tc.want)
			}
		})
	}
}

func TestResolveRejectsInvalidBoardMetadataButKeepsBoardName(t *testing.T) {
	dir := t.TempDir()
	boardCases := []struct {
		name string
		text string
	}{
		{name: "malformed yaml", text: "---\nproject: [broken\n---\n## Doing\n"},
		{name: "duplicate project", text: "---\nproject: One\nproject: Two\n---\n## Doing\n"},
		{name: "null project", text: "---\nproject:\n---\n## Doing\n"},
		{name: "numeric project", text: "---\nproject: 12\n---\n## Doing\n"},
		{name: "blank project", text: "---\nproject:   \n---\n## Doing\n"},
		{name: "multiline project", text: "---\nproject: |\n  One\n---\n## Doing\n"},
	}
	for _, tc := range boardCases {
		t.Run(tc.name, func(t *testing.T) {
			board := writeFixture(t, filepath.Join(dir, "Strict Board.md"), tc.text)
			got := Resolve(Source{RecordedBoardPath: board})
			if got.Label() != "Board: Strict Board" {
				t.Fatalf("Label() = %q, want Board: Strict Board", got.Label())
			}
		})
	}
}

func TestResolveConflictingBoardReferencesPreferRecordedOrigin(t *testing.T) {
	dir := t.TempDir()
	recorded := writeFixture(t, filepath.Join(dir, "Recorded Board.md"),
		"---\nkanban-plugin: board\nproject: Recorded Project\n---\n## Doing\n")
	other := writeFixture(t, filepath.Join(dir, "Other Board.md"),
		"---\nkanban-plugin: board\nproject: Other Project\n---\n## Doing\n")
	note := writeFixture(t, filepath.Join(dir, "Note.md"),
		"---\nagent_board: "+other+"\n---\n# Note\n")

	got := Resolve(Source{NotePath: note, RecordedBoardPath: recorded})
	if got.Label() != "Board project: Recorded Project" {
		t.Fatalf("Label() = %q, want recorded board project", got.Label())
	}
	if strings.Contains(got.Label(), "Other") {
		t.Fatalf("conflicting agent_board leaked into attribution: %q", got.Label())
	}

	plainRecorded := writeFixture(t, filepath.Join(dir, "Plain Recorded Board.md"),
		"---\nkanban-plugin: board\n---\n## Doing\n")
	got = Resolve(Source{NotePath: note, RecordedBoardPath: plainRecorded})
	if got.Label() != "Board: Plain Recorded Board" {
		t.Fatalf("Label() = %q, want recorded board name without another board's project", got.Label())
	}

	duplicate := writeFixture(t, filepath.Join(dir, "Duplicate Board.md"),
		"---\nagent_board: "+recorded+"\nagent_board: "+other+"\n---\n")
	got = Resolve(Source{NotePath: duplicate})
	if got.Label() != "No project" {
		t.Fatalf("ambiguous agent_board Label() = %q, want No project", got.Label())
	}

	invalidPath := writeFixture(t, filepath.Join(dir, "Invalid Agent Board.md"),
		"---\nagent_board: "+other+"\n---\n")
	got = Resolve(Source{NotePath: invalidPath, RecordedBoardPath: "bad\nboard.md"})
	if got.Label() != "No project" {
		t.Fatalf("invalid recorded board Label() = %q, want No project", got.Label())
	}
}

func TestLoaderBoundsAndDeduplicatesReads(t *testing.T) {
	dir := t.TempDir()
	board := filepath.Join(dir, "Board.md")
	note := filepath.Join(dir, "Note.md")
	unrelated := filepath.Join(dir, "Unrelated.md")
	files := map[string]string{
		board:     "---\nproject: Board Project\n---\n## Doing\n",
		note:      "---\nagent_board: " + board + "\n---\n# Note\n",
		unrelated: "---\nproject: Unrelated\n---\n",
	}
	reads := map[string]int{}
	loader := NewLoader()
	loader.read = func(path string) (string, error) {
		reads[path]++
		text, ok := files[path]
		if !ok {
			return "", errors.New("missing")
		}
		return text, nil
	}

	first := loader.Resolve(Source{NotePath: note, RecordedBoardPath: board})
	second := loader.Resolve(Source{NotePath: note, RecordedBoardPath: board})
	if first.Label() != "Board project: Board Project" || second.Label() != "Board project: Board Project" {
		t.Fatalf("labels = %q, %q", first.Label(), second.Label())
	}
	if reads[note] != 1 || reads[board] != 1 {
		t.Fatalf("reads = %#v, want each linked file read once per loader", reads)
	}
	if reads[unrelated] != 0 {
		t.Fatalf("resolver read unrelated file: %#v", reads)
	}

	captureReads := map[string]int{}
	captureLoader := NewLoader()
	captureLoader.read = func(path string) (string, error) {
		captureReads[path]++
		text, ok := files[path]
		if !ok {
			return "", errors.New("missing")
		}
		return text, nil
	}
	got := captureLoader.Resolve(Source{NotePath: note, AuthorizedBoardPaths: []string{board}})
	if got.Label() != "Board project: Board Project" {
		t.Fatalf("note fallback Label() = %q", got.Label())
	}
	if captureReads[note] != 1 || captureReads[board] != 1 || captureReads[unrelated] != 0 {
		t.Fatalf("capture reads = %#v", captureReads)
	}
}

func TestResolveUntrustedNoteAgentBoardNeverReadsArbitraryPaths(t *testing.T) {
	dir := t.TempDir()
	secret := writeFixture(t, filepath.Join(dir, "Elsewhere", "Unrelated Board.md"),
		"---\nkanban-plugin: board\nproject: Secret Project\n---\n## Doing\n")
	authorized := writeFixture(t, filepath.Join(dir, "Authorized Board.md"),
		"---\nkanban-plugin: board\nproject: Authorized Project\n---\n## Doing\n")
	note := writeFixture(t, filepath.Join(dir, "Untrusted.md"),
		"---\nagent_board: "+secret+"\n---\n# Untrusted\n")

	reads := map[string]int{}
	files := map[string]string{
		note:       "---\nagent_board: " + secret + "\n---\n# Untrusted\n",
		secret:     "---\nkanban-plugin: board\nproject: Secret Project\n---\n## Doing\n",
		authorized: "---\nkanban-plugin: board\nproject: Authorized Project\n---\n## Doing\n",
	}
	read := func(path string) (string, error) {
		reads[path]++
		text, ok := files[path]
		if !ok {
			return "", errors.New("missing")
		}
		return text, nil
	}

	// A capture has no recorded originating board; the note naming a path is
	// not authorization to read it.
	got := NewLoaderWithRead(read).Resolve(Source{NotePath: note})
	if got.Label() != "No project" {
		t.Fatalf("untrusted capture agent_board Label() = %q, want No project", got.Label())
	}
	if reads[secret] != 0 {
		t.Fatalf("resolver read unrelated path named by note: %#v", reads)
	}

	// Even with some authorized workspace board paths, a different path in the
	// note is not read and does not fall back to the authorized board.
	reads = map[string]int{}
	got = NewLoaderWithRead(read).Resolve(Source{NotePath: note, AuthorizedBoardPaths: []string{authorized}})
	if got.Label() != "No project" {
		t.Fatalf("unauthorized note board Label() = %q, want No project", got.Label())
	}
	if reads[secret] != 0 || reads[authorized] != 0 {
		t.Fatalf("reads = %#v, want only the linked note", reads)
	}

	// Relative paths named by a note are also untrusted.
	relativeNote := writeFixture(t, filepath.Join(dir, "Relative.md"),
		"---\nagent_board: Elsewhere/Unrelated Board.md\n---\n# Relative\n")
	reads = map[string]int{}
	files[relativeNote] = "---\nagent_board: Elsewhere/Unrelated Board.md\n---\n# Relative\n"
	got = NewLoaderWithRead(read).Resolve(Source{NotePath: relativeNote})
	if got.Label() != "No project" {
		t.Fatalf("relative untrusted agent_board Label() = %q, want No project", got.Label())
	}
	for path := range reads {
		if path != relativeNote {
			t.Fatalf("resolver read untrusted relative path %q: %#v", path, reads)
		}
	}

	// An explicitly authorized workspace board path matching the note is
	// allowed to be read and attributed.
	authorizedNote := writeFixture(t, filepath.Join(dir, "Authorized Note.md"),
		"---\nagent_board: "+authorized+"\n---\n# Authorized\n")
	files[authorizedNote] = "---\nagent_board: " + authorized + "\n---\n# Authorized\n"
	reads = map[string]int{}
	got = NewLoaderWithRead(read).Resolve(Source{NotePath: authorizedNote, AuthorizedBoardPaths: []string{authorized}})
	if got.Label() != "Board project: Authorized Project" {
		t.Fatalf("authorized agent_board Label() = %q, want Board project: Authorized Project", got.Label())
	}
	if reads[secret] != 0 || reads[authorized] != 1 {
		t.Fatalf("authorized reads = %#v", reads)
	}

	// A session's recorded BoardPath remains directly authorized.
	reads = map[string]int{}
	files[note] = "---\nagent_board: " + secret + "\n---\n# Untrusted\n"
	got = NewLoaderWithRead(read).Resolve(Source{NotePath: note, RecordedBoardPath: authorized})
	if got.Label() != "Board project: Authorized Project" {
		t.Fatalf("recorded origin Label() = %q", got.Label())
	}
	if reads[secret] != 0 || reads[authorized] != 1 {
		t.Fatalf("recorded reads = %#v", reads)
	}
}

func TestResolvePreservesSourceBytes(t *testing.T) {
	dir := t.TempDir()
	boardText := "---\r\nkanban-plugin: board\r\nproject: Board\r\n---\r\n## Doing\r\n"
	noteText := "---\nproject: Note\ncustom: keep\n---\nBody\n"
	board := writeFixture(t, filepath.Join(dir, "Board.md"), boardText)
	note := writeFixture(t, filepath.Join(dir, "Note.md"), noteText)
	beforeNote, err := os.ReadFile(note)
	if err != nil {
		t.Fatal(err)
	}
	beforeBoard, err := os.ReadFile(board)
	if err != nil {
		t.Fatal(err)
	}
	_ = Resolve(Source{NotePath: note, RecordedBoardPath: board})
	afterNote, _ := os.ReadFile(note)
	afterBoard, _ := os.ReadFile(board)
	if string(afterNote) != string(beforeNote) || string(afterBoard) != string(beforeBoard) {
		t.Fatalf("resolver changed source bytes")
	}
}

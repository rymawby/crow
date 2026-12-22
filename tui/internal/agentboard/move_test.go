package agentboard

import (
	"errors"
	"strings"
	"testing"

	"crow/tui/internal/safeio"
)

func TestMoveTaskToUniqueHeadingPreservesContentAndLineEndings(t *testing.T) {
	dir := t.TempDir()
	boardPath := dir + "/Board.md"
	notePath := dir + "/Plan.md"
	boardText := strings.Join([]string{
		"---",
		"kanban-plugin: board",
		"---",
		"## Spec",
		"- [x] Keep checked",
		"- [ ] [[Plan]]",
		"  Nested detail",
		"    Deep detail",
		"## Do",
		"- [ ] Existing",
		"## Done",
		"- [ ] Finished",
		"%% kanban:settings",
		`{"kanban-plugin":"board"}`,
		"%%",
		"",
	}, "\r\n")
	noteText := "---\r\ntitle: Plan\r\nstatus: work\r\n---\r\n# Plan\r\n"
	writeFixture(t, boardPath, boardText)
	writeFixture(t, notePath, noteText)

	guards := 0
	result, err := Move(MoveRequest{
		NotePath: notePath, BoardPath: boardPath, Destination: "  do  ",
		Guard: func(string) error { guards++; return nil },
	})
	if err != nil {
		t.Fatal(err)
	}
	if !result.Moved || result.AlreadyThere {
		t.Fatalf("result = %+v, want moved", result)
	}
	if !strings.EqualFold(result.Destination, "Do") || result.SourceColumn != "Spec" {
		t.Fatalf("columns = %q -> %q", result.SourceColumn, result.Destination)
	}
	if guards != 2 {
		t.Fatalf("guards = %d, want 2", guards)
	}
	if got := readFixture(t, notePath); got != noteText {
		t.Fatalf("move changed the note:\n%s", got)
	}
	updated := readFixture(t, boardPath)
	wantBlock := "## Do\r\n- [ ] [[Plan]]\r\n  Nested detail\r\n    Deep detail\r\n- [ ] Existing\r\n"
	if !strings.Contains(updated, wantBlock) {
		t.Fatalf("board after move:\n%s", updated)
	}
	if !strings.Contains(updated, "## Spec\r\n- [x] Keep checked\r\n") || !strings.Contains(updated, "%% kanban:settings\r\n{\"kanban-plugin\":\"board\"}\r\n%%\r\n") {
		t.Fatalf("unrelated board text changed:\n%s", updated)
	}
	if strings.Contains(strings.ReplaceAll(updated, "\r\n", ""), "\n") {
		t.Fatalf("line endings changed:\n%s", updated)
	}
}

func TestMoveIdempotentWhenAlreadyInUniqueDestination(t *testing.T) {
	dir := t.TempDir()
	boardPath := dir + "/Board.md"
	notePath := dir + "/Plan.md"
	boardText := "---\nkanban-plugin: board\n---\n## Do\n- [ ] [[Plan]]\n  Detail\n## Done\n"
	writeFixture(t, boardPath, boardText)
	writeFixture(t, notePath, "---\ntitle: Plan\n---\n# Plan\n")

	guards := 0
	result, err := Move(MoveRequest{
		NotePath: notePath, BoardPath: boardPath, Destination: "do",
		Guard: func(string) error { guards++; return nil },
	})
	if err != nil {
		t.Fatal(err)
	}
	if result.Moved || !result.AlreadyThere {
		t.Fatalf("result = %+v", result)
	}
	if guards != 2 {
		t.Fatalf("guards = %d, want both read guards", guards)
	}
	if got := readFixture(t, boardPath); got != boardText {
		t.Fatalf("already-in-destination board rewritten:\n%s", got)
	}
}

func TestMoveRejectsInvalidDestinationsAndAmbiguousReferencesWithoutWriting(t *testing.T) {
	cases := []struct {
		name      string
		board     string
		dest      string
		skipNote  bool
		wantError string
	}{
		{
			name:      "missing heading",
			board:     "---\nkanban-plugin: board\n---\n## Spec\n- [ ] [[Plan]]\n",
			dest:      "Do",
			wantError: "no Do column",
		},
		{
			name:      "blank heading",
			board:     "---\nkanban-plugin: board\n---\n## Spec\n- [ ] [[Plan]]\n",
			dest:      "   ",
			wantError: "destination",
		},
		{
			name:      "duplicate heading",
			board:     "---\nkanban-plugin: board\n---\n## Spec\n- [ ] [[Plan]]\n## Do\n- [ ] One\n##  do \n- [ ] Two\n",
			dest:      "Do",
			wantError: "duplicate",
		},
		{
			name:      "duplicate linked tasks",
			board:     "---\nkanban-plugin: board\n---\n## Spec\n- [ ] [[Plan]]\n- [ ] [[Plan]]\n## Do\n",
			dest:      "Do",
			wantError: "more than one",
		},
		{
			name:      "no linked task",
			board:     "---\nkanban-plugin: board\n---\n## Spec\n- [ ] [[Other]]\n## Do\n",
			dest:      "Do",
			wantError: "no board task links",
		},
		{
			name:      "not a kanban board",
			board:     "# Notes\n- [ ] [[Plan]]\n",
			dest:      "Do",
			wantError: "Kanban",
		},
		{
			name:      "supporting note missing",
			board:     "---\nkanban-plugin: board\n---\n## Spec\n- [ ] [[Plan]]\n## Do\n",
			dest:      "Do",
			skipNote:  true,
			wantError: "Plan.md",
		},
	}
	for _, test := range cases {
		t.Run(test.name, func(t *testing.T) {
			dir := t.TempDir()
			boardPath := dir + "/Board.md"
			notePath := dir + "/Plan.md"
			writeFixture(t, boardPath, test.board)
			if !test.skipNote {
				writeFixture(t, notePath, "---\ntitle: Plan\n---\n# Plan\n")
			}
			_, err := Move(MoveRequest{NotePath: notePath, BoardPath: boardPath, Destination: test.dest})
			if err == nil {
				t.Fatal("move succeeded")
			}
			if !strings.Contains(strings.ToLower(err.Error()), strings.ToLower(test.wantError)) {
				t.Fatalf("error = %v, want %q", err, test.wantError)
			}
			if got := readFixture(t, boardPath); got != test.board {
				t.Fatalf("failed move changed board:\n%s", got)
			}
		})
	}
}

func TestMoveRejectsStaleRevisionAndGuardFailuresWithoutWriting(t *testing.T) {
	dir := t.TempDir()
	boardPath := dir + "/Board.md"
	notePath := dir + "/Plan.md"
	boardText := "---\nkanban-plugin: board\n---\n## Spec\n- [ ] [[Plan]]\n## Do\n"
	writeFixture(t, boardPath, boardText)
	writeFixture(t, notePath, "---\ntitle: Plan\n---\n# Plan\n")

	_, err := Move(MoveRequest{
		NotePath: notePath, BoardPath: boardPath, Destination: "Do",
		Expected: safeio.Revision{1},
	})
	if err == nil || !errors.Is(err, safeio.ErrChanged) {
		t.Fatalf("stale revision error = %v, want safeio.ErrChanged", err)
	}
	if got := readFixture(t, boardPath); got != boardText {
		t.Fatalf("stale move wrote board:\n%s", got)
	}

	guardCalls := 0
	_, err = Move(MoveRequest{
		NotePath: notePath, BoardPath: boardPath, Destination: "Do",
		Guard: func(string) error {
			guardCalls++
			if guardCalls == 2 {
				return errors.New("locked while moving")
			}
			return nil
		},
	})
	if err == nil || !strings.Contains(err.Error(), "locked while moving") {
		t.Fatalf("guard error = %v", err)
	}
	if guardCalls != 2 {
		t.Fatalf("guard calls = %d, want 2", guardCalls)
	}
	if got := readFixture(t, boardPath); got != boardText {
		t.Fatalf("guard failure wrote board:\n%s", got)
	}
}

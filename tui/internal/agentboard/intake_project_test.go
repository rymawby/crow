package agentboard

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"crow/tui/internal/frontmatter"
	"crow/tui/internal/markdown"
	"crow/tui/internal/safeio"
)

func projectBoardFixture(t *testing.T, dir, frontMatter string) (string, string, safeio.Revision, int) {
	t.Helper()
	boardPath := filepath.Join(dir, "Board.md")
	text := "---\n" + frontMatter + "---\n## Doing\n- [ ] Existing\n## Doing\n- [ ] Later\n## Spec\n- [ ] Draft\n"
	writeFixture(t, boardPath, text)
	snapshot, err := safeio.Read(boardPath)
	if err != nil {
		t.Fatal(err)
	}
	board := markdown.ParseBoard(snapshot.Text)
	return boardPath, text, snapshot.Revision, board.Columns[1].ID
}

func noteHasField(t *testing.T, text, key string) bool {
	t.Helper()
	document, err := frontmatter.Parse(text)
	if err != nil {
		t.Fatal(err)
	}
	for _, field := range document.Fields {
		if field.Key == key {
			return true
		}
	}
	return false
}

func TestBoardProjectStrictParsing(t *testing.T) {
	valid := []struct {
		name string
		text string
		want string
	}{
		{name: "no frontmatter", text: "## Doing\n- [ ] Task\n", want: ""},
		{name: "frontmatter without project", text: "---\nkanban-plugin: board\n---\n## Doing\n", want: ""},
		{name: "plain project", text: "---\nkanban-plugin: board\nproject: PopScreen\n---\n## Doing\n", want: "PopScreen"},
		{name: "quoted project", text: "---\nproject: \"Pop Screen\"\n---\n## Doing\n", want: "Pop Screen"},
		{name: "crlf project", text: "---\r\nkanban-plugin: board\r\nproject: PopScreen\r\n---\r\n## Doing\r\n", want: "PopScreen"},
	}
	for _, tc := range valid {
		t.Run(tc.name, func(t *testing.T) {
			got, err := BoardProject(tc.text)
			if err != nil {
				t.Fatalf("BoardProject error = %v", err)
			}
			if got != tc.want {
				t.Fatalf("BoardProject = %q, want %q", got, tc.want)
			}
		})
	}

	invalid := []struct {
		name string
		text string
	}{
		{name: "malformed yaml", text: "---\nproject: [broken\n---\n## Doing\n"},
		{name: "unclosed frontmatter", text: "---\nproject: PopScreen\n## Doing\n"},
		{name: "duplicate project", text: "---\nproject: One\nproject: Two\n---\n## Doing\n"},
		{name: "numeric project", text: "---\nproject: 123\n---\n## Doing\n"},
		{name: "list project", text: "---\nproject: [PopScreen]\n---\n## Doing\n"},
		{name: "empty project", text: "---\nproject:   \n---\n## Doing\n"},
		{name: "null project", text: "---\nproject:\n---\n## Doing\n"},
		{name: "multiline project", text: "---\nproject: |\n  PopScreen\n---\n## Doing\n"},
	}
	for _, tc := range invalid {
		t.Run(tc.name, func(t *testing.T) {
			got, err := BoardProject(tc.text)
			if err == nil {
				t.Fatalf("BoardProject = %q, want an error", got)
			}
		})
	}
}

func TestCreateRequestProjectWritesOptionalFrontmatter(t *testing.T) {
	t.Run("with project", func(t *testing.T) {
		root := t.TempDir()
		boardPath, _, revision, columnID := projectBoardFixture(t, root, "kanban-plugin: board\nproject: PopScreen\n")
		result, err := Create(CreateRequest{
			BoardPath: boardPath,
			Title:     "Project card",
			ColumnID:  columnID,
			Expected:  revision,
			Project:   "PopScreen",
			Now:       time.Date(2026, 12, 21, 9, 0, 0, 0, time.UTC),
		})
		if err != nil {
			t.Fatal(err)
		}
		note := readFixture(t, result.NotePath)
		if got := scalarField(t, note, "project"); got != "PopScreen" {
			t.Fatalf("note project = %q, want PopScreen\n%s", got, note)
		}
		if got := scalarField(t, note, "title"); got != "Project card" {
			t.Fatalf("note title = %q, want Project card", got)
		}
	})

	t.Run("without project stays omitted", func(t *testing.T) {
		root := t.TempDir()
		boardPath, _, revision, columnID := projectBoardFixture(t, root, "kanban-plugin: board\n")
		result, err := Create(CreateRequest{
			BoardPath: boardPath,
			Title:     "No project card",
			ColumnID:  columnID,
			Expected:  revision,
			Now:       time.Date(2026, 12, 21, 9, 0, 0, 0, time.UTC),
		})
		if err != nil {
			t.Fatal(err)
		}
		note := readFixture(t, result.NotePath)
		if noteHasField(t, note, "project") {
			t.Fatalf("note invented a project field:\n%s", note)
		}
	})

	t.Run("invalid project is refused", func(t *testing.T) {
		root := t.TempDir()
		boardPath, originalBoard, revision, columnID := projectBoardFixture(t, root, "kanban-plugin: board\n")
		_, err := Create(CreateRequest{
			BoardPath: boardPath,
			Title:     "Bad project card",
			ColumnID:  columnID,
			Expected:  revision,
			Project:   "Bad\nProject",
		})
		if err == nil {
			t.Fatal("invalid project was accepted")
		}
		if got := readFixture(t, boardPath); got != originalBoard {
			t.Fatalf("invalid project changed board:\n%s", got)
		}
		if _, statErr := os.Stat(filepath.Join(root, "Bad project card.md")); !errors.Is(statErr, os.ErrNotExist) {
			t.Fatalf("invalid project created a note: %v", statErr)
		}
	})
}

func TestIntakeJournalPropagatesBoardProjectAndEnforcesIdentity(t *testing.T) {
	root := t.TempDir()
	boardPath, originalBoard, revision, exactColumn := projectBoardFixture(t, root, "kanban-plugin: board\nproject: PopScreen\n")
	journalDir := filepath.Join(root, "journal")
	journal, err := NewIntakeJournal(journalDir)
	if err != nil {
		t.Fatal(err)
	}
	guardCalls := 0
	request := IntakeCreateRequest{
		OperationID: "project-op-1",
		BoardPath:   boardPath,
		ColumnID:    exactColumn,
		Expected:    revision,
		Title:       "Project intake",
		Request:     "Fix the mapped project issue.",
		Intent:      IntakeImplementation,
		Project:     "PopScreen",
		Now:         time.Date(2026, 12, 21, 9, 0, 0, 0, time.UTC),
	}
	request.Guard = func(path string) error {
		guardCalls++
		if guardCalls == 2 {
			record := readIntakeJournalFile(t, journalDir, request.OperationID)
			if record["project"] != "PopScreen" {
				t.Fatalf("persisted project = %v, want PopScreen", record["project"])
			}
			if record["phase"] != "creating" {
				t.Fatalf("persisted phase = %v, want creating", record["phase"])
			}
			if _, statErr := os.Stat(filepath.Join(root, "Project intake.md")); !errors.Is(statErr, os.ErrNotExist) {
				t.Fatalf("note existed before side effects: %v", statErr)
			}
		}
		return nil
	}
	result, err := journal.Create(request)
	if err != nil {
		t.Fatal(err)
	}
	if result.Project != "PopScreen" {
		t.Fatalf("result project = %q, want PopScreen", result.Project)
	}
	if got := readFixture(t, boardPath); strings.Contains(got, "project: PopScreen\n") == false {
		t.Fatalf("board project was lost:\n%s", got)
	}
	note := readFixture(t, result.NotePath)
	if got := scalarField(t, note, "project"); got != "PopScreen" {
		t.Fatalf("note project = %q, want PopScreen\n%s", got, note)
	}
	if got := scalarField(t, note, "agent_board"); got != boardPath {
		t.Fatalf("note agent_board = %q, want %q", got, boardPath)
	}
	lookup, err := journal.Lookup(request.OperationID)
	if err != nil {
		t.Fatal(err)
	}
	if lookup.Project != "PopScreen" {
		t.Fatalf("lookup project = %q, want PopScreen", lookup.Project)
	}
	if lookup.Result == nil || lookup.Result.Project != "PopScreen" {
		t.Fatalf("lookup result = %+v, want project PopScreen", lookup.Result)
	}
	updatedBoard := readFixture(t, boardPath)

	replayed, err := journal.Create(request)
	if err != nil {
		t.Fatal(err)
	}
	if replayed != result {
		t.Fatalf("replayed result = %+v, want %+v", replayed, result)
	}
	if got := readFixture(t, boardPath); got != updatedBoard {
		t.Fatalf("idempotent replay changed board:\n%s", got)
	}
	if got := readFixture(t, result.NotePath); got != note {
		t.Fatal("idempotent replay changed note")
	}

	changed := request
	changed.Guard = nil
	changed.Project = "Other"
	_, err = journal.Create(changed)
	if !errors.Is(err, ErrIntakeOperationConflict) {
		t.Fatalf("changed project retry error = %v, want ErrIntakeOperationConflict", err)
	}
	if got := readFixture(t, boardPath); got != updatedBoard {
		t.Fatal("changed project retry changed board")
	}
	if got := readFixture(t, result.NotePath); got != note {
		t.Fatal("changed project retry changed note")
	}
	_ = originalBoard
}

func TestIntakeJournalRejectsProjectMismatchAndInvalidBoardFrontmatter(t *testing.T) {
	cases := []struct {
		name        string
		frontMatter string
		request     string
	}{
		{name: "session project differs from board", frontMatter: "kanban-plugin: board\nproject: PopScreen\n", request: "Other"},
		{name: "session project missing for board project", frontMatter: "kanban-plugin: board\nproject: PopScreen\n", request: ""},
		{name: "session project set for board without project", frontMatter: "kanban-plugin: board\n", request: "PopScreen"},
		{name: "malformed board frontmatter", frontMatter: "kanban-plugin: board\nproject: [broken\n", request: ""},
		{name: "non-string board project", frontMatter: "kanban-plugin: board\nproject: 123\n", request: ""},
		{name: "empty board project", frontMatter: "kanban-plugin: board\nproject:   \n", request: ""},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			root := t.TempDir()
			boardPath, originalBoard, revision, exactColumn := projectBoardFixture(t, root, tc.frontMatter)
			journalDir := filepath.Join(root, "journal")
			journal, err := NewIntakeJournal(journalDir)
			if err != nil {
				t.Fatal(err)
			}
			request := IntakeCreateRequest{
				OperationID: "project-reject",
				BoardPath:   boardPath,
				ColumnID:    exactColumn,
				Expected:    revision,
				Title:       "Rejected project card",
				Request:     "Do not create against a mismatched project.",
				Intent:      IntakeOther,
				Project:     tc.request,
			}
			_, err = journal.Create(request)
			if err == nil {
				t.Fatal("mismatched or invalid project request was accepted")
			}
			if !strings.Contains(strings.ToLower(err.Error()), "project") &&
				!strings.Contains(strings.ToLower(err.Error()), "front matter") {
				t.Fatalf("error = %v, want project/front matter context", err)
			}
			if got := readFixture(t, boardPath); got != originalBoard {
				t.Fatalf("rejected project request changed board:\n%s", got)
			}
			if _, statErr := os.Stat(filepath.Join(root, "Rejected project card.md")); !errors.Is(statErr, os.ErrNotExist) {
				t.Fatalf("rejected project request created a note: %v", statErr)
			}
			if entries, readErr := os.ReadDir(journalDir); readErr == nil && len(entries) != 0 {
				t.Fatalf("rejected project request left journal entries %v", entries)
			}
		})
	}
}

func TestIntakeJournalWithoutProjectKeepsLegacyRecordAndNote(t *testing.T) {
	root := t.TempDir()
	boardPath, _, revision, exactColumn := projectBoardFixture(t, root, "kanban-plugin: board\n")
	journalDir := filepath.Join(root, "journal")
	journal, err := NewIntakeJournal(journalDir)
	if err != nil {
		t.Fatal(err)
	}
	request := IntakeCreateRequest{
		OperationID: "no-project-op",
		BoardPath:   boardPath,
		ColumnID:    exactColumn,
		Expected:    revision,
		Title:       "No project intake",
		Request:     "Keep the no-project fallback.",
		Intent:      IntakeOther,
	}
	result, err := journal.Create(request)
	if err != nil {
		t.Fatal(err)
	}
	if result.Project != "" {
		t.Fatalf("result project = %q, want empty", result.Project)
	}
	note := readFixture(t, result.NotePath)
	if noteHasField(t, note, "project") {
		t.Fatalf("no-project note emitted a project field:\n%s", note)
	}
	recordBytes := readFixture(t, filepath.Join(journalDir, "intake-"+request.OperationID+".json"))
	if strings.Contains(recordBytes, `"project"`) {
		t.Fatalf("legacy no-project journal record emitted a project field:\n%s", recordBytes)
	}
	lookup, err := journal.Lookup(request.OperationID)
	if err != nil {
		t.Fatal(err)
	}
	if lookup.Project != "" {
		t.Fatalf("lookup project = %q, want empty", lookup.Project)
	}
	replayed, err := journal.Create(request)
	if err != nil {
		t.Fatal(err)
	}
	if replayed != result {
		t.Fatalf("replayed result = %+v, want %+v", replayed, result)
	}
	changed := request
	changed.Project = "PopScreen"
	_, err = journal.Create(changed)
	if !errors.Is(err, ErrIntakeOperationConflict) {
		t.Fatalf("changed project error = %v, want ErrIntakeOperationConflict", err)
	}
}

func TestIntakeJournalExistingSchemaCompatibilityWithoutProject(t *testing.T) {
	// A legacy version-1 completed record written without a project field must
	// still load, replay and preserve its original note and board state.
	root := t.TempDir()
	boardPath, _, revision, exactColumn := projectBoardFixture(t, root, "kanban-plugin: board\n")
	journalDir := filepath.Join(root, "journal")
	journal, err := NewIntakeJournal(journalDir)
	if err != nil {
		t.Fatal(err)
	}
	opID := "legacy-project-record"
	request := IntakeCreateRequest{
		OperationID: opID,
		BoardPath:   boardPath,
		ColumnID:    exactColumn,
		Expected:    revision,
		Title:       "Legacy project record",
		Request:     "Load an existing record without a project field.",
		Intent:      IntakeImplementation,
		Now:         time.Date(2026, 12, 21, 9, 0, 0, 0, time.UTC),
	}
	result, err := journal.Create(request)
	if err != nil {
		t.Fatal(err)
	}
	note := readFixture(t, result.NotePath)
	updatedBoard := readFixture(t, boardPath)
	recordPath := filepath.Join(journalDir, "intake-"+opID+".json")
	legacy := readFixture(t, recordPath)
	if strings.Contains(legacy, `"project"`) {
		t.Fatalf("expected omitempty project in legacy-compatible record:\n%s", legacy)
	}
	// Re-read from disk without any project-specific migration step.
	restarted, err := NewIntakeJournal(journalDir)
	if err != nil {
		t.Fatal(err)
	}
	lookup, err := restarted.Lookup(opID)
	if err != nil {
		t.Fatal(err)
	}
	if lookup.Project != "" || lookup.Phase != IntakePhaseCompleted || lookup.Result == nil || lookup.Result.Project != "" {
		t.Fatalf("legacy lookup = %+v result=%+v", lookup, lookup.Result)
	}
	replayed, err := restarted.Create(request)
	if err != nil {
		t.Fatalf("legacy replay error = %v", err)
	}
	if replayed != result {
		t.Fatalf("legacy replay = %+v, want %+v", replayed, result)
	}
	if got := readFixture(t, result.NotePath); got != note {
		t.Fatal("legacy replay changed note")
	}
	if got := readFixture(t, boardPath); got != updatedBoard {
		t.Fatal("legacy replay changed board")
	}
	if got := readFixture(t, boardPath); strings.Count(got, "[[") != 1 {
		t.Fatalf("legacy replay duplicated card:\n%s", got)
	}
}

package agentboard

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"crow/tui/internal/markdown"
	"crow/tui/internal/safeio"
)

func canonicalNoteSessionKey(t *testing.T, notePath string) string {
	t.Helper()
	resolved, err := filepath.EvalSymlinks(notePath)
	if err != nil {
		t.Fatal(err)
	}
	return "note:" + filepath.Clean(resolved)
}

func TestIntakeJournalInitializesNoteFromReceivedRequest(t *testing.T) {
	root := t.TempDir()
	realDir := filepath.Join(root, "real")
	if err := os.MkdirAll(realDir, 0o700); err != nil {
		t.Fatal(err)
	}
	linkedDir := filepath.Join(root, "linked")
	if err := os.Symlink(realDir, linkedDir); err != nil {
		t.Fatal(err)
	}
	boardPath, _, revision, exactColumn, _ := intakeTestBoard(t, linkedDir)
	journal, err := NewIntakeJournal(filepath.Join(root, "journal"))
	if err != nil {
		t.Fatal(err)
	}
	rawRequest := "Write a specification for the launch rollout.\n\n## User-supplied heading\nKeep `status` unchanged and preserve ```literal``` samples.\n"
	now := time.Date(2026, 12, 21, 10, 0, 0, 0, time.UTC)
	result, err := journal.Create(IntakeCreateRequest{
		OperationID: "intake-note-1",
		BoardPath:   boardPath,
		ColumnID:    exactColumn,
		Expected:    revision,
		Title:       "Launch rollout specification",
		Request:     rawRequest,
		Intent:      IntakeSpecification,
		Now:         now,
	})
	if err != nil {
		t.Fatal(err)
	}
	note := readFixture(t, result.NotePath)
	if strings.Contains(note, "Waiting for an initial task") {
		t.Fatalf("intake note still claims it is waiting for an initial task:\n%s", note)
	}
	if got := scalarField(t, note, "agent_status"); got != string(StatusWorking) {
		t.Errorf("agent_status = %q, want working", got)
	}
	detail := scalarField(t, note, "agent_status_detail")
	if strings.TrimSpace(detail) == "" || strings.Contains(strings.ToLower(detail), "waiting for an initial task") {
		t.Errorf("agent_status_detail = %q, want meaningful working detail", detail)
	}
	if got, want := scalarField(t, note, "agent_session"), canonicalNoteSessionKey(t, result.NotePath); got != want {
		t.Errorf("agent_session = %q, want canonical %q", got, want)
	}
	if scalarField(t, note, "status") != "" {
		t.Error("intake note invented workflow status")
	}
	if !strings.Contains(note, rawRequest) {
		t.Errorf("intake note did not preserve the raw request:\n%s", note)
	}
	for _, want := range []string{
		"## Request",
		"## Problem and outcome",
		"## Scope and constraints",
		"## Behavior and acceptance criteria",
		"## Design decisions and alternatives",
		"## Test plan",
		"## Open questions",
		"## Status",
	} {
		if !strings.Contains(note, want) {
			t.Errorf("specification intake note missing heading %q:\n%s", want, note)
		}
	}
	if strings.Contains(note, "## Desired outcome") {
		t.Error("specification note used implementation brief headings")
	}
	if strings.Contains(note, "intake-note-1") {
		t.Error("private operation id leaked into the intake note")
	}
}

func TestIntakeJournalUsesIntentAppropriateBriefHeadings(t *testing.T) {
	cases := []struct {
		name       string
		intent     IntakeKind
		want       []string
		unexpected []string
	}{
		{
			name:   "specification",
			intent: IntakeSpecification,
			want: []string{
				"## Request",
				"## Problem and outcome",
				"## Scope and constraints",
				"## Behavior and acceptance criteria",
				"## Design decisions and alternatives",
				"## Test plan",
				"## Open questions",
				"## Status",
			},
			unexpected: []string{"## Desired outcome", "## Verification"},
		},
		{
			name:   "implementation",
			intent: IntakeImplementation,
			want: []string{
				"## Request",
				"## Desired outcome",
				"## Context and reproduction",
				"## Proposed scope and approach",
				"## Verification",
				"## Open questions",
				"## Result and limitations",
			},
			unexpected: []string{"## Problem and outcome", "## Test plan"},
		},
		{
			name:   "other",
			intent: IntakeOther,
			want: []string{
				"## Request",
				"## Context",
				"## Open questions",
				"## Status",
			},
			unexpected: []string{"## Problem and outcome", "## Desired outcome"},
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			root := t.TempDir()
			boardPath, _, revision, exactColumn, _ := intakeTestBoard(t, root)
			journal, err := NewIntakeJournal(filepath.Join(root, "journal"))
			if err != nil {
				t.Fatal(err)
			}
			rawRequest := "Handle this request without losing any detail.\nLine two with **markdown**."
			result, err := journal.Create(IntakeCreateRequest{
				OperationID: "intent-" + tc.name,
				BoardPath:   boardPath,
				ColumnID:    exactColumn,
				Expected:    revision,
				Title:       "Intent " + tc.name,
				Request:     rawRequest,
				Intent:      tc.intent,
			})
			if err != nil {
				t.Fatal(err)
			}
			note := readFixture(t, result.NotePath)
			if got := scalarField(t, note, "agent_status"); got != string(StatusWorking) {
				t.Errorf("agent_status = %q, want working", got)
			}
			if !strings.Contains(note, rawRequest) {
				t.Errorf("raw request was not preserved verbatim:\n%s", note)
			}
			for _, want := range tc.want {
				if !strings.Contains(note, want) {
					t.Errorf("note missing heading %q:\n%s", want, note)
				}
			}
			for _, unwanted := range tc.unexpected {
				if strings.Contains(note, unwanted) {
					t.Errorf("note unexpectedly contains %q:\n%s", unwanted, note)
				}
			}
		})
	}
}

func TestIntakeJournalCollisionNoteGetsItsOwnSessionKeyAndBrief(t *testing.T) {
	root := t.TempDir()
	boardPath, _, revision, _, specColumn := intakeTestBoard(t, root)
	existingPath := filepath.Join(root, "Plan.md")
	writeFixture(t, existingPath, "authored note stays untouched\n")
	journal, err := NewIntakeJournal(filepath.Join(root, "journal"))
	if err != nil {
		t.Fatal(err)
	}
	rawRequest := "Turn the plan into a concrete implementation brief."
	result, err := journal.Create(IntakeCreateRequest{
		OperationID: "collision-note-op",
		BoardPath:   boardPath,
		ColumnID:    specColumn,
		Expected:    revision,
		Title:       "Plan",
		Request:     rawRequest,
		Intent:      IntakeImplementation,
	})
	if err != nil {
		t.Fatal(err)
	}
	if result.NoteName != "Plan 2" || filepath.Base(result.NotePath) != "Plan 2.md" {
		t.Fatalf("collision note = %q / %q, want Plan 2.md", result.NotePath, result.NoteName)
	}
	if got := readFixture(t, existingPath); got != "authored note stays untouched\n" {
		t.Fatalf("existing note changed: %q", got)
	}
	note := readFixture(t, result.NotePath)
	if got, want := scalarField(t, note, "agent_session"), canonicalNoteSessionKey(t, result.NotePath); got != want {
		t.Errorf("collision note agent_session = %q, want %q", got, want)
	}
	if !strings.Contains(note, rawRequest) {
		t.Errorf("collision note lost raw request:\n%s", note)
	}
	if got := scalarField(t, note, "agent_status"); got != string(StatusWorking) {
		t.Errorf("collision note agent_status = %q, want working", got)
	}
	board := readFixture(t, boardPath)
	if !strings.Contains(board, "[[Plan 2]]") || strings.Contains(board, "[[Plan]]") {
		t.Fatalf("board did not link the collision-free note:\n%s", board)
	}
}

func TestCreateRequestOptionalInitialBodyLifecycleAndSessionKeyForNote(t *testing.T) {
	root := t.TempDir()
	boardPath := filepath.Join(root, "Board.md")
	writeFixture(t, boardPath, "---\nkanban-plugin: board\n---\n## Doing\n- [ ] Existing\n")
	writeFixture(t, filepath.Join(root, "Custom work.md"), "existing authored note\n")
	snapshot, err := safeio.Read(boardPath)
	if err != nil {
		t.Fatal(err)
	}
	columnID := markdown.ParseBoard(snapshot.Text).Columns[0].ID
	var keyInputPath string
	body := "# Custom work\n\n## Request\n\nCustom initial brief body.\n"
	now := time.Date(2026, 12, 21, 11, 0, 0, 0, time.UTC)
	result, err := Create(CreateRequest{
		BoardPath:    boardPath,
		Title:        "Custom work",
		ColumnID:     columnID,
		Expected:     snapshot.Revision,
		Now:          now,
		InitialBody:  body,
		Status:       StatusWorking,
		StatusDetail: "Working on the custom intake.",
		SessionKeyForNote: func(notePath string) string {
			keyInputPath = notePath
			return "note:custom:" + filepath.Base(notePath)
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	if filepath.Base(result.NotePath) != "Custom work 2.md" {
		t.Fatalf("note path = %q, want collision-suffixed Custom work 2.md", result.NotePath)
	}
	if keyInputPath != result.NotePath {
		t.Errorf("SessionKeyForNote received %q, want created note path %q", keyInputPath, result.NotePath)
	}
	if got := readFixture(t, filepath.Join(root, "Custom work.md")); got != "existing authored note\n" {
		t.Fatalf("existing note changed: %q", got)
	}
	note := readFixture(t, result.NotePath)
	if got := scalarField(t, note, "agent_status"); got != string(StatusWorking) {
		t.Errorf("agent_status = %q, want working", got)
	}
	if got := scalarField(t, note, "agent_status_detail"); got != "Working on the custom intake." {
		t.Errorf("agent_status_detail = %q", got)
	}
	if got := scalarField(t, note, "agent_session"); got != "note:custom:Custom work 2.md" {
		t.Errorf("agent_session = %q", got)
	}
	if got := scalarField(t, note, "status"); got != "" {
		t.Errorf("workflow status was invented: %q", got)
	}
	if !strings.HasSuffix(note, body) {
		t.Errorf("custom initial body was not used exactly:\n%s", note)
	}
}

func TestCreateRequestWithoutOptionalFieldsKeepsLegacyInitialization(t *testing.T) {
	root := t.TempDir()
	boardPath := filepath.Join(root, "Board.md")
	writeFixture(t, boardPath, "---\nkanban-plugin: board\n---\n## Doing\n- [ ] Existing\n")
	snapshot, err := safeio.Read(boardPath)
	if err != nil {
		t.Fatal(err)
	}
	result, err := Create(CreateRequest{
		BoardPath: boardPath,
		Title:     "Legacy task",
		ColumnID:  markdown.ParseBoard(snapshot.Text).Columns[0].ID,
		Expected:  snapshot.Revision,
		Now:       time.Date(2026, 12, 21, 12, 0, 0, 0, time.UTC),
	})
	if err != nil {
		t.Fatal(err)
	}
	note := readFixture(t, result.NotePath)
	if got := scalarField(t, note, "agent_status"); got != string(StatusInputRequired) {
		t.Errorf("legacy agent_status = %q, want input_required", got)
	}
	if got := scalarField(t, note, "agent_status_detail"); got != "Waiting for an initial task." {
		t.Errorf("legacy agent_status_detail = %q", got)
	}
	if got := scalarField(t, note, "agent_session"); got != "" {
		t.Errorf("legacy agent_session = %q, want omitted without a session key", got)
	}
	if !strings.Contains(note, "## Activity") || !strings.Contains(note, "input_required") {
		t.Errorf("legacy body missing Activity lifecycle line:\n%s", note)
	}
}

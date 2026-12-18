package observation

import (
	"strings"
	"testing"
	"time"

	"crow/tui/internal/markdown"
)

func testNote(cardKey, revision, title string) NoteTarget {
	return NoteTarget{
		Path:       "/vault/" + cardKey + ".md",
		CardKey:    cardKey,
		ColumnID:   "workflow:work",
		ColumnName: "Work",
		Title:      title,
		Revision:   revision,
	}
}

func testBoard(t *testing.T, path, revision, text string) BoardTarget {
	t.Helper()
	board := markdown.ParseBoard(text)
	target := BoardTarget{Path: path, Revision: revision}
	for _, column := range board.Columns {
		parsed := BoardColumn{ID: column.ID, Title: column.Title}
		for _, item := range column.Cards {
			parsed.Cards = append(parsed.Cards, BoardCard{
				ID: item.ID, Title: item.Text, Details: append([]string(nil), item.Details...), Checked: item.Checked,
			})
		}
		target.Columns = append(target.Columns, parsed)
	}
	return target
}

func changeSet(out Outcome) map[string]Change {
	result := map[string]Change{}
	for _, change := range out.Changes {
		result[string(change.Kind)+":"+change.CardKey] = change
	}
	return result
}

func TestFirstObservationEstablishesABaselineWithoutReplayingEdits(t *testing.T) {
	base := time.Unix(1000, 0)
	coordinator := NewCoordinator()
	coordinator.Debounce = 100 * time.Millisecond

	scan := Scan{
		WorkspaceRevision: "w1",
		Notes:             []NoteTarget{testNote("workspace:m1", "r1", "Alpha")},
	}
	out := coordinator.Observe(scan, base)
	if !out.Baselined {
		t.Fatal("the first observation was not reported as a baseline")
	}
	if len(out.Changes) != 0 {
		t.Fatalf("baseline replayed edits: %#v", out.Changes)
	}

	edited := Scan{
		WorkspaceRevision: "w1",
		Notes:             []NoteTarget{testNote("workspace:m1", "r2", "Alpha changed")},
	}
	out = coordinator.Observe(edited, base.Add(10*time.Millisecond))
	if len(out.Changes) != 0 {
		t.Fatalf("a burst was emitted before the quiet period: %#v", out.Changes)
	}
	out = coordinator.Observe(edited, base.Add(200*time.Millisecond))
	if len(out.Changes) != 1 {
		t.Fatalf("changes = %#v, want one settled edit", out.Changes)
	}
	change := out.Changes[0]
	if change.Kind != Edited || change.CardKey != "workspace:m1" || change.Revision != "r2" || change.Title != "Alpha changed" {
		t.Fatalf("change = %#v", change)
	}
	if got := out.ChangedPaths; len(got) != 1 || got[0] != "/vault/workspace:m1.md" {
		t.Fatalf("changed paths = %#v", got)
	}
}

func TestBurstIsDebouncedAndAnUnchangedRevisionIsNotRepeated(t *testing.T) {
	base := time.Unix(2000, 0)
	coordinator := NewCoordinator()
	coordinator.Debounce = 100 * time.Millisecond
	scan := func(revision, title string) Scan {
		return Scan{Notes: []NoteTarget{testNote("workspace:m1", revision, title)}}
	}
	coordinator.Observe(scan("r1", "Alpha"), base)

	coordinator.Observe(scan("r2", "Alpha two"), base.Add(10*time.Millisecond))
	out := coordinator.Observe(scan("r3", "Alpha three"), base.Add(60*time.Millisecond))
	if len(out.Changes) != 0 {
		t.Fatalf("an in-flight burst emitted an event: %#v", out.Changes)
	}
	out = coordinator.Observe(scan("r3", "Alpha three"), base.Add(170*time.Millisecond))
	if len(out.Changes) != 1 || out.Changes[0].Revision != "r3" {
		t.Fatalf("settled changes = %#v, want one edit at the final revision", out.Changes)
	}
	out = coordinator.Observe(scan("r3", "Alpha three"), base.Add(400*time.Millisecond))
	if len(out.Changes) != 0 {
		t.Fatalf("an unchanged revision was emitted again: %#v", out.Changes)
	}
}

func TestBoardChangesDeriveAddedRemovedAndEditedWithoutLineShiftNoise(t *testing.T) {
	base := time.Unix(3000, 0)
	path := "/vault/Board.md"
	before := testBoard(t, path, "b1", "## To do\n- [ ] Alpha\n- [ ] Beta\n## Done\n- [ ] Gamma\n")
	after := testBoard(t, path, "b2", "## To do\n- [ ] Beta\n  extra detail\n## Done\n- [ ] Gamma\n- [ ] Delta\n")

	coordinator := NewCoordinator()
	coordinator.Debounce = 100 * time.Millisecond
	coordinator.Observe(Scan{Boards: []BoardTarget{before}}, base)
	coordinator.Observe(Scan{Boards: []BoardTarget{after}}, base.Add(10*time.Millisecond))
	out := coordinator.Observe(Scan{Boards: []BoardTarget{after}}, base.Add(200*time.Millisecond))

	changes := changeSet(out)
	removed, ok := changes["removed:board:"+path+"#1"]
	if !ok || removed.Title != "Alpha" || removed.ColumnID != "board:"+path+"#0" {
		t.Fatalf("removed Alpha = %#v", changes)
	}
	edited, ok := changes["edited:board:"+path+"#1"]
	if !ok || edited.Title != "Beta" || edited.ColumnID != "board:"+path+"#0" {
		t.Fatalf("edited Beta = %#v", changes)
	}
	if len(changes) != 3 {
		t.Fatalf("changes = %#v, want exactly Alpha removed, Beta edited and Delta added", changes)
	}
	for _, change := range out.Changes {
		if change.Title == "Delta" && (change.Kind != Added || change.ColumnID != "board:"+path+"#3") {
			t.Fatalf("added Delta = %#v", change)
		}
	}
}

func TestBoardMoveEmitsSourceRemovedThenDestinationAdded(t *testing.T) {
	base := time.Unix(4000, 0)
	path := "/vault/Board.md"
	before := testBoard(t, path, "b1", "## To do\n- [ ] Alpha\n- [ ] Beta\n## Done\n- [ ] Gamma\n")
	after := testBoard(t, path, "b2", "## To do\n- [ ] Beta\n## Done\n- [ ] Gamma\n- [ ] Alpha\n")

	coordinator := NewCoordinator()
	coordinator.Debounce = 100 * time.Millisecond
	coordinator.Observe(Scan{Boards: []BoardTarget{before}}, base)
	coordinator.Observe(Scan{Boards: []BoardTarget{after}}, base.Add(10*time.Millisecond))
	out := coordinator.Observe(Scan{Boards: []BoardTarget{after}}, base.Add(200*time.Millisecond))
	if len(out.Changes) != 2 {
		t.Fatalf("changes = %#v, want a removed and an added event", out.Changes)
	}
	removed, added := out.Changes[0], out.Changes[1]
	if removed.Kind != Removed || removed.Title != "Alpha" || removed.ColumnID != "board:"+path+"#0" {
		t.Fatalf("removed = %#v", removed)
	}
	if added.Kind != Added || added.Title != "Alpha" || added.ColumnID != "board:"+path+"#2" {
		t.Fatalf("added = %#v", added)
	}
	if added.MoveFrom != removed.CardKey {
		t.Fatalf("MoveFrom = %q, want %q", added.MoveFrom, removed.CardKey)
	}
}

func TestDuplicateTaskTitlesAreSuppressedInsteadOfGuessed(t *testing.T) {
	base := time.Unix(5000, 0)
	path := "/vault/Board.md"
	before := testBoard(t, path, "b1", "## To do\n- [ ] Repeat\n  first\n## Done\n- [ ] Repeat\n  second\n")
	after := testBoard(t, path, "b2", "## To do\n- [ ] Repeat\n  changed\n## Done\n- [ ] Repeat\n  second\n")

	coordinator := NewCoordinator()
	coordinator.Debounce = 100 * time.Millisecond
	coordinator.Observe(Scan{Boards: []BoardTarget{before}}, base)
	coordinator.Observe(Scan{Boards: []BoardTarget{after}}, base.Add(10*time.Millisecond))
	out := coordinator.Observe(Scan{Boards: []BoardTarget{after}}, base.Add(200*time.Millisecond))
	if len(out.Changes) != 0 {
		t.Fatalf("ambiguous duplicate titles emitted changes: %#v", out.Changes)
	}
	if len(out.Suppressed) == 0 || !strings.Contains(out.Suppressed[0].Reason, "ambiguous") {
		t.Fatalf("suppressed = %#v, want an ambiguity reason", out.Suppressed)
	}
}

func TestNoteIdentitySurvivesARelocatedPathWithoutAnEditEvent(t *testing.T) {
	base := time.Unix(6000, 0)
	coordinator := NewCoordinator()
	coordinator.Debounce = 100 * time.Millisecond
	first := testNote("workspace:m1", "r1", "Alpha")
	coordinator.Observe(Scan{Notes: []NoteTarget{first}}, base)

	moved := first
	moved.Path = "/vault/elsewhere/Alpha.md"
	out := coordinator.Observe(Scan{Notes: []NoteTarget{moved}}, base.Add(200*time.Millisecond))
	if len(out.Changes) != 0 {
		t.Fatalf("a path relocation was promoted to an edit: %#v", out.Changes)
	}
}

func TestRemovalFollowsUniqueSourceHeadingAfterLineShift(t *testing.T) {
	base := time.Unix(7000, 0)
	path := "/vault/Board.md"
	before := testBoard(t, path, "b1", "## To do\n- [ ] Alpha\n## Done\n- [ ] Beta\n")
	after := testBoard(t, path, "b2", "## To do\n- [ ] Alpha\n  extra detail\n## Done\n")

	coordinator := NewCoordinator()
	coordinator.Debounce = 100 * time.Millisecond
	coordinator.Observe(Scan{Boards: []BoardTarget{before}}, base)
	coordinator.Observe(Scan{Boards: []BoardTarget{after}}, base.Add(10*time.Millisecond))
	out := coordinator.Observe(Scan{Boards: []BoardTarget{after}}, base.Add(200*time.Millisecond))
	removed := false
	for _, change := range out.Changes {
		if change.Kind == Removed && change.Title == "Beta" {
			removed = change.ColumnName == "Done" && change.ColumnOccurrences == 1
		}
	}
	if !removed || len(out.Suppressed) != 0 {
		t.Fatalf("want removal from the uniquely named Done column: %#v", out)
	}
	found := false
	for _, change := range out.Changes {
		if change.Kind == Edited && change.Title == "Alpha" {
			found = true
		}
	}
	if !found {
		t.Fatalf("changes = %#v, want the clean Alpha edit", out.Changes)
	}
}

func TestWorkspaceRevisionChangeIsReportedOnce(t *testing.T) {
	base := time.Unix(8000, 0)
	coordinator := NewCoordinator()
	out := coordinator.Observe(Scan{WorkspaceRevision: "w1"}, base)
	if !out.Baselined || out.WorkspaceChanged {
		t.Fatalf("first outcome = %#v, want a silent baseline", out)
	}
	out = coordinator.Observe(Scan{WorkspaceRevision: "w2"}, base.Add(time.Second))
	if !out.WorkspaceChanged {
		t.Fatalf("outcome = %#v, want a workspace change", out)
	}
	out = coordinator.Observe(Scan{WorkspaceRevision: "w2"}, base.Add(2*time.Second))
	if out.WorkspaceChanged {
		t.Fatalf("the same workspace revision was reported again: %#v", out)
	}
}

func TestOwnBoardWriteBaselineIsNotReplayedAndTheNextExternalChangeIs(t *testing.T) {
	base := time.Unix(9000, 0)
	path := "/vault/Board.md"
	original := testBoard(t, path, "b1", "## To do\n- [ ] Alpha\n")
	own := testBoard(t, path, "b2", "## To do\n- [ ] Alpha\n- [ ] Own addition\n")
	external := testBoard(t, path, "b3", "## To do\n- [ ] Alpha\n- [ ] Own addition\n- [ ] External addition\n")

	coordinator := NewCoordinator()
	coordinator.Debounce = 100 * time.Millisecond
	coordinator.Observe(Scan{Boards: []BoardTarget{original}}, base)
	coordinator.RecordBoard(own)
	out := coordinator.Observe(Scan{Boards: []BoardTarget{own}}, base.Add(200*time.Millisecond))
	if len(out.Changes) != 0 {
		t.Fatalf("the process's own board write reappeared: %#v", out.Changes)
	}
	coordinator.Observe(Scan{Boards: []BoardTarget{external}}, base.Add(300*time.Millisecond))
	out = coordinator.Observe(Scan{Boards: []BoardTarget{external}}, base.Add(500*time.Millisecond))
	if len(out.Changes) != 1 || out.Changes[0].Title != "External addition" || out.Changes[0].Kind != Added {
		t.Fatalf("changes = %#v, want only the external addition", out.Changes)
	}
}

func TestMoveAcrossDuplicateColumnHeadingsUsesTheirOrderedIdentity(t *testing.T) {
	base := time.Unix(10000, 0)
	path := "/vault/Duplicate.md"
	before := testBoard(t, path, "b1", "## Done\n- [ ] One\n## Done\n- [ ] Two\n")
	after := testBoard(t, path, "b2", "## Done\n- [ ] Two\n## Done\n- [ ] One\n")

	coordinator := NewCoordinator()
	coordinator.Debounce = 100 * time.Millisecond
	coordinator.Observe(Scan{Boards: []BoardTarget{before}}, base)
	coordinator.Observe(Scan{Boards: []BoardTarget{after}}, base.Add(10*time.Millisecond))
	out := coordinator.Observe(Scan{Boards: []BoardTarget{after}}, base.Add(200*time.Millisecond))
	if len(out.Changes) != 4 {
		t.Fatalf("changes = %#v, want removed+added for each card across the duplicate columns", out.Changes)
	}
	removed, added := 0, 0
	for _, change := range out.Changes {
		if change.Kind == Removed {
			removed++
		}
		if change.Kind == Added {
			added++
		}
	}
	if removed != 2 || added != 2 {
		t.Fatalf("removed/added = %d/%d, want 2/2", removed, added)
	}
	if len(out.Suppressed) != 0 {
		t.Fatalf("suppressed = %#v, want no ambiguity for ordered duplicate headings", out.Suppressed)
	}
}

func TestSameColumnReplacementIsSuppressedInsteadOfGuessedAsEdit(t *testing.T) {
	base := time.Unix(11000, 0)
	path := "/vault/Board.md"
	before := testBoard(t, path, "b1", "## To do\n- [ ] Old title\n  old body\n")
	after := testBoard(t, path, "b2", "## To do\n- [ ] New title\n  new body\n")

	coordinator := NewCoordinator()
	coordinator.Debounce = 100 * time.Millisecond
	coordinator.Observe(Scan{Boards: []BoardTarget{before}}, base)
	coordinator.Observe(Scan{Boards: []BoardTarget{after}}, base.Add(10*time.Millisecond))
	out := coordinator.Observe(Scan{Boards: []BoardTarget{after}}, base.Add(200*time.Millisecond))
	if len(out.Changes) != 0 {
		t.Fatalf("changes = %#v, want no guessed removal/addition pair", out.Changes)
	}
	if len(out.Suppressed) != 2 {
		t.Fatalf("suppressed = %#v, want both ambiguous identities reported", out.Suppressed)
	}
}

func TestColumnHeadingRenameDoesNotMoveItsCards(t *testing.T) {
	base := time.Unix(12000, 0)
	path := "/vault/Board.md"
	before := testBoard(t, path, "b1", "## To do\n- [ ] Alpha\n")
	after := testBoard(t, path, "b2", "## Doing\n- [ ] Alpha\n")

	coordinator := NewCoordinator()
	coordinator.Debounce = 100 * time.Millisecond
	coordinator.Observe(Scan{Boards: []BoardTarget{before}}, base)
	coordinator.Observe(Scan{Boards: []BoardTarget{after}}, base.Add(10*time.Millisecond))
	out := coordinator.Observe(Scan{Boards: []BoardTarget{after}}, base.Add(200*time.Millisecond))
	if len(out.Changes) != 0 {
		t.Fatalf("a column rename was reported as card moves: %#v", out.Changes)
	}
}

func TestClosingABoardDropsItsBaselineSoReopeningDoesNotReplayEdits(t *testing.T) {
	base := time.Unix(13000, 0)
	path := "/vault/Board.md"
	original := testBoard(t, path, "b1", "## To do\n- [ ] Alpha\n")
	edited := testBoard(t, path, "b2", "## To do\n- [ ] Alpha\n- [ ] Edited while closed\n")

	coordinator := NewCoordinator()
	coordinator.Debounce = 100 * time.Millisecond
	coordinator.Observe(Scan{Boards: []BoardTarget{original}}, base)
	coordinator.Observe(Scan{}, base.Add(time.Second))
	out := coordinator.Observe(Scan{Boards: []BoardTarget{edited}}, base.Add(2*time.Second))
	if len(out.Changes) != 0 {
		t.Fatalf("reopening replayed an edit from while the board was unwatched: %#v", out.Changes)
	}
}

func TestUnreadableBoardKeepsItsBaselineForRetry(t *testing.T) {
	base := time.Unix(14000, 0)
	path := "/vault/Board.md"
	original := testBoard(t, path, "b1", "## To do\n- [ ] Alpha\n")
	edited := testBoard(t, path, "b2", "## To do\n- [ ] Alpha\n- [ ] Arrived during read failure\n")

	coordinator := NewCoordinator()
	coordinator.Debounce = 100 * time.Millisecond
	coordinator.Observe(Scan{Boards: []BoardTarget{original}}, base)
	coordinator.Observe(Scan{UnavailableBoards: []string{path}}, base.Add(time.Second))
	coordinator.Observe(Scan{Boards: []BoardTarget{edited}}, base.Add(2*time.Second))
	out := coordinator.Observe(Scan{Boards: []BoardTarget{edited}}, base.Add(2300*time.Millisecond))
	if len(out.Changes) != 1 || out.Changes[0].Title != "Arrived during read failure" {
		t.Fatalf("changes = %#v, want the edit observed after the temporary failure", out.Changes)
	}
}

func TestAnUnavailableSourceRefreshesOnceThenRetriesFromItsBaseline(t *testing.T) {
	base := time.Unix(15000, 0)
	note := testNote("workspace:m1", "r1", "Alpha")
	edited := testNote("workspace:m1", "r2", "Alpha after recovery")

	coordinator := NewCoordinator()
	coordinator.Debounce = 100 * time.Millisecond
	coordinator.Observe(Scan{Notes: []NoteTarget{note}}, base)
	out := coordinator.Observe(Scan{UnavailableNotes: []string{"workspace:m1"}}, base.Add(time.Second))
	if len(out.ChangedPaths) != 1 || out.ChangedPaths[0] != note.Path {
		t.Fatalf("changed paths = %#v, want one missing-state refresh", out.ChangedPaths)
	}
	out = coordinator.Observe(Scan{UnavailableNotes: []string{"workspace:m1"}}, base.Add(2*time.Second))
	if len(out.ChangedPaths) != 0 {
		t.Fatalf("a repeated unavailable scan refreshed again: %#v", out.ChangedPaths)
	}
	coordinator.Observe(Scan{Notes: []NoteTarget{edited}}, base.Add(3*time.Second))
	out = coordinator.Observe(Scan{Notes: []NoteTarget{edited}}, base.Add(3300*time.Millisecond))
	if len(out.Changes) != 1 || out.Changes[0].Revision != "r2" {
		t.Fatalf("changes = %#v, want the edit observed after recovery", out.Changes)
	}
}

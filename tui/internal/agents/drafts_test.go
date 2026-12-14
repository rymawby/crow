package agents

import (
	"strings"
	"testing"
	"time"
)

func TestDraftRecordsRoundTripWithTargetIdentityAndClear(t *testing.T) {
	state := NewState()
	itemID := 7
	target := Target{CardID: "card-a", ItemID: &itemID}
	record := DraftRecord{
		ID:         "draft-1",
		Path:       "/tmp/agent-drafts/agent-draft-1.json",
		TargetPath: "/tmp/Board.md",
		TargetKind: "board",
		Title:      "Task A",
		MemberID:   "card-a",
		UpdatedAt:  time.Date(2026, 12, 14, 12, 0, 0, 0, time.UTC),
	}
	state.SetDraft(target, record)

	got := state.Draft(target)
	if got == nil {
		t.Fatal("draft record was not stored")
	}
	if got.Target().Key() != target.Key() {
		t.Fatalf("target = %q, want %q", got.Target().Key(), target.Key())
	}
	if got.Path != record.Path || got.TargetPath != record.TargetPath || got.TargetKind != "board" {
		t.Fatalf("record = %+v", got)
	}

	data, err := state.Marshal()
	if err != nil {
		t.Fatal(err)
	}
	reloaded, err := DecodeState(data)
	if err != nil {
		t.Fatal(err)
	}
	restored := reloaded.Draft(target)
	if restored == nil || restored.Path != record.Path || restored.Target().Key() != target.Key() {
		t.Fatalf("restored = %+v", restored)
	}
	if list := reloaded.Drafts(); len(list) != 1 || list[0].Target().Key() != target.Key() {
		t.Fatalf("draft list = %+v", list)
	}
	if byKey := reloaded.DraftByKey(target.Key()); byKey == nil || byKey.ID != record.ID {
		t.Fatalf("draft by key = %+v", byKey)
	}
	if !reloaded.ClearDraft(target) {
		t.Fatal("clear did not report a removed record")
	}
	if reloaded.Draft(target) != nil {
		t.Fatal("draft record survived clear")
	}
	if reloaded.ClearDraft(target) {
		t.Fatal("clearing a missing record should report false")
	}
}

func TestDraftContentRoundTripsReviewUndoAndConflicts(t *testing.T) {
	content := DraftContent{
		Base:      "# Alpha\nBase.\n",
		AgentBase: "# Alpha\nAgent base.\n",
		Revision:  strings.Repeat("a", 64),
		Draft:     "# Alpha\nUser change.\nAgent conclusion.\n",
		Undo:      "# Alpha\nBase.\n",
		Mode:      EditReview,
		Review:    &DraftReview{Base: "# Alpha\nAgent base.\n", Proposed: "# Alpha\nProposed.\n"},
		Conflicts: []EditConflict{{BaseText: "Base.", ProposedText: "Agent.", Reason: "kept your text"}},
	}
	data, err := EncodeDraftContent(content)
	if err != nil {
		t.Fatal(err)
	}
	restored, err := DecodeDraftContent(data)
	if err != nil {
		t.Fatal(err)
	}
	if restored.Version != DraftContentVersion {
		t.Fatalf("version = %d", restored.Version)
	}
	if restored.Draft != content.Draft || restored.Undo != content.Undo || restored.Mode != EditReview {
		t.Fatalf("restored = %+v", restored)
	}
	if restored.Review == nil || restored.Review.Proposed != content.Review.Proposed {
		t.Fatalf("review = %+v", restored.Review)
	}
	if len(restored.Conflicts) != 1 || restored.Conflicts[0].Reason != "kept your text" {
		t.Fatalf("conflicts = %+v", restored.Conflicts)
	}
}

func TestDraftContentRejectsAnUnknownVersion(t *testing.T) {
	if _, err := DecodeDraftContent([]byte(`{"version":99,"draft":"x"}`)); err == nil {
		t.Fatal("an unknown draft content version was accepted")
	}
}

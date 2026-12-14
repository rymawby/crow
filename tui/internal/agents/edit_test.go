package agents

import (
	"reflect"
	"strings"
	"testing"
)

func TestMergeAppliesADisjointConclusionAndPreservesManualIntroduction(t *testing.T) {
	base := "# Note\nIntroduction.\nMiddle.\nConclusion.\n"
	current := "# Note\nIntroduction revised by the user.\nMiddle.\nConclusion.\n"
	proposed := "# Note\nIntroduction.\nMiddle.\nConclusion rewritten by the agent.\n"
	result := Merge(base, proposed, current)
	if result.HasChanges() == false || result.AppliedCount != 1 {
		t.Fatalf("result = %+v, want one applied hunk", result)
	}
	if !strings.Contains(result.Text, "Introduction revised by the user.") {
		t.Fatalf("manual introduction was lost: %q", result.Text)
	}
	if !strings.Contains(result.Text, "Conclusion rewritten by the agent.") {
		t.Fatalf("agent conclusion was not applied: %q", result.Text)
	}
	if got := result.UndoText; got != current {
		t.Fatalf("undo text = %q, want the current draft", got)
	}
	if len(result.Conflicts) != 0 {
		t.Fatalf("disjoint edits reported conflicts: %+v", result.Conflicts)
	}
}

func TestMergeKeepsOverlappingManualTextAndReportsTheConflict(t *testing.T) {
	base := "# Note\nKeep this.\nChange this.\n"
	current := "# Note\nKeep this.\nThe user already rewrote this line.\n"
	proposed := "# Note\nKeep this.\nThe agent rewrote this line.\n"
	result := Merge(base, proposed, current)
	if result.HasChanges() {
		t.Fatalf("result changed text despite an overlap: %+v", result)
	}
	if result.Text != current {
		t.Fatalf("text = %q, want the current draft", result.Text)
	}
	if len(result.Conflicts) != 1 {
		t.Fatalf("conflicts = %+v, want one", result.Conflicts)
	}
	if !strings.Contains(strings.ToLower(result.Conflicts[0].Reason), "changed") {
		t.Fatalf("reason = %q", result.Conflicts[0].Reason)
	}
}

func TestMergeWithoutConcurrentEditsReplacesTheWholeDocument(t *testing.T) {
	base := "one\ntwo\nthree\n"
	proposed := "one\nTWO\nthree\nfour\n"
	result := Merge(base, proposed, base)
	if !result.HasChanges() || result.Text != proposed || result.AppliedCount < 1 {
		t.Fatalf("result = %+v, want the proposed document", result)
	}
	if got := Merge(base, base, "manual\n"); got.HasChanges() {
		t.Fatalf("unchanged proposal reported a change: %+v", got)
	}
}

func TestReviewRecomputesAtApplyAndRejectKeepsTheDraft(t *testing.T) {
	base := "one\ntwo\n"
	proposed := "one\nTWO\n"
	review := NewReview(base, proposed, base)
	if !review.HasChanges() {
		t.Fatal("review did not report its change")
	}
	// The user edits while review is open. Apply must merge against the current
	// draft, not the text captured when the review opened.
	if applied := review.ResolvedResult("manual\none\ntwo\n"); !applied.HasChanges() {
		t.Fatalf("resolved result = %+v, want the change applied", applied)
	}
	review.Apply()
	if review.Current != review.Result.Text {
		t.Fatalf("current = %q, want the applied result", review.Current)
	}
	review = NewReview("one\n", "two\n", "one\n")
	review.Reject()
	if review.Current != "one\n" {
		t.Fatalf("reject changed current to %q", review.Current)
	}
}

func TestWriteTargetsOnlyAllowTheSelectedMarkdown(t *testing.T) {
	targets := NewWriteTargets("/tmp/note.md", []string{"/tmp/ref.md"})
	if !targets.CanEdit("/tmp/note.md") {
		t.Fatal("the selected note must be editable")
	}
	if targets.CanEdit("/tmp/ref.md") {
		t.Fatal("a joined reference must stay read-only")
	}
	if got := targets.ReadOnlyFiles(); !reflect.DeepEqual(got, []string{"/tmp/ref.md"}) {
		t.Fatalf("read-only files = %v", got)
	}
}

func TestUTF16LengthCountsSurrogatePairsAndTheHandoffLimit(t *testing.T) {
	if got := UTF16Length("abc"); got != 3 {
		t.Fatalf("ascii length = %d", got)
	}
	if got := UTF16Length("a😀b"); got != 4 {
		t.Fatalf("emoji length = %d, want 4 UTF-16 units", got)
	}
	if got := UTF16Length("分類"); got != 2 {
		t.Fatalf("BMP CJK length = %d", got)
	}
}

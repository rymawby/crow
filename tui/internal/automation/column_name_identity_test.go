package automation

import (
	"strings"
	"testing"
)

func TestNamedBoardColumnFollowsShiftAndRejectsDuplicates(t *testing.T) {
	rule := Rule{ColumnID: "board:/vault/Board.md#5", ColumnName: "Done"}
	event := Event{ColumnID: "board:/vault/Board.md#12", ColumnName: "Done", ColumnOccurrences: 1}
	if !EventMatchesColumn(event, rule) {
		t.Fatal("unique named column should survive a line shift")
	}
	event.ColumnOccurrences = 2
	if EventMatchesColumn(event, rule) {
		t.Fatal("duplicate heading must not match")
	}
	event.ColumnOccurrences = 1
	event.ColumnID = "board:/vault/Other.md#12"
	if EventMatchesColumn(event, rule) {
		t.Fatal("different board must not match")
	}
}

func TestNamedBoardColumnMatchingIgnoresOldFingerprintAndNeverInfersLegacy(t *testing.T) {
	canonical := Rule{ColumnID: "board:/vault/Board.md", ColumnName: "Done"}
	event := Event{ColumnID: "board:/vault/Board.md#20", ColumnName: "Done", ColumnOccurrences: 1}
	if !EventMatchesColumn(event, canonical) {
		t.Fatal("canonical named binding did not match a later unique heading")
	}
	fingerprinted := Rule{ColumnID: "board:/vault/Board.md#5", ColumnName: "Done", ColumnOccurrence: 1, ColumnOccurrences: 2}
	if !EventMatchesColumn(event, fingerprinted) {
		t.Fatal("a unique heading should still follow its exact name when an old fingerprint is present")
	}
	// Duplicate headings stay ambiguous regardless of a matching old fingerprint.
	event.ColumnOccurrences = 2
	event.ColumnOccurrence = 1
	if EventMatchesColumn(event, fingerprinted) {
		t.Fatal("duplicate heading matched through an old fingerprint")
	}
	event.ColumnOccurrences = 1
	event.ColumnOccurrence = 0
	nameless := Rule{ColumnID: "board:/vault/Board.md#20"}
	if EventMatchesColumn(event, nameless) {
		t.Fatal("nameless legacy rule inferred a target from its line id")
	}
	if EventMatchesColumn(Event{ColumnID: "board:/vault/Board.md#20", ColumnName: "Done"}, canonical) {
		t.Fatal("an event without a uniqueness count was trusted")
	}
	if EventMatchesColumn(Event{ColumnID: "board:/vault/Board.md#20", ColumnName: "done", ColumnOccurrences: 1}, canonical) {
		t.Fatal("heading matching must use the exact configured name")
	}
}

func TestDecodeCanonicalNameBindingAndLegacyRules(t *testing.T) {
	canonical, err := DecodeRules(`version: 1
rules:
  - id: done
    name: Done
    column: 'board:/vault/Board.md'
    columnName: Exact Heading
    event: added
    action:
      type: script
      script: /scripts/done.sh
`)
	if err != nil {
		t.Fatal(err)
	}
	rule, ok := canonical.Rule("done")
	if !ok || rule.ColumnID != "board:/vault/Board.md" || rule.ColumnName != "Exact Heading" {
		t.Fatalf("canonical rule = %#v", rule)
	}
	if _, err := DecodeRules(`version: 1
rules:
  - id: missing-name
    column: 'board:/vault/Board.md'
    action:
      type: script
      script: /scripts/done.sh
`); err == nil {
		t.Fatal("a new canonical board binding without columnName decoded")
	}
	legacy, err := DecodeRules(`version: 1
rules:
  - id: legacy
    column: 'board:/vault/Board.md#5'
    action:
      type: script
      script: /scripts/done.sh
`)
	if err != nil {
		t.Fatal(err)
	}
	if got, ok := legacy.Rule("legacy"); !ok || got.ColumnID != "board:/vault/Board.md#5" || got.ColumnName != "" {
		t.Fatalf("legacy rule = %#v", got)
	}
}

func TestReviewBindingsUsesUniqueExactNameIdentity(t *testing.T) {
	path := "/vault/Board.md"
	outlines := map[string]BoardOutline{CanonicalPath(path): {
		Path: path, Revision: "rev-1", Available: true,
		Columns: []ColumnOutline{
			{ID: 10, Title: "Done", Cards: 1},
			{ID: 20, Title: "Later", Cards: 1},
		},
	}}
	rules := RuleSet{Version: 1, Rules: []Rule{
		// Existing legacy line selector moved to line 20; its unique name still binds.
		{ID: "moved", ColumnID: BoardColumnSelector(path, 5), ColumnName: "Done", Event: EventAdded, Enabled: true},
		// Canonical new binding.
		{ID: "canonical", ColumnID: "board:" + path, ColumnName: "Done", Event: EventEdited, Enabled: true},
		// Missing heading.
		{ID: "missing", ColumnID: "board:" + path, ColumnName: "Renamed", Event: EventAdded, Enabled: true},
		// Legacy nameless rule.
		{ID: "legacy", ColumnID: BoardColumnSelector(path, 10), Event: EventAdded, Enabled: true},
	}}
	reviews := ReviewBindings(rules, outlines)
	if len(reviews) != 4 {
		t.Fatalf("reviews = %#v", reviews)
	}
	byID := map[string]BindingReview{}
	for _, review := range reviews {
		byID[review.RuleID] = review
	}
	if byID["moved"].State != BindingCurrent || byID["canonical"].State != BindingCurrent {
		t.Fatalf("unique named bindings should be current after a shift: %#v", byID)
	}
	if byID["missing"].State != BindingUnresolved || byID["missing"].SuggestedID != -1 {
		t.Fatalf("missing heading review = %#v", byID["missing"])
	}
	if byID["legacy"].State == BindingCurrent || byID["legacy"].SuggestedID != -1 {
		t.Fatalf("nameless legacy review should pause with an explicit choice: %#v", byID["legacy"])
	}
	changes := BindingChanges(reviews)
	for _, change := range changes {
		for _, id := range change.AffectedRuleIDs {
			if id == "moved" || id == "canonical" {
				t.Fatalf("unique named binding was paused: %#v", changes)
			}
		}
	}
}

func TestReviewBindingsPausesDuplicateHeadingsRegardlessOfFingerprint(t *testing.T) {
	path := "/vault/Board.md"
	outlines := map[string]BoardOutline{CanonicalPath(path): {
		Path: path, Revision: "rev-2", Available: true,
		Columns: []ColumnOutline{
			{ID: 5, Title: "Done", Cards: 1},
			{ID: 9, Title: "Done", Cards: 1},
		},
	}}
	rules := RuleSet{Version: 1, Rules: []Rule{
		{ID: "fingerprinted", ColumnID: BoardColumnSelector(path, 5), ColumnName: "Done",
			ColumnOccurrence: 1, ColumnOccurrences: 2, Event: EventAdded, Enabled: true},
		{ID: "canonical", ColumnID: "board:" + path, ColumnName: "Done", Event: EventAdded, Enabled: true},
	}}
	for _, review := range ReviewBindings(rules, outlines) {
		if review.State != BindingAmbiguous || review.SuggestedID != -1 {
			t.Fatalf("duplicate heading review = %#v, want ambiguous with no suggestion", review)
		}
		if !strings.Contains(strings.ToLower(review.Reason), "duplicate") && !strings.Contains(review.Reason, "named") {
			t.Fatalf("duplicate reason is not actionable: %q", review.Reason)
		}
	}
}

func TestRebindAndAssignWriteCanonicalNameBindings(t *testing.T) {
	updated, rule, err := RebindColumn(rebindSource, "build", BoardColumnSelector("/vault/Board.md", 7),
		ColumnChoice{ID: 3, Title: "To do", Occurrence: 1, Occurrences: 1})
	if err != nil {
		t.Fatal(err)
	}
	if rule.ColumnID != "board:/vault/Board.md" || rule.ColumnName != "To do" ||
		rule.ColumnOccurrence != 0 || rule.ColumnOccurrences != 0 {
		t.Fatalf("rebound rule = %#v", rule)
	}
	if !strings.Contains(updated, "column: 'board:/vault/Board.md'\n    columnName: To do") ||
		strings.Contains(updated, "columnOccurrence") {
		t.Fatalf("rebind YAML = \n%s", updated)
	}
	if !strings.Contains(updated, "column: 'board:/vault/Board.md#9'") {
		t.Fatalf("rebind rewrote the unrelated rule:\n%s", updated)
	}

	assigned, changed, err := AssignRuleColumn(controlRules, "inbox-script",
		BoardColumnSelector("/vault/Board.md", 7), "Done", ScopeBoard, 2, 2)
	if err != nil {
		t.Fatal(err)
	}
	if changed.ColumnID != "board:/vault/Board.md" || changed.ColumnName != "Done" ||
		changed.ColumnOccurrence != 0 || changed.ColumnOccurrences != 0 {
		t.Fatalf("assigned rule = %#v", changed)
	}
	if strings.Contains(assigned, "/vault/Board.md#") || strings.Contains(assigned, "columnOccurrence") {
		t.Fatalf("assignment did not write the canonical name binding:\n%s", assigned)
	}
}

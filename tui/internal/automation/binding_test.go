package automation

import (
	"reflect"
	"strings"
	"testing"
)

func bindingOutline(revision string) BoardOutline {
	return BoardOutline{
		Path: "/vault/Board.md", Revision: revision, Available: true,
		Columns: []ColumnOutline{
			{ID: 3, Title: "To do", Cards: 1},
			{ID: 5, Title: "Done", Cards: 2},
			{ID: 7, Title: "Done", Cards: 1},
		},
	}
}

func bindingRules(path string) RuleSet {
	return RuleSet{Version: 1, Rules: []Rule{
		// The first "Done" heading still resolves and its duplicate-heading
		// occurrence fingerprint still matches.
		{ID: "current", Name: "Current", ColumnID: BoardColumnSelector(path, 5), ColumnName: "Done",
			ColumnOccurrence: 1, ColumnOccurrences: 2, Event: EventAdded, Enabled: true},
		// The selector points at the second "Done"; the rule names "To do".
		{ID: "shifted", Name: "Shifted", ColumnID: BoardColumnSelector(path, 7), ColumnName: "To do", Event: EventAdded, Enabled: true},
		// No column sits on line 9 and two headings are named "Done".
		{ID: "ambiguous", Name: "Ambiguous", ColumnID: BoardColumnSelector(path, 9), ColumnName: "Done", Event: EventAdded, Enabled: true},
		// The heading the rule named is gone and the selector points elsewhere.
		{ID: "lost", Name: "Lost", ColumnID: BoardColumnSelector(path, 5), ColumnName: "Review", Event: EventRemoved, Enabled: true},
		// Workspace selectors are stable and are not reviewed here.
		{ID: "workspace", Name: "Workspace", ColumnID: "workflow:work", ColumnName: "Work", Event: EventAdded, Enabled: true},
	}}
}

func reviewsByRule(reviews []BindingReview) map[string]BindingReview {
	indexed := map[string]BindingReview{}
	for _, review := range reviews {
		indexed[review.RuleID] = review
	}
	return indexed
}

func TestReviewBindingsClassifiesCurrentShiftedAndAmbiguousSelectors(t *testing.T) {
	path := "/vault/Board.md"
	outlines := map[string]BoardOutline{CanonicalPath(path): bindingOutline("rev-7")}
	reviews := ReviewBindings(bindingRules(path), outlines)
	byRule := reviewsByRule(reviews)
	if _, ok := byRule["workspace"]; ok {
		t.Fatal("a workspace selector was reviewed as a board binding")
	}
	if len(byRule) != 4 {
		t.Fatalf("reviews = %#v, want the four board selectors", reviews)
	}

	current := byRule["current"]
	if current.State != BindingCurrent || current.SuggestedID != -1 {
		t.Fatalf("current binding = %#v", current)
	}
	if current.BoardRevision != "rev-7" || current.ResolvedTitle != "Done" {
		t.Fatalf("current binding revision/resolution = %#v", current)
	}

	shifted := byRule["shifted"]
	if shifted.State != BindingShifted {
		t.Fatalf("shifted state = %q, want %q", shifted.State, BindingShifted)
	}
	if shifted.SuggestedID != 3 {
		t.Fatalf("shifted suggestion = %d, want the only column named To do (3)", shifted.SuggestedID)
	}
	if len(shifted.Candidates) != 1 || shifted.Candidates[0].Title != "To do" || shifted.Candidates[0].Position != 1 {
		t.Fatalf("shifted candidates = %#v", shifted.Candidates)
	}
	if !strings.Contains(shifted.Reason, "To do") {
		t.Fatalf("shifted reason = %q", shifted.Reason)
	}

	ambiguous := byRule["ambiguous"]
	if ambiguous.State != BindingAmbiguous || ambiguous.SuggestedID != -1 {
		t.Fatalf("ambiguous binding = %#v, want no guessed suggestion", ambiguous)
	}
	if len(ambiguous.Candidates) != 2 {
		t.Fatalf("ambiguous candidates = %#v, want both Done headings", ambiguous.Candidates)
	}
	if ambiguous.Candidates[0].Occurrence != 1 || ambiguous.Candidates[0].Occurrences != 2 ||
		ambiguous.Candidates[1].Occurrence != 2 || ambiguous.Candidates[1].Occurrences != 2 {
		t.Fatalf("duplicate occurrence labels = %#v", ambiguous.Candidates)
	}
	if ambiguous.Candidates[0].ID != 5 || ambiguous.Candidates[1].ID != 7 {
		t.Fatalf("duplicate order = %#v, want document order", ambiguous.Candidates)
	}
	if len(ambiguous.Columns) != 3 {
		t.Fatalf("ambiguous columns = %#v, want every column for an explicit choice", ambiguous.Columns)
	}

	lost := byRule["lost"]
	if lost.State != BindingUnresolved || lost.SuggestedID != -1 {
		t.Fatalf("lost binding = %#v", lost)
	}
	if len(lost.Candidates) != 0 {
		t.Fatalf("lost candidates = %#v, want none", lost.Candidates)
	}
	if !strings.Contains(lost.Reason, "Review") {
		t.Fatalf("lost reason = %q", lost.Reason)
	}
}

func duplicateHeadingRules(path string) RuleSet {
	// Both headings are named "Done". The stored occurrence is the only
	// thing that distinguishes them.
	return RuleSet{Version: 1, Rules: []Rule{
		{ID: "second", Name: "Second Done", ColumnID: BoardColumnSelector(path, 7), ColumnName: "Done",
			ColumnOccurrence: 2, ColumnOccurrences: 2, Event: EventAdded, Enabled: true},
		{ID: "uncertain", Name: "Uncertain", ColumnID: BoardColumnSelector(path, 7), ColumnName: "Done",
			Event: EventAdded, Enabled: true},
	}}
}

func TestReviewBindingsDetectsAStoredOccurrenceThatLandedOnTheOtherIdenticalHeading(t *testing.T) {
	path := "/vault/Board.md"
	outlines := map[string]BoardOutline{CanonicalPath(path): bindingOutline("rev-7")}
	rules := RuleSet{Version: 1, Rules: []Rule{
		// The board shifted so the selector now sits on the first "Done".
		// The recorded occurrence is the second one.
		{ID: "build", Name: "Build", ColumnID: BoardColumnSelector(path, 5), ColumnName: "Done",
			ColumnOccurrence: 2, ColumnOccurrences: 2, Event: EventAdded, Enabled: true},
	}}
	reviews := ReviewBindings(rules, outlines)
	if len(reviews) != 1 {
		t.Fatalf("reviews = %#v", reviews)
	}
	review := reviews[0]
	if review.State != BindingShifted {
		t.Fatalf("state = %q, want %q for a different identical heading", review.State, BindingShifted)
	}
	if review.SuggestedID != 7 {
		t.Fatalf("suggested column = %d, want the recorded second Done occurrence (7)", review.SuggestedID)
	}
	if review.ResolvedOccurrence != 1 || review.ResolvedOccurrences != 2 {
		t.Fatalf("resolved occurrence = %d of %d, want 1 of 2", review.ResolvedOccurrence, review.ResolvedOccurrences)
	}
	changes := BindingChanges(reviews)
	if len(changes) != 1 || changes[0].AffectedRuleIDs[0] != "build" {
		t.Fatalf("the same-title shift did not pause the rule: %#v", changes)
	}
}

func TestReviewBindingsRequiresAnExplicitReviewForAProvenOccurrenceMatch(t *testing.T) {
	path := "/vault/Board.md"
	outlines := map[string]BoardOutline{CanonicalPath(path): bindingOutline("rev-7")}
	reviews := ReviewBindings(duplicateHeadingRules(path), outlines)
	byRule := reviewsByRule(reviews)
	second, ok := byRule["second"]
	if !ok || second.State != BindingCurrent {
		t.Fatalf("second Done review = %#v, want current", second)
	}
	// A rule that binds one of several identically named headings without
	// an occurrence cannot prove continuity, so dispatch must pause rather
	// than accept whichever column the line index happens to reach.
	uncertain := byRule["uncertain"]
	if uncertain.State != BindingAmbiguous {
		t.Fatalf("legacy duplicate review = %#v, want ambiguous", uncertain)
	}
	if uncertain.SuggestedID != -1 {
		t.Fatalf("legacy duplicate suggestion = %d, want no guess", uncertain.SuggestedID)
	}
	if !strings.Contains(uncertain.Reason, "occurrence") {
		t.Fatalf("legacy duplicate reason = %q", uncertain.Reason)
	}
	changes := BindingChanges(reviews)
	if len(changes) != 1 || changes[0].AffectedRuleIDs[0] != "uncertain" {
		t.Fatalf("dispatch pauses = %#v, want only the unproven duplicate binding", changes)
	}
}

func TestReviewBindingsPausesWhenAnotherIdenticalHeadingChangesTheFingerprint(t *testing.T) {
	path := "/vault/Board.md"
	outline := bindingOutline("rev-9")
	outline.Columns = append(outline.Columns, ColumnOutline{ID: 11, Title: "Done", Cards: 1})
	outlines := map[string]BoardOutline{CanonicalPath(path): outline}
	rules := RuleSet{Version: 1, Rules: []Rule{
		{ID: "first", Name: "First Done", ColumnID: BoardColumnSelector(path, 5), ColumnName: "Done",
			ColumnOccurrence: 1, ColumnOccurrences: 2, Event: EventAdded, Enabled: true},
	}}
	review := ReviewBindings(rules, outlines)[0]
	if review.State != BindingAmbiguous {
		t.Fatalf("state = %q, want %q when a new identical heading appears", review.State, BindingAmbiguous)
	}
	if review.SuggestedID != -1 {
		t.Fatalf("suggestion = %d, want no guess after the duplicate count changed", review.SuggestedID)
	}
	if !strings.Contains(review.Reason, "1 of 3") {
		t.Fatalf("reason does not name the resolved occurrence: %q", review.Reason)
	}
}

func TestReviewBindingsPausesWhenTheOnlyRemainingIdenticalHeadingMayBeAnotherColumn(t *testing.T) {
	path := "/vault/Board.md"
	// The other "Done" column disappeared. The selector resolves to a
	// heading with the same title, but the recorded duplicate fingerprint
	// cannot prove this is still the bound column.
	outlines := map[string]BoardOutline{CanonicalPath(path): {
		Path: path, Revision: "rev-10", Available: true,
		Columns: []ColumnOutline{{ID: 5, Title: "Done", Cards: 1}},
	}}
	rules := RuleSet{Version: 1, Rules: []Rule{
		{ID: "first", Name: "First Done", ColumnID: BoardColumnSelector(path, 5), ColumnName: "Done",
			ColumnOccurrence: 1, ColumnOccurrences: 2, Event: EventAdded, Enabled: true},
	}}
	review := ReviewBindings(rules, outlines)[0]
	if review.State != BindingAmbiguous {
		t.Fatalf("state = %q, want %q when duplicate head continuity is unproven", review.State, BindingAmbiguous)
	}
	if review.SuggestedID != -1 {
		t.Fatalf("suggestion = %d, want no guess", review.SuggestedID)
	}
}

func TestReviewBindingsPausesAnIncompleteOccurrenceFingerprint(t *testing.T) {
	path := "/vault/Board.md"
	outlines := map[string]BoardOutline{CanonicalPath(path): {
		Path: path, Revision: "rev-11", Available: true,
		Columns: []ColumnOutline{{ID: 5, Title: "Done", Cards: 1}},
	}}
	rules := RuleSet{Version: 1, Rules: []Rule{
		{ID: "build", Name: "Build", ColumnID: BoardColumnSelector(path, 5), ColumnName: "Done",
			ColumnOccurrence: 2, Event: EventAdded, Enabled: true},
	}}
	review := ReviewBindings(rules, outlines)[0]
	if review.State != BindingAmbiguous {
		t.Fatalf("state = %q, want %q for a partial fingerprint", review.State, BindingAmbiguous)
	}
	if review.SuggestedID != -1 {
		t.Fatalf("suggestion = %d, want no guess", review.SuggestedID)
	}
	if !strings.Contains(review.Reason, "incomplete occurrence") {
		t.Fatalf("reason = %q", review.Reason)
	}
}

func TestReviewBindingsReportsAnUnavailableBoardWithoutAResolvedSelector(t *testing.T) {
	path := "/vault/Board.md"
	rules := RuleSet{Version: 1, Rules: []Rule{
		{ID: "build", Name: "Build", ColumnID: BoardColumnSelector(path, 5), ColumnName: "Done", Event: EventAdded, Enabled: true},
	}}
	outlines := map[string]BoardOutline{CanonicalPath(path): {
		Path: path, Available: false, Problem: "the board file is missing",
	}}
	reviews := ReviewBindings(rules, outlines)
	if len(reviews) != 1 {
		t.Fatalf("reviews = %#v", reviews)
	}
	review := reviews[0]
	if review.State != BindingUnavailable || review.BoardRevision != "" || review.SuggestedID != -1 {
		t.Fatalf("unavailable review = %#v", review)
	}
	if !strings.Contains(review.Reason, "missing") {
		t.Fatalf("unavailable reason = %q", review.Reason)
	}
	changes := BindingChanges(reviews)
	if len(changes) != 1 || changes[0].Kind != ChangeBinding || len(changes[0].AffectedRuleIDs) != 1 || changes[0].AffectedRuleIDs[0] != "build" {
		t.Fatalf("an unreadable board did not pause its rule: %#v", changes)
	}
}

func TestReviewBindingsTreatsARecordedHeadingRenameAsUnresolvedNotAShift(t *testing.T) {
	path := "/vault/Board.md"
	outlines := map[string]BoardOutline{CanonicalPath(path): {
		Path: path, Revision: "rev-8", Available: true,
		Columns: []ColumnOutline{{ID: 3, Title: "Doing", Cards: 1}},
	}}
	// The heading was renamed on the same line. Column identity is the
	// selector, so Crow keeps the binding but asks the user to confirm it
	// rather than silently claiming it is current or guessing another column.
	rules := RuleSet{Version: 1, Rules: []Rule{
		{ID: "build", Name: "Build", ColumnID: BoardColumnSelector(path, 3), ColumnName: "Done", Event: EventAdded, Enabled: true},
	}}
	reviews := ReviewBindings(rules, outlines)
	if len(reviews) != 1 {
		t.Fatalf("reviews = %#v", reviews)
	}
	review := reviews[0]
	if review.State != BindingUnresolved {
		t.Fatalf("renamed state = %q, want %q", review.State, BindingUnresolved)
	}
	if review.SuggestedID != -1 {
		t.Fatalf("renamed suggestion = %d, want no guess", review.SuggestedID)
	}
	if len(review.Columns) != 1 || review.Columns[0].ID != 3 {
		t.Fatalf("renamed columns = %#v, want the current selector as an explicit choice", review.Columns)
	}
}

func TestBindingChangesPauseOnlySelectorsThatMustBeRebound(t *testing.T) {
	path := "/vault/Board.md"
	outlines := map[string]BoardOutline{CanonicalPath(path): bindingOutline("rev-7")}
	reviews := ReviewBindings(bindingRules(path), outlines)
	changes := BindingChanges(reviews)
	affected := map[string]PendingChange{}
	for _, change := range changes {
		if change.Kind != ChangeBinding {
			t.Fatalf("binding change kind = %q", change.Kind)
		}
		for _, id := range change.AffectedRuleIDs {
			affected[id] = change
		}
	}
	for _, id := range []string{"shifted", "ambiguous", "lost"} {
		if _, ok := affected[id]; !ok {
			t.Fatalf("%s binding did not pause the rule: %#v", id, changes)
		}
	}
	for _, id := range []string{"current", "workspace"} {
		if _, ok := affected[id]; ok {
			t.Fatalf("%s binding paused a rule that still resolves", id)
		}
	}
	if strings.Contains(affected["shifted"].Message, "Skipped:") {
		t.Fatalf("binding message contains the dispatch prefix twice: %q", affected["shifted"].Message)
	}
	if !strings.Contains(strings.ToLower(affected["shifted"].Message), "rebind") {
		t.Fatalf("binding message does not offer rebind: %q", affected["shifted"].Message)
	}
}

const rebindSource = `# Crow automation rules
version: 1
rules:
  - id: build
    name: Build handoff
    column: 'board:/vault/Board.md#7'
    columnName: To do
    columnOccurrence: 1
    columnOccurrences: 1
    event: added
    enabled: true
    action:
      type: script
      script: /scripts/build.sh
    completion: manual
  - id: review
    name: Review
    column: 'board:/vault/Board.md#9'
    columnName: Review
    event: removed
    action:
      type: script
      script: /scripts/review.sh
`

func TestRebindColumnChangesOnlyTheReviewedSelector(t *testing.T) {
	updated, rule, err := RebindColumn(rebindSource, "build", BoardColumnSelector("/vault/Board.md", 7),
		ColumnChoice{ID: 3, Title: "To do", Occurrence: 1, Occurrences: 1})
	if err != nil {
		t.Fatal(err)
	}
	if rule.ID != "build" || rule.ColumnID != BoardColumnSelector("/vault/Board.md", 3) || rule.ColumnName != "To do" {
		t.Fatalf("rebuilt rule = %#v", rule)
	}
	before, err := DecodeRules(rebindSource)
	if err != nil {
		t.Fatal(err)
	}
	after, err := DecodeRules(updated)
	if err != nil {
		t.Fatalf("rebound rules do not decode: %v\n%s", err, updated)
	}
	if len(after.Rules) != len(before.Rules) || after.Version != before.Version {
		t.Fatalf("rebind changed the rule count or version: %#v", after)
	}
	for index := range before.Rules {
		want, got := before.Rules[index], after.Rules[index]
		if want.ID == "build" {
			want.ColumnID = BoardColumnSelector("/vault/Board.md", 3)
			want.ColumnName = "To do"
		}
		if !reflect.DeepEqual(got, want) {
			t.Fatalf("rule %d = %#v, want %#v", index, got, want)
		}
	}
	if !strings.Contains(updated, "# Crow automation rules") {
		t.Fatalf("the rebind dropped an unrelated comment:\n%s", updated)
	}
	if !strings.Contains(updated, "/scripts/review.sh") {
		t.Fatalf("the rebind dropped an unrelated rule:\n%s", updated)
	}
}

func TestRebindColumnCanConfirmARenamedHeadingWithoutMovingTheSelector(t *testing.T) {
	updated, rule, err := RebindColumn(rebindSource, "build", BoardColumnSelector("/vault/Board.md", 7),
		ColumnChoice{ID: 7, Title: "Doing", Occurrence: 1, Occurrences: 1})
	if err != nil {
		t.Fatal(err)
	}
	if rule.ColumnID != BoardColumnSelector("/vault/Board.md", 7) || rule.ColumnName != "Doing" {
		t.Fatalf("rename confirmation = %#v", rule)
	}
	decoded, err := DecodeRules(updated)
	if err != nil {
		t.Fatal(err)
	}
	stored, ok := decoded.Rule("build")
	if !ok || stored.ColumnID != BoardColumnSelector("/vault/Board.md", 7) || stored.ColumnName != "Doing" {
		t.Fatalf("stored rule = %#v", stored)
	}
}

func TestRebindColumnRecordsTheDuplicateHeadingOccurrence(t *testing.T) {
	const source = `version: 1
rules:
  - id: build
    name: Build handoff
    column: 'board:/vault/Board.md#5'
    columnName: Done
    columnOccurrence: 1
    columnOccurrences: 2
    event: added
    action:
      type: script
      script: /scripts/build.sh
`
	updated, rule, err := RebindColumn(source, "build", BoardColumnSelector("/vault/Board.md", 5),
		ColumnChoice{ID: 7, Title: "Done", Occurrence: 2, Occurrences: 2})
	if err != nil {
		t.Fatal(err)
	}
	if rule.ColumnID != BoardColumnSelector("/vault/Board.md", 7) || rule.ColumnName != "Done" ||
		rule.ColumnOccurrence != 2 || rule.ColumnOccurrences != 2 {
		t.Fatalf("rebound duplicate heading = %#v", rule)
	}
	if !strings.Contains(updated, "columnOccurrence: 2") || !strings.Contains(updated, "columnOccurrences: 2") {
		t.Fatalf("the rebind did not record the occurrence:\n%s", updated)
	}
	decoded, err := DecodeRules(updated)
	if err != nil {
		t.Fatal(err)
	}
	stored, ok := decoded.Rule("build")
	if !ok || stored.ColumnOccurrence != 2 || stored.ColumnOccurrences != 2 {
		t.Fatalf("stored duplicate heading = %#v", stored)
	}
}

func TestRebindColumnRefusesARepeatedNoOp(t *testing.T) {
	if _, _, err := RebindColumn(rebindSource, "build", BoardColumnSelector("/vault/Board.md", 7),
		ColumnChoice{ID: 7, Title: "To do", Occurrence: 1, Occurrences: 1}); err == nil {
		t.Fatal("rebind accepted a selector and heading that were already recorded")
	}
}

func TestRebindColumnRefusesStaleInputsInsteadOfGuessing(t *testing.T) {
	valid := ColumnChoice{ID: 3, Title: "To do", Occurrence: 1, Occurrences: 1}
	if _, _, err := RebindColumn(rebindSource, "missing", BoardColumnSelector("/vault/Board.md", 7), valid); err == nil {
		t.Fatal("rebind accepted an unknown rule")
	}
	if _, _, err := RebindColumn(rebindSource, "build", BoardColumnSelector("/vault/Board.md", 8), valid); err == nil {
		t.Fatal("rebind accepted a selector that changed after review")
	}
	if _, _, err := RebindColumn(rebindSource, "build", BoardColumnSelector("/vault/Board.md", 7),
		ColumnChoice{ID: 3, Title: "To do", Occurrence: 1, Occurrences: 1}); err != nil {
		t.Fatalf("a valid rebind was refused: %v", err)
	}
	invalid := []ColumnChoice{
		{ID: 3, Title: "", Occurrence: 1, Occurrences: 1},
		{ID: 3, Title: "To do", Occurrence: 0, Occurrences: 1},
		{ID: 3, Title: "To do", Occurrence: 2, Occurrences: 1},
		{ID: -1, Title: "To do", Occurrence: 1, Occurrences: 1},
	}
	for _, target := range invalid {
		if _, _, err := RebindColumn(rebindSource, "build", BoardColumnSelector("/vault/Board.md", 7), target); err == nil {
			t.Fatalf("rebind accepted an invalid target %#v", target)
		}
	}
}

func TestParseBoardSelectorKeepsPathsThatContainHashes(t *testing.T) {
	cases := []struct {
		selector string
		path     string
		id       int
		ok       bool
	}{
		{"board:/vault/Board.md#12", "/vault/Board.md", 12, true},
		{"board:/vault/a#b/Board.md#0", "/vault/a#b/Board.md", 0, true},
		{"workflow:work", "", 0, false},
		{"board:/vault/Board.md", "", 0, false},
		{"board:/vault/Board.md#-1", "", 0, false},
		{"board:/vault/Board.md#x", "", 0, false},
		{"", "", 0, false},
	}
	for _, test := range cases {
		path, id, ok := ParseBoardSelector(test.selector)
		if ok != test.ok || path != test.path || id != test.id {
			t.Errorf("ParseBoardSelector(%q) = (%q, %d, %v), want (%q, %d, %v)", test.selector, path, id, ok, test.path, test.id, test.ok)
		}
	}
}

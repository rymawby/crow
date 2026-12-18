package automation

import (
	"reflect"
	"strings"
	"testing"
)

func uniqueBindingOutline(revision string) BoardOutline {
	return BoardOutline{
		Path: "/vault/Board.md", Revision: revision, Available: true,
		Columns: []ColumnOutline{
			{ID: 3, Title: "To do", Cards: 1},
			{ID: 5, Title: "Done", Cards: 2},
			{ID: 7, Title: "Later", Cards: 1},
		},
	}
}

func duplicateBindingOutline(revision string) BoardOutline {
	return BoardOutline{
		Path: "/vault/Board.md", Revision: revision, Available: true,
		Columns: []ColumnOutline{
			{ID: 3, Title: "To do", Cards: 1},
			{ID: 5, Title: "Done", Cards: 2},
			{ID: 7, Title: "Done", Cards: 1},
		},
	}
}

func reviewsByRule(reviews []BindingReview) map[string]BindingReview {
	indexed := map[string]BindingReview{}
	for _, review := range reviews {
		indexed[review.RuleID] = review
	}
	return indexed
}

func TestReviewBindingsUsesExactUniqueNameIdentityAndPausesMissingAndLegacy(t *testing.T) {
	path := "/vault/Board.md"
	outlines := map[string]BoardOutline{CanonicalPath(path): uniqueBindingOutline("rev-7")}
	rules := RuleSet{Version: 1, Rules: []Rule{
		// The legacy line selector moved; the unique recorded name still binds.
		{ID: "moved", Name: "Moved", ColumnID: BoardColumnSelector(path, 99), ColumnName: "Done", Event: EventAdded, Enabled: true},
		// New canonical name binding.
		{ID: "canonical", Name: "Canonical", ColumnID: BoardNameSelector(path), ColumnName: "Done", Event: EventEdited, Enabled: true},
		// Recorded heading is missing.
		{ID: "lost", Name: "Lost", ColumnID: BoardColumnSelector(path, 5), ColumnName: "Review", Event: EventRemoved, Enabled: true},
		// Legacy nameless binding needs explicit review.
		{ID: "legacy", Name: "Legacy", ColumnID: BoardColumnSelector(path, 5), Event: EventAdded, Enabled: true},
		// Workspace selectors are stable and are not reviewed here.
		{ID: "workspace", Name: "Workspace", ColumnID: "workflow:work", ColumnName: "Work", Event: EventAdded, Enabled: true},
	}}
	reviews := ReviewBindings(rules, outlines)
	byRule := reviewsByRule(reviews)
	if _, ok := byRule["workspace"]; ok {
		t.Fatal("a workspace selector was reviewed as a board binding")
	}
	if len(byRule) != 4 {
		t.Fatalf("reviews = %#v, want the four board selectors", reviews)
	}

	for _, id := range []string{"moved", "canonical"} {
		review := byRule[id]
		if review.State != BindingCurrent || review.SuggestedID != -1 {
			t.Fatalf("%s current binding = %#v", id, review)
		}
		if review.BoardRevision != "rev-7" || review.ResolvedTitle != "Done" {
			t.Fatalf("%s revision/resolution = %#v", id, review)
		}
	}

	lost := byRule["lost"]
	if lost.State != BindingUnresolved || lost.SuggestedID != -1 {
		t.Fatalf("lost binding = %#v", lost)
	}
	if len(lost.Candidates) != 0 || !strings.Contains(lost.Reason, "Review") {
		t.Fatalf("lost candidates/reason = %#v", lost)
	}
	if len(lost.Columns) != 3 {
		t.Fatalf("lost columns = %#v, want every column for an explicit choice", lost.Columns)
	}

	legacy := byRule["legacy"]
	if legacy.State == BindingCurrent || legacy.SuggestedID != -1 {
		t.Fatalf("nameless legacy binding = %#v, want pause and explicit choice", legacy)
	}
	if !strings.Contains(legacy.Reason, "no heading name") {
		t.Fatalf("legacy reason = %q", legacy.Reason)
	}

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
	for _, id := range []string{"lost", "legacy"} {
		if _, ok := affected[id]; !ok {
			t.Fatalf("%s binding did not pause the rule: %#v", id, changes)
		}
		if !strings.Contains(strings.ToLower(affected[id].Message), "rebind") {
			t.Fatalf("%s binding message does not offer rebind: %q", id, affected[id].Message)
		}
	}
	for _, id := range []string{"moved", "canonical", "workspace"} {
		if _, ok := affected[id]; ok {
			t.Fatalf("%s binding paused a rule that still resolves: %#v", id, changes)
		}
	}
}

func TestReviewBindingsPausesDuplicateNamedHeadingsRegardlessOfFingerprint(t *testing.T) {
	path := "/vault/Board.md"
	outlines := map[string]BoardOutline{CanonicalPath(path): duplicateBindingOutline("rev-7")}
	rules := RuleSet{Version: 1, Rules: []Rule{
		// A historical duplicate fingerprint is not authoritative.
		{ID: "fingerprinted", Name: "Second Done", ColumnID: BoardColumnSelector(path, 7), ColumnName: "Done",
			ColumnOccurrence: 2, ColumnOccurrences: 2, Event: EventAdded, Enabled: true},
		{ID: "canonical", Name: "Canonical Done", ColumnID: BoardNameSelector(path), ColumnName: "Done",
			Event: EventAdded, Enabled: true},
		{ID: "unique", Name: "Unique", ColumnID: BoardColumnSelector(path, 3), ColumnName: "To do",
			Event: EventAdded, Enabled: true},
	}}
	byRule := reviewsByRule(ReviewBindings(rules, outlines))
	ambiguous := map[string]BindingReview{}
	for _, id := range []string{"fingerprinted", "canonical"} {
		review := byRule[id]
		if review.State != BindingAmbiguous || review.SuggestedID != -1 {
			t.Fatalf("%s duplicate binding = %#v, want ambiguous with no suggestion", id, review)
		}
		if len(review.Candidates) != 2 ||
			review.Candidates[0].Occurrence != 1 || review.Candidates[1].Occurrence != 2 {
			t.Fatalf("%s duplicate candidates = %#v", id, review.Candidates)
		}
		if !strings.Contains(review.Reason, "Done") {
			t.Fatalf("%s duplicate reason = %q", id, review.Reason)
		}
		ambiguous[id] = review
	}
	if byRule["unique"].State != BindingCurrent {
		t.Fatalf("a unique heading beside duplicates should stay current: %#v", byRule["unique"])
	}
	changes := BindingChanges(ReviewBindings(rules, outlines))
	addressed := map[string]bool{}
	for _, change := range changes {
		for _, id := range change.AffectedRuleIDs {
			addressed[id] = true
		}
	}
	if !addressed["fingerprinted"] || !addressed["canonical"] || addressed["unique"] {
		t.Fatalf("duplicate pause set = %#v", changes)
	}
}

func TestReviewBindingsReportsAnUnavailableBoardWithoutAResolvedSelector(t *testing.T) {
	path := "/vault/Board.md"
	rules := RuleSet{Version: 1, Rules: []Rule{
		{ID: "build", Name: "Build", ColumnID: BoardNameSelector(path), ColumnName: "Done", Event: EventAdded, Enabled: true},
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
		t.Fatalf("renamed columns = %#v, want the renamed heading as an explicit choice", review.Columns)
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

func TestRebindColumnChangesOnlyTheReviewedRuleToCanonicalNameBinding(t *testing.T) {
	updated, rule, err := RebindColumn(rebindSource, "build", BoardColumnSelector("/vault/Board.md", 7),
		ColumnChoice{ID: 3, Title: "To do", Occurrence: 1, Occurrences: 1})
	if err != nil {
		t.Fatal(err)
	}
	if rule.ID != "build" || rule.ColumnID != BoardNameSelector("/vault/Board.md") || rule.ColumnName != "To do" {
		t.Fatalf("rebuilt rule = %#v", rule)
	}
	if rule.ColumnOccurrence != 0 || rule.ColumnOccurrences != 0 {
		t.Fatalf("rebind kept obsolete fingerprint: %#v", rule)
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
			want.ColumnID = BoardNameSelector("/vault/Board.md")
			want.ColumnName = "To do"
			want.ColumnOccurrence = 0
			want.ColumnOccurrences = 0
		}
		if !reflect.DeepEqual(got, want) {
			t.Fatalf("rule %d = %#v, want %#v", index, got, want)
		}
	}
	if !strings.Contains(updated, "# Crow automation rules") {
		t.Fatalf("the rebind dropped an unrelated comment:\n%s", updated)
	}
	if !strings.Contains(updated, "/scripts/review.sh") || !strings.Contains(updated, "board:/vault/Board.md#9") {
		t.Fatalf("the rebind dropped or rewrote an unrelated rule:\n%s", updated)
	}
	if !strings.Contains(updated, "column: 'board:/vault/Board.md'") || strings.Contains(updated, "columnOccurrence") {
		t.Fatalf("the rebind did not write clean canonical YAML:\n%s", updated)
	}
}

func TestRebindColumnCanConfirmARenamedHeadingWithoutMovingTheSelector(t *testing.T) {
	updated, rule, err := RebindColumn(rebindSource, "build", BoardColumnSelector("/vault/Board.md", 7),
		ColumnChoice{ID: 7, Title: "Doing", Occurrence: 1, Occurrences: 1})
	if err != nil {
		t.Fatal(err)
	}
	if rule.ColumnID != BoardNameSelector("/vault/Board.md") || rule.ColumnName != "Doing" {
		t.Fatalf("rename confirmation = %#v", rule)
	}
	decoded, err := DecodeRules(updated)
	if err != nil {
		t.Fatal(err)
	}
	stored, ok := decoded.Rule("build")
	if !ok || stored.ColumnID != BoardNameSelector("/vault/Board.md") || stored.ColumnName != "Doing" {
		t.Fatalf("stored rule = %#v", stored)
	}
}

func TestRebindColumnRemovesOldDuplicateFingerprintFields(t *testing.T) {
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
		ColumnChoice{ID: 5, Title: "Done", Occurrence: 1, Occurrences: 2})
	if err != nil {
		t.Fatal(err)
	}
	if rule.ColumnID != BoardNameSelector("/vault/Board.md") || rule.ColumnName != "Done" ||
		rule.ColumnOccurrence != 0 || rule.ColumnOccurrences != 0 {
		t.Fatalf("rebound duplicate heading = %#v", rule)
	}
	if strings.Contains(updated, "columnOccurrence") {
		t.Fatalf("the rebind did not remove obsolete fingerprint fields:\n%s", updated)
	}
	decoded, err := DecodeRules(updated)
	if err != nil {
		t.Fatal(err)
	}
	stored, ok := decoded.Rule("build")
	if !ok || stored.ColumnOccurrence != 0 || stored.ColumnOccurrences != 0 {
		t.Fatalf("stored duplicate heading = %#v", stored)
	}
}

func TestRebindColumnRefusesARepeatedNoOp(t *testing.T) {
	const canonical = `version: 1
rules:
  - id: build
    name: Build handoff
    column: 'board:/vault/Board.md'
    columnName: To do
    event: added
    action:
      type: script
      script: /scripts/build.sh
`
	if _, _, err := RebindColumn(canonical, "build", BoardNameSelector("/vault/Board.md"),
		ColumnChoice{ID: 7, Title: "To do", Occurrence: 1, Occurrences: 1}); err == nil {
		t.Fatal("rebind accepted a selector and heading that were already recorded")
	}
	updated, _, err := RebindColumn(rebindSource, "build", BoardColumnSelector("/vault/Board.md", 7),
		ColumnChoice{ID: 3, Title: "To do", Occurrence: 1, Occurrences: 1})
	if err != nil {
		t.Fatal(err)
	}
	if _, _, err := RebindColumn(updated, "build", BoardNameSelector("/vault/Board.md"),
		ColumnChoice{ID: 3, Title: "To do", Occurrence: 1, Occurrences: 1}); err == nil {
		t.Fatal("repeated canonical rebind was accepted")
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
	if _, _, err := RebindColumn(rebindSource, "build", BoardColumnSelector("/vault/Board.md", 7), valid); err != nil {
		t.Fatalf("a valid rebind was refused: %v", err)
	}
	invalid := []ColumnChoice{
		{ID: 3, Title: ""},
		{ID: -1, Title: "To do"},
	}
	for _, target := range invalid {
		if _, _, err := RebindColumn(rebindSource, "build", BoardColumnSelector("/vault/Board.md", 7), target); err == nil {
			t.Fatalf("rebind accepted an invalid target %#v", target)
		}
	}
}

func TestParseBoardSelectorParsesCanonicalNameAndLegacyLineSelectors(t *testing.T) {
	cases := []struct {
		selector string
		path     string
		id       int
		ok       bool
	}{
		{"board:/vault/Board.md#12", "/vault/Board.md", 12, true},
		{"board:/vault/a#b/Board.md#0", "/vault/a#b/Board.md", 0, true},
		{"board:/vault/Board.md", "/vault/Board.md", -1, true},
		{"board:/vault/a#b/Board.md", "/vault/a#b/Board.md", -1, true},
		{"workflow:work", "", 0, false},
		{"board:/vault/Board.md#-1", "", 0, false},
		{"", "", 0, false},
	}
	for _, test := range cases {
		path, id, ok := ParseBoardSelector(test.selector)
		if ok != test.ok || path != test.path || id != test.id {
			t.Errorf("ParseBoardSelector(%q) = (%q, %d, %v), want (%q, %d, %v)", test.selector, path, id, ok, test.path, test.id, test.ok)
		}
	}
}

package filters

import (
	"encoding/json"
	"errors"
	"testing"

	"crow/tui/internal/markdown"
)

func candidate() Candidate {
	return Candidate{
		Title:     "Plan",
		Preview:   "Text",
		Project:   "Crow",
		Source:    "slack",
		Tags:      []string{"alpha", "beta"},
		Status:    markdown.Work,
		Locked:    false,
		Available: true,
		Filename:  "plan.md",
	}
}

func TestMatchesCombinesGroupsAndSupportsAllOrAnyTags(t *testing.T) {
	locked := true
	filter := Filter{
		Text:     "plan",
		Projects: []string{"other", "crow"},
		Sources:  []string{"slack"},
		Statuses: []markdown.Workflow{markdown.Work},
		Tags:     []string{"alpha", "missing"},
	}
	if !filter.Matches(candidate()) {
		t.Fatal("expected a candidate matching every group to match")
	}
	filter.RequireAllTags = true
	if filter.Matches(candidate()) {
		t.Fatal("Has all must reject when one requested tag is absent")
	}
	filter.Tags = []string{"alpha", "beta"}
	filter.Locked = &locked
	if filter.Matches(candidate()) {
		t.Fatal("a locked=true criterion must reject an unlocked card")
	}
	unlocked := false
	filter.Locked = &unlocked
	if !filter.Matches(candidate()) {
		t.Fatal("a locked=false criterion should accept an unlocked card")
	}
}

func TestTextMatchesOnlyTitleAndPreview(t *testing.T) {
	c := candidate()
	for _, query := range []string{"plan", "text", "PLAN TEXT"} {
		if !(Filter{Text: query}).Matches(c) {
			t.Errorf("text %q should match title or preview", query)
		}
	}
	for _, query := range []string{"crow", "slack", "alpha", "plan.md"} {
		if (Filter{Text: query}).Matches(c) {
			t.Errorf("text %q must not search project, source, tags or filename", query)
		}
	}
}

func TestMissingMetadataUsesProductDefaults(t *testing.T) {
	c := Candidate{Title: "Note"}
	if !(Filter{Projects: []string{"No project"}, Sources: []string{"markdown"}}).Matches(c) {
		t.Fatal("empty project/source should match the documented defaults")
	}
	if (Filter{Projects: []string{"Crow"}}).Matches(c) {
		t.Fatal("an explicit project must not match a missing project")
	}
	noTitle := Candidate{Filename: "fallback.md"}
	if !(Filter{Text: "fallback"}).Matches(noTitle) {
		t.Fatal("text should fall back to the filename when a title is unavailable")
	}
}

func TestGroupsAreCaseInsensitiveAndTagsAreNormalized(t *testing.T) {
	c := candidate()
	filter := Filter{
		Projects: []string{"  CROW  "},
		Sources:  []string{"Slack"},
		Tags:     []string{"#ALPHA", " beta "},
	}
	if !filter.Normalized().Matches(c) {
		t.Fatal("group values should compare case-insensitively after normalization")
	}
	if (Filter{Tags: []string{"gamma"}}).Matches(c) {
		t.Fatal("Has any should reject an absent tag")
	}
}

func TestStatusAndAvailabilityGroupsUseORAndAny(t *testing.T) {
	c := candidate()
	if !(Filter{Statuses: []markdown.Workflow{markdown.Done, markdown.Work}}).Matches(c) {
		t.Fatal("multiple statuses should combine with OR")
	}
	if (Filter{Statuses: []markdown.Workflow{markdown.Done}}).Matches(c) {
		t.Fatal("a non-matching status must reject the card")
	}
	unavailable := false
	if (Filter{Available: &unavailable}).Matches(c) {
		t.Fatal("available=false must reject an available file")
	}
	if !(Filter{}).Matches(c) {
		t.Fatal("an empty filter matches every card")
	}
}

func TestParseGroupsAndStatuses(t *testing.T) {
	got := ParseGroups(" alpha, ,beta ,,#gamma ")
	want := []string{"alpha", "beta", "#gamma"}
	if len(got) != len(want) {
		t.Fatalf("groups = %#v, want %#v", got, want)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("groups = %#v, want %#v", got, want)
		}
	}
	statuses, err := ParseStatuses("Triage, work ,done")
	if err != nil {
		t.Fatal(err)
	}
	if len(statuses) != 3 || statuses[1] != markdown.Work {
		t.Fatalf("statuses = %#v", statuses)
	}
	if _, err := ParseStatuses("work, someday"); err == nil {
		t.Fatal("an unknown status must be rejected")
	}
	if StatusesValid("work, someday") {
		t.Fatal("StatusesValid must report an unknown status")
	}
	if !StatusesValid("") || !StatusesValid(" WORK ") {
		t.Fatal("blank or case-insensitive statuses should be valid")
	}
}

func TestCollectionKeepsDuplicateNamesWithStableIDs(t *testing.T) {
	var collection Collection
	first, err := collection.Add(New("", "Same"))
	if err != nil {
		t.Fatal(err)
	}
	second, err := collection.Add(New("", "Same"))
	if err != nil {
		t.Fatal(err)
	}
	if first.ID == "" || second.ID == "" || first.ID == second.ID {
		t.Fatalf("IDs = %q / %q, want distinct non-empty IDs", first.ID, second.ID)
	}
	if len(collection) != 2 || collection[0].Name != "Same" || collection[1].Name != "Same" {
		t.Fatalf("collection = %#v", collection)
	}
	if err := collection.Rename(first.ID, "Renamed"); err != nil {
		t.Fatal(err)
	}
	if collection[0].Name != "Renamed" || collection[1].Name != "Same" {
		t.Fatalf("rename changed the wrong filter: %#v", collection)
	}
	if !collection.Remove(first.ID) {
		t.Fatal("Remove should report the filter existed")
	}
	if collection.Remove(first.ID) {
		t.Fatal("Remove should report a missing filter")
	}
	if len(collection) != 1 {
		t.Fatalf("collection = %#v, want one", collection)
	}
	if _, ok := collection.ByID(second.ID); !ok {
		t.Fatal("the surviving filter should still resolve by ID")
	}
	if _, ok := collection.ByID("missing"); ok {
		t.Fatal("an unknown ID must not resolve")
	}
}

func TestValidateRejectsBlankNamesAndInvalidStatuses(t *testing.T) {
	if err := (Filter{Name: "   "}).Validate(); err == nil {
		t.Fatal("a blank filter name must be rejected")
	}
	if err := (Filter{Name: "Okay"}).Validate(); err != nil {
		t.Fatalf("a named filter should validate: %v", err)
	}
	if err := (Filter{Name: "Okay", Statuses: []markdown.Workflow{"someday"}}).Validate(); err == nil {
		t.Fatal("an invalid status must be rejected")
	}
	var collection Collection
	if _, err := collection.Add(Filter{Name: ""}); err == nil {
		t.Fatal("adding a blank filter must fail")
	}
}

func TestParentViewDefaultsAndClearing(t *testing.T) {
	f := New("id", "Name")
	if f.ParentView != DefaultParentView || f.ParentOr("Fallback") != DefaultParentView {
		t.Fatalf("parent = %q, want %q", f.ParentView, DefaultParentView)
	}
	parent := Filter{ID: "child", ParentView: "Backlog"}
	var collection Collection
	collection = append(collection, parent)
	if got := collection.ParentOf("child", DefaultParentView); got != "Backlog" {
		t.Fatalf("ParentOf = %q, want Backlog", got)
	}
	if got := collection.ParentOf("gone", DefaultParentView); got != DefaultParentView {
		t.Fatalf("missing parent fallback = %q", got)
	}
	if got := (Filter{}).ParentOr(DefaultParentView); got != DefaultParentView {
		t.Fatalf("empty parent fallback = %q", got)
	}
}

func TestFilterJSONRoundTripsNativeShapeAndDefaults(t *testing.T) {
	f := Filter{ID: "id", Name: "Plan", Text: "plan"}.Normalized()
	encoded, err := json.Marshal(f)
	if err != nil {
		t.Fatal(err)
	}
	var keys map[string]json.RawMessage
	if err := json.Unmarshal(encoded, &keys); err != nil {
		t.Fatal(err)
	}
	for _, key := range []string{"id", "name", "text", "parentView"} {
		if _, ok := keys[key]; !ok {
			t.Fatalf("encoded filter is missing %q: %s", key, encoded)
		}
	}
	if string(keys["parentView"]) != `"All work"` {
		t.Fatalf("parentView = %s", keys["parentView"])
	}
	var decoded Filter
	if err := json.Unmarshal([]byte(`{"id":"old","name":"Old","text":""}`), &decoded); err != nil {
		t.Fatal(err)
	}
	if decoded.ParentView != "" {
		t.Fatalf("an older filter should decode without inventing a parent: %q", decoded.ParentView)
	}
	if decoded.ParentOr(DefaultParentView) != DefaultParentView {
		t.Fatal("an older filter should fall back to All work")
	}
}

func TestNewIDLooksLikeAStableUUID(t *testing.T) {
	first, second := NewID(), NewID()
	if len(first) != 36 || first == second {
		t.Fatalf("IDs = %q / %q, want distinct UUID-shaped values", first, second)
	}
	if first[8] != '-' || first[13] != '-' || first[18] != '-' || first[23] != '-' {
		t.Fatalf("ID %q is not UUID shaped", first)
	}
}

func TestUpdateReplacesAllCriteriaAtTheSameIdentityAndPosition(t *testing.T) {
	var collection Collection
	first, err := collection.Add(Filter{Name: "First", Text: "one"})
	if err != nil {
		t.Fatal(err)
	}
	second, err := collection.Add(Filter{Name: "Second", Text: "two"})
	if err != nil {
		t.Fatal(err)
	}
	updated, err := collection.Update(Filter{
		ID:             first.ID,
		Name:           "First edited",
		Text:           "changed",
		Projects:       []string{"Studio"},
		Sources:        []string{"obsidian"},
		Tags:           []string{"#plan"},
		Statuses:       []markdown.Workflow{markdown.Work},
		RequireAllTags: true,
		ParentView:     "Work",
	})
	if err != nil {
		t.Fatal(err)
	}
	if updated.ID != first.ID || updated.Name != "First edited" || updated.Text != "changed" {
		t.Fatalf("updated = %#v", updated)
	}
	if len(collection) != 2 || collection[0].ID != first.ID || collection[1].ID != second.ID {
		t.Fatalf("collection order/identity changed: %#v", collection)
	}
	stored, ok := collection.ByID(first.ID)
	if !ok || stored.Name != "First edited" || !stored.RequireAllTags ||
		len(stored.Projects) != 1 || len(stored.Sources) != 1 || len(stored.Tags) != 1 ||
		len(stored.Statuses) != 1 || stored.ParentView != "Work" {
		t.Fatalf("stored filter = %#v", stored)
	}
	if other, _ := collection.ByID(second.ID); other.Text != "two" {
		t.Fatalf("the other filter changed: %#v", other)
	}
}

func TestUpdateRejectsMissingIdentityInvalidCriteriaAndDuplicateIDs(t *testing.T) {
	var collection Collection
	first, err := collection.Add(Filter{Name: "First"})
	if err != nil {
		t.Fatal(err)
	}
	second, err := collection.Add(Filter{Name: "Second"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := collection.Update(Filter{Name: "No ID"}); err == nil {
		t.Fatal("an update without an identity must be rejected")
	}
	if _, err := collection.Update(Filter{ID: "missing", Name: "Missing"}); err == nil {
		t.Fatal("an update for an unknown filter must be rejected")
	}
	if _, err := collection.Update(Filter{ID: first.ID, Name: "   "}); err == nil {
		t.Fatal("an update with a blank name must be rejected")
	}
	if _, err := collection.Update(Filter{ID: first.ID, Name: "Bad", Statuses: []markdown.Workflow{"someday"}}); err == nil {
		t.Fatal("an update with an invalid status must be rejected")
	}
	if len(collection) != 2 || collection[0].ID != first.ID || collection[1].ID != second.ID {
		t.Fatalf("failed updates changed the collection: %#v", collection)
	}
}

func TestCollectionRejectsDuplicateIDs(t *testing.T) {
	var collection Collection
	if _, err := collection.Add(New("same", "One")); err != nil {
		t.Fatal(err)
	}
	if _, err := collection.Add(New("same", "Two")); !errors.Is(err, ErrDuplicateID) {
		t.Fatalf("error = %v, want ErrDuplicateID", err)
	}
}

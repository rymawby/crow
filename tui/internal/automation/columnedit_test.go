package automation

import (
	"fmt"
	"reflect"
	"strings"
	"testing"
)

// controlRules keeps comments, an unknown rule field and an explicit order so
// the targeted edits must preserve unrelated document content.
const controlRules = `# Crow automation rules
version: 1
rules:
  # the Inbox rule stays first
  - id: inbox-script
    name: Inbox script
    column: inbox
    event: added
    note: keep me
    action:
      type: script
      script: inbox.sh
    completion: manual
  - id: work-script
    name: Work script
    column: workflow:work
    columnName: Work
    event: edited
    order: 4
    enabled: false
    action:
      type: script
      script: work.sh
    completion: manual
`

func ruleByID(t *testing.T, rules RuleSet, id string) Rule {
	t.Helper()
	rule, ok := rules.Rule(id)
	if !ok {
		t.Fatalf("rule %q is missing from %#v", id, rules.Rules)
	}
	return rule
}

func TestSetRuleEnabledChangesOnlyThatRuleAndKeepsDocumentContent(t *testing.T) {
	before, err := DecodeRules(controlRules)
	if err != nil {
		t.Fatal(err)
	}
	updated, changed, err := SetRuleEnabled(controlRules, "inbox-script", false)
	if err != nil {
		t.Fatal(err)
	}
	if changed.Enabled {
		t.Fatal("the returned rule is still enabled")
	}
	after, err := DecodeRules(updated)
	if err != nil {
		t.Fatalf("the updated rules do not decode: %v\n%s", err, updated)
	}
	if ruleByID(t, after, "inbox-script").Enabled {
		t.Fatal("the saved rule is still enabled")
	}
	wantWork := ruleByID(t, before, "work-script")
	gotWork := ruleByID(t, after, "work-script")
	if !reflect.DeepEqual(gotWork, wantWork) {
		t.Fatalf("another rule changed: got %#v, want %#v", gotWork, wantWork)
	}
	for _, fragment := range []string{"# Crow automation rules", "# the Inbox rule stays first", "note: keep me"} {
		if !strings.Contains(updated, fragment) {
			t.Errorf("updated rules lost %q:\n%s", fragment, updated)
		}
	}
	if _, _, err := SetRuleEnabled(updated, "inbox-script", false); err == nil {
		t.Fatal("a repeated enablement change rewrote the document")
	}
}

func TestMoveRuleChangesEffectiveOrderAndKeepsOtherFields(t *testing.T) {
	before, err := DecodeRules(controlRules)
	if err != nil {
		t.Fatal(err)
	}
	updated, moved, err := MoveRule(controlRules, "inbox-script", 1)
	if err != nil {
		t.Fatal(err)
	}
	if moved.ID != "inbox-script" {
		t.Fatalf("moved rule = %#v", moved)
	}
	after, err := DecodeRules(updated)
	if err != nil {
		t.Fatalf("the updated rules do not decode: %v\n%s", err, updated)
	}
	var ordered []string
	for _, rule := range after.OrderedRules() {
		ordered = append(ordered, rule.ID)
	}
	if want := []string{"work-script", "inbox-script"}; !reflect.DeepEqual(ordered, want) {
		t.Fatalf("ordered rules = %#v, want %#v\n%s", ordered, want, updated)
	}
	for _, id := range []string{"inbox-script", "work-script"} {
		want := ruleByID(t, before, id)
		got := ruleByID(t, after, id)
		want.Order, got.Order = 0, 0
		if !reflect.DeepEqual(got, want) {
			t.Fatalf("rule %s changed beyond order: got %#v, want %#v", id, got, want)
		}
	}
	if !strings.Contains(updated, "note: keep me") {
		t.Errorf("moving a rule lost the unknown field:\n%s", updated)
	}
	if _, _, err := MoveRule(controlRules, "inbox-script", -1); err == nil {
		t.Fatal("a rule moved above the first position")
	}
}

func TestMoveRuleKeepsInterleavedExplicitOrdersCoherent(t *testing.T) {
	const text = `version: 1
rules:
  - id: alpha
    name: Alpha
    column: inbox
    event: added
    order: 0
    action:
      type: script
      script: inbox.sh
    completion: manual
  # beta is intentionally last in effective order
  - id: beta
    name: Beta
    column: workflow:work
    columnName: Work
    event: added
    order: 2
    action:
      type: script
      script: inbox.sh
    completion: manual
  - id: gamma
    name: Gamma
    column: workflow:done
    columnName: Done
    event: added
    order: 1
    action:
      type: script
      script: inbox.sh
    completion: manual
`
	before, err := DecodeRules(text)
	if err != nil {
		t.Fatal(err)
	}
	updated, _, err := MoveRule(text, "alpha", 1)
	if err != nil {
		t.Fatal(err)
	}
	after, err := DecodeRules(updated)
	if err != nil {
		t.Fatalf("the updated rules do not decode: %v\n%s", err, updated)
	}
	var ordered []string
	for _, rule := range after.OrderedRules() {
		ordered = append(ordered, rule.ID)
	}
	if want := []string{"gamma", "alpha", "beta"}; !reflect.DeepEqual(ordered, want) {
		t.Fatalf("ordered rules = %#v, want %#v\n%s", ordered, want, updated)
	}
	wantBeta := ruleByID(t, before, "beta")
	gotBeta := ruleByID(t, after, "beta")
	if !reflect.DeepEqual(gotBeta, wantBeta) {
		t.Fatalf("an unrelated explicit-order rule changed: got %#v, want %#v", gotBeta, wantBeta)
	}
	if !strings.Contains(updated, "# beta is intentionally last") {
		t.Errorf("the move lost a comment:\n%s", updated)
	}
}

func TestMoveRuleMatchesRequestedOrderAcrossExplicitOrderCombinations(t *testing.T) {
	ids := []string{"alpha", "beta", "gamma", "delta"}
	for a := -1; a < 4; a++ {
		for b := -1; b < 4; b++ {
			for c := -1; c < 4; c++ {
				for d := -1; d < 4; d++ {
					orders := []int{a, b, c, d}
					var text strings.Builder
					text.WriteString("version: 1\nrules:\n")
					for index, id := range ids {
						fmt.Fprintf(&text, "  - id: %s\n    name: %s\n    column: inbox\n    event: added\n", id, id)
						if orders[index] >= 0 {
							fmt.Fprintf(&text, "    order: %d\n", orders[index])
						}
						text.WriteString("    action:\n      type: script\n      script: inbox.sh\n    completion: manual\n")
					}
					before, err := DecodeRules(text.String())
					if err != nil {
						t.Fatalf("fixture does not decode: %v\n%s", err, text.String())
					}
					ordered := before.OrderedRules()
					for index := range ordered {
						for _, offset := range []int{-1, 1} {
							target := index + offset
							if target < 0 || target >= len(ordered) {
								continue
							}
							desired := append([]Rule(nil), ordered...)
							desired[index], desired[target] = desired[target], desired[index]
							updated, _, err := MoveRule(text.String(), ordered[index].ID, offset)
							if err != nil {
								t.Fatalf("orders %v move %s by %d: %v", orders, ordered[index].ID, offset, err)
							}
							after, err := DecodeRules(updated)
							if err != nil {
								t.Fatalf("updated rules do not decode: %v\n%s", err, updated)
							}
							var got []string
							for _, rule := range after.OrderedRules() {
								got = append(got, rule.ID)
							}
							var want []string
							for _, rule := range desired {
								want = append(want, rule.ID)
							}
							if !reflect.DeepEqual(got, want) {
								t.Fatalf("orders %v move %s by %d: order = %#v, want %#v", orders, ordered[index].ID, offset, got, want)
							}
						}
					}
				}
			}
		}
	}
}

func TestAssignRuleColumnRecordsIdentityNameAndScopeForOnlyThatRule(t *testing.T) {
	before, err := DecodeRules(controlRules)
	if err != nil {
		t.Fatal(err)
	}
	updated, changed, err := AssignRuleColumn(controlRules, "inbox-script", "board:/vault/Board.md#7", "Done", ScopeBoard, 2, 2)
	if err != nil {
		t.Fatal(err)
	}
	if changed.ColumnID != "board:/vault/Board.md" || changed.ColumnName != "Done" || changed.Scope != ScopeBoard ||
		changed.ColumnOccurrence != 0 || changed.ColumnOccurrences != 0 {
		t.Fatalf("changed rule = %#v", changed)
	}
	after, err := DecodeRules(updated)
	if err != nil {
		t.Fatalf("the updated rules do not decode: %v\n%s", err, updated)
	}
	wantWork := ruleByID(t, before, "work-script")
	gotWork := ruleByID(t, after, "work-script")
	if !reflect.DeepEqual(gotWork, wantWork) {
		t.Fatalf("another rule changed: got %#v, want %#v", gotWork, wantWork)
	}
	if !strings.Contains(updated, "column: 'board:/vault/Board.md'") ||
		!strings.Contains(updated, "columnName: Done") || !strings.Contains(updated, "scope: board") ||
		strings.Contains(updated, "columnOccurrence") || strings.Contains(updated, "/vault/Board.md#") {
		t.Errorf("assignment did not record the canonical name binding:\n%s", updated)
	}
	if _, _, err := AssignRuleColumn(updated, "inbox-script", "board:/vault/Board.md#7", "Done", ScopeBoard, 2, 2); err == nil {
		t.Fatal("a repeated column assignment rewrote the document")
	}
}

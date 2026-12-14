package automation

import (
	"strings"
	"testing"
)

func TestBaselineRecordsRevisionWithoutGrantingExecutionPermission(t *testing.T) {
	scripts := map[string]string{"/scripts/one.sh": "rev-1"}
	ack := Baseline(rulesYAML, scripts)
	if !ack.Baselined {
		t.Fatal("baseline was not recorded")
	}
	if ack.Enabled {
		t.Fatal("a baseline must not auto-enable migrated rule scripts")
	}
	if ack.RulesRevision != Revision(rulesYAML) {
		t.Fatalf("rules revision = %q", ack.RulesRevision)
	}
	if ack.ScriptRevisions["/scripts/one.sh"] != "rev-1" {
		t.Fatalf("script revisions = %+v", ack.ScriptRevisions)
	}
	rules, err := DecodeRules(rulesYAML)
	if err != nil {
		t.Fatal(err)
	}
	if changes := DetectExternalChanges(ack, rulesYAML, scripts, &rules); len(changes) != 0 {
		t.Fatalf("baseline reported offline edits as external changes: %+v", changes)
	}
	changes := EnablementChanges(ack, rules)
	if len(changes) != 1 || changes[0].Kind != ChangePermission || !changes[0].Valid {
		t.Fatalf("enablement changes = %+v", changes)
	}
	if len(changes[0].AffectedRuleIDs) != 3 {
		t.Fatalf("affected rules = %v", changes[0].AffectedRuleIDs)
	}
	if !strings.Contains(changes[0].Message, "Acknowledge") {
		t.Fatalf("message = %q", changes[0].Message)
	}
}

func TestAcknowledgeGrantsPermissionAndLaterExternalEditsPause(t *testing.T) {
	ack := Acknowledge(rulesYAML, map[string]string{"/scripts/one.sh": "rev-1"})
	if !ack.Enabled || !ack.Baselined {
		t.Fatalf("acknowledgment = %+v", ack)
	}
	rules, err := DecodeRules(rulesYAML)
	if err != nil {
		t.Fatal(err)
	}
	if changes := EnablementChanges(ack, rules); len(changes) != 0 {
		t.Fatalf("acknowledged rules still require enablement: %+v", changes)
	}
	if changes := DetectExternalChanges(ack, strings.Replace(rulesYAML, "Shell one", "Shell one edited", 1), map[string]string{"/scripts/one.sh": "rev-2"}, &rules); len(changes) == 0 {
		t.Fatal("an external edit was not detected after acknowledgment")
	}
	disabled := ack
	disabled.Enabled = false
	if changes := DetectExternalChanges(disabled, rulesYAML, map[string]string{"/scripts/one.sh": "rev-1"}, &rules); len(changes) != 0 {
		t.Fatalf("disabling permission must not look like an external edit: %+v", changes)
	}
}

func TestRemovedAcknowledgedScriptPausesItsRules(t *testing.T) {
	ack := Acknowledge(rulesYAML, map[string]string{"/scripts/one.sh": "rev-1"})
	rules, err := DecodeRules(rulesYAML)
	if err != nil {
		t.Fatal(err)
	}
	changes := DetectExternalChanges(ack, rulesYAML, map[string]string{}, &rules)
	if len(changes) != 1 {
		t.Fatalf("removed script changes = %+v", changes)
	}
	if changes[0].Kind != ChangeScript || !strings.Contains(changes[0].Message, "removed") {
		t.Fatalf("removed script = %+v", changes[0])
	}
	if len(changes[0].AffectedRuleIDs) != 1 || changes[0].AffectedRuleIDs[0] != "shell-one" {
		t.Fatalf("affected = %v", changes[0].AffectedRuleIDs)
	}
}

package agentboard

import (
	"strings"
	"testing"
)

func TestCompletedImplementationDoneGuidance(t *testing.T) {
	skill := Skill()
	checks := map[string][]string{
		"explicit completion": {
			"requested implementation or bug fix",
			"available verification",
			"explicit agent action",
			"not an inference",
			"completed spec",
			"provider becoming idle",
			"spec-only",
			"do not call `crow card complete`",
		},
		"guarded command": {
			"guarded `crow card complete`",
			"crow card complete",
			"do not invent command flags",
			"only flags the installed command documents",
			"never hand-edit",
		},
		"unique done target": {
			"unique existing `Done` column",
			"case-insensitive after trimming",
			"unique resolved wiki link",
			"never by title or a stale line key",
			"freshly reviewed board revision",
			"do not create a column",
			"missing, duplicated, locked, ambiguous",
			"concurrently changed",
			"already in `Done`",
			"must not duplicate",
		},
		"durable operations and failures": {
			"separate durable operations",
			"not a multi-file transaction",
			"which completed and which did not",
			"without duplicating the task",
			"never report completion",
			"preserve",
			"workflow `status`",
			"checkbox state",
		},
	}
	for name, phrases := range checks {
		t.Run(name, func(t *testing.T) {
			for _, phrase := range phrases {
				if !strings.Contains(skill, phrase) {
					t.Errorf("skill missing %q", phrase)
				}
			}
		})
	}
	if strings.Contains(skill, "card complete --") {
		t.Error("skill invents flags for crow card complete")
	}
	if !strings.Contains(LaunchPrompt(LaunchContext{}), skill) {
		t.Error("launch prompt does not contain the completed-implementation guidance")
	}
}

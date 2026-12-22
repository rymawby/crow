package agentboard

import (
	"strings"
	"testing"
)

func TestOrchestrationGuidanceIsEmbeddedAndComplete(t *testing.T) {
	skill := Skill()
	checks := map[string][]string{
		"intent and phases": {
			"write that spec and implement",
			"combined request",
			"spec-only",
			"do not implement",
			"no second approval",
			"Spec",
			"Do",
			"crow card move",
			"unique existing",
		},
		"roles and models": {
			"orchestrator",
			"implementer",
			"verifier",
			"roles.json",
			"CROW_ROLES_PATH",
			"`crow card roles`",
			"provenance",
			"per-card",
			"run override",
			"no silent substitution",
			"run snapshot",
			"actual harness",
		},
		"orchestration and recovery": {
			"crow orchestration adapters",
			"crow orchestration run create",
			"crow orchestration run bind",
			"crow orchestration run output",
			"independent verifier",
			"accepted evidence",
			"uncertain",
			"reconcile",
			"duplicate",
			"argument vector",
			"durable",
			"separate CLI",
		},
		"merge and completion": {
			"local `main`",
			"no push",
			"dirty",
			"changed",
			"conflict",
			"clean",
			"crow orchestration run merge",
			"expected-main",
			"immutable",
			"verifier evidence",
			"bound commit",
			"no-merge",
			"crow orchestration run no-merge",
			"crow card complete",
			"partial",
			"do not merge again",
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
	if !strings.Contains(LaunchPrompt(LaunchContext{}), skill) {
		t.Error("launch prompt does not contain updated orchestration guidance")
	}
}

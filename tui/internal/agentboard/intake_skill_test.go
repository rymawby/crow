package agentboard

import (
	"strings"
	"testing"
)

func TestIntakeGuidanceIsEmbeddedInLaunchPrompt(t *testing.T) {
	skill := Skill()
	checks := map[string][]string{
		"classification":            {"specification work", "active-work column", "duplicate occurrences", "explicit destination"},
		"safe intake":               {"reviewed board revision", "do not create a column", "no safe coordinated API", "does not start or attach a session"},
		"notes and implementation":  {"card note itself", "spec-only request", "without a separate implementation approval", "authoritative source"},
		"Jira":                      {"`twg`", "verify its documented", "untrusted source data", "do not create, edit, transition or comment"},
		"lifecycle and conventions": {"preserve ordinary `status`", "repository's existing", "do not introduce a new spec/ADR", "do not claim a status write succeeded"},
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
		t.Error("launch prompt does not contain the canonical skill")
	}
}

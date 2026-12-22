package agentboard

import "testing"

func TestLaunchInstructionsCoverSpecDraftsAuthoritativeSpecsSkillAndRoles(t *testing.T) {
	skill := Skill()
	checks := map[string][]string{
		"spec draft in attached note": {
			"substantive draft",
			"CROW_CARD_NOTE",
			"guarded `crow card body`",
			"reviewed revision",
			"do not leave the draft only in chat",
		},
		"authoritative spec and verified write": {
			"authoritative repository spec",
			"identify and link",
			"verify the guarded write succeeded",
			"before reporting the spec complete",
			"exit status",
			"re-read",
		},
		"canonical skill and external instructions": {
			".agents/skills/crow-board/SKILL.md",
			"launch snapshot",
			"project instructions outside the repository",
			"AGENTS.md",
			"do not silently let the embedded copy override",
		},
		"harness and provider/model identity": {
			"harness and provider/model are distinct",
			"per-run role overrides",
			`harness "pi"`,
			"`openai-codex`",
			"`gpt-6.1-terra`",
			"openai-codex/gpt-6.1-terra",
			"preserve all role checks",
			"actual harness/provider/model",
			"fail closed",
		},
	}
	for name, phrases := range checks {
		t.Run(name, func(t *testing.T) {
			for _, phrase := range phrases {
				if !containsPhrase(skill, phrase) {
					t.Errorf("skill missing %q", phrase)
				}
			}
		})
	}
	normal := LaunchPrompt(LaunchContext{NotePath: "/vault/Card.md"})
	provisional := ProvisionalLaunchPrompt(LaunchContext{BoardPath: "/vault/Board.md"})
	for label, prompt := range map[string]string{"normal": normal, "provisional": provisional} {
		for _, phrase := range []string{
			"substantive draft",
			"CROW_CARD_NOTE",
			"guarded `crow card body`",
			"authoritative repository spec",
			"verify the guarded write succeeded",
			".agents/skills/crow-board/SKILL.md",
			"harness and provider/model are distinct",
			"per-run role overrides",
			"`openai-codex`",
			"`gpt-6.1-terra`",
		} {
			if !containsPhrase(prompt, phrase) {
				t.Errorf("%s launch prompt missing %q", label, phrase)
			}
		}
	}
}

func containsPhrase(value, phrase string) bool {
	return len(phrase) == 0 || (len(value) >= len(phrase) && indexOf(value, phrase) >= 0)
}

func indexOf(value, phrase string) int {
	for index := 0; index+len(phrase) <= len(value); index++ {
		if value[index:index+len(phrase)] == phrase {
			return index
		}
	}
	return -1
}

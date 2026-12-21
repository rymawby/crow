package agentboard

import (
	"strings"
	"testing"
)

func TestProvisionalLaunchPromptBootstrapsIntakeAndQueriesLiveContext(t *testing.T) {
	context := LaunchContext{
		NotePath:      "/vault/NotYetAssociated.md",
		BoardPath:     "/vault/Board.md",
		CardKey:       "board:/vault/Board.md#7",
		ColumnKey:     "board:/vault/Board.md#3",
		BoardColumn:   2,
		SessionKey:    "provisional:abc123",
		WorkspacePath: "/vault/workspace.json",
	}
	prompt := ProvisionalLaunchPrompt(context)
	if !strings.Contains(prompt, Skill()) {
		t.Fatal("provisional launch prompt does not contain the canonical skill")
	}
	header := prompt
	if index := strings.Index(prompt, Skill()); index >= 0 {
		header = prompt[:index]
	}

	checks := map[string][]string{
		"provisional identity": {
			"provisional Crow agent-only intake session",
			"initial launch snapshot",
			"- CROW_SESSION_KEY=provisional:abc123",
			"- CROW_BOARD_PATH=/vault/Board.md",
			"- CROW_CARD_KEY=board:/vault/Board.md#7",
			"- CROW_COLUMN_KEY=board:/vault/Board.md#3",
			"- CROW_BOARD_COLUMN=2",
			"- CROW_WORKSPACE_PATH=/vault/workspace.json",
		},
		"note association": {
			"No card note exists or is associated yet",
			"CROW_CARD_NOTE is not set until",
			"created and this session is associated",
		},
		"live identity through CLI help": {
			"crow card intake-context",
			"crow card intake-create",
			"CLI help",
			"--help",
			"do not invent options",
			"Use `crow card intake-context` to discover the live session and board identity",
			"Query `crow card intake-context` again after creation and association",
		},
		"separate initial prompt": {
			"initial user prompt is delivered separately",
			"not the user's request",
		},
	}
	for name, phrases := range checks {
		t.Run(name, func(t *testing.T) {
			for _, phrase := range phrases {
				if !strings.Contains(header, phrase) {
					t.Errorf("provisional launch prompt missing %q", phrase)
				}
			}
		})
	}

	if strings.Contains(prompt, context.NotePath) {
		t.Error("provisional launch prompt exposes a note path before association")
	}
	if strings.Contains(prompt, "- CROW_CARD_NOTE=") {
		t.Error("provisional launch prompt declares CROW_CARD_NOTE before association")
	}
	for _, line := range strings.Split(header, "\n") {
		if !strings.Contains(line, "card intake-") {
			continue
		}
		stripped := strings.ReplaceAll(line, "--help", "")
		if strings.Contains(stripped, "--") {
			t.Errorf("provisional launch prompt invents intake command options in %q", line)
		}
	}
}

func TestLaunchPromptKeepsNormalNoteBackedContext(t *testing.T) {
	context := LaunchContext{
		NotePath:      "/vault/Card.md",
		BoardPath:     "/vault/Board.md",
		CardKey:       "board:/vault/Board.md#7",
		ColumnKey:     "board:/vault/Board.md#3",
		BoardColumn:   2,
		SessionKey:    "note:/vault/Card.md",
		WorkspacePath: "/vault/workspace.json",
	}
	prompt := LaunchPrompt(context)
	for _, want := range []string{
		"# Crow agent launch context",
		"You are working in a Crow-managed card session.",
		"- CROW_CARD_NOTE=/vault/Card.md",
		"- CROW_CARD_KEY=board:/vault/Board.md#7",
		"- CROW_BOARD_PATH=/vault/Board.md",
		"- CROW_COLUMN_KEY=board:/vault/Board.md#3",
		"- CROW_BOARD_COLUMN=2",
		"- CROW_SESSION_KEY=note:/vault/Card.md",
		"- CROW_WORKSPACE_PATH=/vault/workspace.json",
		Skill(),
	} {
		if !strings.Contains(prompt, want) {
			t.Errorf("normal launch prompt missing %q", want)
		}
	}
	if strings.Contains(prompt, "# Crow provisional intake launch context") {
		t.Error("normal launch prompt was replaced by the provisional bootstrap")
	}
}

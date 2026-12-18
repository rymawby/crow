package agentboard

import (
	_ "embed"
	"fmt"
	"strings"
)

// skillMarkdown is the canonical repository and launch-time crow-board skill.
//
//go:embed SKILL.md
var skillMarkdown string

// Skill returns the exact instructions discovered at .agents/skills/crow-board.
func Skill() string { return skillMarkdown }

// LaunchContext is the explicit identity available to a provider process.
type LaunchContext struct {
	NotePath      string
	BoardPath     string
	CardKey       string
	ColumnKey     string
	BoardColumn   int
	SessionKey    string
	WorkspacePath string
}

// LaunchPrompt embeds the skill and current identity so the user's project does
// not need a checkout of Crow for the provider to use the board workflow.
func LaunchPrompt(context LaunchContext) string {
	var prompt strings.Builder
	prompt.WriteString("# Crow agent launch context\n\n")
	prompt.WriteString("You are working in a Crow-managed card session. Read and follow the embedded crow-board skill below.\n\n")
	fmt.Fprintf(&prompt, "- CROW_CARD_NOTE=%s\n", context.NotePath)
	fmt.Fprintf(&prompt, "- CROW_CARD_KEY=%s\n", context.CardKey)
	fmt.Fprintf(&prompt, "- CROW_BOARD_PATH=%s\n", context.BoardPath)
	fmt.Fprintf(&prompt, "- CROW_COLUMN_KEY=%s\n", context.ColumnKey)
	if context.BoardColumn > 0 {
		fmt.Fprintf(&prompt, "- CROW_BOARD_COLUMN=%d\n", context.BoardColumn)
	}
	fmt.Fprintf(&prompt, "- CROW_SESSION_KEY=%s\n", context.SessionKey)
	fmt.Fprintf(&prompt, "- CROW_WORKSPACE_PATH=%s\n\n", context.WorkspacePath)
	prompt.WriteString("Empty board fields mean this was not a board launch; do not invent one. The card note is the work and monitoring target.\n\n")
	prompt.WriteString(skillMarkdown)
	return prompt.String()
}

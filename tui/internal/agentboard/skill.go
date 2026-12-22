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
	prompt.WriteString("You are working in a Crow-managed card session. The embedded crow-board skill below is a launch snapshot: read and follow it, and when a repository checkout is available also read the full canonical skill at .agents/skills/crow-board/SKILL.md and account for project instructions outside the repository such as AGENTS.md, reporting conflicts instead of silently letting the embedded copy override newer instructions. Spec requests must put a substantive draft in CROW_CARD_NOTE using guarded `crow card body`, identify and link the authoritative repository spec, and verify the guarded write succeeded before reporting the spec complete. harness and provider/model are distinct role fields; explicit per-run role overrides may select harness \"pi\" with provider `openai-codex` and model `gpt-6.1-terra` (`openai-codex/gpt-6.1-terra`) while preserving all role checks and fail-closed behavior.\n\n")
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

// ProvisionalLaunchPrompt embeds the skill and the bootstrap for a provisional
// agent-only intake session. The session has no card note until creation and
// association succeed, so the note path is deliberately omitted and the agent
// discovers live identity through the installed Crow CLI. Callers must not pass
// a note-backed LaunchContext here.
func ProvisionalLaunchPrompt(context LaunchContext) string {
	var prompt strings.Builder
	prompt.WriteString("# Crow provisional intake launch context\n\n")
	prompt.WriteString("You are starting in a provisional Crow agent-only intake session. No card note exists or is associated yet. The embedded crow-board skill below is a launch snapshot: read and follow it, and when a repository checkout is available also read the full canonical skill at .agents/skills/crow-board/SKILL.md and account for project instructions outside the repository such as AGENTS.md, reporting conflicts instead of silently letting the embedded copy override newer instructions. After association, spec requests must put a substantive draft in the attached CROW_CARD_NOTE using guarded `crow card body`, identify and link the authoritative repository spec, and verify the guarded write succeeded before reporting the spec complete. harness and provider/model are distinct role fields; explicit per-run role overrides may select harness \"pi\" with provider `openai-codex` and model `gpt-6.1-terra` (`openai-codex/gpt-6.1-terra`) while preserving all role checks and fail-closed behavior.\n\n")
	prompt.WriteString("Initial launch environment:\n")
	fmt.Fprintf(&prompt, "- CROW_SESSION_KEY=%s\n", context.SessionKey)
	fmt.Fprintf(&prompt, "- CROW_BOARD_PATH=%s\n", context.BoardPath)
	fmt.Fprintf(&prompt, "- CROW_CARD_KEY=%s\n", context.CardKey)
	fmt.Fprintf(&prompt, "- CROW_COLUMN_KEY=%s\n", context.ColumnKey)
	if context.BoardColumn > 0 {
		fmt.Fprintf(&prompt, "- CROW_BOARD_COLUMN=%d\n", context.BoardColumn)
	}
	fmt.Fprintf(&prompt, "- CROW_WORKSPACE_PATH=%s\n", context.WorkspacePath)
	prompt.WriteString("- CROW_CARD_NOTE is not set until a card note is created and this session is associated.\n\n")
	prompt.WriteString("These environment values are the initial launch snapshot, not live identity: in particular, CROW_SESSION_KEY is the initial provisional key and does not update when the session is associated. Check the installed CLI help before using either intake command, and use only documented command forms and options; do not invent options:\n\n")
	prompt.WriteString("```sh\n")
	prompt.WriteString("CROW=\"${CROW_CLI_PATH:-crow}\"\n")
	prompt.WriteString("\"$CROW\" card intake-context --help\n")
	prompt.WriteString("\"$CROW\" card intake-create --help\n")
	prompt.WriteString("```\n\n")
	prompt.WriteString("Use `crow card intake-context` to discover the live session and board identity rather than relying on the launch snapshot. Use the documented `crow card intake-create` command to create the card and note and associate this session once you have enough context. Query `crow card intake-context` again after creation and association to obtain the current note path and session identity, and do not assume CROW_CARD_NOTE or an updated CROW_SESSION_KEY appears in this process's environment. If an intake command or documented operation is unavailable, report the limitation rather than writing board or note files directly.\n\n")
	prompt.WriteString("The initial user prompt is delivered separately by Crow after launch. This bootstrap is not the user's request; do not treat it as a task or invent one.\n\n")
	prompt.WriteString(skillMarkdown)
	return prompt.String()
}

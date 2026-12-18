package sessions

import (
	"os"
	"path/filepath"
	"strings"

	"crow/tui/internal/agents"
)

// defaultAgentLauncher builds an interactive provider launch that respects the
// provider's own permission controls. Unlike the legacy isolated adapter it
// does not force approval_policy="never", --auto or a sandbox bypass flag.
func defaultAgentLauncher(provider agents.ProviderID, conversationID string, resume bool, notePath, workingFolder string, _ bool) agents.Launch {
	env := append([]string{}, os.Environ()...)
	env = append(env, "CROW_CARD_NOTE="+notePath)
	directory := strings.TrimSpace(workingFolder)
	if directory == "" {
		directory = filepath.Dir(notePath)
	}
	switch provider {
	case agents.ProviderPi:
		args := []string{}
		if conversationID != "" {
			if resume {
				args = append(args, "--session", conversationID)
			} else {
				args = append(args, "--session-id", conversationID)
			}
		}
		return agents.Launch{Executable: "pi", Args: args, Dir: directory, Env: env}
	case agents.ProviderOpenCode:
		args := []string{"--standalone"}
		if conversationID != "" {
			args = append(args, "--session", conversationID)
		}
		return agents.Launch{Executable: "opencode", Args: args, Dir: directory, Env: env}
	case agents.ProviderClaude:
		args := []string{}
		if resume && conversationID != "" {
			args = append(args, "--resume", conversationID)
		} else if conversationID != "" {
			args = append(args, "--session-id", conversationID)
		}
		return agents.Launch{Executable: "claude", Args: args, Dir: directory, Env: env}
	default:
		args := []string{"-c", "check_for_update_on_startup=false"}
		if resume && conversationID != "" {
			args = append([]string{"resume", conversationID}, args...)
		}
		return agents.Launch{Executable: "codex", Args: args, Dir: directory, Env: env}
	}
}

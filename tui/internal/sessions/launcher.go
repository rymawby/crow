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
	contextPrompt := "The card note is at " + notePath + ". Work with that note."
	elsewhere := !sameDirectory(filepath.Dir(notePath), workingFolder)
	directory := strings.TrimSpace(workingFolder)
	if directory == "" {
		directory = filepath.Dir(notePath)
	}
	switch provider {
	case agents.ProviderOpenCode:
		args := []string{"--standalone"}
		if conversationID != "" {
			args = append(args, "--session", conversationID)
		}
		if elsewhere {
			args = append(args, "--prompt", contextPrompt)
		}
		return agents.Launch{Executable: "opencode", Args: args, Dir: directory, Env: env}
	case agents.ProviderClaude:
		args := []string{}
		if resume && conversationID != "" {
			args = append(args, "--resume", conversationID)
		} else if conversationID != "" {
			args = append(args, "--session-id", conversationID)
		}
		if elsewhere {
			args = append(args, contextPrompt)
		}
		return agents.Launch{Executable: "claude", Args: args, Dir: directory, Env: env}
	default:
		args := []string{"-c", "check_for_update_on_startup=false"}
		if resume && conversationID != "" {
			args = append([]string{"resume", conversationID}, args...)
		}
		if elsewhere {
			args = append(args, contextPrompt)
		}
		return agents.Launch{Executable: "codex", Args: args, Dir: directory, Env: env}
	}
}

func sameDirectory(first, second string) bool {
	if strings.TrimSpace(first) == "" || strings.TrimSpace(second) == "" {
		return false
	}
	a, errA := filepath.Abs(first)
	b, errB := filepath.Abs(second)
	if errA != nil || errB != nil {
		return filepath.Clean(first) == filepath.Clean(second)
	}
	if resolved, err := filepath.EvalSymlinks(a); err == nil {
		a = resolved
	}
	if resolved, err := filepath.EvalSymlinks(b); err == nil {
		b = resolved
	}
	return filepath.Clean(a) == filepath.Clean(b)
}

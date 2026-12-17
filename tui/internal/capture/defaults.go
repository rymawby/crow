package capture

import (
	"os"
	"path/filepath"
	"strings"
)

// DefaultStagingRoot is the single hand-off directory shared by the TUI,
// headless CLI and the Alfred workflow. CROW_CAPTURE_STAGING retains the
// existing workflow configuration.
func DefaultStagingRoot(getenv func(string) string, goos string) (string, error) {
	if value := strings.TrimSpace(getenv("CROW_CAPTURE_STAGING")); value != "" {
		return expandPath(value)
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return "", err
	}
	if goos == "darwin" {
		return filepath.Join(home, "Library", "Application Support", "Crow", "Capture Staging"), nil
	}
	return filepath.Join(stateRoot(getenv, home), "capture-staging"), nil
}

// DefaultAttachmentsRoot is Crow's durable attachment store.
func DefaultAttachmentsRoot(getenv func(string) string, goos string) (string, error) {
	if value := strings.TrimSpace(getenv("CROW_CAPTURE_ATTACHMENTS")); value != "" {
		return expandPath(value)
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return "", err
	}
	if goos == "darwin" {
		return filepath.Join(home, "Library", "Application Support", "Crow", AttachmentDirName), nil
	}
	return filepath.Join(stateRoot(getenv, home), "capture-attachments"), nil
}

func stateRoot(getenv func(string) string, home string) string {
	if state := strings.TrimSpace(getenv("XDG_STATE_HOME")); state != "" {
		return filepath.Join(state, "crow")
	}
	return filepath.Join(home, ".local", "state", "crow")
}

func expandPath(value string) (string, error) {
	if value == "~" || strings.HasPrefix(value, "~/") {
		home, err := os.UserHomeDir()
		if err != nil {
			return "", err
		}
		value = filepath.Join(home, strings.TrimPrefix(value, "~"))
	}
	return filepath.Abs(value)
}

// DefaultInboxFolder is the configurable Crow application folder for owned
// Inbox notes. It defaults beside the terminal workspace so isolated
// workspaces never write into a real user folder.
func DefaultInboxFolder(workspacePath string, getenv func(string) string) string {
	if getenv != nil {
		if value := strings.TrimSpace(getenv("CROW_INBOX_FOLDER")); value != "" {
			if expanded, err := expandPath(value); err == nil {
				return expanded
			}
		}
	}
	if strings.TrimSpace(workspacePath) != "" {
		if absolute, err := filepath.Abs(workspacePath); err == nil {
			return filepath.Join(filepath.Dir(absolute), "Inbox")
		}
		return filepath.Join(filepath.Dir(workspacePath), "Inbox")
	}
	return filepath.Join(os.TempDir(), "crow-inbox")
}

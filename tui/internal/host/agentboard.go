package host

import (
	"fmt"

	"crow/tui/internal/workspace"
)

// GuardAgentBoard checks the advisory lock immediately before a board write.
// Revision checks remain the file repository's responsibility.
func (h *Host) GuardAgentBoard(path string) error {
	lock, err := h.frontMatterLock(path)
	if err != nil {
		return fmt.Errorf("the board lock state could not be checked: %w", err)
	}
	if lock != nil {
		return fmt.Errorf("the board is locked by %s", lock.Owner)
	}
	return nil
}

// GuardAgentNote applies the same fail-closed lock, retained-draft and live
// Neovim checks as linked-note front matter automation.
func (h *Host) GuardAgentNote(path string) error {
	lock, err := h.frontMatterLock(path)
	if err != nil {
		return fmt.Errorf("the note lock state could not be checked: %w", err)
	}
	if lock != nil {
		return fmt.Errorf("the note is locked by %s", lock.Owner)
	}
	ws, err := workspace.Load(h.workspacePath)
	if err != nil {
		return fmt.Errorf("the workspace could not be read before updating the note: %w", err)
	}
	if draft := matchingDraft(ws, path); draft != "" {
		return fmt.Errorf("the note has an unsaved %s draft; save or discard it before updating agent status", draft)
	}
	if reason, err := h.detachedNeovimDraft(path); err != nil {
		return err
	} else if reason != "" {
		return fmt.Errorf("%s", reason)
	}
	return nil
}

package host

import (
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"

	"crow/tui/internal/agents"
	"crow/tui/internal/automation"
	"crow/tui/internal/sessions"
	"crow/tui/internal/workspace"
)

// GuardAgentBoard checks the advisory lock and fail-closed retained-draft,
// line-keyed state and live Neovim state immediately before a board write.
// Board intake and completion insert or remove tasks and therefore shift every
// later line-keyed position on the board. Legacy task-scoped agent state,
// retained drafts, active automation runs and line-keyed automation history
// cannot be safely remapped by those writes, so they block rather than be
// silently reassigned. Note-keyed sessions, other boards and ordinary clean
// boards remain allowed. Revision checks remain the file repository's
// responsibility.
func (h *Host) GuardAgentBoard(path string) error {
	lock, err := h.frontMatterLock(path)
	if err != nil {
		return fmt.Errorf("the board lock state could not be checked: %w", err)
	}
	if lock != nil {
		return fmt.Errorf("the board is locked by %s", lock.Owner)
	}
	ws, err := workspace.Load(h.workspacePath)
	if err != nil {
		return fmt.Errorf("the workspace could not be read before updating the board: %w", err)
	}
	target := automation.CanonicalPath(path)
	if draft := matchingDraft(ws, target); draft != "" {
		return fmt.Errorf("the board has an unsaved %s draft; save or discard it before updating the board", draft)
	}
	if err := guardBoardLineKeyedState(ws, path, target); err != nil {
		return err
	}
	if reason, err := h.detachedNeovimBoardDraft(target); err != nil {
		return err
	} else if reason != "" {
		return fmt.Errorf("%s", reason)
	}
	return nil
}

func guardBoardLineKeyedState(ws *workspace.Workspace, boardPath, canonical string) error {
	if ws == nil {
		return nil
	}
	memberIDs := map[string]bool{}
	for _, file := range ws.Files {
		if strings.TrimSpace(file.ID) == "" {
			continue
		}
		if automation.CanonicalPath(file.Path) == canonical {
			memberIDs[file.ID] = true
			continue
		}
		if fileInfo, err := os.Stat(file.Path); err == nil {
			if boardInfo, boardErr := os.Stat(boardPath); boardErr == nil && os.SameFile(fileInfo, boardInfo) {
				memberIDs[file.ID] = true
			}
		}
	}
	matchesBoard := func(cardID string) bool {
		if strings.TrimSpace(cardID) == "" {
			return false
		}
		if memberIDs[cardID] {
			return true
		}
		if path, _, ok := automation.ParseBoardSelector(cardID); ok {
			return automation.CanonicalPath(path) == canonical
		}
		return false
	}
	agentStateError := func() error {
		return fmt.Errorf("the board write is blocked: %s has legacy task-scoped agent state keyed by board line position; clear or migrate it before updating the board", filepath.Base(boardPath))
	}
	for key, state := range ws.AgentState.Targets {
		if !boardTargetStateHasData(state) {
			continue
		}
		cardID, hasItem := splitBoardTargetKey(key)
		if matchesBoard(cardID) && hasItem {
			return agentStateError()
		}
		if state.Draft != nil && matchesBoard(state.Draft.CardID) {
			return agentStateError()
		}
		for _, session := range state.Sessions {
			if session.BoardItemID != nil && matchesBoard(session.CardID) {
				return agentStateError()
			}
		}
	}
	for _, run := range ws.Automation.Runs {
		cardPath, cardLine, cardOK := automation.ParseBoardSelector(run.CardKey)
		columnPath, columnLine, columnOK := automation.ParseBoardSelector(run.ColumnID)
		cardOnBoard := cardOK && automation.CanonicalPath(cardPath) == canonical
		columnOnBoard := columnOK && automation.CanonicalPath(columnPath) == canonical
		if !cardOnBoard && !columnOnBoard {
			continue
		}
		if run.Active() {
			return fmt.Errorf("the board write is blocked: %s has an active automation or T3 Code run keyed to this board; finish or clear it before updating the board", filepath.Base(boardPath))
		}
		if (cardOnBoard && cardLine >= 0) || (columnOnBoard && columnLine >= 0) {
			return fmt.Errorf("the board write is blocked: %s has task-scoped automation history keyed by board line position; clear or migrate it before updating the board", filepath.Base(boardPath))
		}
	}
	return nil
}

func splitBoardTargetKey(key string) (string, bool) {
	index := strings.LastIndex(key, "#")
	if index <= 0 || index == len(key)-1 {
		return key, false
	}
	itemID, err := strconv.Atoi(key[index+1:])
	if err != nil || itemID < 0 {
		return key, false
	}
	return key[:index], true
}

func boardTargetStateHasData(state *agents.TargetState) bool {
	if state == nil {
		return false
	}
	return state.Draft != nil || len(state.Joins.Items) > 0 || len(state.Sessions) > 0 || state.T3Restore != nil || state.ActiveSessionID != ""
}

func (h *Host) detachedNeovimBoardDraft(target string) (string, error) {
	state, err := sessions.QueryNoteEditorState(h.sessionRoot, target)
	if err != nil {
		return "", fmt.Errorf("the board's detached Neovim buffer state could not be verified; nothing was written: %w", err)
	}
	if state.Conflict {
		return "The board has an unresolved Neovim conflict in the detached session; resolve it before updating the board.", nil
	}
	if state.Live && state.Modified {
		return "The board has unsaved Neovim edits in the detached session; save or discard them before updating the board.", nil
	}
	return "", nil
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

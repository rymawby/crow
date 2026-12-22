package agentboard

import (
	"errors"
	"fmt"
	"strings"

	"crow/tui/internal/markdown"
	"crow/tui/internal/safeio"
)

// MoveRequest moves one task, identified only by its unique resolved link to
// NotePath, into the unique existing Destination column of BoardPath. Expected,
// when non-zero, is the reviewed board revision. Guard is rechecked before
// reading and before saving (including for an already-in-destination result).
type MoveRequest struct {
	NotePath    string
	BoardPath   string
	Destination string
	Expected    safeio.Revision
	Guard       Guard
}

// MoveResult reports the durable board state. AlreadyThere and Moved are
// mutually exclusive; a failed move returns an error and no changed files.
type MoveResult struct {
	NotePath      string
	BoardPath     string
	Destination   string
	SourceColumn  string
	Moved         bool
	AlreadyThere  bool
	BoardSnapshot safeio.Snapshot
}

// Move preserves the task's checkbox, text, nested detail lines, unrelated
// board text, settings block and line endings. It never creates a column,
// never changes the supporting note and is idempotent when the task already
// sits in the destination column.
func Move(request MoveRequest) (MoveResult, error) {
	var result MoveResult
	noteDisplay, notePath, err := canonicalCompletionPath(request.NotePath, "note")
	if err != nil {
		return result, err
	}
	boardDisplay, boardPath, err := canonicalCompletionPath(request.BoardPath, "board")
	if err != nil {
		return result, err
	}
	result.NotePath = noteDisplay
	result.BoardPath = boardDisplay
	if sameResolvedPath(notePath, boardPath) {
		return result, errors.New("the supporting note and board must be different files")
	}
	destination := strings.TrimSpace(request.Destination)
	if destination == "" {
		return result, errors.New("a destination column heading is required")
	}
	if strings.ContainsAny(destination, "\r\n") {
		return result, errors.New("the destination column heading must be a single line")
	}
	if request.Guard != nil {
		if err := request.Guard(boardPath); err != nil {
			return result, err
		}
	}
	snapshot, err := safeio.Read(boardPath)
	if err != nil {
		return result, err
	}
	result.BoardSnapshot = snapshot
	if request.Expected != (safeio.Revision{}) && snapshot.Revision != request.Expected {
		return result, safeio.ErrChanged
	}
	if !markdown.IsKanbanBoard(snapshot.Text) {
		return result, errors.New("the board lacks an Obsidian Kanban board marker; the board was not changed")
	}
	board := markdown.ParseBoard(snapshot.Text)
	itemID, sourceColumnID, err := linkedTask(boardPath, notePath, board)
	if err != nil {
		return result, err
	}
	sourceColumnTitle := ""
	destinationID, destinationCount, destinationTitle := -1, 0, ""
	for _, column := range board.Columns {
		if column.ID == sourceColumnID {
			sourceColumnTitle = column.Title
		}
		if strings.EqualFold(strings.TrimSpace(column.Title), destination) {
			destinationID = column.ID
			destinationTitle = column.Title
			destinationCount++
		}
	}
	switch {
	case destinationCount == 0:
		return result, fmt.Errorf("the board has no %s column; add one existing column or choose another destination; the board was not changed", destination)
	case destinationCount > 1:
		return result, fmt.Errorf("the board has %d %s columns; duplicate headings are ambiguous; the board was not changed", destinationCount, destination)
	}
	result.Destination = destinationTitle
	result.SourceColumn = sourceColumnTitle
	if sourceColumnID == destinationID {
		if request.Guard != nil {
			if err := request.Guard(boardPath); err != nil {
				return result, err
			}
		}
		result.AlreadyThere = true
		return result, nil
	}
	updated, err := markdown.MoveTask(snapshot.Text, itemID, destinationID, 0)
	if err != nil {
		return result, fmt.Errorf("the linked board task could not be moved: %w", err)
	}
	if request.Guard != nil {
		if err := request.Guard(boardPath); err != nil {
			return result, err
		}
	}
	saved, err := safeio.Save(boardPath, updated, snapshot.Revision)
	if err != nil {
		return result, err
	}
	result.Moved = true
	result.BoardSnapshot = saved
	return result, nil
}

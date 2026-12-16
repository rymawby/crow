package workspace

import (
	"crow/tui/internal/capture"
	"crow/tui/internal/linkage"
)

// BoardTransfer is the durable journal for moving one standalone-board task to
// Inbox or another board. It records exact reviewed and planned revisions and
// task hashes for both files so recovery can distinguish uncommitted,
// partially committed and ambiguous states without matching titles.
type BoardTransfer struct {
	ID                     string `json:"id"`
	Kind                   string `json:"kind"` // "inbox" or "board"
	SourcePath             string `json:"sourcePath"`
	SourceColumnID         int    `json:"sourceColumnID"`
	SourceColumnTitle      string `json:"sourceColumnTitle"`
	SourceItemID           int    `json:"sourceItemID"`
	SourceCardText         string `json:"sourceCardText"`
	SourceReviewedRevision string `json:"sourceReviewedRevision"`
	SourcePlannedRevision  string `json:"sourcePlannedRevision"`
	SourceTaskHash         string `json:"sourceTaskHash"`
	SourceRemovedLines     int    `json:"sourceRemovedLines,omitempty"`

	DestinationPath             string        `json:"destinationPath,omitempty"`
	DestinationColumnID         int           `json:"destinationColumnID,omitempty"`
	DestinationColumnTitle      string        `json:"destinationColumnTitle,omitempty"`
	DestinationColumnOccurrence int           `json:"destinationColumnOccurrence,omitempty"`
	DestinationItemID           int           `json:"destinationItemID,omitempty"`
	DestinationReviewedRevision string        `json:"destinationReviewedRevision,omitempty"`
	DestinationPlannedRevision  string        `json:"destinationPlannedRevision,omitempty"`
	DestinationTaskHash         string        `json:"destinationTaskHash,omitempty"`
	DestinationInsertedLines    int           `json:"destinationInsertedLines,omitempty"`
	DestinationStateMigrated    bool          `json:"destinationStateMigrated,omitempty"`
	InboxItem                   *capture.Item `json:"inboxItem,omitempty"`
	InboxCommitted              bool          `json:"inboxCommitted,omitempty"`

	SourceAgentKey           string `json:"sourceAgentKey,omitempty"`
	DestinationAgentKey      string `json:"destinationAgentKey,omitempty"`
	DestinationAgentCardID   string `json:"destinationAgentCardID,omitempty"`
	SourceAutomationKey      string `json:"sourceAutomationKey,omitempty"`
	DestinationAutomationKey string `json:"destinationAutomationKey,omitempty"`

	CreatedAt linkage.Time `json:"createdAt"`
}

func (w *Workspace) AddBoardTransfer(record BoardTransfer) {
	w.RemoveBoardTransfer(record.ID)
	w.PendingBoardTransfers = append(w.PendingBoardTransfers, record)
}

func (w *Workspace) BoardTransfer(id string) (BoardTransfer, bool) {
	for _, record := range w.PendingBoardTransfers {
		if record.ID == id {
			return record, true
		}
	}
	return BoardTransfer{}, false
}

func (w *Workspace) BoardTransfers() []BoardTransfer {
	return append([]BoardTransfer(nil), w.PendingBoardTransfers...)
}

func (w *Workspace) SetBoardTransfer(record BoardTransfer) bool {
	for index := range w.PendingBoardTransfers {
		if w.PendingBoardTransfers[index].ID == record.ID {
			w.PendingBoardTransfers[index] = record
			return true
		}
	}
	return false
}

func (w *Workspace) RemoveBoardTransfer(id string) bool {
	for index := range w.PendingBoardTransfers {
		if w.PendingBoardTransfers[index].ID == id {
			w.PendingBoardTransfers = append(w.PendingBoardTransfers[:index], w.PendingBoardTransfers[index+1:]...)
			return true
		}
	}
	return false
}

// AddInboxItem prepends one durable Inbox arrival unless its exact ID already
// exists, which makes recovery idempotent without matching task text.
func (w *Workspace) AddInboxItem(item capture.Item) bool {
	for _, existing := range w.InboxItems {
		if existing.ID == item.ID {
			return false
		}
	}
	w.InboxItems = append([]capture.Item{item}, w.InboxItems...)
	return true
}

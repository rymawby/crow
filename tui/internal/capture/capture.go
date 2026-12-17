// Package capture ports Crow's add-card URL, staged Alfred hand-off, durable
// attachment store, Inbox record and request-receipt contract to the portable
// terminal runtime. It never opens targets and never writes the native
// workspace JSON.
package capture

import (
	"encoding/json"
	"errors"

	"crow/tui/internal/linkage"
)

const (
	Scheme = "crow"
	Host   = "add-card"

	MaxBodyBytes      = 1_000_000
	MaxURLBytes       = 8_192
	MaxFiles          = 20
	MaxFileBytes      = 50 * 1024 * 1024
	MaxTotalBytes     = 200 * 1024 * 1024
	MaxManifestBytes  = 1_048_576
	ManifestName      = "capture.json"
	AttachmentDirName = "Capture Attachments"
)

// Request is one decoded capture. RawLink keeps the original Linkage URL so it
// survives filing, relaunch and migration.
type Request struct {
	Title       string                 `json:"title,omitempty"`
	Origin      string                 `json:"origin,omitempty"`
	RawLink     string                 `json:"rawLink,omitempty"`
	Link        *linkage.OpenReference `json:"link,omitempty"`
	Body        string                 `json:"body,omitempty"`
	SourceURL   string                 `json:"sourceURL,omitempty"`
	StagedToken string                 `json:"stagedToken,omitempty"`
	Attachments []AttachmentDescriptor `json:"attachments,omitempty"`
	NewMarkdown bool                   `json:"newMarkdown,omitempty"`
	RequestID   string                 `json:"requestID,omitempty"`
}

// AttachmentDescriptor participates in the canonical idempotency payload.
type AttachmentDescriptor struct {
	Name      string `json:"name"`
	ByteCount int64  `json:"byteCount"`
	Digest    string `json:"digest"`
}

// Parsed is the result of a crow://add-card URL: either a decoded request or a
// staged token that must be loaded from the app-owned staging root.
type Parsed struct {
	Request     *Request
	StagedToken string
}

// ParseError separates a rejected request shape (malformed) from one that is
// deliberately unsupported (blocked), so callers can show the exact contract.
type ParseError struct {
	Kind    string
	Message string
}

func (e *ParseError) Error() string { return e.Message }

const (
	ErrorMalformed = "malformed"
	ErrorBlocked   = "blocked"
)

// Attachment is a durable Crow copy. The selected original is never changed.
type Attachment struct {
	ID        string `json:"id"`
	Name      string `json:"name"`
	Path      string `json:"path"`
	ByteCount int64  `json:"byteCount"`
	IsImage   bool   `json:"isImage"`
}

// TransferRecord is one durable Copy destination completed for an Inbox
// capture. Copies leave the capture active and never populate Filed history.
// ColumnOccurrence is the 1-based duplicate-heading occurrence at the reviewed
// board revision.
type TransferRecord struct {
	ID                  string       `json:"id"`
	Kind                string       `json:"kind,omitempty"`
	BoardPath           string       `json:"boardPath"`
	ColumnTitle         string       `json:"columnTitle"`
	ColumnOccurrence    int          `json:"columnOccurrence"`
	ColumnID            int          `json:"columnID"`
	BoardItemID         *int         `json:"boardItemID,omitempty"`
	DestinationRevision string       `json:"destinationRevision,omitempty"`
	CompletedAt         linkage.Time `json:"completedAt"`
}

// PendingTransfer journals a destination write before the board is changed so
// an interrupted or partially failed transfer can report its actual outcome
// and retry without writing a duplicate task.
type PendingTransfer struct {
	ID               string           `json:"id"`
	Kind             string           `json:"kind"` // copy or move
	BoardPath        string           `json:"boardPath"`
	ColumnTitle      string           `json:"columnTitle"`
	ColumnOccurrence int              `json:"columnOccurrence"`
	ColumnID         int              `json:"columnID"`
	ReviewedRevision string           `json:"reviewedRevision"`
	PlannedRevision  string           `json:"plannedRevision"`
	TaskText         string           `json:"taskText"`
	InsertedLines    int              `json:"insertedLines,omitempty"`
	NoteMove         *PendingNoteMove `json:"noteMove,omitempty"`
	CreatedAt        linkage.Time     `json:"createdAt"`
}

// PendingNoteLink journals one Markdown reference file update performed by a
// Crow-owned note move so it can be rechecked against concurrent Obsidian
// changes and rolled back on failure.
type PendingNoteLink struct {
	Path           string `json:"path"`
	BeforeRevision string `json:"beforeRevision"`
	BeforeText     string `json:"beforeText"`
	AfterText      string `json:"afterText,omitempty"`
}

// PendingNoteMove is the durable plan for moving a Crow-owned Inbox note into
// a board folder and rewriting vault references. It keeps both sides of every
// planned write so recovery can verify, finish or roll back without silently
// overwriting concurrent changes.
type PendingNoteMove struct {
	OldPath             string            `json:"oldPath"`
	SourcePath          string            `json:"sourcePath"`
	SourceRevision      string            `json:"sourceRevision"`
	SourceContent       string            `json:"sourceContent"`
	SourceMode          uint32            `json:"sourceMode,omitempty"`
	DestinationPath     string            `json:"destinationPath"`
	NewPath             string            `json:"newPath"`
	DestinationExisted  bool              `json:"destinationExisted,omitempty"`
	DestinationRevision string            `json:"destinationRevision,omitempty"`
	DestinationBefore   string            `json:"destinationBefore,omitempty"`
	DestinationContent  string            `json:"destinationContent"`
	Links               []PendingNoteLink `json:"links,omitempty"`
}

// Item is one persistent Inbox arrival.
type Item struct {
	ID                  string             `json:"id"`
	Title               string             `json:"title"`
	Origin              string             `json:"origin,omitempty"`
	RawLink             string             `json:"rawLink,omitempty"`
	Reference           *linkage.Reference `json:"reference,omitempty"`
	ReferenceAvailable  bool               `json:"referenceAvailable"`
	ReferenceProblem    string             `json:"referenceProblem,omitempty"`
	Body                string             `json:"body,omitempty"`
	SourceURL           string             `json:"sourceURL,omitempty"`
	Attachments         []Attachment       `json:"attachments,omitempty"`
	NotePath            string             `json:"notePath,omitempty"`
	NoteKind            string             `json:"noteKind,omitempty"` // "crow" owned or "existing" vault note
	NoteError           string             `json:"noteError,omitempty"`
	NoteBookmark        string             `json:"noteBookmark,omitempty"`
	CapturedAt          linkage.Time       `json:"capturedAt"`
	RequestID           string             `json:"requestID,omitempty"`
	FiledAt             *linkage.Time      `json:"filedAt,omitempty"`
	DestinationLabel    string             `json:"destinationLabel,omitempty"`
	DestinationIsBoard  bool               `json:"destinationIsBoard,omitempty"`
	DestinationPath     string             `json:"destinationPath,omitempty"`
	DestinationCardID   string             `json:"destinationCardID,omitempty"`
	DestinationRevision string             `json:"destinationRevision,omitempty"`
	DestinationItemID   *int               `json:"destinationItemID,omitempty"`
	Copies              []TransferRecord   `json:"copies,omitempty"`
	PendingTransfer     *PendingTransfer   `json:"pendingTransfer,omitempty"`
	TaskSource          *TaskSource        `json:"taskSource,omitempty"`
}

func (i Item) IsFiled() bool { return i.FiledAt != nil }

// UnmarshalJSON keeps native compatibility: an Inbox item that predates or
// omits referenceAvailable is treated as available, matching the Swift model.
func (i *Item) UnmarshalJSON(data []byte) error {
	type plain Item
	var decoded plain
	if err := json.Unmarshal(data, &decoded); err != nil {
		return err
	}
	var fields map[string]json.RawMessage
	if err := json.Unmarshal(data, &fields); err == nil {
		if _, ok := fields["referenceAvailable"]; !ok {
			decoded.ReferenceAvailable = true
		}
	}
	*i = Item(decoded)
	return nil
}

// RequestState is the persisted receipt state for one request id.
type RequestState string

const (
	StateReserved RequestState = "reserved"
	StateActive   RequestState = "active"
	StateFiled    RequestState = "filed"
	StateRemoved  RequestState = "removed"
)

// RequestRecord is the cross-relaunch idempotency association.
type RequestRecord struct {
	Payload string       `json:"payload"`
	ItemID  string       `json:"itemID,omitempty"`
	State   RequestState `json:"state"`
	Message string       `json:"message,omitempty"`
}

// Outcome reports an idempotent capture resolution.
type Outcome struct {
	Item    Item
	Created bool
	State   RequestState
	Message string
}

// StagedFile is one manifest file reference. Files are single-component names
// inside the token directory; paths are never accepted.
type StagedFile struct {
	Name string `json:"name"`
	File string `json:"file"`
}

// Manifest is the staged hand-off written by Alfred.
type Manifest struct {
	Version     int          `json:"version"`
	RequestID   string       `json:"requestID,omitempty"`
	Title       string       `json:"title,omitempty"`
	Origin      string       `json:"origin,omitempty"`
	Body        string       `json:"body,omitempty"`
	URL         string       `json:"url,omitempty"`
	Link        string       `json:"link,omitempty"`
	NewMarkdown bool         `json:"newMarkdown,omitempty"`
	Files       []StagedFile `json:"files,omitempty"`
}

// StagedAttachment is a validated manifest file before durable import.
type StagedAttachment struct {
	Name      string `json:"name"`
	Path      string `json:"path"`
	ByteCount int64  `json:"byteCount"`
	Digest    string `json:"digest"`
	IsImage   bool   `json:"isImage"`
}

// Resolved is a validated staged capture.
type Resolved struct {
	Request   Request
	Files     []StagedAttachment
	Directory string
}

var (
	ErrInvalidToken  = errors.New("the staged capture token is invalid")
	ErrMissingTitle  = errors.New("a title is required before this card can be captured")
	ErrRequestReused = errors.New("that requestId was already used for a different capture")
)

// Importer copies validated staged files into Crow's durable attachment store.
type Importer struct{ Root string }

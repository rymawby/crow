// Package agentboard owns the durable metadata and guarded file operations
// used by Crow-launched agents. It keeps agent lifecycle separate from Crow's
// established aggregate workflow status and preserves independent Markdown.
package agentboard

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"crow/tui/internal/cardcreation"
	"crow/tui/internal/frontmatter"
	"crow/tui/internal/handoff"
	"crow/tui/internal/markdown"
	"crow/tui/internal/safeio"
)

// Status is the agent-managed lifecycle stored in agent_status. It is
// deliberately distinct from the workflow values stored in status.
type Status string

const (
	StatusInputRequired Status = "input_required"
	StatusWorking       Status = "working"
	StatusDone          Status = "done"
	StatusError         Status = "error"
)

// Guard rechecks authorization and unsaved-editor state at a write boundary.
type Guard func(path string) error

// CreateRequest describes one exact board column in a reviewed revision.
// InitialBody, Status and StatusDetail are optional initializers; when omitted
// the legacy input_required note and default Activity body are preserved.
type CreateRequest struct {
	BoardPath         string
	Title             string
	ColumnID          int
	Expected          safeio.Revision
	SessionKey        string
	SessionKeyForNote func(notePath string) string
	InitialBody       string
	// Body is an optional alias for InitialBody.
	Body         string
	Status       Status
	StatusDetail string
	// InitialStatus and InitialStatusDetail are optional aliases for Status and
	// StatusDetail.
	InitialStatus       Status
	InitialStatusDetail string
	Now                 time.Time
	Guard               Guard
}

// CreateResult identifies both durable halves of the new agent card.
type CreateResult struct {
	NotePath      string
	NoteName      string
	BoardPath     string
	CardKey       string
	ColumnKey     string
	ItemID        int
	ColumnID      int
	BoardSnapshot safeio.Snapshot
}

// StatusRequest updates the current note's agent-owned fields only.
type StatusRequest struct {
	NotePath   string
	Status     Status
	Detail     string
	BoardPath  string
	CardKey    string
	ColumnKey  string
	SessionKey string
	Now        time.Time
	Guard      Guard
}

// StatusResult reports whether a durable status write was needed.
type StatusResult struct {
	NotePath string
	Status   Status
	Changed  bool
	Snapshot safeio.Snapshot
}

// ParseStatus rejects invented or provider-specific lifecycle values.
func ParseStatus(raw string) (Status, error) {
	status := Status(strings.ToLower(strings.TrimSpace(raw)))
	switch status {
	case StatusInputRequired, StatusWorking, StatusDone, StatusError:
		return status, nil
	default:
		return "", fmt.Errorf("unknown agent status %q; choose input_required, working, done or error", raw)
	}
}

func canonicalFilePath(raw, label string) (string, error) {
	if strings.TrimSpace(raw) == "" {
		return "", fmt.Errorf("%s is required", label)
	}
	absolute, err := filepath.Abs(strings.TrimSpace(raw))
	if err != nil {
		return "", err
	}
	if !strings.EqualFold(filepath.Ext(absolute), ".md") {
		return "", fmt.Errorf("%s must be a Markdown file", label)
	}
	return filepath.Clean(absolute), nil
}

func timestamp(now time.Time) string {
	if now.IsZero() {
		now = time.Now()
	}
	return now.UTC().Format(time.RFC3339)
}

func createLifecycle(request CreateRequest) (Status, string, error) {
	status := request.Status
	if status == "" {
		status = request.InitialStatus
	}
	if status == "" {
		status = StatusInputRequired
	} else {
		parsed, err := ParseStatus(string(status))
		if err != nil {
			return "", "", err
		}
		status = parsed
	}
	detail := strings.TrimSpace(request.StatusDetail)
	if detail == "" {
		detail = strings.TrimSpace(request.InitialStatusDetail)
	}
	if detail == "" {
		switch status {
		case StatusInputRequired:
			detail = "Waiting for an initial task."
		case StatusWorking:
			detail = "Working on the requested task."
		case StatusDone:
			detail = "The requested task is complete."
		case StatusError:
			detail = "The requested task failed."
		}
	}
	return status, detail, nil
}

// Create makes a linked note and unchecked board task. The note is created
// exclusively, the board is saved against its reviewed revision, and a failed
// board save removes only the new note when its bytes are still unchanged.
func Create(request CreateRequest) (CreateResult, error) {
	boardPath, err := canonicalFilePath(request.BoardPath, "board")
	if err != nil {
		return CreateResult{}, err
	}
	title, err := cardcreation.ValidateTitle(request.Title)
	if err != nil {
		return CreateResult{}, err
	}
	status, statusDetail, err := createLifecycle(request)
	if err != nil {
		return CreateResult{}, err
	}
	snapshot, err := safeio.Read(boardPath)
	if err != nil {
		return CreateResult{}, err
	}
	if request.Expected != (safeio.Revision{}) && snapshot.Revision != request.Expected {
		return CreateResult{}, safeio.ErrChanged
	}
	if !markdown.IsKanbanBoard(snapshot.Text) {
		return CreateResult{}, errors.New("the destination lacks an Obsidian Kanban board marker")
	}
	if request.Guard != nil {
		if err := request.Guard(boardPath); err != nil {
			return CreateResult{}, err
		}
	}
	directory := filepath.Dir(boardPath)
	created := ""
	updated := ""
	noteName := ""
	var insertion cardcreation.InsertResult
	for attempt := 0; attempt < 100; attempt++ {
		noteName = cardcreation.AvailableName(title, directory, nil)
		insertion, err = cardcreation.InsertLinkedNoteCard(snapshot.Text, request.ColumnID, noteName, "")
		if err != nil {
			return CreateResult{}, fmt.Errorf("the agent card could not be inserted: %w", err)
		}
		notePath := filepath.Join(directory, noteName+".md")
		cardKey := handoff.BoardKey(boardPath, insertion.ItemID)
		columnKey := handoff.BoardKey(boardPath, request.ColumnID)
		now := timestamp(request.Now)
		fields := []frontmatter.Field{
			{Key: "title", Node: frontmatter.String(title)},
			{Key: "origin", Node: frontmatter.String("board")},
			{Key: "agent_status", Node: frontmatter.String(string(status))},
			{Key: "agent_status_detail", Node: frontmatter.String(statusDetail)},
			{Key: "agent_board", Node: frontmatter.String(boardPath)},
			{Key: "agent_card", Node: frontmatter.String(cardKey)},
			{Key: "agent_column", Node: frontmatter.String(columnKey)},
			{Key: "agent_created", Node: frontmatter.String(now)},
			{Key: "agent_updated", Node: frontmatter.String(now)},
		}
		sessionKey := strings.TrimSpace(request.SessionKey)
		if sessionKey == "" && request.SessionKeyForNote != nil {
			sessionKey = strings.TrimSpace(request.SessionKeyForNote(notePath))
		}
		if sessionKey != "" {
			fields = append(fields, frontmatter.Field{Key: "agent_session", Node: frontmatter.String(sessionKey)})
		}
		body := request.InitialBody
		if body == "" {
			body = request.Body
		}
		if body == "" {
			body = "# " + title + "\n\n## Activity\n\n- " + now + " · " + string(status) + " · " + statusDetail + "\n"
		}
		content, encodeErr := frontmatter.Encode(fields, body)
		if encodeErr != nil {
			return CreateResult{}, encodeErr
		}
		wasCreated, createErr := cardcreation.CreateNoteAt(notePath, content)
		if createErr != nil {
			return CreateResult{}, createErr
		}
		if !wasCreated {
			continue
		}
		created = notePath
		updated = content
		break
	}
	if created == "" {
		return CreateResult{}, errors.New("a free agent-note filename could not be found")
	}
	rollback := func() {
		if data, readErr := os.ReadFile(created); readErr == nil && string(data) == updated {
			_ = os.Remove(created)
		}
	}
	if request.Guard != nil {
		if err := request.Guard(boardPath); err != nil {
			rollback()
			return CreateResult{}, err
		}
	}
	boardSnapshot, err := safeio.Save(boardPath, insertion.Markdown, snapshot.Revision)
	if err != nil {
		rollback()
		return CreateResult{}, err
	}
	return CreateResult{
		NotePath: created, NoteName: noteName, BoardPath: boardPath,
		CardKey:   handoff.BoardKey(boardPath, insertion.ItemID),
		ColumnKey: handoff.BoardKey(boardPath, request.ColumnID),
		ItemID:    insertion.ItemID, ColumnID: request.ColumnID, BoardSnapshot: boardSnapshot,
	}, nil
}

// SetStatus updates only agent-owned scalar fields and saves with the exact
// revision read after the first guard. Unrelated YAML, body text and line
// endings are retained by frontmatter.SetScalar.
func SetStatus(request StatusRequest) (StatusResult, error) {
	status, err := ParseStatus(string(request.Status))
	if err != nil {
		return StatusResult{}, err
	}
	notePath, err := canonicalFilePath(request.NotePath, "note")
	if err != nil {
		return StatusResult{}, err
	}
	if request.Guard != nil {
		if err := request.Guard(notePath); err != nil {
			return StatusResult{}, err
		}
	}
	snapshot, err := safeio.Read(notePath)
	if err != nil {
		return StatusResult{}, err
	}
	updated := snapshot.Text
	changed := false
	set := func(key, value string) error {
		var fieldChanged bool
		var setErr error
		updated, fieldChanged, setErr = frontmatter.SetScalar(updated, key, value)
		if setErr != nil {
			return setErr
		}
		changed = changed || fieldChanged
		return nil
	}
	if err := set("agent_status", string(status)); err != nil {
		return StatusResult{}, err
	}
	if err := set("agent_status_detail", strings.TrimSpace(request.Detail)); err != nil {
		return StatusResult{}, err
	}
	for _, field := range []struct{ key, value string }{
		{"agent_board", strings.TrimSpace(request.BoardPath)},
		{"agent_card", strings.TrimSpace(request.CardKey)},
		{"agent_column", strings.TrimSpace(request.ColumnKey)},
		{"agent_session", strings.TrimSpace(request.SessionKey)},
	} {
		if field.value == "" {
			continue
		}
		if err := set(field.key, field.value); err != nil {
			return StatusResult{}, err
		}
	}
	if err := set("agent_updated", timestamp(request.Now)); err != nil {
		return StatusResult{}, err
	}
	if !changed {
		return StatusResult{NotePath: notePath, Status: status, Snapshot: snapshot}, nil
	}
	if request.Guard != nil {
		if err := request.Guard(notePath); err != nil {
			return StatusResult{}, err
		}
	}
	saved, err := safeio.Save(notePath, updated, snapshot.Revision)
	if err != nil {
		return StatusResult{}, err
	}
	return StatusResult{NotePath: notePath, Status: status, Changed: true, Snapshot: saved}, nil
}

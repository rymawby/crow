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

	"gopkg.in/yaml.v3"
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
	// Project is an optional front matter project value. When empty the
	// project field is omitted from the new note.
	Project     string
	InitialBody string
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

// NormalizeProject trims an optional project value and rejects control
// characters that cannot be represented safely as a single-line project name.
// An absent or blank value normalizes to the empty string.
func NormalizeProject(raw string) (string, error) {
	if strings.ContainsAny(raw, "\r\n") {
		return "", errors.New("project must be a single-line value")
	}
	trimmed := strings.TrimSpace(raw)
	for _, r := range trimmed {
		if r < 0x20 || r == 0x7f {
			return "", errors.New("project contains an invalid control character")
		}
	}
	return trimmed, nil
}

// BoardProject returns the explicit project declared in a board's own front
// matter. Absent project metadata returns an empty string. Malformed front
// matter, duplicate project keys, non-string values or an empty project field
// return an error so callers fail closed instead of treating them as absent.
func BoardProject(text string) (string, error) {
	document, err := frontmatter.Parse(text)
	if err != nil {
		return "", fmt.Errorf("board front matter is invalid: %w", err)
	}
	normalized := strings.ReplaceAll(text, "\r\n", "\n")
	normalized = strings.ReplaceAll(normalized, "\r", "\n")
	if !document.HasFrontMatter && (strings.HasPrefix(normalized, "---\n") || normalized == "---") {
		return "", errors.New("board front matter is not closed")
	}
	found := false
	project := ""
	for _, field := range document.Fields {
		if field.Key != "project" {
			continue
		}
		if found {
			return "", errors.New("board front matter defines project more than once")
		}
		found = true
		node := field.Node
		if node == nil || node.Kind != yaml.ScalarNode || node.Tag != "!!str" {
			return "", errors.New("board project metadata must be a non-empty string")
		}
		if node.Style&(yaml.LiteralStyle|yaml.FoldedStyle) != 0 {
			return "", errors.New("board project metadata must be a single-line string")
		}
		value, normalizeErr := NormalizeProject(node.Value)
		if normalizeErr != nil {
			return "", fmt.Errorf("board project metadata is invalid: %w", normalizeErr)
		}
		if value == "" {
			return "", errors.New("board project metadata must be a non-empty string")
		}
		project = value
	}
	return project, nil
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
	project, err := NormalizeProject(request.Project)
	if err != nil {
		return CreateResult{}, fmt.Errorf("the project is invalid: %w", err)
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
		}
		if project != "" {
			fields = append(fields, frontmatter.Field{Key: "project", Node: frontmatter.String(project)})
		}
		fields = append(fields,
			frontmatter.Field{Key: "agent_status", Node: frontmatter.String(string(status))},
			frontmatter.Field{Key: "agent_status_detail", Node: frontmatter.String(statusDetail)},
			frontmatter.Field{Key: "agent_board", Node: frontmatter.String(boardPath)},
			frontmatter.Field{Key: "agent_card", Node: frontmatter.String(cardKey)},
			frontmatter.Field{Key: "agent_column", Node: frontmatter.String(columnKey)},
			frontmatter.Field{Key: "agent_created", Node: frontmatter.String(now)},
			frontmatter.Field{Key: "agent_updated", Node: frontmatter.String(now)},
		)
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

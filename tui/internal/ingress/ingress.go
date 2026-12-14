// Package ingress orchestrates portable capture: URL/staged decoding, durable
// attachments, note creation, idempotent receipts and pending recovery. The
// TUI and headless CLI share this service so captures work with the TUI closed.
package ingress

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"
	"unicode"

	"crow/tui/internal/capture"
	"crow/tui/internal/linkage"
	"crow/tui/internal/workspace"
)

type Service struct {
	WorkspacePath   string
	StagingRoot     string
	AttachmentsRoot string
	// Folder overrides the workspace capture folder for one command.
	Folder string
	Now    func() time.Time
	// Committed runs only after one durable Inbox commit. A hook failure is
	// reported in Result.Warning and never rolls the capture back.
	Committed func(Committed) error
}

// Committed is one capture that reached a durable, newly created Inbox row.
type Committed struct {
	Item capture.Item
}

type Result struct {
	Outcome capture.Outcome
	Pending *workspace.PendingCapture
	Message string
	Warning string
}

// CaptureURL decodes and commits one crow:// URL. A staged token is resolved
// against the shared staging root. Nothing is written to a native workspace.
func (s Service) CaptureURL(raw string) (Result, error) {
	ws, err := s.load()
	if err != nil {
		return Result{}, err
	}
	parsed, err := capture.ParseURL(raw, ws.LinkageEntries)
	if err != nil {
		return Result{}, err
	}
	if parsed.StagedToken != "" {
		if existing, ok := ws.ExistingStaged(parsed.StagedToken); ok {
			if existing.State != capture.StateReserved {
				capture.RemoveStaged(parsed.StagedToken, s.StagingRoot)
			}
			return Result{Outcome: existing, Message: existing.Message}, nil
		}
		resolved, err := capture.LoadStaged(parsed.StagedToken, s.StagingRoot, ws.LinkageEntries)
		if err != nil {
			return Result{}, err
		}
		return s.CaptureResolved(resolved)
	}
	return s.CaptureRequest(*parsed.Request)
}

// CaptureResolved commits an already loaded staged capture.
func (s Service) CaptureResolved(resolved capture.Resolved) (Result, error) {
	return s.finish(resolved.Request, resolved.Files, "")
}

// CaptureRequest commits a request, loading its staged files when needed.
func (s Service) CaptureRequest(request capture.Request) (Result, error) {
	return s.captureRequest(request, "")
}

func (s Service) captureRequest(request capture.Request, pendingID string) (Result, error) {
	if request.StagedToken != "" {
		ws, err := s.load()
		if err != nil {
			return Result{}, err
		}
		if existing, ok := ws.ExistingStaged(request.StagedToken); ok {
			if existing.State != capture.StateReserved {
				capture.RemoveStaged(request.StagedToken, s.StagingRoot)
			}
			return Result{Outcome: existing, Message: existing.Message}, nil
		}
		resolved, err := capture.LoadStaged(request.StagedToken, s.StagingRoot, ws.LinkageEntries)
		if err != nil {
			return Result{}, err
		}
		return s.finish(resolved.Request, resolved.Files, pendingID)
	}
	return s.finish(request, nil, pendingID)
}

func (s Service) finish(request capture.Request, files []capture.StagedAttachment, pendingID string) (Result, error) {
	now := s.now()
	ws, err := s.load()
	if err != nil {
		return Result{}, err
	}
	if existing, ok := ws.ExistingCapture(request); ok {
		if existing.State != capture.StateReserved {
			capture.RemoveStaged(request.StagedToken, s.StagingRoot)
		}
		return Result{Outcome: existing, Message: existing.Message}, nil
	}
	folder := strings.TrimSpace(s.Folder)
	if folder == "" {
		folder = strings.TrimSpace(ws.CaptureFolder)
	}
	needsFolder := request.NewMarkdown && folder == ""
	if request.MissingTitle() || needsFolder {
		pending := workspace.PendingCapture{
			ID:             pendingID,
			Request:        request,
			CreatedAt:      linkage.Time{Time: now.UTC()},
			RequiresFolder: needsFolder,
		}
		if pending.ID == "" {
			pending.ID = strings.TrimSpace(request.RequestID)
		}
		if pending.ID == "" {
			pending.ID = capture.NewID()
		}
		switch {
		case request.MissingTitle() && needsFolder:
			pending.Message = "Enter a title and choose a capture folder before committing this capture."
		case request.MissingTitle():
			pending.Message = "Enter a title for this Inbox capture."
			if request.Link != nil && request.Link.Problem != "" {
				pending.Message = request.Link.Problem
			}
		default:
			pending.Message = "Choose a capture folder before creating a new Markdown note."
		}
		if err := workspace.Mutate(s.WorkspacePath, func(loaded *workspace.Workspace) error {
			loaded.AddPending(pending)
			return nil
		}); err != nil {
			return Result{}, err
		}
		return Result{Pending: &pending, Message: pending.Message}, nil
	}

	var notePath string
	noteCreated := false
	if request.NewMarkdown {
		notePath, noteCreated, err = createEmptyNote(folder, request.EffectiveTitle())
		if err != nil {
			return Result{}, err
		}
	}
	var attachments []capture.Attachment
	batchID := ""
	if len(files) > 0 {
		batchID = capture.NewID()
		attachments, err = (capture.Importer{Root: s.AttachmentsRoot}).Import(files, batchID)
		if err != nil {
			rollbackNote(notePath, noteCreated)
			return Result{}, err
		}
	}

	var result Result
	var committed bool
	err = workspace.Mutate(s.WorkspacePath, func(loaded *workspace.Workspace) error {
		if existing, ok := loaded.ExistingCapture(request); ok {
			result = Result{Outcome: existing, Message: existing.Message}
			return nil
		}
		outcome := loaded.BeginCapture(request, now)
		if !outcome.Created || outcome.State != capture.StateReserved {
			result = Result{Outcome: outcome, Message: outcome.Message}
			return nil
		}
		item := loaded.CommitCapture(request, request.EffectiveTitle(), notePath, request.Link, attachments, now)
		if pendingID != "" {
			loaded.RemovePending(pendingID)
		}
		committed = true
		result = Result{
			Outcome: capture.Outcome{Item: item, Created: true, State: capture.StateActive},
			Message: "Captured to Inbox · " + item.Title,
		}
		return nil
	})
	if err != nil {
		if batchID != "" {
			(capture.Importer{Root: s.AttachmentsRoot}).RemoveBatch(batchID)
		}
		rollbackNote(notePath, noteCreated)
		return Result{}, err
	}
	if !committed {
		if batchID != "" {
			(capture.Importer{Root: s.AttachmentsRoot}).RemoveBatch(batchID)
		}
		rollbackNote(notePath, noteCreated)
		if result.Outcome.State != capture.StateReserved {
			capture.RemoveStaged(request.StagedToken, s.StagingRoot)
		}
		return result, nil
	}
	capture.RemoveStaged(request.StagedToken, s.StagingRoot)
	if warning := s.committedHook(result.Outcome.Item); warning != "" {
		result.Warning = warning
	}
	return result, nil
}

// committedHook runs the optional post-commit automation boundary. A hook
// failure is reported but never changes the durable Inbox outcome.
func (s Service) committedHook(item capture.Item) string {
	if s.Committed == nil {
		return ""
	}
	if err := s.Committed(Committed{Item: item}); err != nil {
		return "The capture was kept, but its automation did not run: " + err.Error()
	}
	return ""
}

// CompletePending finishes a recoverable capture with a title the user
// supplied. The pending record is removed only after the Inbox commit.
func (s Service) CompletePending(id, title string) (Result, error) {
	ws, err := s.load()
	if err != nil {
		return Result{}, err
	}
	pending, ok := ws.PendingCapture(id)
	if !ok {
		return Result{}, errors.New("that incomplete capture is no longer available")
	}
	request := pending.Request
	if strings.TrimSpace(title) != "" {
		request.Title = strings.TrimSpace(title)
	}
	folder := strings.TrimSpace(s.Folder)
	if folder == "" {
		folder = strings.TrimSpace(ws.CaptureFolder)
	}
	if request.NewMarkdown && folder == "" {
		pending.RequiresFolder = true
		pending.Message = "Choose a capture folder before creating a new Markdown note."
		if err := workspace.Mutate(s.WorkspacePath, func(loaded *workspace.Workspace) error {
			loaded.AddPending(pending)
			return nil
		}); err != nil {
			return Result{}, err
		}
		return Result{Pending: &pending, Message: pending.Message}, nil
	}
	if request.MissingTitle() {
		pending.Message = "Enter a title for this Inbox capture."
		if err := workspace.Mutate(s.WorkspacePath, func(loaded *workspace.Workspace) error {
			loaded.AddPending(pending)
			return nil
		}); err != nil {
			return Result{}, err
		}
		return Result{Pending: &pending, Message: pending.Message}, nil
	}
	return s.captureRequest(request, id)
}

// CancelPending removes an incomplete capture and its staged hand-off. No
// Inbox row is created or removed.
func (s Service) CancelPending(id string) error {
	ws, err := s.load()
	if err != nil {
		return err
	}
	pending, ok := ws.PendingCapture(id)
	if !ok {
		return errors.New("that incomplete capture is no longer available")
	}
	if err := workspace.Mutate(s.WorkspacePath, func(loaded *workspace.Workspace) error {
		loaded.RemovePending(id)
		return nil
	}); err != nil {
		return err
	}
	capture.RemoveStaged(pending.Request.StagedToken, s.StagingRoot)
	return nil
}

func (s Service) PendingCaptures() ([]workspace.PendingCapture, error) {
	ws, err := s.load()
	if err != nil {
		return nil, err
	}
	return ws.PendingCaptureList(), nil
}

func (s Service) load() (*workspace.Workspace, error) {
	return workspace.Load(s.WorkspacePath)
}

func (s Service) now() time.Time {
	if s.Now != nil {
		return s.Now()
	}
	return time.Now()
}

func createEmptyNote(folder, title string) (string, bool, error) {
	if strings.TrimSpace(folder) == "" {
		return "", false, errors.New("choose a capture folder before creating a new Markdown note")
	}
	if err := os.MkdirAll(folder, 0o700); err != nil {
		return "", false, fmt.Errorf("the capture folder could not be prepared: %w", err)
	}
	slug := slugify(title)
	for attempt := 0; attempt < 100; attempt++ {
		name := slug
		if attempt > 0 {
			name = fmt.Sprintf("%s-%d", slug, attempt+1)
		}
		path := filepath.Join(folder, name+".md")
		handle, err := os.OpenFile(path, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600)
		if errors.Is(err, os.ErrExist) {
			continue
		}
		if err != nil {
			return "", false, err
		}
		if err := handle.Sync(); err != nil {
			handle.Close()
			_ = os.Remove(path)
			return "", false, err
		}
		if err := handle.Close(); err != nil {
			_ = os.Remove(path)
			return "", false, err
		}
		return path, true, nil
	}
	return "", false, errors.New("could not choose a unique capture note name")
}

func rollbackNote(path string, created bool) {
	if !created || path == "" {
		return
	}
	if info, err := os.Stat(path); err == nil && info.Size() == 0 {
		_ = os.Remove(path)
	}
}

func slugify(value string) string {
	var builder strings.Builder
	dash := false
	for _, r := range strings.ToLower(value) {
		if unicode.IsLetter(r) || unicode.IsDigit(r) {
			builder.WriteRune(r)
			dash = false
		} else if !dash && builder.Len() > 0 {
			builder.WriteRune('-')
			dash = true
		}
	}
	result := strings.Trim(builder.String(), "-")
	if len([]rune(result)) > 60 {
		result = string([]rune(result)[:60])
	}
	if result == "" {
		result = "capture"
	}
	return result
}

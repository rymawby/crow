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
	"crow/tui/internal/cardcreation"
	"crow/tui/internal/linkage"
	"crow/tui/internal/workspace"
)

type Service struct {
	WorkspacePath   string
	StagingRoot     string
	AttachmentsRoot string
	// Folder overrides the workspace capture folder for one command.
	Folder string
	// DefaultFolder overrides the workspace-default Crow application folder.
	DefaultFolder string
	Now           func() time.Time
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
		// A retained capture whose note creation failed can be safely retried
		// by repeating the same request; no second Inbox item or note is made.
		if existing.State == capture.StateActive && existing.Item.NotePath == "" && existing.Item.NoteError != "" {
			if retried, retryErr := s.retryNoteForWorkspace(existing.Item.ID); retryErr == nil {
				existing.Item = retried
				return Result{Outcome: existing, Message: "Retried the Inbox note for “" + retried.Title + "”."}, nil
			}
		}
		return Result{Outcome: existing, Message: existing.Message}, nil
	}
	folder := strings.TrimSpace(s.Folder)
	if folder == "" {
		folder = strings.TrimSpace(ws.CaptureFolder)
	}
	configuredFolder := folder != ""
	if folder == "" {
		folder = strings.TrimSpace(s.DefaultFolder)
	}
	if folder == "" {
		folder = capture.DefaultInboxFolder(s.WorkspacePath, os.Getenv)
	}
	needsFolder := request.NewMarkdown && !configuredFolder && strings.TrimSpace(s.DefaultFolder) == ""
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
	noteContent := ""
	noteError := ""
	var attachments []capture.Attachment
	batchID := ""
	if len(files) > 0 {
		batchID = capture.NewID()
		attachments, err = (capture.Importer{Root: s.AttachmentsRoot}).Import(files, batchID)
		if err != nil {
			return Result{}, err
		}
	}
	provisional := capture.Item{
		Title: request.EffectiveTitle(), Origin: request.Origin, RawLink: request.RawLink,
		Reference: requestLinkReference(request), Body: request.Body, SourceURL: request.SourceURL,
		Attachments: attachments, CapturedAt: linkage.Time{Time: now.UTC()}, RequestID: request.RequestID,
		ReferenceAvailable: true,
	}
	if request.NewMarkdown {
		// Explicit newMarkdown retains its original contract: an empty note
		// exists at capture and content is materialized when filed.
		notePath, noteCreated, err = createEmptyNote(folder, request.EffectiveTitle())
		if err != nil {
			noteError = err.Error()
			notePath = ""
		}
	} else {
		noteContent, _ = capture.NoteContent(provisional)
		notePath, noteCreated, err = createOwnedNote(folder, request.EffectiveTitle(), noteContent)
		if err != nil {
			noteError = err.Error()
			notePath = ""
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
		if noteError != "" {
			for index := range loaded.InboxItems {
				if loaded.InboxItems[index].ID == item.ID {
					loaded.InboxItems[index].NoteError = noteError
					item = loaded.InboxItems[index]
					break
				}
			}
		}
		if pendingID != "" {
			loaded.RemovePending(pendingID)
		}
		committed = true
		message := "Captured to Inbox · " + item.Title
		if noteError != "" {
			message = "Captured to Inbox · " + item.Title + " · note creation failed: " + noteError + " (retry from Inbox)"
		}
		result = Result{
			Outcome: capture.Outcome{Item: item, Created: true, State: capture.StateActive},
			Message: message,
		}
		if noteError != "" {
			result.Warning = "The capture was kept in Inbox but its Markdown note could not be created: " + noteError
		}
		return nil
	})
	if err != nil {
		if batchID != "" {
			(capture.Importer{Root: s.AttachmentsRoot}).RemoveBatch(batchID)
		}
		rollbackNote(notePath, noteCreated, noteContent)
		return Result{}, err
	}
	if !committed {
		if batchID != "" {
			(capture.Importer{Root: s.AttachmentsRoot}).RemoveBatch(batchID)
		}
		rollbackNote(notePath, noteCreated, noteContent)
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

func requestLinkReference(request capture.Request) *linkage.Reference {
	if request.Link != nil {
		return &request.Link.Reference
	}
	return nil
}

// RetryNote creates the Markdown note for a retained active Inbox item whose
// immediate note creation failed. It reuses the same Inbox item and never
// creates a duplicate.
func (s Service) RetryNote(itemID string) (Result, error) {
	item, err := s.retryNoteForWorkspace(itemID)
	if err != nil {
		return Result{}, err
	}
	return Result{Outcome: capture.Outcome{Item: item, Created: false, State: capture.StateActive}, Message: "Created the Inbox note for “" + item.Title + "”.", Warning: ""}, nil
}

func (s Service) retryNoteForWorkspace(itemID string) (capture.Item, error) {
	ws, err := s.load()
	if err != nil {
		return capture.Item{}, err
	}
	item, ok := ws.InboxItem(itemID)
	if !ok || item.IsFiled() {
		return capture.Item{}, errors.New("that Inbox card is no longer active")
	}
	if item.NotePath != "" {
		if info, statErr := os.Stat(item.NotePath); statErr == nil && info.Mode().IsRegular() {
			return item, nil
		}
	}
	folder := strings.TrimSpace(s.Folder)
	if folder == "" {
		folder = strings.TrimSpace(ws.CaptureFolder)
	}
	if folder == "" {
		folder = strings.TrimSpace(s.DefaultFolder)
	}
	if folder == "" {
		folder = capture.DefaultInboxFolder(s.WorkspacePath, os.Getenv)
	}
	content, contentErr := capture.NoteContent(item)
	if contentErr != nil {
		return capture.Item{}, contentErr
	}
	path, created, createErr := createOwnedNote(folder, item.Title, content)
	if createErr != nil {
		_ = workspace.Mutate(s.WorkspacePath, func(loaded *workspace.Workspace) error {
			for index := range loaded.InboxItems {
				if loaded.InboxItems[index].ID == itemID {
					loaded.InboxItems[index].NoteError = createErr.Error()
					break
				}
			}
			return nil
		})
		return capture.Item{}, createErr
	}
	updated := item
	err = workspace.Mutate(s.WorkspacePath, func(loaded *workspace.Workspace) error {
		for index := range loaded.InboxItems {
			if loaded.InboxItems[index].ID != itemID {
				continue
			}
			if loaded.InboxItems[index].IsFiled() {
				return errors.New("that Inbox card is no longer active")
			}
			loaded.InboxItems[index].NotePath = path
			loaded.InboxItems[index].NoteKind = "crow"
			loaded.InboxItems[index].NoteError = ""
			updated = loaded.InboxItems[index]
			return nil
		}
		return errors.New("that Inbox card no longer exists")
	})
	if err != nil {
		if created {
			rollbackNote(path, true, content)
		}
		return capture.Item{}, err
	}
	return updated, nil
}

func createOwnedNote(folder, title, content string) (string, bool, error) {
	if strings.TrimSpace(folder) == "" {
		return "", false, errors.New("no Crow application folder is configured for Inbox notes")
	}
	if err := os.MkdirAll(folder, 0o700); err != nil {
		return "", false, fmt.Errorf("the Crow application folder could not be prepared: %w", err)
	}
	info, err := os.Stat(folder)
	if err != nil {
		return "", false, err
	}
	if !info.IsDir() {
		return "", false, errors.New("the Crow application folder is not a directory")
	}
	path, err := cardcreation.CreateNote(folder, title, content)
	if err != nil {
		return "", false, err
	}
	return path, true, nil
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

func rollbackNote(path string, created bool, expectedContent string) {
	if !created || path == "" {
		return
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return
	}
	if len(data) == 0 || string(data) == expectedContent {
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

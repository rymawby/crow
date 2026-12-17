package workspace

import (
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"crow/tui/internal/capture"
	"crow/tui/internal/linkage"
	"crow/tui/internal/safeio"
)

// Mutate serializes a load-modify-save cycle across cooperating terminal
// processes. The workspace lock is held across the read, callback and write so
// a CLI capture cannot overwrite a concurrent TUI change.
func Mutate(path string, mutate func(*Workspace) error) error {
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return err
	}
	unlock, err := safeio.LockFile(path)
	if err != nil {
		return err
	}
	defer unlock()
	loaded, err := Load(path)
	if err != nil {
		return err
	}
	if err := mutate(loaded); err != nil {
		return err
	}
	return loaded.save(path, false)
}

// BeginCapture resolves an existing request or reserves a new one. No file
// writes happen here.
func (w *Workspace) BeginCapture(request capture.Request, now time.Time) capture.Outcome {
	if w.InboxRequests == nil {
		w.InboxRequests = map[string]capture.RequestRecord{}
	}
	if id := request.RequestID; id != "" {
		if existing, ok := w.InboxRequests[id]; ok {
			if existing.Payload != request.CanonicalPayload() {
				return capture.Outcome{
					Item:    w.placeholderItem(request, now),
					Created: false,
					State:   existing.State,
					Message: capture.ErrRequestReused.Error(),
				}
			}
			switch existing.State {
			case capture.StateReserved:
				return capture.Outcome{
					Item:    w.placeholderItem(request, now),
					Created: false,
					State:   capture.StateReserved,
					Message: "This capture is already being confirmed.",
				}
			default:
				if item, ok := w.InboxItem(existing.ItemID); ok {
					return capture.Outcome{
						Item:    item,
						Created: false,
						State:   existing.State,
						Message: stateMessage(existing.State),
					}
				}
				return capture.Outcome{
					Item:    w.placeholderItem(request, now),
					Created: false,
					State:   existing.State,
					Message: "That capture is no longer in the active Inbox.",
				}
			}
		}
		w.InboxRequests[id] = capture.RequestRecord{Payload: request.CanonicalPayload(), State: capture.StateReserved}
	}
	return capture.Outcome{
		Item:    w.placeholderItem(request, now),
		Created: true,
		State:   capture.StateReserved,
	}
}

// CancelCapture releases a reservation on cancellation or a fully rolled-back
// failure.
func (w *Workspace) CancelCapture(request capture.Request) {
	if request.RequestID == "" || w.InboxRequests == nil {
		return
	}
	if record, ok := w.InboxRequests[request.RequestID]; ok && record.State == capture.StateReserved {
		delete(w.InboxRequests, request.RequestID)
	}
}

// CommitCapture records the Inbox row and receipt. The caller persists the
// workspace afterwards.
func (w *Workspace) CommitCapture(request capture.Request, title, notePath string, reference *linkage.OpenReference, attachments []capture.Attachment, now time.Time) capture.Item {
	item := capture.Item{
		ID:                 capture.NewID(),
		Title:              strings.TrimSpace(title),
		Origin:             strings.TrimSpace(request.Origin),
		RawLink:            request.RawLink,
		Body:               request.Body,
		SourceURL:          request.SourceURL,
		Attachments:        append([]capture.Attachment(nil), attachments...),
		NotePath:           notePath,
		CapturedAt:         linkage.Time{Time: now.UTC()},
		RequestID:          request.RequestID,
		ReferenceAvailable: true,
	}
	if strings.TrimSpace(notePath) != "" {
		item.NoteKind = "crow"
	}
	if reference != nil {
		item.Reference = &reference.Reference
		item.ReferenceAvailable = reference.Available
		item.ReferenceProblem = reference.Problem
	} else if request.Link != nil {
		item.Reference = &request.Link.Reference
		item.ReferenceAvailable = request.Link.Available
		item.ReferenceProblem = request.Link.Problem
	}
	w.InboxItems = append([]capture.Item{item}, w.InboxItems...)
	if w.InboxRequests == nil {
		w.InboxRequests = map[string]capture.RequestRecord{}
	}
	if id := request.RequestID; id != "" {
		w.InboxRequests[id] = capture.RequestRecord{
			Payload: request.CanonicalPayload(),
			ItemID:  item.ID,
			State:   capture.StateActive,
		}
	}
	if token := strings.ToLower(strings.TrimSpace(request.StagedToken)); token != "" {
		if w.StagedCaptures == nil {
			w.StagedCaptures = map[string]string{}
		}
		w.StagedCaptures[token] = item.ID
	}
	return item
}

// MarkInboxFiled records the destination at filing time. A filed row remains
// visible in Inbox history.
func (w *Workspace) MarkInboxFiled(itemID, label string, isBoard bool, path, cardID string, destinationItemID *int, notePath, destinationRevision string, now time.Time) {
	for index := range w.InboxItems {
		if w.InboxItems[index].ID != itemID {
			continue
		}
		filedAt := linkage.Time{Time: now.UTC()}
		w.InboxItems[index].FiledAt = &filedAt
		w.InboxItems[index].DestinationLabel = label
		w.InboxItems[index].DestinationIsBoard = isBoard
		w.InboxItems[index].DestinationPath = path
		w.InboxItems[index].DestinationCardID = cardID
		w.InboxItems[index].DestinationItemID = destinationItemID
		w.InboxItems[index].DestinationRevision = destinationRevision
		if notePath != "" {
			w.InboxItems[index].NotePath = notePath
		}
		if requestID := w.InboxItems[index].RequestID; requestID != "" {
			if record, ok := w.InboxRequests[requestID]; ok {
				record.State = capture.StateFiled
				w.InboxRequests[requestID] = record
			}
		}
		return
	}
}

// RemoveInboxItem removes an active row and retains the request receipt as
// removed so a late retry cannot duplicate it.
func (w *Workspace) RemoveInboxItem(itemID string) {
	for index, item := range w.InboxItems {
		if item.ID != itemID {
			continue
		}
		w.InboxItems = append(w.InboxItems[:index], w.InboxItems[index+1:]...)
		if item.RequestID != "" {
			if record, ok := w.InboxRequests[item.RequestID]; ok {
				record.State = capture.StateRemoved
				w.InboxRequests[item.RequestID] = record
			}
		}
		return
	}
}

// SetInboxPendingTransfer stores or clears the durable transfer journal for
// one Inbox item without changing its active/filed state.
func (w *Workspace) SetInboxPendingTransfer(itemID string, pending *capture.PendingTransfer) bool {
	for index := range w.InboxItems {
		if w.InboxItems[index].ID != itemID {
			continue
		}
		w.InboxItems[index].PendingTransfer = pending
		return true
	}
	return false
}

// AddInboxCopy records one committed Copy destination on an active Inbox
// capture. It never marks the capture filed.
func (w *Workspace) AddInboxCopy(itemID string, record capture.TransferRecord) bool {
	for index := range w.InboxItems {
		if w.InboxItems[index].ID != itemID {
			continue
		}
		for _, existing := range w.InboxItems[index].Copies {
			if existing.ID == record.ID {
				return true
			}
		}
		w.InboxItems[index].Copies = append(w.InboxItems[index].Copies, record)
		w.InboxItems[index].PendingTransfer = nil
		return true
	}
	return false
}

func (w *Workspace) ActiveInbox() []capture.Item {
	var result []capture.Item
	for _, item := range w.InboxItems {
		if !item.IsFiled() {
			result = append(result, item)
		}
	}
	sort.SliceStable(result, func(i, j int) bool {
		return result[i].CapturedAt.After(result[j].CapturedAt.Time)
	})
	return result
}

func (w *Workspace) FiledInbox() []capture.Item {
	var result []capture.Item
	for _, item := range w.InboxItems {
		if item.IsFiled() {
			result = append(result, item)
		}
	}
	sort.SliceStable(result, func(i, j int) bool {
		left, right := result[i].FiledAt, result[j].FiledAt
		if left == nil || right == nil {
			return left != nil
		}
		return left.After(right.Time)
	})
	return result
}

func (w *Workspace) InboxItem(id string) (capture.Item, bool) {
	for _, item := range w.InboxItems {
		if item.ID == id {
			return item, true
		}
	}
	return capture.Item{}, false
}

// ExistingCapture resolves a repeat-safe request ID before any file work.
func (w *Workspace) ExistingCapture(request capture.Request) (capture.Outcome, bool) {
	if request.RequestID == "" {
		return capture.Outcome{}, false
	}
	record, ok := w.InboxRequests[request.RequestID]
	if !ok {
		return capture.Outcome{}, false
	}
	if record.Payload != request.CanonicalPayload() {
		return capture.Outcome{
			Item:    w.placeholderItem(request, time.Now()),
			Created: false,
			State:   record.State,
			Message: capture.ErrRequestReused.Error(),
		}, true
	}
	if item, ok := w.InboxItem(record.ItemID); ok {
		return capture.Outcome{Item: item, Created: false, State: record.State, Message: stateMessage(record.State)}, true
	}
	return capture.Outcome{
		Item:    w.placeholderItem(request, time.Now()),
		Created: false,
		State:   record.State,
		Message: "That capture is no longer in the active Inbox.",
	}, true
}

// ExistingStaged resolves a redelivered staged token after its manifest was
// removed. The receipt survives filing and removal.
func (w *Workspace) ExistingStaged(token string) (capture.Outcome, bool) {
	normalized := strings.ToLower(strings.TrimSpace(token))
	itemID, ok := w.StagedCaptures[normalized]
	if !ok {
		return capture.Outcome{}, false
	}
	if item, ok := w.InboxItem(itemID); ok {
		state := capture.StateActive
		if item.IsFiled() {
			state = capture.StateFiled
		}
		return capture.Outcome{Item: item, Created: false, State: state, Message: stateMessage(state)}, true
	}
	return capture.Outcome{
		Item:    capture.Item{Title: "Inbox capture"},
		Created: false,
		State:   capture.StateRemoved,
		Message: "That capture was removed.",
	}, true
}

func (w *Workspace) AddPending(pending PendingCapture) {
	w.RemovePending(pending.ID)
	w.PendingCaptures = append(w.PendingCaptures, pending)
}

func (w *Workspace) PendingCapture(id string) (PendingCapture, bool) {
	for _, pending := range w.PendingCaptures {
		if pending.ID == id {
			return pending, true
		}
	}
	return PendingCapture{}, false
}

func (w *Workspace) PendingCaptureList() []PendingCapture {
	return append([]PendingCapture(nil), w.PendingCaptures...)
}

// ReservedRequestIDs reports interrupted request receipts that have no Inbox
// row. They are shown as recoverable work so they cannot hide silently.
func (w *Workspace) ReservedRequestIDs() []string {
	var ids []string
	for id, record := range w.InboxRequests {
		if record.State == capture.StateReserved && record.ItemID == "" {
			ids = append(ids, id)
		}
	}
	sort.Strings(ids)
	return ids
}

// RemoveRequest releases one reservation or stale receipt.
func (w *Workspace) RemoveRequest(id string) {
	delete(w.InboxRequests, id)
}

func (w *Workspace) RemovePending(id string) {
	for index, pending := range w.PendingCaptures {
		if pending.ID == id {
			w.PendingCaptures = append(w.PendingCaptures[:index], w.PendingCaptures[index+1:]...)
			return
		}
	}
}

// MergeLinkage imports history repeat-safely and preserves hotkey preferences.
func (w *Workspace) MergeLinkage(snapshot linkage.Snapshot) int {
	before := len(w.LinkageEntries)
	w.LinkageEntries = linkage.Merge(snapshot.Entries, w.LinkageEntries)
	added := len(w.LinkageEntries) - before
	if snapshot.ActionHotkey != nil {
		w.LinkageActionHotkey = snapshot.ActionHotkey
	}
	if snapshot.HistoryHotkey != nil {
		w.LinkageHistoryHotkey = snapshot.HistoryHotkey
	}
	if snapshot.LaunchAtLogin != nil {
		w.LinkageLaunchAtLogin = snapshot.LaunchAtLogin
	}
	return added
}

func stateMessage(state capture.RequestState) string {
	switch state {
	case capture.StateFiled:
		return "That capture was already filed."
	case capture.StateRemoved:
		return "That capture was removed."
	case capture.StateReserved:
		return "This capture is already being confirmed."
	default:
		return "That capture already exists."
	}
}

func (w *Workspace) placeholderItem(request capture.Request, now time.Time) capture.Item {
	item := capture.Item{
		Title:              request.EffectiveTitle(),
		Origin:             request.Origin,
		RawLink:            request.RawLink,
		Body:               request.Body,
		SourceURL:          request.SourceURL,
		RequestID:          request.RequestID,
		CapturedAt:         linkage.Time{Time: now.UTC()},
		ReferenceAvailable: true,
	}
	if item.Title == "" {
		item.Title = strings.TrimSpace(request.Title)
	}
	if item.Title == "" {
		item.Title = "Inbox capture"
	}
	if request.Link != nil {
		item.Reference = &request.Link.Reference
		item.ReferenceAvailable = request.Link.Available
		item.ReferenceProblem = request.Link.Problem
	}
	return item
}

package automation

import (
	"encoding/json"
	"sort"
	"strings"
	"time"
)

// Ledger is the durable automation state: tracked runs, acknowledged rule and
// script revisions, and ids of already-dispatched observed changes. A host
// embeds it in the terminal workspace state so relaunch restores indicators,
// movement guards and acknowledgment state.
type Ledger struct {
	Runs             []Run             `json:"automationRuns,omitempty"`
	Acknowledgment   Acknowledgment    `json:"automationAcknowledgment,omitempty"`
	DispatchedEvents map[string]string `json:"dispatchedEvents,omitempty"`
}

func NewLedger() *Ledger { return &Ledger{DispatchedEvents: map[string]string{}} }

const maxStoredRuns = 200

func (l *Ledger) AppendRuns(runs ...Run) {
	if l == nil {
		return
	}
	l.Runs = append(l.Runs, runs...)
	toDrop := len(l.Runs) - maxStoredRuns
	if toDrop <= 0 {
		return
	}
	// Only completed history is disposable. Active runs still control
	// duplicate suppression, status polling and movement guards.
	kept := make([]Run, 0, maxStoredRuns)
	for _, run := range l.Runs {
		if toDrop > 0 && !run.Active() {
			toDrop--
			continue
		}
		kept = append(kept, run)
	}
	l.Runs = kept
}

func (l *Ledger) CompleteRun(id string) bool {
	if l == nil || id == "" {
		return false
	}
	for index := range l.Runs {
		if l.Runs[index].ID == id {
			l.Runs[index].State = RunComplete
			l.Runs[index].FinishedAt = timePointer(time.Now())
			return true
		}
	}
	return false
}

// SettleThread clears active tracking for a thread when T3 reports a terminal
// status. The thread itself keeps running; only Crow's tracking ends.
func (l *Ledger) SettleThread(threadID, status, link string) bool {
	if l == nil {
		return false
	}
	changed := false
	now := time.Now()
	for index := range l.Runs {
		run := &l.Runs[index]
		if run.ThreadID != threadID || !run.Active() {
			continue
		}
		run.State = RunComplete
		run.FinishedAt = &now
		if status != "" {
			run.ThreadStatus = status
		}
		if link != "" {
			run.ThreadLink = link
		}
		if run.Message == "" {
			run.Message = "T3 thread " + defaultStatus(status) + "."
		}
		changed = true
	}
	return changed
}

func (l *Ledger) UpdateThread(threadID, status, link string) bool {
	if l == nil {
		return false
	}
	changed := false
	for index := range l.Runs {
		run := &l.Runs[index]
		if run.ThreadID != threadID || !run.Active() {
			continue
		}
		if status != "" && run.ThreadStatus != status {
			run.ThreadStatus = status
			changed = true
		}
		if link != "" && run.ThreadLink != link {
			run.ThreadLink = link
			changed = true
		}
	}
	return changed
}

func (l *Ledger) MarkThreadUnknown(threadID string) bool {
	return l.UpdateThread(threadID, "unknown", "")
}

func (l *Ledger) RunsForCard(cardKey string) []Run {
	if l == nil {
		return nil
	}
	var runs []Run
	for _, run := range l.Runs {
		if run.CardKey == cardKey {
			runs = append(runs, run)
		}
	}
	return runs
}

func (l *Ledger) HasActiveAutomation(cardKey string) bool {
	if l == nil {
		return false
	}
	for _, run := range l.Runs {
		if run.CardKey == cardKey && run.BlocksMovement() {
			return true
		}
	}
	return false
}

func (l *Ledger) HasActiveManual(cardKey string) bool {
	if l == nil {
		return false
	}
	for _, run := range l.Runs {
		if run.CardKey == cardKey && run.IsManual() && run.Active() {
			return true
		}
	}
	return false
}

// AttachedRuns returns active runs that can safely display on this card/task.
// A manual board run attaches only while both the captured task title and the
// whole-board revision still match, so an external edit cannot move the
// indicator onto a different task, even one with identical text.
func (l *Ledger) AttachedRuns(cardKey, itemTitle, cardRevision string) []Run {
	if l == nil {
		return nil
	}
	var runs []Run
	for _, run := range l.Runs {
		if run.CardKey != cardKey || !run.Active() {
			continue
		}
		if run.IsManual() && strings.HasPrefix(cardKey, "board:") {
			if run.CardTitle == "" || run.CardRevision == "" || itemTitle == "" || cardRevision == "" {
				continue
			}
			if run.CardTitle != itemTitle || run.CardRevision != cardRevision {
				continue
			}
		}
		runs = append(runs, run)
	}
	return runs
}

// CompleteManualRuns stops tracking manual runs matching the predicate without
// touching configured rule runs or the T3 thread.
func (l *Ledger) CompleteManualRuns(predicate func(Run) bool) int {
	if l == nil {
		return 0
	}
	count := 0
	now := time.Now()
	for index := range l.Runs {
		run := &l.Runs[index]
		if !run.IsManual() || !run.Active() {
			continue
		}
		if predicate != nil && !predicate(*run) {
			continue
		}
		run.State = RunComplete
		run.FinishedAt = &now
		count++
	}
	return count
}

func (l *Ledger) CompleteManual(cardKey string) int {
	return l.CompleteManualRuns(func(run Run) bool { return run.CardKey == cardKey })
}

// ClaimEvent records one observed change id and reports whether dispatch should
// proceed. Repeated notifications for the same observed change are suppressed
// even across relaunch.
func (l *Ledger) ClaimEvent(eventID string, now time.Time) bool {
	if l == nil || eventID == "" {
		return true
	}
	if l.DispatchedEvents == nil {
		l.DispatchedEvents = map[string]string{}
	}
	if _, seen := l.DispatchedEvents[eventID]; seen {
		return false
	}
	if now.IsZero() {
		now = time.Now()
	}
	l.DispatchedEvents[eventID] = now.UTC().Format(time.RFC3339Nano)
	l.pruneDispatchedEvents()
	return true
}

const maxDispatchedEvents = 500

// pruneDispatchedEvents keeps the remembered event ids bounded so a feedback
// loop cannot grow the workspace without limit. The newest observations win.
func (l *Ledger) pruneDispatchedEvents() {
	if l == nil || len(l.DispatchedEvents) <= maxDispatchedEvents {
		return
	}
	type entry struct {
		key string
		at  time.Time
	}
	entries := make([]entry, 0, len(l.DispatchedEvents))
	for key, value := range l.DispatchedEvents {
		at, err := time.Parse(time.RFC3339Nano, value)
		if err != nil {
			at = time.Time{}
		}
		entries = append(entries, entry{key: key, at: at})
	}
	sort.Slice(entries, func(i, j int) bool {
		if entries[i].at.Equal(entries[j].at) {
			return entries[i].key < entries[j].key
		}
		return entries[i].at.Before(entries[j].at)
	})
	for index := 0; index < len(entries)-maxDispatchedEvents; index++ {
		delete(l.DispatchedEvents, entries[index].key)
	}
}

func (l *Ledger) EventClaimed(eventID string) bool {
	if l == nil || eventID == "" {
		return false
	}
	_, seen := l.DispatchedEvents[eventID]
	return seen
}

func DecodeLedger(data []byte) (*Ledger, error) {
	var ledger Ledger
	if err := json.Unmarshal(data, &ledger); err != nil {
		return nil, err
	}
	if ledger.DispatchedEvents == nil {
		ledger.DispatchedEvents = map[string]string{}
	}
	if ledger.Acknowledgment.ScriptRevisions == nil {
		ledger.Acknowledgment.ScriptRevisions = map[string]string{}
	}
	ledger.pruneDispatchedEvents()
	return &ledger, nil
}

func defaultStatus(status string) string {
	if strings.TrimSpace(status) == "" {
		return "settled"
	}
	return status
}

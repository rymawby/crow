package agents

import (
	"encoding/json"
	"errors"
	"fmt"
	"sort"
	"time"
)

// DraftContentVersion is the on-disk version for one recovered unsaved agent
// draft. Bump it only for an incompatible change; unknown versions are refused
// rather than guessed at.
const DraftContentVersion = 1

// DraftReview preserves a Review changes proposal across restart. The merge is
// recomputed against the recovered draft when the proposal is applied.
type DraftReview struct {
	Base     string `json:"base"`
	Proposed string `json:"proposed"`
}

// DraftContent is the Crow-owned sidecar for one unsaved agent draft. It stays
// outside the workspace document so a large draft body does not duplicate the
// project metadata that the revision-checked workspace save protects.
type DraftContent struct {
	Version   int            `json:"version"`
	Base      string         `json:"base"`
	AgentBase string         `json:"agentBase"`
	Revision  string         `json:"revision"`
	Draft     string         `json:"draft"`
	Undo      string         `json:"undo,omitempty"`
	Mode      EditMode       `json:"mode"`
	Review    *DraftReview   `json:"review,omitempty"`
	Conflicts []EditConflict `json:"conflicts,omitempty"`
}

// DraftRecord connects a card or board task to its Crow-owned sidecar and the
// original target it was captured from. It never holds note content itself.
type DraftRecord struct {
	ID          string    `json:"id"`
	CardID      string    `json:"cardID"`
	BoardItemID *int      `json:"boardItemID,omitempty"`
	Path        string    `json:"path"`
	TargetPath  string    `json:"targetPath"`
	TargetKind  string    `json:"targetKind"`
	Title       string    `json:"title"`
	MemberID    string    `json:"memberID,omitempty"`
	UpdatedAt   time.Time `json:"updatedAt"`
}

// Target reconstructs the stable card or task identity for the draft.
func (r DraftRecord) Target() Target {
	return Target{CardID: r.CardID, ItemID: cloneInt(r.BoardItemID)}
}

// Key is the stable identity used by palette rows and recovery dispatch.
func (r DraftRecord) Key() string { return r.Target().Key() }

// EncodeDraftContent serializes one draft sidecar deterministically enough for
// equality checks and writes.
func EncodeDraftContent(content DraftContent) ([]byte, error) {
	content.Version = DraftContentVersion
	if content.Mode == "" {
		content.Mode = EditDirect
	}
	data, err := json.MarshalIndent(content, "", "  ")
	if err != nil {
		return nil, err
	}
	return append(data, '\n'), nil
}

// DecodeDraftContent refuses missing or future versions so an older Crow never
// silently drops unknown recovery state.
func DecodeDraftContent(data []byte) (DraftContent, error) {
	var content DraftContent
	if err := json.Unmarshal(data, &content); err != nil {
		return DraftContent{}, fmt.Errorf("decode agent draft: %w", err)
	}
	if content.Version != DraftContentVersion {
		return DraftContent{}, errors.New("unsupported agent draft content version")
	}
	if content.Mode == "" {
		content.Mode = EditDirect
	}
	return content, nil
}

// Draft returns a copy of the durable draft for a target.
func (s *State) Draft(target Target) *DraftRecord {
	if s == nil || s.Targets == nil {
		return nil
	}
	state, ok := s.Targets[target.Key()]
	if !ok || state == nil || state.Draft == nil {
		return nil
	}
	record := *state.Draft
	record.BoardItemID = cloneInt(record.BoardItemID)
	return &record
}

// SetDraft records the sidecar and identity for a target. The caller owns the
// sidecar file; this method only stores durable metadata.
func (s *State) SetDraft(target Target, record DraftRecord) DraftRecord {
	if record.ID == "" {
		record.ID = NewID()
	}
	if record.UpdatedAt.IsZero() {
		record.UpdatedAt = s.now()
	}
	record.CardID = target.CardID
	record.BoardItemID = cloneInt(target.ItemID)
	state := s.target(target)
	stored := record
	stored.BoardItemID = cloneInt(record.BoardItemID)
	state.Draft = &stored
	return record
}

// ClearDraft removes one target's durable draft metadata. The sidecar is owned
// by the host, which removes it only after this change is persisted.
func (s *State) ClearDraft(target Target) bool {
	if s == nil || s.Targets == nil {
		return false
	}
	state, ok := s.Targets[target.Key()]
	if !ok || state == nil || state.Draft == nil {
		return false
	}
	state.Draft = nil
	return true
}

// Drafts lists durable drafts in stable target order so palette rows and
// startup notices do not depend on map iteration.
func (s *State) Drafts() []DraftRecord {
	if s == nil || s.Targets == nil {
		return nil
	}
	keys := make([]string, 0, len(s.Targets))
	for key, state := range s.Targets {
		if state != nil && state.Draft != nil {
			keys = append(keys, key)
		}
	}
	sort.Strings(keys)
	records := make([]DraftRecord, 0, len(keys))
	for _, key := range keys {
		state := s.Targets[key]
		record := *state.Draft
		record.BoardItemID = cloneInt(record.BoardItemID)
		records = append(records, record)
	}
	return records
}

// DraftByKey finds the durable draft for a palette row identity.
func (s *State) DraftByKey(key string) *DraftRecord {
	for _, record := range s.Drafts() {
		if record.Key() == key {
			return &record
		}
	}
	return nil
}

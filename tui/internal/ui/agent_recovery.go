package ui

import (
	"encoding/hex"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	tea "charm.land/bubbletea/v2"

	"crow/tui/internal/agents"
	"crow/tui/internal/safeio"
)

// validateAgentDrafts fails closed when a workspace record points at anything
// but a Crow-owned sidecar. Recovery must never be able to read or replace the
// original Markdown through the draft record itself.
func (m *Model) validateAgentDrafts() error {
	records := m.ws.AgentState.Drafts()
	if len(records) == 0 {
		return nil
	}
	dir, err := filepath.Abs(m.agentDraftsDir)
	if err != nil {
		return err
	}
	if err := ensureStagingDirectory(dir); err != nil {
		return fmt.Errorf("prepare agent draft folder: %w", err)
	}
	for _, record := range records {
		if !m.agentDraftPathSafe(record.Path, record.TargetPath) {
			return errors.New("workspace contains an invalid agent draft path; workspace and source files were left untouched")
		}
		path, err := filepath.Abs(record.Path)
		if err != nil {
			return err
		}
		info, err := os.Lstat(path)
		if err == nil && info.Mode()&os.ModeSymlink != 0 {
			return errors.New("workspace contains an agent draft symlink; workspace and source files were left untouched")
		}
		if err != nil && !errors.Is(err, os.ErrNotExist) {
			return fmt.Errorf("read agent draft path: %w", err)
		}
	}
	return nil
}

func (m *Model) agentDraftPathSafe(path, targetPath string) bool {
	if strings.TrimSpace(path) == "" {
		return false
	}
	dir, err := filepath.Abs(m.agentDraftsDir)
	if err != nil {
		return false
	}
	absolute, err := filepath.Abs(path)
	if err != nil {
		return false
	}
	name := filepath.Base(absolute)
	if filepath.Dir(absolute) != dir || !strings.HasPrefix(name, "agent-draft-") || filepath.Ext(name) != ".json" {
		return false
	}
	if strings.TrimSpace(targetPath) != "" {
		if filepath.Clean(targetPath) == filepath.Clean(absolute) || sameExistingFile(absolute, targetPath) {
			return false
		}
	}
	return true
}

func (m *Model) readAgentDraft(record agents.DraftRecord) (agents.DraftContent, error) {
	if !m.agentDraftPathSafe(record.Path, record.TargetPath) {
		return agents.DraftContent{}, errors.New("the draft path is not Crow-owned")
	}
	data, err := os.ReadFile(record.Path)
	if err != nil {
		return agents.DraftContent{}, err
	}
	return agents.DecodeDraftContent(data)
}

func agentRevisionString(revision safeio.Revision) string {
	return hex.EncodeToString(revision[:])
}

func agentRevisionFromString(value string) (safeio.Revision, bool) {
	var revision safeio.Revision
	data, err := hex.DecodeString(strings.TrimSpace(value))
	if err != nil || len(data) != len(revision[:]) {
		return safeio.Revision{}, false
	}
	copy(revision[:], data)
	return revision, true
}

func agentRuntimeDirty(runtime *agentRuntime) bool {
	if runtime == nil {
		return false
	}
	return runtime.draft != runtime.fileBase || runtime.undo != "" || runtime.review != nil || len(runtime.conflicts) > 0
}

// persistAgentDraft writes the current unsaved state to a Crow-owned sidecar
// and records it in the revision-checked workspace. A clean draft clears the
// record instead. Neither path writes the original Markdown.
func (m *Model) persistAgentDraft(runtime *agentRuntime) error {
	if runtime == nil || strings.TrimSpace(runtime.spec.Path) == "" || runtime.spec.Target.CardID == "" {
		return nil
	}
	target := runtime.spec.Target
	if !agentRuntimeDirty(runtime) {
		if m.ws.AgentState.Draft(target) != nil && !m.clearAgentDraftRecord(target) {
			runtime.status = "The draft is clean but its recovery record could not be cleared."
			return errors.New("the recovery record could not be cleared")
		}
		return nil
	}
	content := agents.DraftContent{
		Base:      runtime.fileBase,
		AgentBase: runtime.agentBase,
		Revision:  agentRevisionString(runtime.spec.Revision),
		Draft:     runtime.draft,
		Undo:      runtime.undo,
		Mode:      runtime.mode,
		Conflicts: append([]agents.EditConflict(nil), runtime.conflicts...),
	}
	if runtime.review != nil {
		content.Review = &agents.DraftReview{Base: runtime.review.Base, Proposed: runtime.review.Proposed}
	}
	data, err := agents.EncodeDraftContent(content)
	if err != nil {
		runtime.status = "The unsaved draft could not be serialized for recovery: " + err.Error()
		return err
	}
	generation := agents.NewID()
	record := agents.DraftRecord{ID: generation}
	previous := m.ws.AgentState.Draft(target)
	if previous != nil {
		record = *previous
	}
	record.Path = filepath.Join(m.agentDraftsDir, "agent-draft-"+generation+".json")
	record.TargetPath = runtime.spec.Path
	record.TargetKind = runtime.spec.Kind
	record.Title = runtime.spec.Title
	record.MemberID = runtime.spec.MemberID
	record.UpdatedAt = m.now()
	if err := ensureStagingDirectory(m.agentDraftsDir); err != nil {
		runtime.status = "The unsaved draft could not be recorded: " + err.Error()
		return err
	}
	if err := writeStagedFile(record.Path, data, 0o600); err != nil {
		runtime.status = "The unsaved draft could not be recorded: " + err.Error()
		return err
	}
	m.ws.AgentState.SetDraft(target, record)
	if !m.saveWorkspace() {
		if previous == nil {
			m.ws.AgentState.ClearDraft(target)
		} else {
			m.ws.AgentState.SetDraft(target, *previous)
		}
		_ = os.Remove(record.Path)
		runtime.status = "The latest draft was kept only in this session because the recovery record could not be saved."
		return errors.New("the recovery record could not be saved")
	}
	if previous != nil && m.agentDraftPathSafe(previous.Path, previous.TargetPath) {
		_ = os.Remove(previous.Path)
	}
	return nil
}

// clearAgentDraftRecord removes the durable metadata only after the workspace
// save succeeds, then removes the sidecar. A failed workspace save leaves the
// sidecar available for the next load instead of losing the unsaved text.
func (m *Model) clearAgentDraftRecord(target agents.Target) bool {
	record := m.ws.AgentState.Draft(target)
	if record == nil {
		return true
	}
	m.ws.AgentState.ClearDraft(target)
	if !m.saveWorkspace() {
		m.ws.AgentState.SetDraft(target, *record)
		return false
	}
	if !m.agentDraftPathSafe(record.Path, record.TargetPath) {
		m.setMessage("The recovery record was cleared but its unsafe sidecar path was not removed.", true)
		return true
	}
	if err := os.Remove(record.Path); err != nil && !errors.Is(err, os.ErrNotExist) {
		m.setMessage("The recovery record was cleared but its sidecar could not be removed: "+err.Error(), true)
	}
	return true
}

func (m *Model) requestDiscardAgentDraft(target agents.Target) {
	if m.ws.AgentState.Draft(target) == nil {
		m.setMessage("There is no unsaved agent draft for this card.", false)
		return
	}
	itemID := target.ItemID
	pending := agents.Target{CardID: target.CardID, ItemID: nil}
	if itemID != nil {
		value := *itemID
		pending.ItemID = &value
	}
	m.pendingAgentDiscard = &pending
	m.confirm = &confirmState{
		title:  "Discard unsaved agent draft",
		body:   "Discard the recovered agent draft? The original Markdown is not changed and no provider is started.",
		action: "discard-agent-draft",
	}
	m.mode = ModeConfirm
}

func (m *Model) discardAgentDraft(target agents.Target) bool {
	if m.ws.AgentState.Draft(target) == nil {
		m.pendingAgentDiscard = nil
		m.setMessage("There is no unsaved agent draft for this card.", false)
		return false
	}
	if !m.clearAgentDraftRecord(target) {
		m.pendingAgentDiscard = nil
		return false
	}
	for _, runtime := range m.agentRuntimes {
		if runtime != nil && runtime.spec.Target.Key() == target.Key() {
			resetAgentDraft(runtime)
			runtime.status = "Discarded the unsaved agent draft. The source was not changed."
		}
	}
	if m.agent != nil && m.agent.spec.Target.Key() == target.Key() {
		if m.agent.recovered && (m.agent.host == nil || !m.agent.host.State().Live()) {
			m.cleanupRecoveredStaging(m.agent)
			m.detachAgent()
		} else {
			resetAgentDraft(m.agent)
			m.agent.status = "Discarded the unsaved agent draft. The source was not changed."
			m.mode = ModeAgent
		}
	}
	m.pendingAgentDiscard = nil
	m.setMessage("Discarded the unsaved agent draft. The source Markdown was not changed.", false)
	return true
}

func resetAgentDraft(runtime *agentRuntime) {
	runtime.draft = runtime.fileBase
	runtime.agentBase = runtime.fileBase
	runtime.undo = ""
	runtime.review = nil
	runtime.conflicts = nil
	if runtime.draftPath != "" {
		_ = writeStagedFile(runtime.draftPath, []byte(runtime.draft), 0o600)
	}
}

// cleanupRecoveredStaging removes only the provider-free recovery working
// directory. A live provider's staging directory is never deleted.
func (m *Model) cleanupRecoveredStaging(runtime *agentRuntime) {
	if runtime == nil || !runtime.recovered || runtime.stagingDir == "" {
		return
	}
	if runtime.host != nil && runtime.host.State().Live() {
		return
	}
	dir := filepath.Clean(runtime.stagingDir)
	root := filepath.Clean(m.agentStagingRoot)
	relative, err := filepath.Rel(root, dir)
	if err != nil || relative == "." || strings.HasPrefix(relative, "..") || !strings.HasPrefix(filepath.Base(dir), "recovered-") {
		return
	}
	_ = os.RemoveAll(dir)
	runtime.stagingDir = ""
	runtime.draftPath = ""
}

// openRecoveredAgent opens the Crow-owned draft without a provider. Save,
// Undo, Review, conflict display and explicit discard stay available; a
// provider starts only through the existing explicit retry action.
func (m *Model) openRecoveredAgent(key string) tea.Cmd {
	record := m.ws.AgentState.DraftByKey(key)
	if record == nil {
		m.setMessage("That agent draft is no longer recorded.", false)
		return nil
	}
	content, err := m.readAgentDraft(*record)
	if err != nil {
		m.setMessage("The recovered agent draft could not be read: "+err.Error(), true)
		return nil
	}
	target := record.Target()
	revision, revisionOK := agentRevisionFromString(content.Revision)
	title := record.Title
	if strings.TrimSpace(title) == "" {
		title = titleFor(record.TargetPath)
	}
	spec := agentSpec{
		Target:   target,
		Title:    title,
		Kind:     record.TargetKind,
		Path:     record.TargetPath,
		MemberID: record.MemberID,
		Base:     content.Base,
		Revision: revision,
	}
	if record.BoardItemID != nil {
		spec.BoardItemID = *record.BoardItemID
	}
	session := agents.SessionRecord{
		ID:          "recovered-" + record.ID,
		CardID:      target.CardID,
		BoardItemID: cloneBoardItemID(target.ItemID),
		Provider:    m.agentDefaultProvider,
		Title:       title,
		Status:      agents.SessionIdle,
		EditMode:    content.Mode,
	}
	if session.Provider == "" {
		session.Provider = agents.ProviderCodex
	}
	if active := m.ws.AgentState.ActiveSession(target); active != nil {
		session = *active
		session.EditMode = content.Mode
	}
	agentBase := content.AgentBase
	if agentBase == "" {
		agentBase = content.Base
	}
	mode := content.Mode
	if mode == "" {
		mode = agents.EditDirect
	}
	runtime := &agentRuntime{
		spec:      spec,
		record:    session,
		draft:     content.Draft,
		fileBase:  content.Base,
		agentBase: agentBase,
		undo:      content.Undo,
		mode:      mode,
		conflicts: append([]agents.EditConflict(nil), content.Conflicts...),
		delivered: map[string]bool{},
		focus:     agentFocusDraft,
		recovered: true,
	}
	if content.Review != nil {
		runtime.review = agents.NewReview(content.Review.Base, content.Review.Proposed, content.Draft)
	}
	dir := filepath.Join(m.agentStagingRoot, "recovered-"+record.ID)
	if err := ensureStagingDirectory(dir); err == nil {
		runtime.stagingDir = dir
		runtime.draftPath = filepath.Join(dir, "draft.md")
		if err := writeStagedFile(runtime.draftPath, []byte(runtime.draft), 0o600); err != nil {
			runtime.status = "The recovered draft could not prepare an editor copy: " + err.Error()
		}
	}
	if runtime.status == "" {
		runtime.status = m.agentRecoveryStatus(runtime, revisionOK)
	}
	m.agent = runtime
	m.mode = ModeAgent
	return nil
}

func cloneBoardItemID(value *int) *int {
	if value == nil {
		return nil
	}
	copyValue := *value
	return &copyValue
}

func (m *Model) agentRecoveryStatus(runtime *agentRuntime, revisionOK bool) string {
	status := "Recovered unsaved draft · provider not started · ctrl+s saves · ctrl+d discards."
	if runtime.review != nil {
		status = fmt.Sprintf("Recovered review · %d change(s) · ctrl+y apply · ctrl+x reject · provider not started.", runtime.review.Result.AppliedCount)
	}
	if len(runtime.conflicts) > 0 {
		status += fmt.Sprintf(" %d conflict(s) kept for review.", len(runtime.conflicts))
	}
	snapshot, err := safeio.Read(runtime.spec.Path)
	if err != nil {
		return status + " The target could not be read; saving is blocked."
	}
	if !revisionOK {
		return status + " The saved revision metadata is unavailable; saving is blocked."
	}
	if snapshot.Revision != runtime.spec.Revision {
		return status + " The file changed on disk since the draft baseline; saving is blocked."
	}
	return status
}

// hydrateAgentDraft seeds an explicitly reopened provider from the recovered
// draft. It is never called during model construction, so relaunch starts no
// process and writes no original Markdown.
func (m *Model) hydrateAgentDraft(runtime *agentRuntime, spec agentSpec) {
	record := m.ws.AgentState.Draft(spec.Target)
	if record == nil {
		return
	}
	if filepath.Clean(record.TargetPath) != filepath.Clean(spec.Path) || record.TargetKind != spec.Kind {
		return
	}
	content, err := m.readAgentDraft(*record)
	if err != nil {
		m.setMessage("The unsaved agent draft could not be restored: "+err.Error(), true)
		return
	}
	revision, revisionOK := agentRevisionFromString(content.Revision)
	runtime.draft = content.Draft
	runtime.fileBase = content.Base
	runtime.agentBase = content.AgentBase
	if runtime.agentBase == "" {
		runtime.agentBase = content.Base
	}
	runtime.undo = content.Undo
	runtime.mode = content.Mode
	if runtime.mode == "" {
		runtime.mode = agents.EditDirect
	}
	runtime.conflicts = append([]agents.EditConflict(nil), content.Conflicts...)
	runtime.record.EditMode = runtime.mode
	runtime.spec.Base = content.Base
	if revisionOK {
		runtime.spec.Revision = revision
	} else {
		runtime.spec.Revision = safeio.Revision{}
		m.setMessage("The unsaved agent draft revision metadata is unavailable; saving is blocked.", true)
	}
	runtime.review = nil
	if content.Review != nil {
		runtime.review = agents.NewReview(content.Review.Base, content.Review.Proposed, content.Draft)
	}
}

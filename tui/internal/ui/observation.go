package ui

import (
	"fmt"
	"strings"
	"time"

	tea "charm.land/bubbletea/v2"

	"crow/tui/internal/automation"
	"crow/tui/internal/display"
	"crow/tui/internal/host"
	"crow/tui/internal/observation"
	"crow/tui/internal/workspace"
)

type observationTickMsg struct{}

type observationScanMsg struct {
	scan observation.Scan
	err  error
}

type observationDispatchMsg struct {
	outcome host.ObservationOutcome
	err     error
}

const observationDefaultInterval = time.Second

// observationInterval backs off slightly for large workspaces so periodic
// scans stay cheap. The scan itself runs off the UI goroutine.
func (m *Model) observationInterval() time.Duration {
	if len(m.ws.Files)+len(m.ws.OpenBoards) > 100 {
		return 3 * time.Second
	}
	return observationDefaultInterval
}

func (m *Model) observationTickCmd() tea.Cmd {
	if m.observationTicking {
		return nil
	}
	m.observationTicking = true
	return tea.Tick(m.observationInterval(), func(time.Time) tea.Msg { return observationTickMsg{} })
}

func (m *Model) observationDebounce() time.Duration {
	if m.observationDebounceValue > 0 {
		return m.observationDebounceValue
	}
	return 300 * time.Millisecond
}

func (m *Model) observationCoordinator() *observation.Coordinator {
	if m.observer == nil {
		m.observer = observation.NewCoordinator()
	}
	if m.observer.Debounce != m.observationDebounce() {
		m.observer.Debounce = m.observationDebounce()
	}
	return m.observer
}

func (m *Model) observationScanNow() (observation.Scan, error) {
	h, err := m.automationHost()
	if err != nil {
		return observation.Scan{}, err
	}
	return h.ScanObservation()
}

func (m *Model) observationScanCmd() tea.Cmd {
	if m.observationScanning {
		return nil
	}
	m.observationScanning = true
	return func() tea.Msg {
		scan, err := m.observationScanNow()
		return observationScanMsg{scan: scan, err: err}
	}
}

// applyObservation folds one completed scan on the UI goroutine. Parsing and
// file reads already happened in the scan command. Safe projections refresh
// first; automation dispatch is a separate command so a script cannot block
// navigation.
func (m *Model) applyObservation(scan observation.Scan) (cmd tea.Cmd) {
	var activeReloadCmd tea.Cmd
	defer func() {
		if cmd != nil && activeReloadCmd != nil {
			cmd = tea.Batch(cmd, activeReloadCmd)
		} else if cmd == nil {
			cmd = activeReloadCmd
		}
		if m.inboxAttrDirty && (m.screen == ScreenInbox || (m.detail != nil && m.detail.kind == "inbox")) {
			cmd = tea.Batch(cmd, m.inboxAttributionCmd())
		}
	}()
	coordinator := m.observationCoordinator()
	outcome := coordinator.Observe(scan, m.now())
	if outcome.Baselined {
		return nil
	}
	if outcome.WorkspaceChanged {
		m.workspaceReloadPending = true
	}
	if m.workspaceReloadPending && m.canApplyObservationReload() {
		m.reloadObservedWorkspace()
	}
	// Decide ownership before refreshing projections: the refresh advances
	// the displayed revision to the scan's revision.
	changes := m.ownedObservationChanges(outcome.Changes)
	if len(outcome.ChangedPaths) > 0 {
		activeReloadCmd = m.refreshObservedPaths(outcome.ChangedPaths)
	}
	m.observationSuppressed = len(outcome.Suppressed)
	if len(outcome.Suppressed) > 0 && len(changes) == 0 && m.canSetObservationMessage() {
		m.setMessage("External change needs attention: "+display.SanitizeLine(outcome.Suppressed[0].Reason), true)
	}
	if len(changes) == 0 {
		return nil
	}
	if m.canSetObservationMessage() {
		added, removed, edited := 0, 0, 0
		for _, change := range changes {
			switch change.Kind {
			case observation.Added:
				added++
			case observation.Removed:
				removed++
			case observation.Edited:
				edited++
			}
		}
		m.setMessage(fmt.Sprintf("External change observed: %d added, %d removed, %d edited.", added, removed, edited), false)
	}
	return m.dispatchObservationCmd(changes)
}

func (m *Model) dispatchObservationCmd(changes []observation.Change) tea.Cmd {
	h, err := m.automationHost()
	if err != nil {
		m.setMessage("External change could not be dispatched: "+err.Error(), true)
		return nil
	}
	snapshot := append([]observation.Change(nil), changes...)
	return func() tea.Msg {
		outcome, err := h.DispatchObserved(snapshot)
		return observationDispatchMsg{outcome: outcome, err: err}
	}
}

func (m *Model) finishObservationDispatch(msg observationDispatchMsg) tea.Cmd {
	if msg.err != nil {
		m.setMessage("External change could not be dispatched: "+msg.err.Error(), true)
		return nil
	}
	if len(msg.outcome.Runs) > 0 || msg.outcome.Duplicates > 0 || len(msg.outcome.AlreadyCommitted) > 0 {
		if m.canApplyObservationReload() {
			m.reloadObservedWorkspace()
		} else {
			m.workspaceReloadPending = true
		}
	}
	parts := make([]string, 0, 3)
	ran, skipped, failed := 0, 0, 0
	for _, run := range msg.outcome.Runs {
		switch run.State {
		case automation.RunStarted, automation.RunSucceeded:
			ran++
		case automation.RunSkipped:
			skipped++
		case automation.RunFailed:
			failed++
		}
	}
	if ran > 0 {
		parts = append(parts, fmt.Sprintf("%d automation action(s) ran", ran))
	}
	if skipped > 0 {
		parts = append(parts, fmt.Sprintf("%d skipped until the rules are acknowledged or a stale column is rebound", skipped))
	}
	if failed > 0 {
		parts = append(parts, fmt.Sprintf("%d failed", failed))
	}
	if len(msg.outcome.Deferred) > 0 {
		parts = append(parts, "destination automation deferred while the earlier task is active; use Space after completion")
	}
	if len(msg.outcome.AlreadyCommitted) > 0 {
		parts = append(parts, "a Crow filing was already committed")
	}
	if len(msg.outcome.Warnings) > 0 {
		parts = append(parts, display.SanitizeLine(msg.outcome.Warnings[0]))
	}
	if m.observationSuppressed > 0 {
		parts = append(parts, fmt.Sprintf("%d ambiguous change(s) need attention", m.observationSuppressed))
	}
	isError := failed > 0 || len(msg.outcome.Warnings) > 0 || m.observationSuppressed > 0
	m.observationSuppressed = 0
	if len(parts) == 0 {
		return nil
	}
	m.setMessage("Observed change: "+strings.Join(parts, " · ")+".", isError)
	return nil
}

// ownedObservationChanges drops changes an agent session already knows at
// that exact revision. Ordinary Crow saves and moves are adopted directly by
// the coordinator, so this must not use the displayed snapshot: a manual `r`
// must not erase a still-undispatched external change.
func (m *Model) ownedObservationChanges(changes []observation.Change) []observation.Change {
	kept := make([]observation.Change, 0, len(changes))
	for _, change := range changes {
		if m.agentOwnsRevision(change.Path, change.Revision) {
			continue
		}
		kept = append(kept, change)
	}
	return kept
}

func (m *Model) agentOwnsRevision(path, revision string) bool {
	if revision == "" {
		return false
	}
	for _, runtime := range m.agentRuntimes {
		if runtime == nil || runtime.spec.Path == "" {
			continue
		}
		if samePathish(runtime.spec.Path, path) && runtime.spec.Revision.String() == revision {
			return true
		}
	}
	return false
}

// refreshObservedPaths reloads clean projections. It leaves an open editor
// draft and any modal interaction untouched. The focused card and board task
// are restored by identity where possible.
func (m *Model) refreshObservedPaths(paths []string) tea.Cmd {
	if m.pending != nil {
		return nil
	}
	focused := ""
	if card := m.focusedCard(); card != nil && m.screen != ScreenBoard {
		focused = card.Membership.ID
	}
	boardChanged := false
	if m.board != nil {
		for _, path := range paths {
			if samePathish(m.board.path, path) {
				boardChanged = true
				break
			}
		}
	}
	detailKind, detailPath, detailScroll := "", "", 0
	if m.detail != nil && (m.detail.kind == "note" || m.detail.kind == "vault") {
		detailKind, detailPath, detailScroll = m.detail.kind, m.detail.path, m.detail.scroll
	}
	m.refresh()
	if focused != "" {
		m.selectCardByMembership(focused)
	}
	var cmd tea.Cmd
	if boardChanged {
		m.refreshObservedBoard()
	} else if m.activeBoardPath != "" {
		for _, path := range paths {
			if samePathish(path, m.activeBoardPath) {
				cmd = m.reloadActiveBoardSourceCmd()
				break
			}
		}
	}
	if detailKind != "" {
		for _, path := range paths {
			if !samePathish(detailPath, path) {
				continue
			}
			if m.openVaultNote(detailPath) && m.detail != nil {
				m.detail.scroll = detailScroll
				m.clampDetailScroll()
				m.mode = ModeDetail
			}
			break
		}
	}
	return cmd
}

// refreshObservedBoard reparses the open board without leaving the screen and
// keeps the selected task when its text and column still resolve.
func (m *Model) refreshObservedBoard() {
	if m.board == nil || m.pending != nil {
		return
	}
	columnIndex := m.board.selection.Col
	row := m.board.selection.Row
	columnTitle := ""
	columnOccurrence := 0
	if columnIndex >= 0 && columnIndex < len(m.board.board.Columns) {
		columnTitle = m.board.board.Columns[columnIndex].Title
		for index := 0; index < columnIndex; index++ {
			if m.board.board.Columns[index].Title == columnTitle {
				columnOccurrence++
			}
		}
	}
	selectedTitle := ""
	if item := m.selectedBoardItem(); item != nil {
		selectedTitle = item.Text
	}
	if err := m.reloadBoardSnapshot(m.board.path); err != nil {
		m.setMessage("Board refresh failed: "+err.Error()+". Press r to retry.", true)
		return
	}
	if selectedTitle != "" && m.restoreBoardTask(columnTitle, columnOccurrence, selectedTitle) {
		m.adjustBoardColumns()
		return
	}
	m.board.selection.Col = clamp(columnIndex, 0, max(0, len(m.board.board.Columns)-1))
	m.board.selection.Row = clamp(row, 0, max(0, len(m.selectedBoardColumn())-1))
	m.adjustBoardColumns()
}

func (m *Model) restoreBoardTask(columnTitle string, occurrence int, itemTitle string) bool {
	if m.board == nil {
		return false
	}
	seen := 0
	for index, column := range m.board.board.Columns {
		if column.Title != columnTitle {
			continue
		}
		if seen != occurrence {
			seen++
			continue
		}
		for row, card := range column.Cards {
			if card.Text == itemTitle {
				m.board.selection = position{Col: index, Row: row}
				return true
			}
		}
		return false
	}
	return false
}

func (m *Model) selectCardByMembership(id string) {
	if id == "" {
		return
	}
	workflows := m.visibleWorkflows()
	for col, workflow := range workflows {
		row := 0
		for _, card := range m.columnCards(col) {
			if card.Membership.ID == id && card.Status == workflow {
				m.selection = position{Col: col, Row: row}
				m.adjustColumns()
				return
			}
			row++
		}
	}
}

func (m *Model) canApplyObservationReload() bool {
	if m.pending != nil || m.agent != nil || m.agentDraftEdit != nil {
		return false
	}
	switch m.mode {
	case ModeNormal, ModeDetail:
		return true
	default:
		return false
	}
}

func (m *Model) canSetObservationMessage() bool {
	return m.mode == ModeNormal || m.mode == ModeDetail
}

// reloadObservedWorkspace applies a durable workspace change from another Crow
// process without changing the active screen, view, Inbox tab or selection.
func (m *Model) reloadObservedWorkspace() {
	before := map[string]bool{}
	for _, item := range m.ws.ActiveInbox() {
		before[item.ID] = true
	}
	focused := ""
	if card := m.focusedCard(); card != nil && m.screen != ScreenBoard {
		focused = card.Membership.ID
	}
	inboxID := m.selectedInboxRow().identity()
	loaded, err := workspace.Load(m.workspacePath)
	if err != nil {
		m.setMessage("Workspace refresh failed: "+err.Error(), true)
		return
	}
	m.ws = loaded
	m.refresh()
	if focused != "" {
		m.selectCardByMembership(focused)
	}
	m.restoreInboxFocus(inboxID)
	m.workspaceReloadPending = false
	added := 0
	for _, item := range m.ws.ActiveInbox() {
		if !before[item.ID] {
			added++
		}
	}
	if added > 0 && m.canSetObservationMessage() {
		m.setMessage(fmt.Sprintf("Inbox · %d new capture(s) arrived.", added), false)
	}
}

// recordObservedNote adopts the note this UI just saved so the next scan does
// not report Crow's own edit as external.
func (m *Model) recordObservedNote(path string) {
	if m.observer == nil {
		return
	}
	card := m.cardByPath(path)
	if card == nil || card.Missing {
		return
	}
	m.observer.RecordNote(observation.NoteTarget{
		Path: card.Path, CardKey: "workspace:" + card.Membership.ID,
		ColumnID: "workflow:" + string(card.Status), ColumnName: card.Status.Label(),
		Title: card.Projection.Title, Tags: append([]string(nil), card.Projection.Tags...),
		FrontMatter: automation.FrontMatter(card.Snapshot.Text),
		Revision:    card.Snapshot.Revision.String(),
	})
}

func (m *Model) recordObservedBoard() {
	if m.observer == nil || m.board == nil {
		return
	}
	m.observer.RecordBoard(host.ObservationBoardTarget(
		m.board.path, m.board.snapshot.Text, m.board.snapshot.Revision.String(),
	))
}

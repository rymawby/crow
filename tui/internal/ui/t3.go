package ui

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	tea "charm.land/bubbletea/v2"

	"crow/tui/internal/agents"
	"crow/tui/internal/automation"
	"crow/tui/internal/display"
	"crow/tui/internal/handoff"
	"crow/tui/internal/host"
	"crow/tui/internal/markdown"
	"crow/tui/internal/safeio"
	"crow/tui/internal/vaults"
	"crow/tui/internal/workspace"
)

type t3StatusTickMsg struct{}

type t3StatusMsg struct {
	result host.PollResult
	err    error
}

// t3StatusTickCmd schedules a quiet periodic poll. The poll itself runs as a
// command, so a slow CLI never blocks the active view.
func (m *Model) t3StatusTickCmd() tea.Cmd {
	if m.t3Ticking {
		return nil
	}
	m.t3Ticking = true
	return tea.Tick(5*time.Second, func(time.Time) tea.Msg { return t3StatusTickMsg{} })
}

func (m *Model) t3TrackingNeeded() bool {
	if m.ws == nil {
		return false
	}
	for _, run := range m.ws.Automation.Runs {
		if run.Active() && run.ThreadID != "" {
			return true
		}
	}
	return false
}

func (m *Model) t3StatusCmd() tea.Cmd {
	if m.t3Polling {
		return nil
	}
	m.t3Polling = true
	poller := m.t3Poller
	if poller == nil {
		poller = m.defaultT3Poller
	}
	return func() tea.Msg {
		result, err := poller()
		return t3StatusMsg{result: result, err: err}
	}
}

func (m *Model) defaultT3Poller() (host.PollResult, error) {
	h, err := m.t3Host()
	if err != nil {
		return host.PollResult{}, err
	}
	return h.RefreshThreads()
}

// finishT3Status applies a background poll on the UI goroutine. A routine
// unreachable poll stays quiet; a settled or newly unknown thread is visible.
func (m *Model) finishT3Status(msg t3StatusMsg) tea.Cmd {
	m.t3Polling = false
	var commands []tea.Cmd
	if msg.err == nil && msg.result.Changed {
		if m.canApplyObservationReload() {
			m.reloadObservedWorkspace()
		} else {
			m.workspaceReloadPending = true
		}
	}
	if msg.err == nil && (len(msg.result.Settled) > 0 || len(msg.result.Unknown) > 0) && m.canSetObservationMessage() {
		m.setMessage(fmt.Sprintf("T3 status refreshed: %d settled, %d unknown.", len(msg.result.Settled), len(msg.result.Unknown)), false)
	}
	if cmd := m.t3StatusTickCmd(); cmd != nil {
		commands = append(commands, cmd)
	}
	return tea.Batch(commands...)
}

// t3HostWithBoundaries builds the manual T3 host with injected process and
// provider boundaries so UI tests never launch a live CLI or agent.
func (m *Model) t3HostWithBoundaries(launcher automation.T3Launcher, cli *handoff.CLI) (*host.Host, error) {
	return host.Open(host.Options{
		WorkspacePath: m.workspacePath,
		Getenv:        nil,
		GOOS:          "",
		Now:           m.now,
		T3Launcher:    launcher,
		T3CLI:         cli,
	})
}

func (m *Model) t3Host() (*host.Host, error) {
	return m.t3HostWithBoundaries(nil, nil)
}

// t3ModeChoices always shows Start and Prepare draft, with actionable guidance
// when a choice is unavailable. It never starts a run.
func (m *Model) t3ModeChoices() []handoff.ModeChoice {
	h, err := m.t3Host()
	if err != nil {
		return handoff.ModeChoices(false, nil, "")
	}
	settings, err := h.Settings()
	if err != nil {
		return handoff.ModeChoices(false, nil, "")
	}
	return handoff.ModeChoices(settings.CLIAvailable, settings.Projects, settings.T3ProjectsPath)
}

func (m *Model) t3ProjectChoices(mode handoff.Mode) []handoff.ProjectChoice {
	h, err := m.t3Host()
	if err != nil {
		return nil
	}
	settings, err := h.Settings()
	if err != nil {
		return nil
	}
	return handoff.ProjectChoices(settings.Projects, mode)
}

// t3SelectionTarget resolves the originating card or board task. A linked-note
// payload never changes this identity.
func (m *Model) t3SelectionTarget() (host.ManualTarget, bool) {
	if m.screen == ScreenBoard && m.board != nil {
		item := m.selectedBoardItem()
		if item == nil || m.board.selection.Col < 0 || m.board.selection.Col >= len(m.board.board.Columns) {
			return host.ManualTarget{}, false
		}
		column := m.board.board.Columns[m.board.selection.Col]
		return host.ManualTarget{
			CardKey:      handoff.BoardKey(m.board.path, item.ID),
			ColumnID:     "board:" + m.board.path + "#" + strconv.Itoa(column.ID),
			CardTitle:    item.Text,
			CardRevision: m.board.snapshot.Revision.String(),
		}, true
	}
	card := m.focusedCard()
	if card == nil {
		return host.ManualTarget{}, false
	}
	return host.ManualTarget{
		CardKey:  "workspace:" + card.Membership.ID,
		ColumnID: "workflow:" + string(card.Status),
		// Workspace tracking is keyed by membership, but the captured revision
		// still proves the payload source has not changed before dispatch.
		CardRevision: card.Snapshot.Revision.String(),
	}, true
}

// t3PayloadSource is one authoritative read of the selected card or task. It
// separates the payload and joins identity from the tracking identity: a board
// task that links a note sends the note but tracks the originating task.
type t3PayloadSource struct {
	tracking   host.ManualTarget
	joinTarget agents.Target
	hasJoin    bool
	title      string
	text       string
	rendered   string
	revision   string
	links      []handoff.LinkChoice
	identity   string
}

// t3PendingHandoff is the explicit mode and payload selection. A project choice
// is the only step that may launch; cancelling or changing a payload clears it
// without side effects.
type t3PendingHandoff struct {
	mode      handoff.Mode
	selection handoff.PayloadSelection
	source    t3PayloadSource
}

// t3ReadPayloadSource re-reads the selected source from disk. It never writes.
func (m *Model) t3ReadPayloadSource() (t3PayloadSource, error) {
	if m.screen == ScreenBoard && m.board != nil {
		item := m.selectedBoardItem()
		if item == nil || m.board.selection.Col < 0 || m.board.selection.Col >= len(m.board.board.Columns) {
			return t3PayloadSource{}, errors.New("select a board card before handing it to T3 Code")
		}
		column := m.board.board.Columns[m.board.selection.Col]
		tracking := host.ManualTarget{
			CardKey:      handoff.BoardKey(m.board.path, item.ID),
			ColumnID:     "board:" + m.board.path + "#" + strconv.Itoa(column.ID),
			CardTitle:    item.Text,
			CardRevision: m.board.snapshot.Revision.String(),
		}
		if path, ok := m.linkedNoteForTask(item.Text); ok {
			return m.t3ReadNoteSource(path, tracking, m.agentTargetForBoardItem(*item))
		}
		snapshot, err := safeio.Read(m.board.path)
		if err != nil {
			return t3PayloadSource{}, err
		}
		block, err := markdown.TaskMarkdown(snapshot.Text, item.ID)
		if err != nil {
			return t3PayloadSource{}, err
		}
		joinTarget := m.agentTargetForBoardItem(*item)
		return t3PayloadSource{
			tracking: tracking, joinTarget: joinTarget, hasJoin: true,
			title: firstLineOfText(item.Text), text: block,
			rendered: m.t3RenderedText(block, m.board.path),
			revision: snapshot.Revision.String(),
			// A task has no file or vault identity of its own. Its link choices
			// are the authorized notes named inside the task block.
			links:    m.t3LinkedNoteLinks(block, m.board.path),
			identity: "board:" + m.board.path + "#" + strconv.Itoa(item.ID),
		}, nil
	}
	card := m.focusedCard()
	if card == nil || card.Missing {
		return t3PayloadSource{}, errors.New("select an available card before handing it to T3 Code")
	}
	tracking := host.ManualTarget{
		CardKey: "workspace:" + card.Membership.ID, ColumnID: "workflow:" + string(card.Status),
		CardRevision: card.Snapshot.Revision.String(),
	}
	return m.t3ReadNoteSource(card.Path, tracking, agents.Target{CardID: card.Membership.ID})
}

// t3ReadNoteSource reads one authorized note and builds its payload and link
// menu. Tracking may differ from the note when a linked board task is selected.
func (m *Model) t3ReadNoteSource(path string, tracking host.ManualTarget, joinTarget agents.Target) (t3PayloadSource, error) {
	snapshot, err := safeio.Read(path)
	if err != nil {
		return t3PayloadSource{}, err
	}
	projection := markdown.Parse(snapshot.Text, filepath.Base(path))
	title := strings.TrimSpace(projection.Title)
	if title == "" {
		title = titleFor(path)
	}
	input := handoff.LinkInput{
		FileURL: agents.FileURL(path), FileLabel: "Source file",
	}
	if projection.SourceURL != nil {
		input.SourceURL = projection.SourceURL.String()
	}
	if obsidian, ok := m.obsidianAppURL(path); ok {
		input.ObsidianURL = obsidian
	}
	input.LinkedNotes = m.t3LinkedNoteLinks(snapshot.Text, path)
	return t3PayloadSource{
		tracking: tracking, joinTarget: joinTarget, hasJoin: true,
		title: title, text: snapshot.Text,
		rendered: m.t3RenderedText(snapshot.Text, path),
		revision: snapshot.Revision.String(),
		links:    handoff.LinkChoices(input),
		identity: "note:" + path,
	}, nil
}

// t3RenderedText resolves only authorized wiki embeds, one level deep.
func (m *Model) t3RenderedText(text, sourcePath string) string {
	return handoff.RenderedText(text, func(target, fragment string) (string, bool) {
		if m.vaultIndex == nil {
			return "", false
		}
		reference := vaults.Reference{Target: target, Fragment: fragment, Embedded: true}
		resolution := m.vaultIndex.Resolve(reference, sourcePath)
		if resolution.Status != vaults.Found || resolution.Path == "" {
			return "", false
		}
		info, err := os.Stat(resolution.Path)
		if err != nil || !info.Mode().IsRegular() {
			return "", false
		}
		data, err := os.ReadFile(resolution.Path)
		if err != nil {
			return "", false
		}
		if fragment != "" {
			if excerpt, ok := vaults.Excerpt(fragment, string(data)); ok {
				return excerpt, true
			}
		}
		return string(data), true
	})
}

// t3LinkedNoteLinks lists the authorized non-embed wiki targets in source
// order. Each value prefers the Obsidian location when one resolves.
func (m *Model) t3LinkedNoteLinks(text, sourcePath string) []handoff.LinkChoice {
	if m.vaultIndex == nil {
		return nil
	}
	sourceCanonical, err := canonicalPath(sourcePath)
	if err != nil {
		sourceCanonical = filepath.Clean(sourcePath)
	}
	seen := map[string]bool{}
	var links []handoff.LinkChoice
	for _, reference := range vaults.ParseReferences(text) {
		if reference.Embedded {
			continue
		}
		resolution := m.vaultIndex.Resolve(reference, sourcePath)
		if resolution.Status != vaults.Found || resolution.Path == "" {
			continue
		}
		canonical, err := canonicalPath(resolution.Path)
		if err != nil {
			canonical = filepath.Clean(resolution.Path)
		}
		if canonical == sourceCanonical || seen[canonical] {
			continue
		}
		seen[canonical] = true
		label := strings.TrimSpace(reference.Label)
		if label == "" {
			label = titleFor(resolution.Path)
		}
		value := agents.FileURL(resolution.Path)
		if obsidian, ok := m.obsidianAppURL(resolution.Path); ok {
			value = obsidian
		}
		links = append(links, handoff.LinkChoice{
			ID: "note-" + canonical, Label: label, Detail: resolution.Path, Value: value,
		})
	}
	return links
}

// t3StartWith performs exactly the requested mode with no joins. Callers that
// own a selected payload use t3StartJoins so the joined context is included.
func (m *Model) t3StartWith(launcher automation.T3Launcher, mode handoff.Mode, projectID, title, payload string) (host.ManualOutcome, error) {
	return m.t3StartJoins(launcher, mode, projectID, title, payload, agents.JoinStack{}, agents.Target{})
}

// t3StartJoins is the only submission boundary. PrepareDraft returns an unsent
// URL; only StartAndTrack launches once. Joins are consumed as part of the
// accepted start save.
func (m *Model) t3StartJoins(launcher automation.T3Launcher, mode handoff.Mode, projectID, title, payload string, joins agents.JoinStack, joinTarget agents.Target) (host.ManualOutcome, error) {
	if launcher == nil {
		launcher = m.automationLauncher
	}
	h, err := m.t3HostWithBoundaries(launcher, nil)
	if err != nil {
		return host.ManualOutcome{}, err
	}
	target, ok := m.t3SelectionTarget()
	if !ok {
		return host.ManualOutcome{}, fmt.Errorf("select a card before handing it to T3 Code")
	}
	var validate func() error
	if mode == handoff.ModeStartAndTrack {
		validate = func() error { return m.validateT3Target(target) }
	}
	outcome, err := h.Manual(host.ManualInput{
		Mode: mode, Target: target, Project: handoff.Project{ID: projectID},
		Title: title, Payload: payload, Joins: joins, JoinTarget: joinTarget, Validate: validate,
	})
	if err != nil {
		return outcome, err
	}
	if mode == handoff.ModePrepareDraft {
		m.setMessage("Prepared an unsent T3 Code draft. Nothing was submitted.", false)
		return outcome, nil
	}
	if !outcome.Persisted {
		// Keep the confirmed launch visible for this session even though the
		// workspace write failed. It is never described as durable.
		if m.ws != nil {
			m.ws.Automation.AppendRuns(outcome.Run)
			m.consumeT3JoinsInMemory(joinTarget, outcome.IncludedJoinIDs)
		}
		m.setMessage(outcome.Warning, true)
		return outcome, nil
	}
	m.reloadWorkspaceFromDisk()
	m.setMessage("T3 Code started in "+display.SanitizeLine(firstNonEmptyString(outcome.Run.Project, projectID))+". Tracking is active for this card.", false)
	return outcome, nil
}

// consumeT3JoinsInMemory keeps the consumed batch and restore album visible for
// a session-only launch or a delivered draft without a second durable write.
func (m *Model) consumeT3JoinsInMemory(target agents.Target, ids []string) {
	if m.ws == nil || strings.TrimSpace(target.CardID) == "" || len(ids) == 0 {
		return
	}
	consumed := m.ws.AgentState.ConsumeJoins(target, ids)
	if len(consumed) > 0 {
		m.ws.AgentState.RecordRestore(target, consumed)
	}
}

// consumeT3JoinsAfterDraft records the accepted draft delivery. Only a
// successful link handoff consumes the included batch.
func (m *Model) consumeT3JoinsAfterDraft(target agents.Target, ids []string) error {
	if m.ws == nil || strings.TrimSpace(target.CardID) == "" || len(ids) == 0 {
		return nil
	}
	err := workspace.Mutate(m.workspacePath, func(current *workspace.Workspace) error {
		consumed := current.AgentState.ConsumeJoins(target, ids)
		if len(consumed) > 0 {
			current.AgentState.RecordRestore(target, consumed)
		}
		return nil
	})
	if err != nil {
		return err
	}
	m.reloadWorkspaceFromDisk()
	return nil
}

// validateT3Target re-reads the tracking identity immediately before launch.
// A board revision or task-text change rejects the start instead of attaching
// tracking to a different task.
func (m *Model) validateT3Target(target host.ManualTarget) error {
	if path, itemID, ok := handoff.BoardLocation(target.CardKey); ok {
		snapshot, err := safeio.Read(path)
		if err != nil {
			return err
		}
		if snapshot.Revision.String() != target.CardRevision {
			return errors.New("the board changed on disk; reopen the command menu")
		}
		board := markdown.ParseBoard(snapshot.Text)
		for _, column := range board.Columns {
			for _, item := range column.Cards {
				if item.ID != itemID {
					continue
				}
				if item.Text != target.CardTitle {
					return errors.New("the board task changed; reopen the command menu")
				}
				return nil
			}
		}
		return errors.New("the board task no longer exists")
	}
	membershipID := strings.TrimPrefix(target.CardKey, "workspace:")
	if membershipID == target.CardKey || membershipID == "" {
		return errors.New("the tracking target is not a workspace card")
	}
	latest, err := workspace.Load(m.workspacePath)
	if err != nil {
		return err
	}
	if _, ok := latest.File(membershipID); !ok {
		return errors.New("the card is no longer in the workspace")
	}
	if target.CardRevision != "" {
		member, _ := latest.File(membershipID)
		snapshot, err := safeio.Read(member.Path)
		if err != nil {
			return err
		}
		if snapshot.Revision.String() != target.CardRevision {
			return errors.New("the note changed on disk; reopen the command menu")
		}
	}
	return nil
}

// t3AttachedIndicator returns the accessible label for the selected card, or
// an empty string when no run safely attaches.
func (m *Model) t3AttachedIndicator() string {
	target, ok := m.t3SelectionTarget()
	if !ok {
		return ""
	}
	return m.automationIndicator(target.CardKey, target.CardTitle, target.CardRevision)
}

// automationIndicator renders the in-progress label for one card identity from
// the already loaded workspace ledger. Renderers should use this per card so an
// automation run blocks movement and stays visible in both board modes.
func (m *Model) automationIndicator(cardKey, itemTitle, cardRevision string) string {
	if m.ws == nil {
		return ""
	}
	runs := m.ws.Automation.AttachedRuns(cardKey, itemTitle, cardRevision)
	if len(runs) == 0 {
		return ""
	}
	for _, run := range runs {
		if run.IsManual() {
			return run.StatusText()
		}
	}
	return "In progress · " + runs[0].RuleName
}

// workspaceCardIndicator is the render hook for a workspace card line.
func (m *Model) workspaceCardIndicator(card Card) string {
	return m.automationIndicator("workspace:"+card.Membership.ID, "", "")
}

// boardTaskIndicator is the render hook for one board task. Both the captured
// task text and the current whole-board revision must still match.
func (m *Model) boardTaskIndicator(columnID int, item markdown.Item) string {
	if m.board == nil {
		return ""
	}
	return m.automationIndicator(
		handoff.BoardKey(m.board.path, item.ID), item.Text, m.board.snapshot.Revision.String(),
	)
}

// t3DetachedIndicators lists tracked board runs that no longer match the
// current board revision or task text, so they remain visible and clearable.
func (m *Model) t3DetachedIndicators(cardID string) []string {
	if m.screen != ScreenBoard || m.board == nil {
		return nil
	}
	h, err := m.t3Host()
	if err != nil {
		return nil
	}
	runs := h.DetachedRuns(cardID, m.board.path, m.board.snapshot.Text, m.board.snapshot.Revision.String())
	var labels []string
	for _, run := range runs {
		labels = append(labels, "Detached T3 run · "+run.CardKey+" · "+run.StatusText())
	}
	return labels
}

// t3OpenPayloadMenu shows only producible transports. Nothing is started.
func (m *Model) t3OpenPayloadMenu(mode handoff.Mode, source t3PayloadSource) {
	choices := handoff.PayloadChoices(strings.TrimSpace(source.text) != "", source.links)
	if len(choices) == 0 {
		m.setMessage("No T3 payload is available for this card.", true)
		return
	}
	items := make([]actionItem, 0, len(choices))
	for _, choice := range choices {
		items = append(items, actionItem{
			ID:    "t3-payload:" + string(mode) + ":" + choice.ID,
			Title: "T3 Code payload: " + choice.Label, Detail: choice.Detail, Key: choice.Key, Enabled: true,
		})
	}
	m.t3Pending = nil
	m.actionMenu = &actionMenuState{items: items}
	m.mode = ModeAction
	m.setMessage("Choose a T3 Code payload for "+mode.Label()+". Esc cancels without submitting.", false)
}

// t3OpenLinkMenu lists each authorized link explicitly. Selecting a link does
// not submit; the project chooser follows.
func (m *Model) t3OpenLinkMenu(mode handoff.Mode, source t3PayloadSource) {
	if len(source.links) == 0 {
		m.setMessage("No resolvable link is available for this card.", true)
		return
	}
	items := make([]actionItem, 0, len(source.links))
	for index, link := range source.links {
		detail := link.Value
		if strings.TrimSpace(link.Detail) != "" {
			detail = link.Detail
		}
		items = append(items, actionItem{
			ID:    "t3-link:" + string(mode) + ":" + strconv.Itoa(index),
			Title: "Link: " + link.Label, Detail: detail, Key: link.Key, Enabled: true,
		})
	}
	m.t3Pending = nil
	m.actionMenu = &actionMenuState{items: items}
	m.mode = ModeAction
	m.setMessage("Choose an authorized T3 Code link for "+mode.Label()+". Esc cancels.", false)
}

// t3OpenProjectMenu is the final chooser. Only selecting a project may launch.
func (m *Model) t3OpenProjectMenu(mode handoff.Mode) {
	choices := m.t3ProjectChoices(mode)
	if len(choices) == 0 {
		for _, choice := range m.t3ModeChoices() {
			if choice.ID == string(mode) && !choice.Available() {
				m.setMessage("T3 Code is unavailable: "+choice.UnavailableReason, true)
				return
			}
		}
		m.setMessage("No configured T3 Code project supports that choice.", true)
		return
	}
	items := make([]actionItem, 0, len(choices))
	for _, choice := range choices {
		items = append(items, actionItem{
			ID:    "t3-project:" + string(mode) + ":" + choice.ID,
			Title: choice.Label, Detail: choice.Detail, Key: choice.Key, Enabled: true,
		})
	}
	m.actionMenu = &actionMenuState{items: items}
	m.mode = ModeAction
	m.setMessage("Choose a T3 Code project for "+mode.Label()+". Esc cancels.", false)
}

// t3PendingMatches rejects a selection that changed during the chooser. Both
// the payload source revision and the tracked identity must still match.
func (p *t3PendingHandoff) matches(fresh t3PayloadSource) bool {
	if p == nil || p.source.identity != fresh.identity || p.source.revision != fresh.revision {
		return false
	}
	if p.source.tracking.CardKey != fresh.tracking.CardKey ||
		p.source.tracking.CardRevision != fresh.tracking.CardRevision ||
		p.source.tracking.CardTitle != fresh.tracking.CardTitle {
		return false
	}
	switch p.selection.Kind {
	case handoff.PayloadText, handoff.PayloadRenderedText:
		return strings.TrimSpace(fresh.text) != ""
	case handoff.PayloadLink:
		if p.selection.Link == nil {
			return false
		}
		for _, link := range fresh.links {
			if link.Value == p.selection.Link.Value {
				return true
			}
		}
		return false
	default:
		return false
	}
}

// t3DispatchPending applies the explicit payload and project choice.
func (m *Model) t3DispatchPending(projectID string) {
	pending := m.t3Pending
	if pending == nil {
		m.setMessage("Choose a T3 Code payload before selecting a project.", true)
		return
	}
	fresh, err := m.t3ReadPayloadSource()
	if err != nil || !pending.matches(fresh) {
		m.t3Pending = nil
		m.setMessage("The card changed or is unavailable. Reopen the command menu.", true)
		return
	}
	payload, err := pending.selection.Text(fresh.text, fresh.rendered)
	if err != nil {
		m.t3Pending = nil
		m.setMessage("The T3 payload is unavailable: "+err.Error(), true)
		return
	}
	var joins agents.JoinStack
	if fresh.hasJoin {
		joins = m.ws.AgentState.Joins(fresh.joinTarget)
	}
	outcome, err := m.t3StartJoins(nil, pending.mode, projectID, fresh.title, payload, joins, fresh.joinTarget)
	if err != nil {
		m.t3Pending = nil
		if pending.mode == handoff.ModePrepareDraft {
			m.setMessage("The T3 Code draft could not be prepared: "+err.Error()+". Joined prompts were kept.", true)
		} else {
			m.setMessage("T3 Code could not start: "+err.Error(), true)
		}
		return
	}
	if pending.mode == handoff.ModePrepareDraft {
		if err := m.opener.OpenURL(outcome.Draft.URL); err != nil {
			m.t3Pending = nil
			m.setMessage("The unsent T3 Code draft link could not be opened: "+err.Error()+". Joined prompts were kept.", true)
			return
		}
		if err := m.consumeT3JoinsAfterDraft(fresh.joinTarget, outcome.IncludedJoinIDs); err != nil {
			m.t3Pending = nil
			m.setMessage("Sent the unsent draft link to T3 Code, but Crow could not save the joined-prompt state: "+err.Error(), true)
			return
		}
		m.setMessage("Sent the unsent draft link to T3 Code. Review the draft before sending.", false)
	}
	m.t3Pending = nil
}

func firstLineOfText(value string) string {
	for _, line := range strings.Split(value, "\n") {
		if trimmed := strings.TrimSpace(line); trimmed != "" {
			return trimmed
		}
	}
	return value
}

func (m *Model) t3CompleteSelected() (int, error) {
	target, ok := m.t3SelectionTarget()
	if !ok {
		return 0, fmt.Errorf("select a card before completing a T3 Code run")
	}
	h, err := m.t3Host()
	if err != nil {
		return 0, err
	}
	count, err := h.CompleteManual(target.CardKey)
	if err != nil {
		return 0, err
	}
	m.reloadWorkspaceFromDisk()
	if count == 0 {
		m.setMessage("No active T3 Code tracking record was attached to this card.", false)
		return 0, nil
	}
	m.setMessage("Stopped tracking the T3 Code run. The thread was not stopped.", false)
	return count, nil
}

func (m *Model) t3PollWith(cli *handoff.CLI) (host.PollResult, error) {
	h, err := m.t3HostWithBoundaries(nil, cli)
	if err != nil {
		return host.PollResult{}, err
	}
	result, err := h.RefreshThreads()
	if err != nil {
		return result, err
	}
	if result.Changed {
		m.reloadWorkspaceFromDisk()
	}
	return result, nil
}

// t3StatusLines summarizes manual runs for a status or detail surface.
func (m *Model) t3StatusLines() []string {
	if m.ws == nil {
		return nil
	}
	ws := m.ws
	var lines []string
	for _, run := range ws.Automation.Runs {
		if !run.IsManual() || !run.Active() {
			continue
		}
		line := run.StatusText() + " · " + run.CardKey
		if run.Project != "" {
			line += " · " + run.Project
		}
		if run.ThreadLink != "" {
			line += " · " + run.ThreadLink
		}
		lines = append(lines, display.SanitizeLine(line))
	}
	return lines
}

// t3ContextActions returns Space menu rows. The caller appends these and routes
// the IDs to runT3Action.
func (m *Model) t3ContextActions() []actionItem {
	target, hasTarget := m.t3SelectionTarget()
	items := make([]actionItem, 0, 5)
	for _, choice := range m.t3ModeChoices() {
		detail := choice.Detail
		if !choice.Available() {
			detail = choice.UnavailableReason
		}
		items = append(items, actionItem{
			ID: "t3-mode:" + choice.ID, Title: "T3 Code: " + choice.Label,
			Detail: detail, Enabled: hasTarget && choice.Available(),
		})
	}
	if indicator := m.t3AttachedIndicator(); indicator != "" {
		items = append(items, actionItem{
			ID: "t3-indicator", Title: indicator, Detail: target.CardKey, Enabled: false,
		})
	}
	if hasTarget {
		if trackedManualRun(m, target) {
			items = append(items, actionItem{
				ID: "t3-complete", Title: "Mark T3 Code complete",
				Detail: "Stops Crow tracking; the T3 thread keeps running", Enabled: true,
			})
		}
		if m.screen == ScreenBoard && m.board != nil {
			if h, err := m.t3Host(); err == nil {
				for _, run := range h.TrackedManualRuns("", m.board.path) {
					if run.CardKey == target.CardKey && run.CardTitle == target.CardTitle && run.CardRevision == target.CardRevision {
						continue
					}
					items = append(items, actionItem{
						ID:     "t3-complete-run:" + run.ID,
						Title:  "Clear detached T3 run: " + run.CardTitle,
						Detail: run.CardKey + " · the T3 thread keeps running", Enabled: true,
					})
				}
			}
		}
	}
	items = append(items, actionItem{
		ID: "t3-refresh", Title: "Refresh T3 thread status",
		Detail: "Polls active tracked threads; unreachable stays unknown", Enabled: true,
	})
	return items
}

// runT3Action handles manual T3 action IDs. Starting always requires an
// explicit mode; selecting a project or payload alone never starts a run.
func (m *Model) runT3Action(id string) bool {
	switch {
	case strings.HasPrefix(id, "t3-mode:"):
		mode := handoff.Mode(strings.TrimPrefix(id, "t3-mode:"))
		for _, choice := range m.t3ModeChoices() {
			if choice.ID == string(mode) && !choice.Available() {
				m.setMessage("T3 Code is unavailable: "+choice.UnavailableReason, true)
				return true
			}
		}
		if len(m.t3ProjectChoices(mode)) == 0 {
			m.setMessage("No configured T3 Code project supports that choice.", true)
			return true
		}
		m.t3Pending = nil
		source, err := m.t3ReadPayloadSource()
		if err != nil {
			m.setMessage("No T3 payload is available: "+err.Error(), true)
			return true
		}
		m.t3OpenPayloadMenu(mode, source)
		return true
	case strings.HasPrefix(id, "t3-payload:"):
		rest := strings.TrimPrefix(id, "t3-payload:")
		parts := strings.SplitN(rest, ":", 2)
		if len(parts) != 2 {
			m.setMessage("That T3 Code payload selection is not valid.", true)
			return true
		}
		mode := handoff.Mode(parts[0])
		kind := handoff.PayloadKind(parts[1])
		source, err := m.t3ReadPayloadSource()
		if err != nil {
			m.setMessage("No T3 payload is available: "+err.Error(), true)
			return true
		}
		switch kind {
		case handoff.PayloadLink:
			m.t3OpenLinkMenu(mode, source)
		case handoff.PayloadText, handoff.PayloadRenderedText:
			m.t3Pending = &t3PendingHandoff{
				mode: mode, selection: handoff.PayloadSelection{Kind: kind}, source: source,
			}
			m.t3OpenProjectMenu(mode)
		default:
			m.setMessage("That T3 Code payload is not available.", true)
		}
		return true
	case strings.HasPrefix(id, "t3-link:"):
		rest := strings.TrimPrefix(id, "t3-link:")
		parts := strings.SplitN(rest, ":", 2)
		if len(parts) != 2 {
			m.setMessage("That T3 Code link selection is not valid.", true)
			return true
		}
		mode := handoff.Mode(parts[0])
		index, err := strconv.Atoi(parts[1])
		if err != nil {
			m.setMessage("That T3 Code link selection is not valid.", true)
			return true
		}
		source, err := m.t3ReadPayloadSource()
		if err != nil || index < 0 || index >= len(source.links) {
			m.setMessage("That T3 Code link is no longer available. Reopen the command menu.", true)
			return true
		}
		link := source.links[index]
		m.t3Pending = &t3PendingHandoff{
			mode:      mode,
			selection: handoff.PayloadSelection{Kind: handoff.PayloadLink, Link: &link},
			source:    source,
		}
		m.t3OpenProjectMenu(mode)
		return true
	case strings.HasPrefix(id, "t3-project:"):
		rest := strings.TrimPrefix(id, "t3-project:")
		parts := strings.SplitN(rest, ":", 2)
		if len(parts) != 2 {
			m.setMessage("That T3 Code project selection is not valid.", true)
			return true
		}
		if m.t3Pending == nil || m.t3Pending.mode != handoff.Mode(parts[0]) {
			m.setMessage("Choose a T3 Code payload before selecting a project.", true)
			return true
		}
		m.t3DispatchPending(parts[1])
		return true
	case id == "t3-complete":
		if _, err := m.t3CompleteSelected(); err != nil {
			m.setMessage("T3 Code tracking could not be completed: "+err.Error(), true)
		}
		return true
	case strings.HasPrefix(id, "t3-complete-run:"):
		runID := strings.TrimPrefix(id, "t3-complete-run:")
		h, err := m.t3Host()
		if err != nil {
			m.setMessage(err.Error(), true)
			return true
		}
		changed, err := h.CompleteRun(runID)
		if err != nil {
			m.setMessage("The detached T3 run could not be cleared: "+err.Error(), true)
			return true
		}
		m.reloadWorkspaceFromDisk()
		if changed {
			m.setMessage("Cleared the detached T3 run. The thread was not stopped.", false)
		} else {
			m.setMessage("That T3 run was no longer active.", false)
		}
		return true
	case id == "t3-refresh":
		result, err := m.t3PollWith(nil)
		if err != nil {
			m.setMessage("T3 Code status could not be refreshed: "+err.Error(), true)
			return true
		}
		m.setMessage(fmt.Sprintf("Polled %d T3 thread(s); %d settled; %d unknown.", result.Snapshots, len(result.Settled), len(result.Unknown)), false)
		return true
	case id == "t3-indicator":
		return true
	}
	return false
}

func trackedManualRun(m *Model, target host.ManualTarget) bool {
	h, err := m.t3Host()
	if err != nil {
		return false
	}
	if path, _, ok := handoff.BoardLocation(target.CardKey); ok {
		return len(h.TrackedManualRuns("", path)) > 0
	}
	for _, run := range h.AttachedRuns(target) {
		if run.IsManual() {
			return true
		}
	}
	return false
}

func firstNonEmptyString(values ...string) string {
	for _, value := range values {
		if strings.TrimSpace(value) != "" {
			return value
		}
	}
	return ""
}

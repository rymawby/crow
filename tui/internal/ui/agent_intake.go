package ui

import (
	"errors"
	"fmt"
	"path/filepath"
	"strings"

	tea "charm.land/bubbletea/v2"
	"github.com/mattn/go-runewidth"

	"crow/tui/internal/agentboard"
	"crow/tui/internal/agents"
	"crow/tui/internal/display"
	"crow/tui/internal/markdown"
	"crow/tui/internal/projects"
	"crow/tui/internal/safeio"
	"crow/tui/internal/sessions"
)

// intakeDraft carries the board target, opening board revision, working
// folder, project, exact provider setting and provisional conversation
// identity for one natural-language intake composer. The UI does not create a
// card, note or provider itself: submission sends the request to the session
// host, which owns the guarded creation and association flow.
type intakeDraft struct {
	boardPath     string
	boardRevision safeio.Revision
	workingFolder string
	project       string
	provider      agents.ProviderID
	key           string
}

// beginAgentIntake opens the board-level natural-language composer. It never
// resolves or acts on the selected card, so it works on an empty board and
// cannot accidentally retarget an existing card.
func (m *Model) beginAgentIntake() {
	if m.screen != ScreenBoard || m.board == nil {
		m.setMessage("Open a standalone Kanban board before starting a card with an agent.", true)
		return
	}
	if !m.sessionsEnabled {
		m.setMessage("Persistent agent sessions are unavailable in this configuration.", true)
		return
	}
	if lock := m.boardLock(); lock != nil {
		m.setMessage("Board locked by "+display.SanitizeLine(lock.Owner)+"; new cards with agent are disabled.", true)
		return
	}
	m.creation = nil
	provider := m.agentDefaultProvider
	if provider == "" {
		provider = agents.ProviderPi
	}
	m.intake = &intakeDraft{
		boardPath:     m.board.path,
		boardRevision: m.board.snapshot.Revision,
		workingFolder: filepath.Dir(m.board.path),
		provider:      provider,
		key:           "intake:" + newID(),
	}
	hint := "Describe the work in natural language. The agent names the card and note, chooses an existing column, and starts the session. Nothing is written until Enter."
	m.openPrompt("agent-intake", "New card with agent", "", hint)
}

// submitAgentIntake sends the natural-language request once to the session
// host. A failure keeps the composer and its provisional key so an explicit
// retry can reuse the same identity instead of starting a duplicate session.
func (m *Model) submitAgentIntake(value string) (tea.Cmd, error) {
	value = strings.TrimSpace(value)
	if value == "" {
		return nil, errors.New("describe the work before starting the agent")
	}
	if m.screen != ScreenBoard || m.board == nil || m.intake == nil {
		return nil, errors.New("the intake board is no longer open; reopen New card with agent")
	}
	draft := m.intake
	if !samePathish(m.board.path, draft.boardPath) {
		return nil, errors.New("the open board changed while composing; reopen New card with agent")
	}
	if !m.sessionsEnabled {
		return nil, errors.New("Persistent agent sessions are unavailable in this configuration.")
	}
	if err := m.checkWriteLock(draft.boardPath); err != nil {
		return nil, fmt.Errorf("new cards with agent are blocked: %w", err)
	}
	// Re-read and resolve the board on submission rather than trusting the
	// project context captured when the composer opened.
	snapshot, err := safeio.Read(draft.boardPath)
	if err != nil {
		return nil, fmt.Errorf("the board could not be read for project resolution: %w", err)
	}
	if snapshot.Revision != draft.boardRevision {
		if m.board != nil && samePathish(m.board.path, draft.boardPath) {
			m.board.snapshot = snapshot
			m.board.board = markdown.ParseBoard(snapshot.Text)
			m.syncActiveBoardSourceFromCurrentBoard()
			m.clampSelection()
			m.adjustBoardColumns()
		}
		draft.boardRevision = snapshot.Revision
		return nil, errors.New("the board changed while composing; review the updated board and retry. Your request was kept.")
	}
	boardProject, err := agentboard.BoardProject(snapshot.Text)
	if err != nil {
		return nil, fmt.Errorf("the board's project metadata is malformed or invalid; fix it before starting an agent session. Your request was kept: %w", err)
	}
	workingFolder, project, err := projects.Resolve(snapshot.Text, draft.boardPath, m.projectsPath)
	if err != nil {
		return nil, fmt.Errorf("the board project could not be resolved: %w", err)
	}
	if project != boardProject {
		return nil, errors.New("the board project could not be resolved consistently; no agent was started")
	}
	draft.workingFolder = workingFolder
	draft.project = project
	if draft.key == "" {
		draft.key = "intake:" + newID()
	}
	provider := draft.provider
	if provider == "" {
		provider = m.agentDefaultProvider
		if provider == "" {
			provider = agents.ProviderPi
		}
	}
	client, err := m.ensureSessionClient()
	if err != nil {
		return nil, err
	}
	resp, err := client.Do(sessions.Request{
		Op:            "open-provisional-agent",
		Key:           draft.key,
		InitialPrompt: value,
		BoardPath:     draft.boardPath,
		WorkingFolder: workingFolder,
		Project:       project,
		Provider:      provider,
	})
	if err != nil {
		return nil, fmt.Errorf("session host error: %w", err)
	}
	m.updateSessionSnapshot(resp.Snapshot)
	m.sessionSnapshotVersion++
	if resp.Error != "" {
		return nil, errors.New(resp.Error)
	}
	if resp.Message != "" {
		m.setMessage(resp.Message, false)
	}
	found := false
	for _, view := range resp.Snapshot.Sessions {
		if view.Key == draft.key {
			found = true
			break
		}
	}
	if !found {
		return nil, errors.New("the session host did not return the intake conversation; the request was kept")
	}
	m.sessionKey = draft.key
	m.mode = ModeSession
	m.sessionHistoryOpen = false
	m.sessionHistoryPos = 0
	m.syncSessionResize()
	if view, ok := m.currentSessionView(); ok {
		m.sessionWasEditorLive = view.EditorLive
		m.sessionWasKey = view.Key
	}
	return m.sessionPollCmd(), nil
}

func intakeTargetLine(target string, width int) string {
	label := "Board: " + display.SanitizeLine(target)
	if runewidth.StringWidth(label) <= width {
		return label
	}
	compact := display.SanitizeLine(homePath(target))
	label = "Board: " + compact
	if runewidth.StringWidth(label) <= width {
		return label
	}
	budget := width - runewidth.StringWidth("Board: ")
	if budget > 0 {
		return "Board: " + truncateInboxPathSuffix(compact, budget)
	}
	return label
}

func (m *Model) renderIntakePrompt() string {
	if m.prompt == nil {
		return m.frame("Crow", "No prompt is open.", "", "esc cancel")
	}
	runes := []rune(m.prompt.value)
	cursor := clamp(m.prompt.cursor, 0, len(runes))
	value := string(runes[:cursor]) + "▏" + string(runes[cursor:])
	width := max(12, m.width-4)
	var body strings.Builder
	body.WriteString("✦ " + m.prompt.title + "\n")
	target := ""
	if m.intake != nil {
		target = m.intake.boardPath
	}
	if target == "" && m.board != nil {
		target = m.board.path
	}
	targetLine := intakeTargetLine(target, width)
	for _, line := range wrapLine(targetLine, width) {
		body.WriteString(line + "\n")
	}
	body.WriteString("\n")
	for _, logical := range strings.Split(value, "\n") {
		for _, line := range wrapLine(logical, max(4, width-2)) {
			body.WriteString("> " + line + "\n")
		}
	}
	if m.prompt.err != "" {
		for _, line := range wrapLine("Error: "+m.prompt.err, width) {
			body.WriteString(line + "\n")
		}
	}
	body.WriteString("\n" + wrapText(m.prompt.hint, width))
	return m.frame("Crow · "+m.prompt.title, "Enter sends · Esc cancels", body.String(), "enter send   esc cancel   ctrl+u clear")
}

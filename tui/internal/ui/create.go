package ui

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"

	"crow/tui/internal/agentboard"
	"crow/tui/internal/automation"
	"crow/tui/internal/cardcreation"
	"crow/tui/internal/display"
	"crow/tui/internal/markdown"
	"crow/tui/internal/safeio"
	"crow/tui/internal/sessions"
	"crow/tui/internal/vaults"
	"crow/tui/internal/workspace"
)

// creationRequest carries a card-creation flow across the intermediate prompts
// (folder choice, Add Column continuation, column chooser and partial-save
// retry) so a retry reuses the same note and never creates a duplicate.
type creationRequest struct {
	kind             string // workspace-text, workspace-markdown, board-text, board-markdown, board-agent
	columnID         int
	columnTitle      string
	columnOccurrence int
	hasColumn        bool // columnID is a captured destination, even when it is line 0
	// boardRevision is the board revision the destination identity was
	// captured in. Line-index column IDs are only meaningful within it, so a
	// board reloaded while the composer is open must not silently retarget.
	boardRevision safeio.Revision
	noteName      string
	notePath      string
	boardPath     string
}

// errKeepPrompt means the flow deliberately keeps the composer open with an
// inline message, for example to propose a collision-free name.
var errKeepPrompt = errors.New("keep prompt open")

func (m *Model) beginNewCard() {
	if m.screen == ScreenBoard {
		m.beginBoardCreation("board-text")
		return
	}
	if m.newCardFolder() == "" {
		m.pendingCreation("workspace-text")
		m.openPrompt("new-folder", "New card folder", "", "A folder for backing Markdown notes. It will be created if missing.")
		return
	}
	m.pendingCreation("workspace-text")
	m.openPrompt("new-text", "New card text", "", "The authored text is saved exactly. The first line names the note.")
}

func (m *Model) beginNewMarkdownCard() {
	if m.screen == ScreenBoard {
		m.beginBoardCreation("board-markdown")
		return
	}
	if m.newCardFolder() == "" {
		m.pendingCreation("workspace-markdown")
		m.openPrompt("new-folder", "New card folder", "", "A folder for backing Markdown notes. It will be created if missing.")
		return
	}
	m.pendingCreation("workspace-markdown")
	m.openPrompt("new-markdown", "New Markdown note", "", "Enter a title. The note is empty and is referenced by a workspace card.")
}

func (m *Model) beginNewAgentSession() {
	if m.screen != ScreenBoard || m.board == nil {
		m.setMessage("Open a standalone Kanban board before creating a board-level agent session.", true)
		return
	}
	if !m.sessionsEnabled {
		m.setMessage("Persistent agent sessions are unavailable in this configuration.", true)
		return
	}
	m.beginBoardCreation("board-agent")
}

func (m *Model) pendingCreation(kind string) {
	// Every entry point starts a fresh request. A partial-save retry never
	// re-enters this helper; it reuses the prompt and request directly.
	m.creation = &creationRequest{kind: kind}
}

func (m *Model) beginBoardCreation(kind string) {
	if m.board == nil {
		return
	}
	if lock := m.boardLock(); lock != nil {
		m.setMessage("Board locked by "+display.SanitizeLine(lock.Owner)+"; new cards are disabled.", true)
		return
	}
	m.pendingCreation(kind)
	m.creation.boardPath = m.board.path
	m.creation.boardRevision = m.board.snapshot.Revision
	if len(m.board.board.Columns) == 0 {
		m.creation.columnID = 0
		m.creation.hasColumn = false
		m.openPrompt("add-column", "Add column", "", "This board has no columns yet. Creating one resumes card creation.")
		return
	}
	target := cardcreation.ResolveBoardTarget(m.board.board, m.activeBoardColumnIndex(), m.board.filter)
	switch {
	case target.NeedsAddColumn:
		m.creation.hasColumn = false
		m.openPrompt("add-column", "Add column", "", "This board has no columns yet. Creating one resumes card creation.")
	case target.NeedsColumnChoice:
		m.creation.hasColumn = false
		m.openColumnChooser()
	default:
		m.captureCreationColumn(m.boardColumnIndex(target.ColumnID))
		m.resumeCreationPrompt()
	}
}

func (m *Model) columnChoiceHint() string {
	var parts []string
	running := map[string]int{}
	for index, column := range m.board.board.Columns {
		running[column.Title]++
		label := fmt.Sprintf("%d %s", index+1, column.Title)
		if running[column.Title] > 1 {
			label += fmt.Sprintf(" (%d)", running[column.Title])
		}
		parts = append(parts, label)
	}
	return "No column is active. Enter a number: " + strings.Join(parts, " · ")
}

// openColumnChooser shows the full board in board order. The short hint keeps
// duplicate-heading occurrence markers visible at ordinary terminal widths.
func (m *Model) openColumnChooser() {
	m.openPrompt("choose-column", "Choose a column · filter hides every card", "", m.columnChoiceHint())
}

func (m *Model) resumeCreationPrompt() {
	if m.creation == nil {
		return
	}
	switch m.creation.kind {
	case "board-text":
		m.openPrompt("new-board-card", "New board card", "", "The card is inserted at the top of the chosen column.")
	case "board-markdown":
		m.openPrompt("new-markdown", "New Markdown note", "", "An empty note is created in the owning vault and referenced from the board.")
	case "board-agent":
		m.openPrompt("new-agent-card", "New agent session", "", "A linked note and unchecked card are created beside this board, then the agent session opens.")
	case "workspace-markdown":
		m.openPrompt("new-markdown", "New Markdown note", "", "Enter a title. The note is empty and is referenced by a workspace card.")
	default:
		m.openPrompt("new-text", "New card text", "", "The authored text is saved exactly. The first line names the note.")
	}
}

func (m *Model) creationWorkflow() markdown.Workflow {
	workflows := m.visibleWorkflows()
	if len(workflows) == 0 {
		return markdown.Triage
	}
	return workflows[clamp(m.selection.Col, 0, len(workflows)-1)]
}

// registerCreatedNoteAt adds an already-created note to the workspace at the top
// of its target workflow. It never rewrites the note. It reports whether the
// active saved/transient filter hides the new card.
func (m *Model) registerCreatedNoteAt(path string, workflow markdown.Workflow) (bool, error) {
	snapshot, err := safeio.Read(path)
	if err != nil {
		return false, fmt.Errorf("could not read saved note %s: %w", path, err)
	}
	projection := markdown.Parse(snapshot.Text, filepath.Base(path))
	file := workspace.File{ID: newID(), Path: path}
	if projection.Workflow != workflow {
		file.Override = workflow
	}
	previous := m.ws.Files
	statusOf := func(existing workspace.File) markdown.Workflow {
		if parsed, ok := markdown.ParseWorkflow(string(existing.Override)); ok {
			return parsed
		}
		for _, card := range m.cards {
			if card.Membership.ID == existing.ID {
				return card.Status
			}
		}
		return markdown.Triage
	}
	m.ws.Files = cardcreation.InsertAtGroupTop(m.ws.Files, file, statusOf, workflow)
	if err := m.ws.Save(m.workspacePath); err != nil {
		m.ws.Files = previous
		return false, fmt.Errorf("note kept at %s; workspace registration failed: %w", path, err)
	}
	m.refresh()
	m.selectCardByPath(path)
	workspaceEvent := automation.Event{
		Kind: automation.EventAdded, CardKey: "workspace:" + file.ID,
		ColumnID: "workflow:" + string(workflow), ColumnName: workflow.Label(),
		Title: projection.Title, Tags: append([]string(nil), projection.Tags...),
		FrontMatter: automation.FrontMatter(snapshot.Text), SourcePath: path,
	}
	hidden := true
	for _, card := range m.cards {
		if card.Membership.ID != file.ID {
			continue
		}
		for col, status := range m.visibleWorkflows() {
			if status != card.Status {
				continue
			}
			for _, candidate := range m.columnCards(col) {
				if candidate.Membership.ID == file.ID {
					hidden = false
				}
			}
		}
	}
	m.dispatchAddedCardEvent(workspaceEvent)
	return hidden, nil
}

func (m *Model) submitWorkspaceText(text string) error {
	if strings.TrimSpace(text) == "" {
		return cardcreation.ErrEmptyText
	}
	folder := m.ws.NewNoteFolder
	if m.prompt != nil && m.prompt.savedNote != "" {
		path := m.prompt.savedNote
		hidden, err := m.registerCreatedNoteAt(path, m.creationWorkflow())
		if err != nil {
			return cardcreation.PartiallySavedError{Message: "The note was saved but the card could not be registered.", NotePath: path}
		}
		m.prompt.savedNote = ""
		m.reportWorkspaceCreated(display.SanitizeLine(filepath.Base(path)), hidden)
		return nil
	}
	if strings.TrimSpace(folder) == "" {
		return cardcreation.ErrRequiresCaptureFolder
	}
	path, err := cardcreation.CreateNote(folder, text, text)
	if err != nil {
		if errors.Is(err, cardcreation.ErrUnusableFolder) {
			return errors.New("the capture folder is missing or unusable. Choose another folder")
		}
		return err
	}
	hidden, err := m.registerCreatedNoteAt(path, m.creationWorkflow())
	if err != nil {
		if m.prompt != nil {
			m.prompt.savedNote = path
		}
		return cardcreation.PartiallySavedError{Message: "The note was saved but the card could not be registered.", NotePath: path}
	}
	m.reportWorkspaceCreated(display.SanitizeLine(filepath.Base(path)), hidden)
	return nil
}

func (m *Model) reportWorkspaceCreated(name string, hidden bool) {
	if hidden {
		m.setMessage("Card created · Hidden by filter.", false)
		return
	}
	m.setMessage("Created "+name+". The source stays in place.", false)
}

// acceptAvailableName implements the explicit-collision rule: the first
// submission proposes a free name and creates nothing; the next submission uses
// the proposal or a revised title.
func (m *Model) acceptAvailableName(title, folder string) (string, bool) {
	available := cardcreation.AvailableName(title, folder, nil)
	if available == title {
		return available, true
	}
	if m.prompt != nil {
		m.prompt.value = available
		m.prompt.cursor = len([]rune(available))
		m.prompt.err = fmt.Sprintf("That name is already used. Press Enter to use %q or revise the title.", available)
	}
	return "", false
}

func (m *Model) submitWorkspaceMarkdown(raw string) error {
	title, err := cardcreation.ValidateTitle(raw)
	if err != nil {
		return err
	}
	folder := m.ws.NewNoteFolder
	if m.prompt != nil && m.prompt.savedNote != "" {
		hidden, err := m.registerCreatedNoteAt(m.prompt.savedNote, m.creationWorkflow())
		if err != nil {
			return cardcreation.PartiallySavedError{Message: "The note was saved but the card could not be registered.", NotePath: m.prompt.savedNote}
		}
		name := filepath.Base(m.prompt.savedNote)
		m.prompt.savedNote = ""
		m.reportWorkspaceCreated(display.SanitizeLine(name), hidden)
		return nil
	}
	if strings.TrimSpace(folder) == "" {
		return cardcreation.ErrRequiresCaptureFolder
	}
	available, ok := m.acceptAvailableName(title, folder)
	if !ok {
		return errKeepPrompt
	}
	var path string
	for attempt := 0; attempt < 100; attempt++ {
		path = filepath.Join(folder, available+".md")
		created, err := cardcreation.CreateNoteAt(path, "")
		if err != nil {
			return err
		}
		if created {
			break
		}
		available = cardcreation.AvailableName(available, folder, nil)
		path = filepath.Join(folder, available+".md")
	}
	if _, err := os.Stat(path); err != nil {
		return errors.New("a free file name could not be found in that folder")
	}
	hidden, err := m.registerCreatedNoteAt(path, m.creationWorkflow())
	if err != nil {
		if m.prompt != nil {
			m.prompt.savedNote = path
		}
		return cardcreation.PartiallySavedError{Message: "The note was saved but the card could not be registered.", NotePath: path}
	}
	m.reportWorkspaceCreated(display.SanitizeLine(filepath.Base(path)), hidden)
	return nil
}

// staleBoardDestinationError explains why a captured destination cannot be
// used after the board file moved to another revision. The draft stays open.
func staleBoardDestinationError() error {
	return errors.New("the board changed on disk while the composer was open, so the captured destination no longer applies. The draft was kept; escape and reopen the card composer")
}

// creationBoardChanged reports whether the board was reloaded after the
// destination was captured. Line-index IDs from the old revision must not be
// applied to the new one.
func (m *Model) creationBoardChanged() bool {
	return m.board != nil && m.creation != nil && m.creation.hasColumn &&
		m.creation.boardRevision != m.board.snapshot.Revision
}

// creationColumn returns the captured destination for the current board. When
// no destination was captured it resolves one from the active column or the
// first visible column and records the current revision.
func (m *Model) creationColumn() (int, bool) {
	if m.board == nil {
		return 0, false
	}
	if m.creation == nil || m.creation.boardPath != m.board.path {
		m.creation = &creationRequest{
			kind:          "board-text",
			boardPath:     m.board.path,
			boardRevision: m.board.snapshot.Revision,
		}
	}
	if m.creation.hasColumn {
		return m.creation.columnID, true
	}
	target := cardcreation.ResolveBoardTarget(m.board.board, m.activeBoardColumnIndex(), m.board.filter)
	if target.NeedsAddColumn || target.NeedsColumnChoice {
		return 0, false
	}
	if !m.captureCreationColumn(m.boardColumnIndex(target.ColumnID)) {
		return 0, false
	}
	return target.ColumnID, true
}

func (m *Model) submitBoardText(text string) error {
	if m.board == nil {
		return errors.New("no board is open")
	}
	if err := m.checkWriteLock(m.board.path); err != nil {
		return fmt.Errorf("new cards are blocked: %w", err)
	}
	if m.creation == nil || m.creation.boardPath != m.board.path {
		return errors.New("the card destination is no longer known; reopen the card composer")
	}
	if m.creationBoardChanged() {
		return staleBoardDestinationError()
	}
	columnID, ok := m.creationColumn()
	if !ok {
		return errors.New("choose a board column first")
	}
	result, err := cardcreation.InsertTextCard(m.board.snapshot.Text, columnID, text, m.board.filter)
	if err != nil {
		if errors.Is(err, cardcreation.ErrEmptyText) {
			return errors.New("enter some card text first")
		}
		return err
	}
	if err := m.commitBoard(result.Markdown); err != nil {
		return err
	}
	if !result.Hidden {
		m.board.selection = position{Col: m.boardColumnIndex(columnID), Row: 0}
		m.board.activeColumn = m.board.selection.Col
		m.adjustBoardColumns()
		m.reportCreated(false)
		m.dispatchBoardCardAdded(m.board.path, columnID, result.ItemID)
		return nil
	}
	m.reportCreated(true)
	m.dispatchBoardCardAdded(m.board.path, columnID, result.ItemID)
	return nil
}

func (m *Model) submitBoardAgent(raw string) (sessionTarget, error) {
	if m.board == nil {
		return sessionTarget{}, errors.New("no board is open")
	}
	if err := m.checkWriteLock(m.board.path); err != nil {
		return sessionTarget{}, fmt.Errorf("new agent cards are blocked: %w", err)
	}
	if m.creation == nil || m.creation.kind != "board-agent" || !samePathish(m.creation.boardPath, m.board.path) {
		return sessionTarget{}, errors.New("the agent-card destination is no longer known; reopen the composer")
	}
	if m.creationBoardChanged() {
		return sessionTarget{}, staleBoardDestinationError()
	}
	columnID, ok := m.creationColumn()
	if !ok {
		return sessionTarget{}, errors.New("choose a board column first")
	}
	result, err := agentboard.Create(agentboard.CreateRequest{
		BoardPath: m.board.path, Title: raw, ColumnID: columnID,
		Expected: m.creation.boardRevision, SessionKeyForNote: sessions.NoteKey,
		Now: m.now(), Guard: m.checkWriteLock,
	})
	if err != nil {
		return sessionTarget{}, err
	}
	m.board.snapshot = result.BoardSnapshot
	m.board.board = markdown.ParseBoard(result.BoardSnapshot.Text)
	m.syncActiveBoardSourceFromCurrentBoard()
	m.clampSelection()
	column, boardColumn, found := m.sessionBoardColumn(result.ItemID)
	if !found {
		return sessionTarget{}, errors.New("the agent card was saved but its destination could not be projected")
	}
	hidden := true
	for _, item := range column.Cards {
		if item.ID == result.ItemID {
			hidden = !markdown.TaskMatches(item, m.board.filter)
			break
		}
	}
	if !hidden {
		m.board.selection = position{Col: boardColumn - 1, Row: 0}
		m.board.activeColumn = m.board.selection.Col
		m.adjustBoardColumns()
	}
	m.authorizeCreatedNote(result.NotePath, filepath.Dir(result.NotePath))
	m.recordObservedBoard()
	m.dispatchBoardCardAdded(m.board.path, columnID, result.ItemID)
	title, err := cardcreation.ValidateTitle(raw)
	if err != nil {
		return sessionTarget{}, err
	}
	return sessionTarget{
		Key: sessions.NoteKey(result.NotePath), CardKey: result.CardKey, Title: title,
		NotePath: result.NotePath, BoardPath: result.BoardPath,
		ColumnKey: result.ColumnKey, BoardColumn: boardColumn,
	}, nil
}

func (m *Model) submitBoardMarkdown(raw string) error {
	if m.board == nil {
		return errors.New("no board is open")
	}
	if err := m.checkWriteLock(m.board.path); err != nil {
		return fmt.Errorf("new cards are blocked: %w", err)
	}
	if m.creation == nil || m.creation.boardPath != m.board.path {
		return errors.New("the card destination is no longer known; reopen the card composer")
	}
	if m.creation.notePath != "" {
		return m.finishBoardMarkdownRetry()
	}
	if m.creationBoardChanged() {
		return staleBoardDestinationError()
	}
	// Resolve the destination before creating the note. A missing destination
	// must never leave a saved note that the board cannot reference.
	columnID, ok := m.creationColumn()
	if !ok {
		return errors.New("choose a board column first")
	}
	title, err := cardcreation.ValidateTitle(raw)
	if err != nil {
		return err
	}
	root, err := vaults.CreationRoot(m.board.path, m.vaultPaths(), m.ws.NewNoteFolder)
	if err != nil || !vaults.UsableDirectory(root) {
		if m.prompt != nil {
			m.prompt.err = "No authorized folder is available for the new note. Add a vault or press Space n f to choose a capture folder."
		}
		return errKeepPrompt
	}
	available, ok := m.acceptAvailableName(title, root)
	if !ok {
		return errKeepPrompt
	}
	var path string
	for attempt := 0; attempt < 100; attempt++ {
		path = filepath.Join(root, available+".md")
		created, err := cardcreation.CreateNoteAt(path, "")
		if err != nil {
			return err
		}
		if created {
			break
		}
		available = cardcreation.AvailableName(available, root, nil)
		path = filepath.Join(root, available+".md")
	}
	result, err := cardcreation.InsertLinkedNoteCard(m.board.snapshot.Text, columnID, available, m.board.filter)
	if err != nil {
		m.rememberPartialBoardNote(path, available)
		return cardcreation.PartiallySavedError{Message: "The note was saved but the card could not be inserted.", NotePath: path}
	}
	if err := m.commitBoard(result.Markdown); err != nil {
		m.rememberPartialBoardNote(path, available)
		return cardcreation.PartiallySavedError{Message: "The note was saved but the card could not be inserted.", NotePath: path}
	}
	if !result.Hidden {
		m.board.selection = position{Col: m.boardColumnIndex(columnID), Row: 0}
		m.board.activeColumn = m.board.selection.Col
		m.adjustBoardColumns()
	}
	m.authorizeCreatedNote(path, root)
	m.reportCreated(result.Hidden)
	m.dispatchBoardCardAdded(m.board.path, columnID, result.ItemID)
	return nil
}

func (m *Model) rememberPartialBoardNote(path, name string) {
	if m.creation == nil {
		m.creation = &creationRequest{kind: "board-markdown", boardPath: m.board.path}
	}
	m.creation.notePath = path
	m.creation.noteName = name
	if m.board != nil {
		m.creation.boardPath = m.board.path
		m.creation.hasColumn = true
		m.creation.boardRevision = m.board.snapshot.Revision
	}
}

// captureCreationColumn records a destination by identity within the current
// revision: line-index ID, heading and duplicate occurrence. The heading and
// occurrence let a retry find the same column after a guarded reload.
func (m *Model) captureCreationColumn(index int) bool {
	if m.board == nil || m.creation == nil || index < 0 || index >= len(m.board.board.Columns) {
		return false
	}
	column := m.board.board.Columns[index]
	occurrence := 0
	for prior := 0; prior < index; prior++ {
		if m.board.board.Columns[prior].Title == column.Title {
			occurrence++
		}
	}
	m.creation.columnID = column.ID
	m.creation.columnTitle = column.Title
	m.creation.columnOccurrence = occurrence
	m.creation.hasColumn = true
	m.creation.boardRevision = m.board.snapshot.Revision
	return true
}

// resolveCreationColumnByIdentity finds the captured heading and occurrence in
// the current revision. Duplicate headings stay distinct without trusting a
// stale line index.
func (m *Model) resolveCreationColumnByIdentity() bool {
	if m.board == nil || m.creation == nil || m.creation.columnTitle == "" {
		return false
	}
	seen := 0
	for index, column := range m.board.board.Columns {
		if column.Title != m.creation.columnTitle {
			continue
		}
		if seen != m.creation.columnOccurrence {
			seen++
			continue
		}
		return m.captureCreationColumn(index)
	}
	return false
}

// resolveRetryDestination re-establishes a destination for an already saved
// note after the board changed. It prefers the captured heading and occurrence;
// when that column is gone it asks for a destination instead of guessing.
func (m *Model) resolveRetryDestination() error {
	if m.resolveCreationColumnByIdentity() {
		return nil
	}
	m.creation.hasColumn = false
	m.creation.boardRevision = m.board.snapshot.Revision
	if len(m.board.board.Columns) == 0 {
		m.openPrompt("add-column", "Add column", "", "The board changed on disk. Add a destination; the saved note is reused.")
		m.prompt.err = "The board changed on disk; the saved note is kept and reused."
	} else {
		m.openColumnChooser()
		m.prompt.err = "The original column is gone. Choose a destination for the saved note."
	}
	return errKeepPrompt
}

func (m *Model) finishBoardMarkdownRetry() error {
	if m.board == nil || m.creation == nil {
		return errors.New("no board is open")
	}
	if err := m.checkWriteLock(m.board.path); err != nil {
		return fmt.Errorf("the saved card is blocked: %w", err)
	}
	if m.creationBoardChanged() || !m.creation.hasColumn {
		if err := m.resolveRetryDestination(); err != nil {
			return err
		}
	}
	columnID := m.creation.columnID
	insert := func(id int) (cardcreation.InsertResult, error) {
		return cardcreation.InsertLinkedNoteCard(m.board.snapshot.Text, id, m.creation.noteName, m.board.filter)
	}
	result, err := insert(columnID)
	if err != nil {
		return cardcreation.PartiallySavedError{Message: "The card could not be inserted.", NotePath: m.creation.notePath}
	}
	err = m.commitBoard(result.Markdown)
	if err != nil && errors.Is(err, safeio.ErrChanged) {
		// The board moved on disk. Reload the newer revision and resolve the
		// destination again; the saved note is reused rather than duplicated.
		if reloadErr := m.rebuildBoard(m.board.path); reloadErr == nil {
			if retryErr := m.resolveRetryDestination(); retryErr != nil {
				return retryErr
			}
			columnID = m.creation.columnID
			if retryResult, retryErr := insert(columnID); retryErr == nil {
				result = retryResult
				err = m.commitBoard(result.Markdown)
			}
		}
	}
	if err != nil {
		return cardcreation.PartiallySavedError{Message: "The card could not be inserted; reload the board and retry.", NotePath: m.creation.notePath}
	}
	if !result.Hidden {
		m.board.selection = position{Col: m.boardColumnIndex(columnID), Row: 0}
		m.board.activeColumn = m.board.selection.Col
		m.adjustBoardColumns()
	}
	m.authorizeCreatedNote(m.creation.notePath, filepath.Dir(m.creation.notePath))
	m.reportCreated(result.Hidden)
	m.dispatchBoardCardAdded(m.board.path, columnID, result.ItemID)
	return nil
}

// authorizeCreatedNote makes a newly created note resolvable immediately by the
// authorized link index without changing workspace membership.
func (m *Model) authorizeCreatedNote(path, root string) {
	changed := false
	if vault, ok := vaults.EnclosingVault(path); ok && !m.hasVault(vault) {
		m.ws.AddVault(newID(), vault)
		changed = true
	} else if !m.hasVault(root) && vaults.UsableDirectory(root) {
		m.ws.AddVault(newID(), root)
		changed = true
	}
	if changed {
		_ = m.ws.Save(m.workspacePath)
	}
	m.refresh()
}

func (m *Model) reportCreated(hidden bool) {
	if hidden {
		m.setMessage("Card created · Hidden by filter. The filter is still applied.", false)
		return
	}
	m.setMessage("Card created. Only the board file was rewritten.", false)
}

func (m *Model) beginAddColumn() {
	if m.board == nil {
		m.setMessage("Open a standalone board to add a column.", false)
		return
	}
	if lock := m.boardLock(); lock != nil {
		m.setMessage("Board locked by "+display.SanitizeLine(lock.Owner)+"; the column cannot be added.", true)
		return
	}
	m.openPrompt("add-column", "Add column", "", "Append one level-two heading to this board. Duplicate names are allowed.")
}

func (m *Model) submitAddColumn(name string) error {
	if m.board == nil {
		return errors.New("no board is open")
	}
	if err := m.checkWriteLock(m.board.path); err != nil {
		return fmt.Errorf("the column could not be added: %w", err)
	}
	updated, err := markdown.AddColumn(m.board.snapshot.Text, name)
	if err != nil {
		return errors.New("use a single-line, non-empty column name")
	}
	if err := m.commitBoard(updated); err != nil {
		return err
	}
	columns := m.board.board.Columns
	if len(columns) == 0 {
		return errors.New("the column was not created")
	}
	index := len(columns) - 1
	m.board.selection = position{Col: index, Row: 0}
	m.board.activeColumn = index
	m.adjustBoardColumns()
	m.setMessage("Added column "+display.SanitizeLine(columns[index].Title)+". Only the board file was rewritten.", false)
	if m.creation != nil && m.creation.boardPath == m.board.path {
		m.captureCreationColumn(index)
		m.resumeCreationPrompt()
		return errKeepPrompt
	}
	return nil
}

func (m *Model) submitColumnChoice(value string) error {
	if m.board == nil {
		return errors.New("no board is open")
	}
	number, err := strconv.Atoi(strings.TrimSpace(value))
	columns := m.board.board.Columns
	if err != nil || number < 1 || number > len(columns) {
		return errors.New("enter a column number from the list")
	}
	if m.creation == nil {
		m.creation = &creationRequest{kind: "board-text", boardPath: m.board.path, boardRevision: m.board.snapshot.Revision}
	}
	if m.creation.boardRevision != m.board.snapshot.Revision {
		// The chooser listed a different revision. Show the full current board
		// rather than mapping a stale ordinal onto a new destination.
		m.creation.hasColumn = false
		m.creation.boardRevision = m.board.snapshot.Revision
		m.openColumnChooser()
		if m.prompt != nil {
			m.prompt.err = "The board changed on disk. Choose the destination again."
		}
		return errKeepPrompt
	}
	m.captureCreationColumn(number - 1)
	m.resumeCreationPrompt()
	return errKeepPrompt
}

func (m *Model) beginNewBoard() {
	paths := m.vaultPaths()
	if len(paths) == 0 {
		m.setMessage("Connect an Obsidian vault before creating a board.", true)
		return
	}
	if len(paths) == 1 {
		m.openBoardFolderChoice(paths[0])
		return
	}
	var lines []string
	for i, path := range paths {
		lines = append(lines, fmt.Sprintf("%d. %s", i+1, path))
	}
	m.openPrompt("new-board-vault", "Choose vault", "", strings.Join(lines, "\n"))
	m.prompt.choices = append([]string(nil), paths...)
}

func boardFolders(root string) ([]string, error) {
	var folders []string
	err := filepath.WalkDir(root, func(path string, entry os.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if !entry.IsDir() {
			return nil
		}
		if path != root && strings.HasPrefix(entry.Name(), ".") {
			return filepath.SkipDir
		}
		folders = append(folders, path)
		return nil
	})
	return folders, err
}

func (m *Model) openBoardFolderChoice(root string) {
	folders, err := boardFolders(root)
	if err != nil {
		m.setMessage("Cannot list vault folders: "+err.Error(), true)
		return
	}
	var lines []string
	for i, folder := range folders {
		rel, _ := filepath.Rel(root, folder)
		lines = append(lines, fmt.Sprintf("%d. %s", i+1, rel))
	}
	m.openPrompt("new-board-folder", "Choose folder · "+filepath.Base(root), "", strings.Join(lines, "\n"))
	m.prompt.pendingID = root
	m.prompt.choices = folders
}

func (m *Model) chooseBoardVault(value string) error {
	n, err := strconv.Atoi(value)
	paths := m.prompt.choices
	if err != nil || n < 1 || n > len(paths) {
		return errors.New("choose a listed vault number")
	}
	m.openBoardFolderChoice(paths[n-1])
	return errKeepPrompt
}

func (m *Model) chooseBoardFolder(value string) error {
	root := m.prompt.pendingID
	folders := m.prompt.choices
	n, err := strconv.Atoi(value)
	if err != nil || n < 1 || n > len(folders) {
		return errors.New("choose a listed folder number")
	}
	m.openPrompt("new-board", "Create new board", "", "Enter a board name in "+folders[n-1])
	m.prompt.pendingID = root
	m.prompt.savedNote = folders[n-1]
	return errKeepPrompt
}

func (m *Model) submitNewBoard(raw string) error {
	name, err := cardcreation.ValidateTitle(raw)
	if err != nil {
		return err
	}
	root := m.prompt.pendingID
	folder := m.prompt.savedNote
	folders, err := boardFolders(root)
	if err != nil {
		return err
	}
	allowed := false
	for _, candidate := range folders {
		if candidate == folder {
			allowed = true
			break
		}
	}
	if !allowed {
		return errors.New("the selected vault folder is no longer available")
	}
	path := filepath.Join(folder, name)
	if !strings.EqualFold(filepath.Ext(path), ".md") {
		path += ".md"
	}
	if info, err := os.Lstat(path); err == nil {
		if !info.Mode().IsRegular() {
			return errors.New("the destination is not a regular file")
		}
		if info.IsDir() {
			return errors.New("choose a Markdown file path, not a folder")
		}
		m.confirmReplaceBoard(path, "")
		return nil
	} else if !errors.Is(err, os.ErrNotExist) {
		return err
	}
	created, err := cardcreation.CreateNoteAt(path, markdown.NewBoardTemplate)
	if err != nil {
		return err
	}
	if !created {
		m.confirmReplaceBoard(path, "The destination appeared while it was being created.")
		return nil
	}
	m.openCreatedBoard(path)
	return nil
}

func (m *Model) confirmReplaceBoard(path, reason string) {
	body := "Replace " + display.SanitizeLine(filepath.Base(path)) + " with a new zero-column Obsidian Kanban board? The existing contents are lost."
	if reason != "" {
		body = reason + " " + body
	}
	m.confirm = &confirmState{
		title:  "Replace board",
		body:   body,
		action: "replace-board:" + path,
	}
	m.mode = ModeConfirm
}

func (m *Model) replaceBoard(path string) {
	if err := m.checkWriteLock(path); err != nil {
		m.setMessage("Board replacement blocked: "+err.Error(), true)
		return
	}
	snapshot, err := safeio.Read(path)
	if err != nil {
		m.setMessage("The destination could not be read: "+err.Error(), true)
		return
	}
	if _, err := safeio.Save(path, markdown.NewBoardTemplate, snapshot.Revision); err != nil {
		if errors.Is(err, safeio.ErrChanged) {
			m.confirmReplaceBoard(path, "The file changed after the confirmation.")
			return
		}
		m.setMessage("Board replacement failed: "+err.Error(), true)
		return
	}
	m.openCreatedBoard(path)
}

func (m *Model) locateBoard(oldPath, raw string) error {
	path, err := canonicalPath(raw)
	if err != nil {
		return err
	}
	if !m.boardAvailable(path) {
		return errors.New("that file does not contain the Obsidian Kanban marker")
	}
	if !m.ws.ReplaceRecentBoard(oldPath, path, titleFor(path)) {
		m.ws.RecordRecentBoard(path, titleFor(path))
	}
	if !m.saveWorkspace() {
		return errors.New("the recovered recent board could not be persisted")
	}
	return m.openBoard(path, true)
}

func (m *Model) openCreatedBoard(path string) {
	if err := m.openBoard(path, true); err != nil {
		m.setMessage("The new board could not be opened: "+err.Error(), true)
		return
	}
	if len(m.board.board.Columns) == 0 {
		m.setMessage("Created an empty board. Use Ctrl+P → Add Column or Space n t to add the first column.", false)
		return
	}
	m.setMessage("Opened board "+display.SanitizeLine(filepath.Base(path))+".", false)
}

func (m *Model) beginJumpColumn() {
	if m.board == nil {
		return
	}
	if len(m.board.board.Columns) == 0 {
		m.setMessage("This board has no columns to jump to.", false)
		return
	}
	var parts []string
	running := map[string]int{}
	for index, column := range m.board.board.Columns {
		running[column.Title]++
		label := fmt.Sprintf("%d %s", index+1, column.Title)
		if running[column.Title] > 1 {
			label += fmt.Sprintf(" (%d)", running[column.Title])
		}
		parts = append(parts, label)
	}
	m.openPrompt("jump-column", "Jump to column", "", "Enter a column number: "+strings.Join(parts, " · "))
}

func (m *Model) submitJumpColumn(value string) error {
	if m.board == nil {
		return errors.New("no board is open")
	}
	number, err := strconv.Atoi(strings.TrimSpace(value))
	columns := m.board.board.Columns
	if err != nil || number < 1 || number > len(columns) {
		return errors.New("enter a column number from the list")
	}
	m.selectBoardColumn(columns[number-1].ID)
	return nil
}

func (m *Model) selectBoardColumn(columnID int) {
	if m.board == nil {
		return
	}
	index := m.boardColumnIndex(columnID)
	m.board.selection = position{Col: index, Row: 0}
	m.board.activeColumn = index
	m.adjustBoardColumns()
	m.ensureVisible()
}

package ui

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	tea "charm.land/bubbletea/v2"

	"crow/tui/internal/capture"
	"crow/tui/internal/display"
	"crow/tui/internal/linkage"
	"crow/tui/internal/markdown"
	"crow/tui/internal/projects"
	"crow/tui/internal/workspace"
)

func (m *Model) openPrompt(kind, title, value, hint string) {
	if kind != "agent-intake" {
		m.intake = nil
	}
	m.prompt = &promptState{kind: kind, title: title, value: value, cursor: len([]rune(value)), err: ""}
	m.promptHintFor(hint)
	m.mode = ModePrompt
}

func (m *Model) promptHintFor(hint string) {
	if m.prompt != nil {
		m.prompt.hint = hint
	}
}

func (m *Model) handlePromptKey(msg tea.KeyPressMsg) tea.Cmd {
	if m.prompt == nil {
		m.mode = ModeNormal
		return nil
	}
	if msg.Code == tea.KeyEscape {
		if m.prompt != nil && m.prompt.kind == "capture-folder" {
			m.pendingFile = nil
			m.pendingDone = nil
		}
		if m.prompt != nil && m.prompt.kind == "merge-key" {
			m.mergeResolve = nil
			m.noteCollision = nil
			m.mode = ModeNormal
			m.prompt = nil
			m.setMessage("Cancelled the note move; both notes and the board were left unchanged.", false)
			return nil
		}
		if m.prompt != nil && m.prompt.kind == "project-folder" {
			m.pendingProjectOpen = nil
		}
		if m.prompt != nil && m.prompt.kind == "agent-intake" {
			m.setMessage("Cancelled the agent request. No card, note, or provider was created.", false)
		}
		m.mode = ModeNormal
		m.prompt = nil
		m.creation = nil
		m.intake = nil
		m.filterDraft = nil
		m.standaloneDraft = nil
		return nil
	}
	if msg.Code == tea.KeyEnter {
		return m.submitPrompt()
	}
	if len(m.prompt.choices) > 0 {
		if msg.Code == tea.KeyDown {
			m.prompt.choiceScroll = min(len(m.prompt.choices)-1, m.prompt.choiceScroll+1)
			return nil
		}
		if msg.Code == tea.KeyUp {
			m.prompt.choiceScroll = max(0, m.prompt.choiceScroll-1)
			return nil
		}
	}
	if msg.Mod&tea.ModCtrl != 0 {
		switch msg.Code {
		case 'u':
			m.prompt.value = ""
			m.prompt.cursor = 0
		case 'w':
			runes := []rune(m.prompt.value)
			cursor := m.prompt.cursor
			for cursor > 0 && runes[cursor-1] == ' ' {
				cursor--
			}
			for cursor > 0 && runes[cursor-1] != ' ' {
				cursor--
			}
			runes = append(runes[:cursor], runes[m.prompt.cursor:]...)
			m.prompt.value = string(runes)
			m.prompt.cursor = cursor
		}
		return nil
	}
	runes := []rune(m.prompt.value)
	switch msg.Code {
	case tea.KeyLeft:
		m.prompt.cursor = clamp(m.prompt.cursor-1, 0, len(runes))
	case tea.KeyRight:
		m.prompt.cursor = clamp(m.prompt.cursor+1, 0, len(runes))
	case tea.KeyHome:
		m.prompt.cursor = 0
	case tea.KeyEnd:
		m.prompt.cursor = len(runes)
	case tea.KeyBackspace:
		if m.prompt.cursor > 0 {
			runes = append(runes[:m.prompt.cursor-1], runes[m.prompt.cursor:]...)
			m.prompt.cursor--
			m.prompt.value = string(runes)
		}
	case tea.KeyDelete:
		if m.prompt.cursor < len(runes) {
			runes = append(runes[:m.prompt.cursor], runes[m.prompt.cursor+1:]...)
			m.prompt.value = string(runes)
		}
	default:
		if msg.Text != "" && msg.Mod&tea.ModAlt == 0 {
			runes = append(runes[:m.prompt.cursor], append([]rune(msg.Text), runes[m.prompt.cursor:]...)...)
			m.prompt.cursor += len([]rune(msg.Text))
			m.prompt.value = string(runes)
		}
	}
	return nil
}

func (m *Model) submitPrompt() tea.Cmd {
	if m.prompt == nil {
		return nil
	}
	value := strings.TrimSpace(m.prompt.value)
	fail := func(err error) tea.Cmd {
		m.prompt.err = err.Error()
		return nil
	}
	kind := m.prompt.kind
	if kind == "agent-intake" {
		cmd, err := m.submitAgentIntake(value)
		if err != nil {
			return fail(err)
		}
		m.prompt = nil
		m.creation = nil
		m.intake = nil
		return cmd
	}
	if strings.HasPrefix(kind, "filter-") {
		if err := m.submitFilterStep(kind, value); err != nil {
			m.prompt.err = err.Error()
			return nil
		}
		if m.filterDraft == nil {
			m.mode = ModeNormal
			m.prompt = nil
		}
		return nil
	}
	if strings.HasPrefix(kind, "sview-edit-") {
		if err := m.submitStandaloneEdit(kind, value); err != nil {
			m.prompt.err = err.Error()
			return nil
		}
		if m.standaloneDraft == nil {
			m.mode = ModeNormal
			m.prompt = nil
		}
		return nil
	}
	if kind == "merge-key" {
		done := m.submitMergeKey(value)
		if !done {
			m.openMergeKeyPrompt()
			return nil
		}
		m.finishMerge()
		return nil
	}
	if kind == "project-folder" {
		target := m.pendingProjectOpen
		if target == nil {
			return fail(errors.New("that project prompt is no longer active"))
		}
		folder, pathErr := canonicalPath(value)
		if pathErr != nil {
			return fail(pathErr)
		}
		info, statErr := os.Stat(folder)
		if statErr != nil || !info.IsDir() {
			return fail(errors.New("enter an existing folder for this project"))
		}
		if setErr := projects.Set(m.projectsPath, target.Project, folder); setErr != nil {
			return fail(setErr)
		}
		m.pendingProjectOpen = nil
		m.prompt = nil
		m.mode = ModeNormal
		return m.openHostAgentWithFolder(*target, folder)
	}
	if kind == "new-agent-card" {
		target, createErr := m.submitBoardAgent(value)
		if createErr != nil {
			return fail(createErr)
		}
		m.prompt = nil
		m.creation = nil
		m.mode = ModeNormal
		return m.openHostAgentTarget(target)
	}
	var err error
	switch kind {
	case "inbox-link-note":
		pendingItemID := m.prompt.pendingID
		err = m.linkInboxExistingNote(pendingItemID, value)
	case "inbox-new":
		if value == "" {
			return fail(errors.New("Enter a title for the Inbox card."))
		}
		result, captureErr := m.inboxService().CaptureRequest(capture.Request{Title: value, Origin: "Crow"})
		if captureErr != nil {
			return fail(captureErr)
		}
		if result.Pending != nil {
			return fail(errors.New(result.Message))
		}
		m.reloadWorkspaceFromDisk()
		m.mode = ModeNormal
		m.prompt = nil
		m.screen = ScreenInbox
		m.inboxTab = 0
		m.inboxCursor = 0
		m.inboxScroll = 0
		m.setMessage(result.Message, false)
		return nil
	case "add-file":
		err = m.addPath(value)
	case "add-vault":
		err = m.addVault(value)
	case "open-board":
		err = m.openBoard(value, true)
	case "relocate":
		err = m.relocateMembership(value)
	case "new-folder":
		if err = m.setNewCardFolder(value); err == nil {
			m.resumeCreationPrompt()
			return nil
		}
	case "set-folder":
		if err = m.setNewCardFolder(value); err == nil {
			if m.creation != nil {
				m.resumeCreationPrompt()
				return nil
			}
			m.setMessage("New-card folder set to "+display.SanitizeLine(m.ws.NewNoteFolder)+".", false)
		}
	case "new-text":
		err = m.submitWorkspaceText(value)
	case "new-markdown":
		if m.screen == ScreenBoard {
			err = m.submitBoardMarkdown(value)
		} else {
			err = m.submitWorkspaceMarkdown(value)
		}
	case "new-board-card":
		err = m.submitBoardText(value)
	case "new-board":
		err = m.submitNewBoard(value)
	case "new-board-vault":
		err = m.chooseBoardVault(value)
	case "new-board-folder":
		err = m.chooseBoardFolder(value)
	case "add-column":
		err = m.submitAddColumn(value)
	case "choose-column":
		err = m.submitColumnChoice(value)
	case "jump-column":
		err = m.submitJumpColumn(value)
	case "board-view-name":
		err = m.submitBoardViewName(value)
	case "locate-board":
		err = m.locateBoard(m.prompt.pendingID, value)
	case "rename-filter":
		err = m.renameFilter(m.prompt.pendingID, value)
	case "rename-sview":
		err = m.renameStandaloneView(m.prompt.pendingID, value)
	case "inbox-title":
		pendingID := m.prompt.pendingID
		if pending, ok := m.ws.PendingCapture(pendingID); ok && pending.Request.NewMarkdown && strings.TrimSpace(m.ws.CaptureFolder) == "" {
			m.pendingDone = &pendingCompleteTarget{id: pendingID, title: value}
			m.openPrompt("capture-folder", "Capture folder", "", "A backing Markdown note is created here. Enter accepts the folder.")
			return nil
		}
		result, err := m.inboxService().CompletePending(pendingID, value)
		if err != nil {
			return fail(err)
		}
		if result.Pending != nil {
			m.prompt.err = result.Message
			return nil
		}
		m.reloadWorkspaceFromDisk()
		m.mode = ModeNormal
		m.prompt = nil
		m.screen = ScreenInbox
		m.inboxTab = 0
		m.inboxCursor = 0
		m.setMessage(result.Message, false)
		return nil
	case "capture-folder":
		if err := m.setCaptureFolder(value); err != nil {
			return fail(err)
		}
		target := m.pendingFile
		complete := m.pendingDone
		m.pendingFile = nil
		m.pendingDone = nil
		m.mode = ModeNormal
		m.prompt = nil
		if complete != nil {
			result, err := m.inboxService().CompletePending(complete.id, complete.title)
			if err != nil {
				m.setMessage(err.Error(), true)
				return nil
			}
			if result.Pending != nil {
				m.setMessage(result.Message, true)
				return nil
			}
			m.reloadWorkspaceFromDisk()
			m.screen = ScreenInbox
			m.inboxTab = 0
			m.inboxCursor = 0
			m.setMessage(result.Message, false)
			return nil
		}
		if target != nil {
			m.requestInboxFile(*target)
			return nil
		}
		m.setMessage("Capture folder set to "+display.SanitizeLine(m.ws.CaptureFolder)+".", false)
		return nil
	case "set-capture-folder":
		err = m.setCaptureFolder(value)
		if err == nil {
			m.setMessage("Inbox capture folder set to "+display.SanitizeLine(m.ws.CaptureFolder)+".", false)
		}
	case "agent-join-file":
		err = m.joinAgentFile(value)
	case "agent-prompts-folder":
		err = m.setAgentPromptFolder(value)
	case "linkage-filter":
		m.linkageFilter = value
		m.linkageCursor = 0
	case "linkage-relink":
		path, pathErr := canonicalPath(value)
		if pathErr != nil {
			err = pathErr
			break
		}
		updated, relinkErr := linkage.Relink(m.ws.LinkageEntries, m.prompt.pendingID, path)
		if relinkErr != nil {
			err = relinkErr
			break
		}
		m.ws.LinkageEntries = updated
		err = m.ws.Save(m.workspacePath)
		if err == nil {
			m.linkageCursor = clamp(m.linkageCursor, 0, max(0, len(m.linkageEntries())-1))
			m.setMessage("Relinked the Linkage entry. Its UUID and loops were kept.", false)
		}
	default:
		err = errors.New("unknown prompt")
	}
	if err != nil {
		if errors.Is(err, errKeepPrompt) {
			return nil
		}
		return fail(err)
	}
	m.prompt = nil
	m.creation = nil
	m.intake = nil
	m.filterDraft = nil
	m.standaloneDraft = nil
	if m.mode == ModePrompt {
		m.mode = ModeNormal
	}
	return nil
}

func (m *Model) handleFilterKey(msg tea.KeyPressMsg) tea.Cmd {
	if msg.Code == tea.KeyEscape {
		m.setActiveFilter("")
		m.filterSelectAll = false
		m.mode = ModeNormal
		return nil
	}
	if msg.Code == tea.KeyEnter {
		m.filterSelectAll = false
		m.mode = ModeNormal
		return nil
	}
	if msg.Mod&tea.ModCtrl != 0 {
		if msg.Code == 'u' {
			m.setActiveFilter("")
			m.filterSelectAll = false
		}
		return nil
	}
	if m.filterSelectAll {
		switch msg.Code {
		case tea.KeyBackspace, tea.KeyDelete:
			m.setActiveFilter("")
			m.filterSelectAll = false
			m.selection = position{}
			m.boardSelectionReset()
			return nil
		default:
			if msg.Text != "" {
				m.setActiveFilter(msg.Text)
				m.filterSelectAll = false
				m.selection = position{}
				m.boardSelectionReset()
				return nil
			}
		}
	}
	current := []rune(m.activeFilter())
	switch msg.Code {
	case tea.KeyBackspace:
		if len(current) > 0 {
			m.setActiveFilter(string(current[:len(current)-1]))
		}
	case tea.KeyDelete:
	default:
		if msg.Text != "" {
			m.setActiveFilter(string(current) + msg.Text)
		}
	}
	m.selection = position{}
	m.boardSelectionReset()
	return nil
}

func (m *Model) boardSelectionReset() {
	if m.board != nil {
		m.board.selection.Row = 0
	}
}

func (m *Model) contextActions() []actionItem {
	var items []actionItem
	if m.screen == ScreenBoard && m.board != nil {
		item := m.selectedBoardItem()
		items = append(items, actionItem{ID: "edit", Title: "Edit card", Detail: "Edit this card block in $VISUAL or $EDITOR", Enabled: item != nil && m.boardLock() == nil})
		items = append(items, actionItem{ID: "links", Title: "Wiki links", Detail: "Resolve links and embeds in this card", Enabled: item != nil})
		items = append(items, actionItem{ID: "move-up", Title: "Move card up", Enabled: item != nil && m.board.selection.Row > 0})
		items = append(items, actionItem{ID: "move-down", Title: "Move card down", Enabled: item != nil && len(m.selectedBoardColumn()) > 1 && m.board.selection.Row < len(m.selectedBoardColumn())-1})
		items = append(items, actionItem{ID: "move-left", Title: "Move card left", Enabled: item != nil && m.board.selection.Col > 0})
		items = append(items, actionItem{ID: "move-right", Title: "Move card right", Enabled: item != nil && m.board.selection.Col < len(m.board.board.Columns)-1})
		for index, column := range m.board.board.Columns {
			items = append(items, actionItem{ID: fmt.Sprintf("board-col:%d", column.ID), Title: "Move to column: " + column.Title, Detail: fmt.Sprintf("Column %d", index+1), Enabled: item != nil && index != m.board.selection.Col})
		}
		items = append(items,
			actionItem{ID: "board-move-inbox", Title: "Move to Inbox", Detail: "Create an Inbox capture and remove this card; linked notes are kept", Enabled: item != nil},
			actionItem{ID: "board-move-board", Title: "Move to board…", Detail: "Choose another board and column; linked notes are kept", Enabled: item != nil},
		)
		items = append(items,
			actionItem{ID: "new-card", Title: "New board card", Enabled: true},
			actionItem{ID: "new-markdown", Title: "New Markdown card", Detail: "Create a note and reference it", Enabled: m.boardLock() == nil},
			actionItem{ID: "agent-new", Title: "New agent session", Detail: "Create a linked card/note, then open Neovim + agent", Enabled: m.sessionsEnabled && m.boardLock() == nil},
			actionItem{ID: "agent-intake", Title: "New card with agent", Detail: "Describe work in natural language; the agent names and creates the card and note", Enabled: m.sessionsEnabled && m.boardLock() == nil},
			actionItem{ID: "add-column", Title: "Add column…", Enabled: m.boardLock() == nil},
			actionItem{ID: "reveal", Title: "Reveal source", Detail: "Show the owning board file", Enabled: true},
			actionItem{ID: "remove-card", Title: "Remove card…", Detail: "Linked notes are kept", Enabled: item != nil && m.boardLock() == nil},
			actionItem{ID: "refresh", Title: "Reload board from disk", Enabled: true},
			actionItem{ID: "back", Title: m.boardBackTitle(), Enabled: true},
			actionItem{ID: "help", Title: "Keyboard help", Enabled: true},
		)
	} else {
		card := m.focusedCard()
		items = append(items, actionItem{ID: "edit", Title: "Edit Markdown", Detail: "Open an isolated draft in $VISUAL or $EDITOR", Enabled: card != nil && card.Locked == nil && !card.Missing})
		items = append(items, actionItem{ID: "links", Title: "Wiki links", Detail: "Resolve links and embeds", Enabled: card != nil})
		items = append(items, actionItem{ID: "move-up", Title: "Move card up", Enabled: card != nil && m.selection.Row > 0})
		items = append(items, actionItem{ID: "move-down", Title: "Move card down", Enabled: card != nil && len(m.columnCards(m.selection.Col)) > 1 && m.selection.Row < len(m.columnCards(m.selection.Col))-1})
		items = append(items, actionItem{ID: "move-left", Title: "Move card left", Enabled: card != nil && m.selection.Col > 0})
		items = append(items, actionItem{ID: "move-right", Title: "Move card right", Enabled: card != nil && m.selection.Col < len(m.visibleWorkflows())-1})
		for index, workflow := range markdown.Workflows {
			enabled := card != nil && index != m.selection.Col
			items = append(items, actionItem{ID: "move-to:" + string(workflow), Title: "Move to " + workflow.Label() + "…", Enabled: enabled})
		}
		items = append(items,
			actionItem{ID: "open-board", Title: "Open as Obsidian board", Detail: "Explicitly open a marked board", Enabled: card != nil},
			actionItem{ID: "relocate", Title: "Relocate membership…", Enabled: card != nil},
			actionItem{ID: "remove-membership", Title: "Remove from workspace…", Detail: "The Markdown file is kept", Enabled: card != nil},
			actionItem{ID: "new-card", Title: "New card…", Enabled: true},
			actionItem{ID: "new-markdown", Title: "New Markdown card…", Detail: "Create an empty note and card", Enabled: true},
			actionItem{ID: "reveal", Title: "Reveal source", Detail: "Show the Markdown file", Enabled: card != nil && !card.Missing},
			actionItem{ID: "set-folder", Title: "Change new-card folder…", Detail: m.ws.NewNoteFolder, Enabled: true},
			actionItem{ID: "set-capture-folder", Title: "Change Inbox capture folder…", Detail: m.ws.CaptureFolder, Enabled: true},
			actionItem{ID: "add-file", Title: "Add Markdown file…", Enabled: true},
			actionItem{ID: "add-vault", Title: "Add vault folder…", Enabled: true},
			actionItem{ID: "vaults", Title: "Remove vault authorization…", Enabled: len(m.ws.Vaults) > 0},
			actionItem{ID: "open-board-prompt", Title: "Open Obsidian board…", Enabled: true},
			actionItem{ID: "refresh", Title: "Refresh from disk", Enabled: true},
			actionItem{ID: "help", Title: "Keyboard help", Enabled: true},
		)
	}
	help := items[len(items)-1]
	items = append(items[:len(items)-1], m.automationContextActions()...)
	items = append(items, m.t3ContextActions()...)
	items = append(items, m.agentContextActions()...)
	items = append(items, m.sessionContextActions()...)
	items = append(items, help)
	return items
}

func (m *Model) openActions() {
	m.actionMenu = &actionMenuState{items: m.contextActions()}
	m.mode = ModeAction
}

func (m *Model) handleActionKey(msg tea.KeyPressMsg) tea.Cmd {
	if m.actionMenu == nil {
		m.mode = ModeNormal
		return nil
	}
	if msg.Code == tea.KeyEscape || msg.Text == "q" {
		m.mode = ModeNormal
		m.actionMenu = nil
		return nil
	}
	switch msg.Code {
	case tea.KeyUp:
		m.moveActionCursor(-1)
	case tea.KeyDown:
		m.moveActionCursor(1)
	case tea.KeyEnter:
		if m.actionMenu.cursor >= 0 && m.actionMenu.cursor < len(m.actionMenu.items) {
			item := m.actionMenu.items[m.actionMenu.cursor]
			if item.Enabled {
				m.actionMenu = nil
				m.mode = ModeNormal
				return m.runAction(item.ID)
			}
		}
	default:
		switch msg.Text {
		case "j":
			m.moveActionCursor(1)
		case "k":
			m.moveActionCursor(-1)
		default:
			if len(msg.Text) == 1 {
				for _, item := range m.actionMenu.items {
					if item.Enabled && item.Key != "" && item.Key == msg.Text {
						m.actionMenu = nil
						m.mode = ModeNormal
						return m.runAction(item.ID)
					}
				}
			}
		}
	}
	return nil
}

func (m *Model) moveActionCursor(direction int) {
	if m.actionMenu == nil || len(m.actionMenu.items) == 0 {
		return
	}
	count := len(m.actionMenu.items)
	for step := 0; step < count; step++ {
		m.actionMenu.cursor = (m.actionMenu.cursor + direction + count) % count
		if m.actionMenu.items[m.actionMenu.cursor].Enabled {
			return
		}
	}
}

func (m *Model) runAction(id string) tea.Cmd {
	if m.runAutomationAction(id) || m.runT3Action(id) {
		return nil
	}
	if strings.HasPrefix(id, "inbox-") {
		return m.runInboxAction(id)
	}
	if strings.HasPrefix(id, "linkage-") {
		return m.runLinkageAction(id)
	}
	if handled, cmd := m.runAgentAction(id); handled {
		return cmd
	}
	if id == "session-edit-note" {
		return m.startHostEditCard()
	}
	if m.runSessionAction(id) {
		return nil
	}
	switch id {
	case "edit":
		if m.openSelectedDetail() {
			return m.startEdit()
		}
	case "links":
		if m.openSelectedDetail() {
			m.openLinks()
		}
	case "move-up":
		if m.screen == ScreenBoard {
			m.moveBoard(0, -1)
		} else {
			m.moveSelected(0, -1)
		}
	case "move-down":
		if m.screen == ScreenBoard {
			m.moveBoard(0, 1)
		} else {
			m.moveSelected(0, 1)
		}
	case "move-left":
		if m.screen == ScreenBoard {
			m.moveBoard(-1, 0)
		} else {
			m.moveSelected(-1, 0)
		}
	case "move-right":
		if m.screen == ScreenBoard {
			m.moveBoard(1, 0)
		} else {
			m.moveSelected(1, 0)
		}
	case "open-board":
		m.openBoardFromSelected()
	case "relocate":
		card := m.focusedCard()
		if card != nil {
			m.openPrompt("relocate", "Relocate "+display.SanitizeLine(card.Filename), card.Path, "Enter the current path of the Markdown file. The source is not modified.")
		}
	case "remove-membership":
		card := m.focusedCard()
		if card != nil {
			m.confirm = &confirmState{
				title:  "Remove from workspace",
				body:   "Remove " + display.SanitizeLine(card.Filename) + " from the workspace? The Markdown file stays on disk.",
				action: "remove-membership",
			}
			m.mode = ModeConfirm
		}
	case "board-move-inbox":
		m.beginBoardTransfer("inbox")
	case "board-move-board":
		m.beginBoardTransfer("board")
	case "remove-card":
		item := m.selectedBoardItem()
		if item != nil {
			m.confirm = &confirmState{
				title:  "Remove board card",
				body:   "Remove “" + display.SanitizeLine(item.Text) + "” from this board? Linked notes are kept. The board Markdown is rewritten.",
				action: "remove-card",
			}
			m.mode = ModeConfirm
		}
	case "new-card":
		m.beginNewCard()
	case "new-markdown":
		m.beginNewMarkdownCard()
	case "add-column":
		m.beginAddColumn()
	case "jump-column":
		m.beginJumpColumn()
	case "save-view":
		m.saveCurrentFilter()
	case "reveal":
		m.revealSelectedSource()
	case "set-folder":
		m.openPrompt("set-folder", "New card folder", m.ws.NewNoteFolder, "Backing Markdown notes are created here.")
	case "set-capture-folder":
		m.openPrompt("set-capture-folder", "Inbox capture folder", m.ws.CaptureFolder, "Captured cards and filed notes are created here.")
	case "add-file":
		m.openPrompt("add-file", "Add Markdown file", "", "Enter adds a membership; the source stays in place.")
	case "add-vault":
		m.openPrompt("add-vault", "Add vault folder", "", "Authorized notes are indexed for links, not added as cards.")
	case "open-board-prompt":
		m.openPrompt("open-board", "Open Obsidian board", "", "Requires the kanban-plugin marker in front matter.")
	case "refresh":
		return m.reloadCurrent()
	case "app-editor":
		m.openAppEditor()
	case "app-obsidian":
		m.openAppObsidian()
	case "board-back":
		return m.goBack()
	case "board-close-current":
		if m.screen == ScreenBoard && m.board != nil {
			m.closeOpenBoard(m.board.path)
		} else {
			m.setMessage("No board is open to close.", false)
		}
	case "back":
		if m.screen == ScreenBoard {
			m.returnFromBoard()
		}
	case "help":
		m.mode = ModeHelp
	default:
		if strings.HasPrefix(id, "move-to:") {
			if workflow, ok := markdown.ParseWorkflow(strings.TrimPrefix(id, "move-to:")); ok {
				m.moveSelectedTo(workflow)
			}
		}
		if strings.HasPrefix(id, "board-col:") {
			var columnID int
			if _, err := fmt.Sscanf(strings.TrimPrefix(id, "board-col:"), "%d", &columnID); err == nil {
				m.moveBoardToColumn(columnID)
			}
		}
		if strings.HasPrefix(id, "board-switch:") {
			m.switchOpenBoard(strings.TrimPrefix(id, "board-switch:"))
		}
		if strings.HasPrefix(id, "board-close:") {
			m.closeOpenBoard(strings.TrimPrefix(id, "board-close:"))
		}
	}
	return nil
}

func (m *Model) moveSelectedTo(workflow markdown.Workflow) {
	card := m.focusedCard()
	if card == nil || card.Status == workflow {
		return
	}
	if card.Locked != nil {
		m.setMessage("Locked by "+display.SanitizeLine(card.Locked.Owner)+"; move is disabled.", true)
		return
	}
	if m.blockMoveForActiveRun() {
		return
	}
	index := -1
	var item = card.Membership
	for i, file := range m.ws.Files {
		if file.ID == card.Membership.ID {
			index = i
			item = file
			break
		}
	}
	if index < 0 {
		return
	}
	m.ws.Files = append(m.ws.Files[:index], m.ws.Files[index+1:]...)
	item.Override = workflow
	m.ws.Files = append([]workspace.File{item}, m.ws.Files...)
	if !m.saveWorkspace() {
		return
	}
	m.refresh()
	for col, candidate := range m.visibleWorkflows() {
		if candidate == workflow {
			m.selection = position{Col: col}
		}
	}
	m.adjustColumns()
	m.setMessage("Moved to "+workflow.Label()+". Workspace placement changed; the source note was not rewritten.", false)
	m.dispatchMoveEvents(workspaceAutomationEvent(*card, card.Status), workspaceAutomationEvent(*card, workflow))
}

func (m *Model) moveBoardToColumn(columnID int) {
	if m.board == nil {
		return
	}
	if lock := m.boardLock(); lock != nil {
		m.setMessage("Board locked by "+display.SanitizeLine(lock.Owner)+"; move is disabled.", true)
		return
	}
	item := m.selectedBoardItem()
	if item == nil {
		return
	}
	if m.blockMoveForActiveRun() {
		return
	}
	sourceColumn := m.board.board.Columns[m.board.selection.Col]
	if sourceColumn.ID == columnID {
		return
	}
	source := boardAutomationEvent(m.board.path, m.board.board.Columns, sourceColumn, *item)
	updated, err := markdown.MoveTask(m.board.snapshot.Text, item.ID, columnID, 0)
	if err != nil {
		m.setMessage("The card could not be moved: "+err.Error(), true)
		return
	}
	destination := 0
	destinationColumnID := columnID
	for index, column := range m.board.board.Columns {
		if column.ID == columnID {
			destination = index
			destinationColumnID = column.ID
		}
	}
	previousDestinationColumnID := destinationColumnID
	if err := m.commitBoard(updated); err != nil {
		return
	}
	m.board.selection = position{Col: destination, Row: 0}
	m.adjustBoardColumns()
	m.setMessage("Moved board card. Only the board file was rewritten.", false)
	m.dispatchBoardMove(source, destination, previousDestinationColumnID)
}

func (m *Model) handleConfirmKey(msg tea.KeyPressMsg) tea.Cmd {
	if m.confirm == nil {
		m.mode = ModeNormal
		return nil
	}
	if msg.Code == tea.KeyEscape || msg.Text == "n" {
		action := m.confirm.action
		if action == "automation-rebind" && m.bindings != nil {
			m.confirm = nil
			m.bindings.target = nil
			m.mode = ModeBindings
			m.setMessage("Cancelled the rebind confirmation; the automation rules were not changed.", false)
			return nil
		}
		if strings.HasPrefix(action, "automation-rule-") && m.rules != nil {
			m.confirm = nil
			m.rules.edit = nil
			m.rules.choosing = false
			m.mode = ModeRules
			m.setMessage("Cancelled the rule change; the automation rules were not changed.", false)
			return nil
		}
		if action == "script-close-discard" && m.script != nil {
			m.confirm = nil
			m.mode = ModeScriptSplit
			m.setMessage("Cancelled closing the split editor. The buffer is unchanged and the file was not written.", false)
			return nil
		}
		if action == "quit-agent-runs" && m.agent != nil {
			m.confirm = nil
			m.mode = ModeAgent
			return nil
		}
		if action == "discard-agent-draft" {
			m.pendingAgentDiscard = nil
			if m.agent != nil {
				m.confirm = nil
				m.mode = ModeAgent
				return nil
			}
		}
		if m.detail != nil {
			m.mode = ModeDetail
		} else {
			m.mode = ModeNormal
		}
		m.confirm = nil
		return nil
	}
	if msg.Code == tea.KeyEnter || msg.Text == "y" {
		action := m.confirm.action
		if action == "automation-rebind" {
			m.confirm = nil
			return m.applyBindingRebind()
		}
		if strings.HasPrefix(action, "automation-rule-") {
			m.confirm = nil
			return m.applyRuleEdit()
		}
		if action == "script-close-discard" {
			m.confirm = nil
			m.closeScriptSplit()
			return nil
		}
		m.confirm = nil
		m.mode = ModeNormal
		if strings.HasPrefix(action, "automation-allow:") {
			m.runAutomationAction(action)
			return nil
		}
		switch action {
		case "remove-membership":
			m.removeMembership()
		case "remove-card":
			m.removeSelectedBoardCard()
		case "reload-disk":
			m.reloadDiskAction()
		case "discard-draft":
			m.discardDraftAction()
		case "discard-agent-draft":
			if m.pendingAgentDiscard != nil {
				m.discardAgentDraft(*m.pendingAgentDiscard)
			}
			m.pendingAgentDiscard = nil
		case "quit-agent-runs":
			if !m.stopAllAgentRuntimes() {
				return nil
			}
			m.quit = true
			m.mode = ModeNormal
			return tea.Quit
		default:
			if strings.HasPrefix(action, "replace-board:") {
				m.replaceBoard(strings.TrimPrefix(action, "replace-board:"))
			}
			if strings.HasPrefix(action, "remove-filter:") {
				m.removeFilter(strings.TrimPrefix(action, "remove-filter:"))
			}
			if strings.HasPrefix(action, "sview-remove:") {
				m.removeStandaloneView(strings.TrimPrefix(action, "sview-remove:"))
			}
			if strings.HasPrefix(action, "remove-vault:") {
				m.removeVault(strings.TrimPrefix(action, "remove-vault:"))
			}
			if strings.HasPrefix(action, "inbox-remove:") {
				itemID := strings.TrimPrefix(action, "inbox-remove:")
				if err := workspace.Mutate(m.workspacePath, func(ws *workspace.Workspace) error {
					ws.RemoveInboxItem(itemID)
					return nil
				}); err != nil {
					m.setMessage("The Inbox item could not be removed: "+err.Error(), true)
					return nil
				}
				m.reloadWorkspaceFromDisk()
				m.screen = ScreenInbox
				m.setMessage("Removed the Inbox item. No note or attachment was deleted.", false)
			}
			if strings.HasPrefix(action, "inbox-cancel-pending:") {
				m.cancelPending(strings.TrimPrefix(action, "inbox-cancel-pending:"))
				m.screen = ScreenInbox
			}
			if strings.HasPrefix(action, "inbox-cancel-reserved:") {
				requestID := strings.TrimPrefix(action, "inbox-cancel-reserved:")
				if err := workspace.Mutate(m.workspacePath, func(ws *workspace.Workspace) error {
					ws.RemoveRequest(requestID)
					return nil
				}); err != nil {
					m.setMessage("The request receipt could not be released: "+err.Error(), true)
					return nil
				}
				m.reloadWorkspaceFromDisk()
				m.screen = ScreenInbox
				m.setMessage("Released the interrupted request receipt.", false)
			}
		}
	}
	return nil
}

func (m *Model) removeVault(path string) {
	canonical, err := canonicalPath(path)
	if err != nil {
		canonical = path
	}
	for _, vault := range m.ws.Vaults {
		candidate, err := canonicalPath(vault.Path)
		if err != nil {
			candidate = vault.Path
		}
		if candidate == canonical {
			m.ws.RemoveVault(vault.ID)
			if !m.saveWorkspace() {
				return
			}
			m.refresh()
			m.setMessage("Removed vault authorization for "+display.SanitizeLine(filepath.Base(path))+". Files were not deleted.", false)
			return
		}
	}
	m.setMessage("That vault was no longer authorized.", false)
}

func (m *Model) helpLines() []string {
	return []string{
		"Crow terminal — keyboard help",
		"",
		"Navigation",
		"  arrows / h j k l     move focus between cards and columns",
		"  tab / shift+tab      next / previous column",
		"  enter                open focused card; reconnect a card's live agent session",
		"  escape               back or clear filter",
		"  q                    quit (ctrl+c always quits)",
		"",
		"Daily workflow",
		"  e                    edit focused note in $VISUAL or $EDITOR",
		"  space space          edit the selected card note in Neovim full-screen (reuses a live editor)",
		"  shift+arrows         move the selected card left/down/up/right",
		"  shift+h/j/k/l        move the selected card left/down/up/right",
		"  shift+backspace      on a board: delete the focused card",
		"  space                leader popup · key sequences, arrows, enter",
		"  space shift+A        open Neovim + agent CLI split (live session host, survives navigation/relaunch)",
		"  space j p            join a prompt snapshot (built-in Write a spec first)",
		"  space j f            join an existing file as read-only context",
		"  space j x / j c      remove the last join / clear all joins",
		"  space r              reveal the card's source file in the file manager",
		"  space k              open the card's linked Kanban board",
		"  space a              apps: T3 Code, Obsidian and the default editor",
		"  space o              open boards: switch, close and go back",
		"  space n t            create a board or backing-note card",
		"  space n m            create an empty note and reference it from a card",
		"  space n w            new card with agent (natural language; creates card and note in session)",
		"  space f r            reload the current board or note from disk",
		"  space u b            review stale board-column automation bindings",
		"  space u r            inspect rules and edit rules/script sources",
		"  m                    full contextual action list",
		"  n                    new card / backing note (standalone boards)",
		"  i                    Inbox: active, filed and incomplete captures",
		"  b                    Inbox: jump to a Kanban board; on a board, return to Inbox",
		"  ctrl+l               Linkage history; import or open references",
		"  a                    add a Markdown file (searchable in Ctrl+P)",
		"  o                    Inbox: open the selected Linkage reference",
		"  /                    filter the focused standalone board",
		"  r                    reload from disk",
		"  ctrl+p, cmd+p or P   command palette: boards, commands, rules, note search",
		"",
		"Notes and boards",
		"  • Crow starts in Inbox; the fixed aggregate workflow board is retired from normal navigation.",
		"  • b in Inbox opens the board-only jump list: open, recent and discovered marked boards.",
		"  • Ctrl+P/Command+P searches commands, boards and views; authorized notes appear once you type a query.",
		"  • Archive/Archived folders and Obsidian Excluded files are omitted from palette and board-jump listings.",
		"  • Space o on a board switches, closes and retraces open boards; Esc or b returns to Inbox.",
		"  • Standalone board columns use the actual terminal width; arrows follow focus horizontally.",
		"",
		"Editing and safety",
		"  • double leader opens the card note (unlinked board cards convert to a note beside the board)",
		"  • the legacy e edit still uses an isolated draft with a guarded save",
		"  • an external change keeps the draft and never overwrites the disk file",
		"  • board moves rewrite only that board; legacy workspace placement records stay compatible",
		"  • locked cards are readable but cannot be edited or moved",
		"  • CROW_LOCK_FIXTURE provides development-only advisory locks",
		"",
		"Persistent Neovim / agent session",
		"  ctrl+g               switch pane focus (split)",
		"  ctrl+o               return to split from full-screen editor",
		"  ctrl+b               return to board; processes keep running in the background host",
		"  ctrl+r               reset editor immediately (no confirmation)",
		"  ctrl+n               reset agent (previous conversation stays in history)",
		"  ctrl+shift+r         reset editor and agent together",
		"  ctrl+t               session history; enter resumes a restorable conversation",
		"",
		"Active agent session tabs",
		"  Active strip         top of every screen; Do and In Progress board cards with live agent sessions",
		"  Shift+Command+[ / ]  previous / next tab (wraps; from a non-tab screen: last / first)",
		"  Shift+Command+1..9   open the numbered tab; extra tabs have no number shortcut",
		"  " + m.keybindings.PreviousTab + " / " + m.keybindings.NextTab + "  configurable previous / next alternatives",
		"  " + m.keybindings.TabList + "             configurable Active list (also Command Palette: Active tabs…)",
		"  terminal limits      Command/Super chords depend on terminal/multiplexer delivery; use the configurable",
		"                       bindings and Active list where Super chords are intercepted or unavailable",
		"  switching never      starts, resets or stops a provider; dirty buffers, modals and conflicts stay guarded",
		"  configurable in     keybindings.json beside the workspace or CROW_KEYBINDINGS_PATH",
		"  project folders     project-folders.json beside the workspace or CROW_PROJECT_FOLDERS_PATH",
		"  role models         roles.json beside the workspace or CROW_ROLES_PATH (crow card roles)",
		"",
		"Agent panel (legacy injected adapter)",
		"  tab                  switch terminal/draft focus (Escape follows focus)",
		"  ctrl+s / ctrl+z      save the Crow draft / undo the last applied edit",
		"  ctrl+v               toggle Direct apply and Review changes",
		"  ctrl+y / ctrl+x      apply or reject a review",
		"  ctrl+o               insert newly joined prompts (never submits)",
		"  ctrl+r / ctrl+n      retry the conversation / start a new session",
		"  ctrl+\\               detach; a live provider keeps running",
		"",
		"Install",
		"  cd tui && mkdir -p ../build && go build -o ../build/crow-terminal ./cmd/crow",
		"  CROW_WORKSPACE_PATH points at an isolated terminal workspace JSON.",
		"",
		"Press ? or escape to close help.",
	}
}

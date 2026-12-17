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
	"crow/tui/internal/filing"
	"crow/tui/internal/ingress"
	"crow/tui/internal/linkage"
	"crow/tui/internal/markdown"
	"crow/tui/internal/workspace"
)

type pendingFileTarget struct {
	itemID      string
	workflow    markdown.Workflow
	boardPath   string
	columnIndex int
	useBoard    bool
}

type inboxRow struct {
	pending *pendingCaptureRow
	item    *capture.Item
}

type pendingCaptureRow struct {
	ID       string
	Title    string
	Prefill  string
	Message  string
	Body     string
	Reserved bool
}

func (m *Model) openInbox() {
	if m.mode != ModeNormal {
		return
	}
	if m.screen != ScreenInbox {
		m.inboxReturn = m.screen
	}
	m.screen = ScreenInbox
	m.mode = ModeNormal
	m.inboxCursor = 0
	m.inboxScroll = 0
	m.inboxTransfer = nil
	m.setMessage("Inbox · active and filed captures. Enter opens, b jumps to boards, Space leader, m actions, tab switches.", false)
}

func (m *Model) handleInboxKey(msg tea.KeyPressMsg) tea.Cmd {
	if isPaletteShortcut(msg) {
		return m.openPalette()
	}
	if msg.Mod&tea.ModCtrl != 0 {
		switch msg.Code {
		case 'l':
			m.openLinkage()
			return nil
		}
	}
	if m.isLeaderKey(msg) {
		m.openLeader()
		return nil
	}
	switch msg.Code {
	case tea.KeyEscape:
		m.returnFromInbox()
		return nil
	case tea.KeyTab:
		m.switchInboxTab(1)
		return nil
	case tea.KeyLeft:
		m.moveInboxFocus(-1, 0)
		return nil
	case tea.KeyRight:
		m.moveInboxFocus(1, 0)
		return nil
	case tea.KeyUp:
		m.moveInboxFocus(0, -1)
		return nil
	case tea.KeyDown:
		m.moveInboxFocus(0, 1)
		return nil
	case tea.KeyEnter:
		m.activateInboxRow()
		return nil
	}
	switch msg.Text {
	case "q":
		if m.inboxReturn == ScreenInbox || (m.inboxReturn == ScreenBoard && m.board == nil) {
			return m.quitModel()
		}
		m.returnFromInbox()
	case "h":
		m.moveInboxFocus(-1, 0)
	case "l":
		m.moveInboxFocus(1, 0)
	case "j":
		m.moveInboxFocus(0, 1)
	case "k":
		m.moveInboxFocus(0, -1)
	case "g":
		m.inboxCursor = 0
		m.inboxScroll = 0
	case "G":
		m.inboxCursor = max(0, len(m.inboxRows())-1)
	case "v":
		m.switchInboxTab(1)
	case "f", "m":
		m.openInboxActions()
	case "o":
		m.openInboxRowLink()
	case "u":
		m.openInboxRowSource()
	case "x":
		m.removeInboxRow()
	case "a":
		m.openPrompt("add-file", "Add Markdown file", "", "Enter adds a workspace membership; the note stays searchable in Ctrl+P.")
	case "n":
		m.openPrompt("inbox-new", "New Inbox card", "", "Enter a title; Escape cancels.")
	case "p":
		m.resumeFirstPending()
	case "r":
		m.reloadWorkspaceFromDisk()
		m.setMessage("Reloaded Inbox from disk.", false)
	case "b":
		return m.openBoardJump()
	case "?":
		m.mode = ModeHelp
	}
	return nil
}

func (m *Model) switchInboxTab(delta int) {
	m.inboxTab = ((m.inboxTab+delta)%2 + 2) % 2
	m.inboxCursor = 0
	m.inboxScroll = 0
}

func (m *Model) returnFromInbox() {
	m.mode = ModeNormal
	m.detail = nil
	switch {
	case m.inboxReturn == ScreenBoard && m.board != nil:
		m.screen = ScreenBoard
	case m.inboxReturn == ScreenLinkage:
		m.screen = ScreenLinkage
	case m.inboxReturn == ScreenWorkspace:
		m.screen = ScreenWorkspace
		m.clampSelection()
		m.adjustColumns()
	default:
		// Inbox is a root public screen: Escape must not expose the retired
		// aggregate status board.
		m.screen = ScreenInbox
		m.inboxReturn = ScreenInbox
	}
}

const inboxTileHeight = 5

// inboxWallColumns makes the Inbox a responsive card wall: one stacked card
// column at narrow widths, two at medium widths and three at wide widths.
func (m *Model) inboxWallColumns() int {
	width := m.width
	if width <= 0 {
		width = 100
	}
	switch {
	case width >= 104:
		return 3
	case width >= 68:
		return 2
	default:
		return 1
	}
}

func inboxTileWidth(width, columns int) int {
	if width <= 0 {
		width = 100
	}
	if columns <= 1 {
		return width
	}
	const gutter = 2
	return max(10, (width-gutter*(columns-1))/columns)
}

// moveInboxFocus moves focus spatially through the card wall. Horizontal Vim
// and arrow moves stay within a row; vertical moves keep the same card column
// where the next row allows it. At narrow widths the single stack only moves
// vertically.
func (m *Model) moveInboxFocus(dx, dy int) {
	rows := m.inboxRows()
	if len(rows) == 0 {
		m.inboxCursor = 0
		m.inboxScroll = 0
		return
	}
	cursor := clamp(m.inboxCursor, 0, len(rows)-1)
	columns := m.inboxWallColumns()
	if columns <= 1 {
		if dy != 0 {
			cursor = clamp(cursor+dy, 0, len(rows)-1)
		}
		m.inboxCursor = cursor
		return
	}
	row := cursor / columns
	col := cursor % columns
	if dx != 0 {
		rowStart := row * columns
		rowEnd := min(len(rows), rowStart+columns)
		next := cursor + dx
		if next >= rowStart && next < rowEnd {
			cursor = next
		}
		m.inboxCursor = cursor
		return
	}
	if dy != 0 {
		maxRow := (len(rows) - 1) / columns
		targetRow := clamp(row+dy, 0, maxRow)
		rowStart := targetRow * columns
		rowWidth := min(columns, len(rows)-rowStart)
		targetCol := min(col, rowWidth-1)
		cursor = rowStart + targetCol
		m.inboxCursor = cursor
	}
}

func (m *Model) inboxRows() []inboxRow {
	var items []capture.Item
	if m.inboxTab == 0 {
		items = m.ws.ActiveInbox()
	} else {
		items = m.ws.FiledInbox()
	}
	rows := make([]inboxRow, 0, len(items)+len(m.ws.PendingCaptures))
	for index := range items {
		item := items[index]
		rows = append(rows, inboxRow{item: &item})
	}
	if m.inboxTab == 0 {
		for _, pending := range m.ws.PendingCaptureList() {
			row := &pendingCaptureRow{
				ID:      pending.ID,
				Title:   pending.Request.EffectiveTitle(),
				Prefill: pending.Request.EffectiveTitle(),
				Message: pending.Message,
				Body:    pending.Request.Body,
			}
			if row.Title == "" {
				row.Title = firstLine(row.Body)
			}
			if row.Title == "" {
				row.Title = "Incomplete capture"
			}
			rows = append(rows, inboxRow{pending: row})
		}
		for _, requestID := range m.ws.ReservedRequestIDs() {
			rows = append(rows, inboxRow{pending: &pendingCaptureRow{
				ID:       requestID,
				Title:    "Interrupted capture",
				Message:  "A previous process reserved this request. Retry it from the caller or cancel the receipt.",
				Reserved: true,
			}})
		}
	}
	return rows
}

func (m *Model) selectedInboxRow() inboxRow {
	rows := m.inboxRows()
	if len(rows) == 0 {
		return inboxRow{}
	}
	return rows[clamp(m.inboxCursor, 0, len(rows)-1)]
}

func (m *Model) activateInboxRow() {
	row := m.selectedInboxRow()
	switch {
	case row.pending != nil:
		m.openPendingPrompt(row.pending)
	case row.item != nil:
		m.openInboxDetail(*row.item)
	}
}

func (m *Model) openPendingPrompt(pending *pendingCaptureRow) {
	if pending.Reserved {
		m.setMessage("This is an interrupted request receipt. Retry the original capture, or press x to cancel the receipt.", false)
		return
	}
	title := pending.Prefill
	m.prompt = &promptState{
		kind:      "inbox-title",
		title:     "Complete capture",
		value:     title,
		cursor:    len([]rune(title)),
		pendingID: pending.ID,
		hint:      "The supplied text, URL and Linkage reference are retained. Enter commits to Inbox; Esc keeps it incomplete.",
	}
	m.mode = ModePrompt
}

func (m *Model) resumeFirstPending() {
	pending := m.ws.PendingCaptureList()
	if len(pending) == 0 {
		m.setMessage("No incomplete captures are waiting.", false)
		return
	}
	first := pending[0]
	row := &pendingCaptureRow{ID: first.ID, Title: first.Request.EffectiveTitle(), Prefill: first.Request.EffectiveTitle(), Message: first.Message, Body: first.Request.Body}
	m.openPendingPrompt(row)
}

func (m *Model) removeInboxRow() {
	row := m.selectedInboxRow()
	switch {
	case row.pending != nil && row.pending.Reserved:
		m.confirm = &confirmState{
			title:  "Cancel interrupted capture",
			body:   "Release this request receipt? No Inbox card exists for it.",
			action: "inbox-cancel-reserved:" + row.pending.ID,
		}
		m.mode = ModeConfirm
	case row.pending != nil:
		m.confirm = &confirmState{
			title:  "Cancel incomplete capture",
			body:   "Discard this incomplete capture and its staged hand-off? No Inbox card exists for it.",
			action: "inbox-cancel-pending:" + row.pending.ID,
		}
		m.mode = ModeConfirm
	case row.item != nil && !row.item.IsFiled():
		m.confirm = &confirmState{
			title:  "Remove Inbox card",
			body:   "Remove “" + display.SanitizeLine(row.item.Title) + "” from Inbox? No note or attachment is deleted.",
			action: "inbox-remove:" + row.item.ID,
		}
		m.mode = ModeConfirm
	case row.item != nil:
		m.setMessage("Filed Inbox history is retained. No action was taken.", false)
	}
}

func (m *Model) openInboxRowLink() {
	row := m.selectedInboxRow()
	if row.item == nil {
		m.setMessage("That incomplete capture has no linked reference yet.", false)
		return
	}
	m.openInboxLink(*row.item)
}

func (m *Model) openInboxRowSource() {
	row := m.selectedInboxRow()
	if row.item == nil {
		return
	}
	m.openInboxSource(*row.item)
}

func (m *Model) openInboxActions() {
	row := m.selectedInboxRow()
	m.inboxTarget = nil
	if row.pending != nil {
		items := []actionItem{
			{ID: "inbox-resume:" + row.pending.ID, Title: "Complete capture", Detail: row.pending.Message, Enabled: !row.pending.Reserved},
			{ID: "inbox-cancel:" + row.pending.ID, Title: "Cancel incomplete capture…", Detail: "No Inbox row exists", Enabled: true},
			{ID: "inbox-import-linkage", Title: "Import Linkage history", Enabled: true},
			{ID: "inbox-linkage", Title: "Linkage history", Enabled: true},
		}
		if row.pending.Reserved {
			items[0].Title = "Interrupted request"
			items[0].Detail = row.pending.Message
		}
		m.actionMenu = &actionMenuState{items: items}
		m.mode = ModeAction
		return
	}
	if row.item == nil {
		m.actionMenu = &actionMenuState{items: []actionItem{
			{ID: "inbox-import-linkage", Title: "Import Linkage history", Enabled: true},
			{ID: "inbox-linkage", Title: "Linkage history", Enabled: true},
		}}
		m.mode = ModeAction
		return
	}
	m.actionMenu = &actionMenuState{items: m.inboxActionsFor(*row.item)}
	m.inboxTarget = row.item
	m.mode = ModeAction
}

func (m *Model) inboxActionsFor(item capture.Item) []actionItem {
	var items []actionItem
	items = append(items,
		actionItem{ID: "inbox-open-link", Title: "Open Linkage reference", Detail: item.RawLink, Enabled: item.RawLink != ""},
		actionItem{ID: "inbox-open-source", Title: "Open web source", Detail: item.SourceURL, Enabled: item.SourceURL != ""},
	)
	for index, attachment := range item.Attachments {
		items = append(items,
			actionItem{ID: fmt.Sprintf("inbox-attachment:%d", index), Title: "Open attachment: " + attachment.Name, Detail: attachment.Path, Enabled: true},
			actionItem{ID: fmt.Sprintf("inbox-reveal:%d", index), Title: "Reveal attachment: " + attachment.Name, Enabled: true},
		)
	}
	if !item.IsFiled() {
		if item.NotePath == "" && item.NoteError != "" {
			items = append(items, actionItem{ID: "inbox-retry-note", Title: "Retry note creation", Detail: item.NoteError, Enabled: true})
		}
		if item.NotePath != "" {
			kind := "Crow-owned note"
			if item.NoteKind == "existing" {
				kind = "existing vault note (edit in place)"
			}
			items = append(items, actionItem{ID: "inbox-edit-note", Title: "Edit note in Neovim", Detail: kind + " · " + item.NotePath, Enabled: true})
		}
		items = append(items,
			actionItem{ID: "inbox-link-note", Title: "Link existing vault note…", Detail: "Edit that original in place; moving the card leaves it where it is", Enabled: true},
			actionItem{ID: "inbox-copy-board", Title: "Copy to board…", Detail: "Keep this capture Active and add a card to an open or recent board", Enabled: true},
			actionItem{ID: "inbox-move-board", Title: "Move to board…", Detail: "File this capture into an open or recent board column", Enabled: true},
			actionItem{ID: "inbox-remove", Title: "Remove from Inbox…", Detail: "Files are kept", Enabled: true},
		)
	} else if !item.DestinationIsBoard && item.DestinationPath != "" {
		items = append(items, actionItem{ID: "inbox-open-destination", Title: "Open filed note", Detail: item.DestinationPath, Enabled: true})
	}
	items = append(items,
		actionItem{ID: "inbox-import-linkage", Title: "Import Linkage history", Enabled: true},
		actionItem{ID: "inbox-linkage", Title: "Linkage history", Enabled: true},
	)
	return items
}

func (m *Model) runInboxAction(id string) tea.Cmd {
	item := m.inboxTarget
	if item == nil {
		if row := m.selectedInboxRow(); row.item != nil {
			item = row.item
		}
	}
	switch {
	case id == "inbox-copy-board" || id == "inbox-move-board":
		if item == nil || item.IsFiled() {
			m.setMessage("That Inbox card is no longer active.", true)
			return nil
		}
		kind := "copy"
		if id == "inbox-move-board" {
			kind = "move"
		}
		m.beginInboxTransfer(kind, item.ID)
	case id == "inbox-detail":
		if item != nil {
			m.openInboxDetail(*item)
		}
	case strings.HasPrefix(id, "inbox-file:"):
		if item == nil {
			return nil
		}
		workflow, ok := markdown.ParseWorkflow(strings.TrimPrefix(id, "inbox-file:"))
		if !ok {
			m.setMessage("Unknown workflow destination.", true)
			return nil
		}
		m.requestInboxFile(pendingFileTarget{itemID: item.ID, workflow: workflow})
	case strings.HasPrefix(id, "inbox-board:"):
		if item == nil || m.board == nil {
			return nil
		}
		var index int
		if _, err := fmt.Sscanf(strings.TrimPrefix(id, "inbox-board:"), "%d", &index); err != nil {
			return nil
		}
		m.requestInboxFile(pendingFileTarget{itemID: item.ID, useBoard: true, boardPath: m.board.path, columnIndex: index})
	case strings.HasPrefix(id, "inbox-attachment:"):
		if item == nil {
			return nil
		}
		var index int
		if _, err := fmt.Sscanf(strings.TrimPrefix(id, "inbox-attachment:"), "%d", &index); err == nil && index >= 0 && index < len(item.Attachments) {
			m.openInboxAttachment(item.Attachments[index])
		}
	case strings.HasPrefix(id, "inbox-reveal:"):
		if item == nil {
			return nil
		}
		var index int
		if _, err := fmt.Sscanf(strings.TrimPrefix(id, "inbox-reveal:"), "%d", &index); err == nil && index >= 0 && index < len(item.Attachments) {
			m.revealInboxAttachment(item.Attachments[index])
		}
	case id == "inbox-retry-note":
		if item == nil {
			return nil
		}
		result, err := m.inboxService().RetryNote(item.ID)
		if err != nil {
			m.setMessage("The Inbox note could not be created: "+err.Error()+". The capture was kept; retry when the folder is available.", true)
			return nil
		}
		m.reloadWorkspaceFromDisk()
		m.setMessage(result.Message, false)
	case id == "inbox-edit-note":
		if item != nil {
			return m.startHostEditItem(item.NotePath, item.Title, item.ID)
		}
	case id == "inbox-link-note":
		if item != nil {
			m.prompt = &promptState{kind: "inbox-link-note", title: "Link existing vault note", pendingID: item.ID, hint: "Enter an existing Markdown note inside an authorized vault. Moving its card leaves the note in place."}
			m.mode = ModePrompt
		}
	case strings.HasPrefix(id, "inbox-resume:"):
		m.resumePending(strings.TrimPrefix(id, "inbox-resume:"))
	case strings.HasPrefix(id, "inbox-cancel:"):
		pendingID := strings.TrimPrefix(id, "inbox-cancel:")
		m.confirm = &confirmState{
			title:  "Cancel incomplete capture",
			body:   "Discard this incomplete capture and its staged hand-off? No Inbox card exists for it.",
			action: "inbox-cancel-pending:" + pendingID,
		}
		m.mode = ModeConfirm
	default:
		switch id {
		case "inbox-open-link":
			if item != nil {
				m.openInboxLink(*item)
			}
		case "inbox-open-source":
			if item != nil {
				m.openInboxSource(*item)
			}
		case "inbox-open-destination":
			if item != nil && item.DestinationPath != "" {
				if err := m.opener.OpenPath(item.DestinationPath); err != nil {
					m.setMessage("The filed note could not be opened: "+err.Error(), true)
				} else {
					m.setMessage("Opened the filed note.", false)
				}
			}
		case "inbox-remove":
			m.removeInboxRow()
		case "inbox-import-linkage":
			m.importLinkage()
		case "inbox-linkage":
			m.openLinkage()
		}
	}
	return nil
}

func (m *Model) requestInboxFile(target pendingFileTarget) {
	item, ok := m.ws.InboxItem(target.itemID)
	if !ok || item.IsFiled() {
		m.setMessage("That Inbox card is no longer active.", true)
		return
	}
	if target.useBoard {
		canonicalBoard, err := canonicalPath(target.boardPath)
		if err != nil {
			m.setMessage("The destination board path is invalid: "+err.Error(), true)
			return
		}
		if m.board == nil || filepath.Clean(m.board.path) != canonicalBoard {
			m.setMessage("Open the destination Obsidian board before filing to it.", true)
			return
		}
		if err := m.checkWriteLock(m.board.path); err != nil {
			m.setMessage("Board filing blocked: "+err.Error(), true)
			return
		}
	}
	if strings.TrimSpace(m.ws.CaptureFolder) == "" && item.NotePath == "" && !target.useBoard {
		m.pendingFile = &target
		m.openPrompt("capture-folder", "Capture folder", "", "A backing Markdown note is created here. Enter accepts the folder.")
		return
	}
	var result filing.Result
	var err error
	if target.useBoard {
		guard := func(path string) error { return m.checkWriteLock(path) }
		result, err = filing.ToBoardAtRevisionGuardedWithHook(m.ws, m.workspacePath, target.itemID, target.boardPath, target.columnIndex, m.ws.CaptureFolder, m.now(), m.board.snapshot.Revision, guard, m.automationFilingCommitted)
	} else {
		result, err = filing.ToWorkflowWithHook(m.ws, m.workspacePath, target.itemID, target.workflow, m.ws.CaptureFolder, m.now(), m.automationFilingCommitted)
	}
	if err != nil {
		m.setMessage("Could not file: "+err.Error(), true)
		m.reloadWorkspaceFromDisk()
		return
	}
	if target.useBoard {
		screen := m.screen
		_ = m.rebuildBoard(target.boardPath)
		m.screen = screen
		m.recordObservedBoard()
	}
	m.detail = nil
	m.refresh()
	m.screen = ScreenInbox
	m.inboxCursor = clamp(m.inboxCursor, 0, max(0, len(m.inboxRows())-1))
	message := "Filed “" + display.SanitizeLine(result.Item.Title) + "” in " + display.SanitizeLine(result.Item.DestinationLabel) + "."
	if result.Warning != "" {
		message = display.SanitizeLine(result.Warning) + " · " + message
	}
	m.setMessage(message, result.Warning != "")
}

func (m *Model) setCaptureFolder(path string) error {
	canonical, err := canonicalPath(path)
	if err != nil {
		return err
	}
	if err := os.MkdirAll(canonical, 0o700); err != nil {
		return err
	}
	info, err := os.Stat(canonical)
	if err != nil || !info.IsDir() {
		return errors.New("the capture folder is not a folder")
	}
	m.ws.CaptureFolder = canonical
	if err := m.ws.Save(m.workspacePath); err != nil {
		return err
	}
	return nil
}

func (m *Model) inboxService() ingress.Service {
	return ingress.Service{
		WorkspacePath:   m.workspacePath,
		StagingRoot:     m.stagingRoot,
		AttachmentsRoot: m.attachments,
		Now:             m.now,
		Committed:       m.automationCaptureCommitted,
	}
}

func (m *Model) openInboxLink(item capture.Item) {
	if item.RawLink == "" {
		m.setMessage("This Inbox card has no Linkage reference.", false)
		return
	}
	reference, err := linkage.ResolveURLWith(item.RawLink, m.ws.LinkageEntries, m.bookmarks)
	if err != nil {
		m.setMessage(err.Error(), true)
		return
	}
	if !reference.Available {
		reference.Reference = dereferenceItem(item)
		reference.Title = item.Title
		reference.Available = item.ReferenceAvailable
		reference.Problem = item.ReferenceProblem
	}
	if err := linkage.OpenWith(reference, m.opener, m.bookmarks); err != nil {
		m.setMessage(err.Error(), true)
		return
	}
	m.setMessage("Opened “"+display.SanitizeLine(reference.Title)+"”.", false)
}

func dereferenceItem(item capture.Item) linkage.Reference {
	if item.Reference != nil {
		return *item.Reference
	}
	return linkage.Reference{PluginID: "unknown", Payload: map[string]string{}}
}

func (m *Model) openInboxSource(item capture.Item) {
	if item.SourceURL == "" {
		m.setMessage("This Inbox card has no web source.", false)
		return
	}
	if err := m.opener.OpenURL(item.SourceURL); err != nil {
		m.setMessage("The source could not be opened: "+err.Error(), true)
		return
	}
	m.setMessage("Opened the captured source.", false)
}

func (m *Model) openInboxAttachment(attachment capture.Attachment) {
	if _, err := os.Stat(attachment.Path); err != nil {
		m.setMessage("“"+display.SanitizeLine(attachment.Name)+"” is no longer available in Crow's attachment store.", true)
		return
	}
	if err := m.opener.OpenPath(attachment.Path); err != nil {
		m.setMessage("The attachment could not be opened: "+err.Error(), true)
		return
	}
	m.setMessage("Opened “"+display.SanitizeLine(attachment.Name)+"”.", false)
}

func (m *Model) revealInboxAttachment(attachment capture.Attachment) {
	if _, err := os.Stat(attachment.Path); err != nil {
		m.setMessage("“"+display.SanitizeLine(attachment.Name)+"” is no longer available in Crow's attachment store.", true)
		return
	}
	if revealer, ok := m.opener.(interface{ RevealPath(string) error }); ok {
		if err := revealer.RevealPath(attachment.Path); err != nil {
			m.setMessage("The attachment could not be revealed: "+err.Error(), true)
			return
		}
		m.setMessage("Revealed “"+display.SanitizeLine(attachment.Name)+"”.", false)
		return
	}
	if err := m.opener.OpenPath(filepath.Dir(attachment.Path)); err != nil {
		m.setMessage("The attachment folder could not be opened: "+err.Error(), true)
		return
	}
	m.setMessage("Opened the attachment folder.", false)
}

func (m *Model) reloadWorkspaceFromDisk() {
	loaded, err := workspace.Load(m.workspacePath)
	if err != nil {
		m.setMessage("Workspace reload failed: "+err.Error(), true)
		return
	}
	m.ws = loaded
	if m.ws.LastView != "" && validView(m.ws.LastView) {
		m.view = m.ws.LastView
	}
	m.refresh()
	m.inboxCursor = clamp(m.inboxCursor, 0, max(0, len(m.inboxRows())-1))
}

func (m *Model) resumePending(id string) {
	pending, ok := m.ws.PendingCapture(id)
	if !ok {
		m.setMessage("That incomplete capture is no longer available.", true)
		return
	}
	row := &pendingCaptureRow{ID: pending.ID, Title: pending.Request.EffectiveTitle(), Prefill: pending.Request.EffectiveTitle(), Message: pending.Message, Body: pending.Request.Body}
	m.openPendingPrompt(row)
}

func (m *Model) cancelPending(id string) {
	if err := m.inboxService().CancelPending(id); err != nil {
		m.setMessage(err.Error(), true)
		return
	}
	m.reloadWorkspaceFromDisk()
	m.setMessage("Cancelled the incomplete capture. Inbox was not changed.", false)
}

func (m *Model) openInboxDetail(item capture.Item) {
	text := capture.BackingText(item)
	var header []string
	header = append(header, "Inbox · "+inboxState(item))
	if item.Origin != "" {
		header = append(header, "Origin: "+item.Origin)
	}
	if !item.CapturedAt.IsZero() {
		header = append(header, "Captured: "+item.CapturedAt.Format("2006-01-02 15:04"))
	}
	if item.RawLink != "" {
		state := "available"
		if !item.ReferenceAvailable {
			state = "unavailable"
			if item.ReferenceProblem != "" {
				state += " · " + item.ReferenceProblem
			}
		}
		header = append(header, "Linkage: "+item.RawLink+" ("+state+")")
	}
	if item.SourceURL != "" {
		header = append(header, "Source: "+item.SourceURL)
	}
	if item.NotePath != "" {
		kind := "Crow-owned note"
		if item.NoteKind == "existing" {
			kind = "existing vault note"
		}
		header = append(header, "Note: "+item.NotePath+" ("+kind+")")
	} else if item.NoteError != "" {
		header = append(header, "Note creation failed: "+item.NoteError+" (retry from Inbox)")
	}
	if item.IsFiled() {
		header = append(header, "Filed: "+item.DestinationLabel)
	}
	for _, copy := range item.Copies {
		header = append(header, "Copied: "+titleFor(copy.BoardPath)+" · "+copy.ColumnTitle)
	}
	if item.PendingTransfer != nil {
		header = append(header, "Pending transfer: "+item.PendingTransfer.Kind+" to "+titleFor(item.PendingTransfer.BoardPath)+" · "+item.PendingTransfer.ColumnTitle+" (retry to recover its committed outcome)")
	}
	for index, attachment := range item.Attachments {
		header = append(header, fmt.Sprintf("Attachment %d: %s · %s", index+1, attachment.Name, attachment.Path))
	}
	m.detail = &detailState{
		kind:        "inbox",
		title:       item.Title,
		path:        item.NotePath,
		subtitle:    inboxState(item),
		text:        strings.Join(header, "\n") + "\n\n" + text,
		sourceURL:   item.SourceURL,
		inboxItemID: item.ID,
		inboxItem:   &item,
		attachments: item.Attachments,
	}
	m.mode = ModeDetail
	m.detail.scroll = 0
}

func inboxState(item capture.Item) string {
	if item.IsFiled() {
		return "filed in " + item.DestinationLabel
	}
	return "active"
}

func (m *Model) renderInbox() string {
	rows := m.inboxRows()
	tab := "Active"
	if m.inboxTab == 1 {
		tab = "Filed"
	}
	title := "Crow · Inbox · " + tab
	active := len(m.ws.ActiveInbox())
	filed := len(m.ws.FiledInbox())
	pending := len(m.ws.PendingCaptureList())
	status := fmt.Sprintf("%d active · %d filed", active, filed)
	if pending > 0 {
		status += fmt.Sprintf(" · %d incomplete", pending)
	}
	if m.message != "" {
		status = m.message
	}
	var body strings.Builder
	if len(rows) == 0 {
		if m.inboxTab == 0 {
			body.WriteString("No active Inbox cards.\n\nPress n to add a card. Captures from crow://add-card, the CLI and Alfred land here.\n")
		} else {
			body.WriteString("No filed Inbox cards yet.\n")
		}
		return m.frame(title, status, body.String(), inboxFooter())
	}
	width := m.width
	if width <= 0 {
		width = 100
	}
	columns := m.inboxWallColumns()
	tileWidth := inboxTileWidth(width, columns)
	totalTileRows := (len(rows) + columns - 1) / columns
	visibleTileRows := max(1, m.bodyHeight()/inboxTileHeight)
	focus := clamp(m.inboxCursor, 0, len(rows)-1)
	m.inboxCursor = focus
	focusRow := focus / columns
	maxScroll := max(0, totalTileRows-visibleTileRows)
	if focusRow < m.inboxScroll {
		m.inboxScroll = focusRow
	}
	if focusRow >= m.inboxScroll+visibleTileRows {
		m.inboxScroll = focusRow - visibleTileRows + 1
	}
	m.inboxScroll = clamp(m.inboxScroll, 0, maxScroll)
	startRow := m.inboxScroll
	endRow := min(totalTileRows, startRow+visibleTileRows)
	var renderedRows []string
	for tileRow := startRow; tileRow < endRow; tileRow++ {
		cells := make([][]string, 0, columns)
		for col := 0; col < columns; col++ {
			index := tileRow*columns + col
			if index >= len(rows) {
				cells = append(cells, nil)
				continue
			}
			cells = append(cells, m.inboxCardTile(rows[index], index == focus, tileWidth))
		}
		renderedRows = append(renderedRows, joinInboxCardRow(cells, tileWidth, columns))
	}
	body.WriteString(strings.Join(renderedRows, "\n"))
	if startRow > 0 || endRow < totalTileRows {
		body.WriteString(fmt.Sprintf("\n— cards %d-%d of %d —", startRow*columns+1, min(endRow*columns, len(rows)), len(rows)))
	}
	return m.frame(title, status, body.String(), inboxFooter())
}

func inboxFooter() string {
	return "n new card   arrows/hjkl move   enter detail   tab active/filed   b boards   space leader   m actions   o link   u source   x remove   ctrl+l Linkage   esc back"
}

func (m *Model) inboxCardTile(row inboxRow, selected bool, width int) []string {
	marker := "  "
	if selected {
		marker = "▶ "
	}
	contentWidth := max(8, width-1)
	var lines []string
	if row.pending != nil {
		state := "incomplete"
		if row.pending.Reserved {
			state = "interrupted"
		}
		preview := inboxPreviewLines(row.pending.Body, 2)
		lines = []string{
			truncatePlain(marker+"! "+display.SanitizeLine(row.pending.Title)+" · "+state, contentWidth),
			truncatePlain("   "+display.SanitizeLine(row.pending.Message), contentWidth),
			truncatePlain("   "+preview[0], contentWidth),
			truncatePlain("   "+preview[1], contentWidth),
		}
		return m.cardSurface(lines, selected, width)
	}
	item := row.item
	var meta []string
	if item.IsFiled() {
		meta = append(meta, "filed: "+display.SanitizeLine(item.DestinationLabel))
	}
	if item.Origin != "" {
		meta = append(meta, display.SanitizeLine(item.Origin))
	}
	if item.IsFiled() {
		if item.FiledAt != nil && !item.FiledAt.IsZero() {
			meta = append(meta, "filed "+item.FiledAt.Format("2006-01-02 15:04"))
		}
	} else if !item.CapturedAt.IsZero() {
		meta = append(meta, "captured "+item.CapturedAt.Format("2006-01-02 15:04"))
	}
	if item.RawLink != "" {
		if item.ReferenceAvailable {
			meta = append(meta, "link available")
		} else {
			meta = append(meta, "link unavailable")
		}
	}
	if item.SourceURL != "" {
		meta = append(meta, "web source")
	}
	if len(item.Attachments) > 0 {
		meta = append(meta, fmt.Sprintf("%d attachment(s)", len(item.Attachments)))
	}
	if len(item.Copies) > 0 {
		meta = append(meta, fmt.Sprintf("copied %d", len(item.Copies)))
	}
	if item.NotePath != "" {
		if item.NoteKind == "existing" {
			meta = append(meta, "existing note")
		} else {
			meta = append(meta, "note linked")
		}
	} else if item.NoteError != "" {
		meta = append(meta, "note not created · retry")
	}
	if item.PendingTransfer != nil {
		meta = append(meta, "transfer pending · retry")
	}
	preview := inboxPreviewLines(item.Body, 2)
	lines = []string{
		truncatePlain(marker+display.SanitizeLine(item.Title), contentWidth),
		truncatePlain("   "+strings.Join(meta, " · "), contentWidth),
		truncatePlain("   "+preview[0], contentWidth),
		truncatePlain("   "+preview[1], contentWidth),
	}
	return m.cardSurface(lines, selected, width)
}

func inboxPreviewLines(body string, count int) []string {
	lines := make([]string, 0, count)
	for _, line := range strings.Split(strings.ReplaceAll(body, "\r\n", "\n"), "\n") {
		trimmed := strings.TrimSpace(display.SanitizeLine(line))
		if trimmed == "" {
			continue
		}
		lines = append(lines, trimmed)
		if len(lines) == count {
			break
		}
	}
	for len(lines) < count {
		lines = append(lines, "")
	}
	return lines
}

func joinInboxCardRow(cells [][]string, width, columns int) string {
	const gutter = 2
	height := inboxTileHeight
	lines := make([]string, 0, height)
	for lineIndex := 0; lineIndex < height; lineIndex++ {
		var builder strings.Builder
		for col := 0; col < columns; col++ {
			if col > 0 {
				builder.WriteString(strings.Repeat(" ", gutter))
			}
			if col < len(cells) && lineIndex < len(cells[col]) {
				builder.WriteString(cells[col][lineIndex])
			} else {
				builder.WriteString(strings.Repeat(" ", width))
			}
		}
		lines = append(lines, builder.String())
	}
	return strings.Join(lines, "\n")
}

func firstLine(value string) string {
	for _, line := range strings.Split(value, "\n") {
		if trimmed := strings.TrimSpace(line); trimmed != "" {
			return trimmed
		}
	}
	return ""
}

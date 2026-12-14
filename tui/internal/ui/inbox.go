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
	m.setMessage("Inbox · active and filed captures. Enter opens, f files, x removes, tab switches.", false)
}

func (m *Model) handleInboxKey(msg tea.KeyPressMsg) tea.Cmd {
	if msg.Mod&tea.ModCtrl != 0 {
		switch msg.Code {
		case 'p':
			return m.openPalette()
		case 'l':
			m.openLinkage()
			return nil
		}
	}
	switch msg.Code {
	case tea.KeyEscape:
		m.returnFromInbox()
		return nil
	case tea.KeyTab:
		m.inboxTab = (m.inboxTab + 1) % 2
		m.inboxCursor = 0
		return nil
	case tea.KeyUp:
		m.moveInboxCursor(-1)
		return nil
	case tea.KeyDown:
		m.moveInboxCursor(1)
		return nil
	case tea.KeyEnter:
		m.activateInboxRow()
		return nil
	}
	switch msg.Text {
	case "q":
		m.returnFromInbox()
	case "j":
		m.moveInboxCursor(1)
	case "k":
		m.moveInboxCursor(-1)
	case "g":
		m.inboxCursor = 0
	case "G":
		m.inboxCursor = max(0, len(m.inboxRows())-1)
	case "v":
		m.inboxTab = (m.inboxTab + 1) % 2
		m.inboxCursor = 0
	case "f", "m", " ":
		m.openInboxActions()
	case "o":
		m.openInboxRowLink()
	case "u":
		m.openInboxRowSource()
	case "x":
		m.removeInboxRow()
	case "p":
		m.resumeFirstPending()
	case "r":
		m.reloadWorkspaceFromDisk()
		m.setMessage("Reloaded Inbox from disk.", false)
	case "?":
		m.mode = ModeHelp
	}
	return nil
}

func (m *Model) returnFromInbox() {
	m.mode = ModeNormal
	m.detail = nil
	if m.inboxReturn == ScreenBoard && m.board != nil {
		m.screen = ScreenBoard
		return
	}
	m.screen = ScreenWorkspace
	m.clampSelection()
	m.adjustColumns()
}

func (m *Model) moveInboxCursor(delta int) {
	rows := m.inboxRows()
	if len(rows) == 0 {
		m.inboxCursor = 0
		return
	}
	m.inboxCursor = clamp(m.inboxCursor+delta, 0, len(rows)-1)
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
		for _, workflow := range markdown.Workflows {
			items = append(items, actionItem{ID: "inbox-file:" + string(workflow), Title: "File to " + workflow.Label(), Detail: "Workspace destination", Enabled: true})
		}
		if m.board != nil {
			locked := m.boardLock() != nil
			for index, column := range m.board.board.Columns {
				detail := "Board destination"
				if locked {
					detail = "Board is locked"
				}
				items = append(items, actionItem{
					ID:      fmt.Sprintf("inbox-board:%d", index),
					Title:   "File to board column: " + column.Title,
					Detail:  detail,
					Enabled: !locked,
				})
			}
		}
		items = append(items, actionItem{ID: "inbox-remove", Title: "Remove from Inbox…", Detail: "Files are kept", Enabled: true})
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
		result, err = filing.ToBoardAtRevisionWithHook(m.ws, m.workspacePath, target.itemID, target.boardPath, target.columnIndex, m.ws.CaptureFolder, m.now(), m.board.snapshot.Revision, m.automationFilingCommitted)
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
	if item.IsFiled() {
		header = append(header, "Filed: "+item.DestinationLabel)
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
			body.WriteString("No active Inbox cards.\n\nCaptures from crow://add-card, the CLI and Alfred land here.\n")
		} else {
			body.WriteString("No filed Inbox cards yet.\n")
		}
	}
	visible := max(1, m.bodyHeight()-3)
	start := 0
	if m.inboxCursor >= visible {
		start = m.inboxCursor - visible + 1
	}
	for index := start; index < min(start+visible, len(rows)); index++ {
		row := rows[index]
		marker := "  "
		if index == m.inboxCursor {
			marker = "▶ "
		}
		if row.pending != nil {
			state := "incomplete"
			if row.pending.Reserved {
				state = "interrupted"
			}
			body.WriteString(marker + "! " + display.SanitizeLine(row.pending.Title) + " · " + state + "\n")
			body.WriteString("   " + display.SanitizeLine(row.pending.Message) + "\n")
			if preview := firstLine(row.pending.Body); preview != "" {
				body.WriteString("   " + truncatePlain(display.SanitizeLine(preview), max(10, m.width-6)) + "\n")
			}
			body.WriteString("\n")
			continue
		}
		item := row.item
		line := marker + display.SanitizeLine(item.Title)
		if item.IsFiled() {
			line += " · filed: " + display.SanitizeLine(item.DestinationLabel)
		}
		body.WriteString(truncatePlain(line, max(10, m.width-2)) + "\n")
		var meta []string
		if item.Origin != "" {
			meta = append(meta, item.Origin)
		}
		if !item.CapturedAt.IsZero() {
			meta = append(meta, item.CapturedAt.Format("2006-01-02 15:04"))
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
		if len(meta) > 0 {
			body.WriteString("   " + truncatePlain(display.SanitizeLine(strings.Join(meta, " · ")), max(10, m.width-6)) + "\n")
		}
		preview := firstLine(item.Body)
		if preview != "" {
			body.WriteString("   " + truncatePlain(display.SanitizeLine(preview), max(10, m.width-6)) + "\n")
		}
		body.WriteString("\n")
	}
	footer := "tab active/filed   enter open   f file   o link   u source   x remove   p incomplete   ctrl+l Linkage   esc back"
	return m.frame(title, status, body.String(), footer)
}

func firstLine(value string) string {
	for _, line := range strings.Split(value, "\n") {
		if trimmed := strings.TrimSpace(line); trimmed != "" {
			return trimmed
		}
	}
	return ""
}

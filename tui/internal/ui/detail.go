package ui

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	tea "charm.land/bubbletea/v2"

	"crow/tui/internal/display"
	"crow/tui/internal/locks"
	"crow/tui/internal/markdown"
	"crow/tui/internal/safeio"
	"crow/tui/internal/vaults"
	"crow/tui/internal/workspace"
)

func (m *Model) openSelectedDetail() bool {
	if m.screen == ScreenBoard {
		return m.openBoardDetail()
	}
	if m.screen == ScreenInbox {
		row := m.selectedInboxRow()
		if row.item == nil {
			if row.pending != nil {
				m.openPendingPrompt(row.pending)
				return false
			}
			return false
		}
		m.openInboxDetail(*row.item)
		return true
	}
	card := m.focusedCard()
	if card == nil {
		m.setMessage("No card is selected.", false)
		return false
	}
	m.buildNoteDetail(card)
	return true
}

func (m *Model) buildNoteDetail(card *Card) {
	snapshot, err := safeio.Read(card.Path)
	if err != nil {
		projection := card.Projection
		if projection.Title == "" {
			projection = markdown.Parse("", card.Filename)
		}
		m.detail = &detailState{
			kind:       "note",
			title:      projection.Title,
			path:       card.Path,
			subtitle:   "Cannot read this note",
			text:       "This file cannot be read right now.\n\n" + err.Error() + "\n\nPress Esc to go back; the membership can be relocated or removed without deleting the file.",
			editable:   false,
			membership: card.Membership.ID,
			lock:       card.Locked,
		}
		m.mode = ModeDetail
		m.detail.scroll = 0
		return
	}
	projection := markdown.Parse(snapshot.Text, card.Filename)
	subtitle := card.Status.Label()
	if projection.Project != "" {
		subtitle += " · " + projection.Project
	}
	subtitle += " · " + projection.Source
	if len(projection.Tags) > 0 {
		subtitle += " · #" + strings.Join(projection.Tags, " #")
	}
	subtitle += " · " + card.Filename
	m.detail = &detailState{
		kind:       "note",
		title:      projection.Title,
		path:       card.Path,
		subtitle:   subtitle,
		text:       snapshot.Text,
		warnings:   projection.Warnings,
		editable:   card.Locked == nil,
		membership: card.Membership.ID,
		lock:       card.Locked,
		links:      m.resolveLinks(snapshot.Text, card.Path),
	}
	if projection.SourceURL != nil {
		m.detail.sourceURL = projection.SourceURL.String()
	}
	m.mode = ModeDetail
	m.detail.scroll = 0
}

func (m *Model) openBoardDetail() bool {
	if m.board == nil {
		return false
	}
	item := m.selectedBoardItem()
	if item == nil {
		m.setMessage("No board card is selected.", false)
		return false
	}
	block, err := markdown.TaskMarkdown(m.board.snapshot.Text, item.ID)
	if err != nil {
		block = item.Text + "\n"
	}
	column := ""
	if m.board.selection.Col >= 0 && m.board.selection.Col < len(m.board.board.Columns) {
		column = m.board.board.Columns[m.board.selection.Col].Title
	}
	subtitle := "Board · " + column
	if item.Checked {
		subtitle += " · checked"
	}
	if len(item.Details) > 0 {
		subtitle += fmt.Sprintf(" · %d detail line(s)", len(item.Details))
	}
	m.detail = &detailState{
		kind:        "board",
		title:       item.Text,
		path:        m.board.path,
		subtitle:    subtitle,
		text:        block,
		editable:    m.boardLock() == nil,
		boardItemID: item.ID,
		lock:        m.boardLock(),
		links:       m.resolveLinks(block, m.board.path),
	}
	m.mode = ModeDetail
	m.detail.scroll = 0
	return true
}

func (m *Model) openVaultNote(path string) bool {
	snapshot, err := safeio.Read(path)
	if err != nil {
		m.setMessage("The linked note could not be read: "+err.Error(), true)
		return false
	}
	if markdown.IsKanbanBoard(snapshot.Text) {
		if err := m.openBoard(path, true); err != nil {
			m.setMessage(err.Error(), true)
		}
		return true
	}
	projection := markdown.Parse(snapshot.Text, filepath.Base(path))
	member, inWorkspace := m.workspaceContains(path)
	editable := inWorkspace
	var lock *locks.Lock
	if inWorkspace {
		lock = locks.Match(m.locks, path)
		editable = lock == nil
	}
	subtitle := "Authorized path · read-only"
	if inWorkspace {
		subtitle = "Workspace note"
	}
	if lock != nil {
		subtitle = "Locked by " + lock.Owner
	}
	m.detail = &detailState{
		kind:       "vault",
		title:      projection.Title,
		path:       path,
		subtitle:   subtitle,
		text:       snapshot.Text,
		warnings:   projection.Warnings,
		editable:   editable,
		membership: member.ID,
		lock:       lock,
		links:      m.resolveLinks(snapshot.Text, path),
	}
	if projection.SourceURL != nil {
		m.detail.sourceURL = projection.SourceURL.String()
	}
	m.mode = ModeDetail
	m.detail.scroll = 0
	if !inWorkspace {
		m.setMessage("Opened linked note read-only. Press a to add it to the workspace for editing.", false)
	}
	return true
}

func (m *Model) openDraft(record workspace.Draft) bool {
	data, err := os.ReadFile(record.DraftPath)
	if err != nil {
		m.setMessage("The retained draft could not be read: "+err.Error(), true)
		return false
	}
	m.detail = &detailState{
		kind:     "draft",
		title:    "Draft · " + titleFor(record.TargetPath),
		path:     record.TargetPath,
		subtitle: "Recoverable draft · target " + record.TargetPath,
		text:     string(data),
		editable: true,
		draft:    &record,
	}
	m.mode = ModeDetail
	m.detail.scroll = 0
	m.setMessage("Retained draft. Press e to reconcile it against the current disk revision; x discards it.", false)
	return true
}

func (m *Model) resolveLinks(text, current string) []linkView {
	if m.vaultIndex == nil {
		return nil
	}
	refs := vaults.ParseReferences(text)
	if len(refs) == 0 {
		return nil
	}
	views := make([]linkView, 0, len(refs))
	for _, reference := range refs {
		label := reference.Label
		if label == "" {
			label = reference.Target
		}
		view := linkView{
			reference: label,
			ref:       reference,
			fragment:  reference.Fragment,
			status:    "missing",
			detail:    "not found in authorized paths",
		}
		resolution := m.vaultIndex.Resolve(reference, current)
		view.status = resolution.Status.String()
		if resolution.Status == vaults.Found {
			view.path = resolution.Path
			view.detail = filepath.Base(resolution.Path)
			if reference.Embedded && reference.Fragment != "" {
				if data, err := os.ReadFile(resolution.Path); err == nil {
					if excerpt, ok := vaults.Excerpt(reference.Fragment, string(data)); ok {
						line := firstNonEmptyLine(excerpt)
						if line != "" {
							view.detail += " · embed: " + line
						}
					}
				}
			}
		} else if resolution.Status == vaults.Ambiguous {
			candidates := m.vaultIndex.Candidates(reference, current)
			for _, path := range candidates {
				view.choices = append(view.choices, linkChoice{path: path, label: m.linkChoiceLabel(path)})
			}
			if len(view.choices) > 0 {
				view.detail = fmt.Sprintf("%d authorized notes match; press Enter to choose", len(view.choices))
			} else {
				view.detail = "multiple authorized notes match; use a path-qualified link"
			}
		}
		views = append(views, view)
	}
	return views
}

func firstNonEmptyLine(value string) string {
	for _, line := range strings.Split(value, "\n") {
		if strings.TrimSpace(line) != "" {
			return display.SanitizeLine(line)
		}
	}
	return ""
}

// linkChoiceLabel distinguishes authorized matches by their path relative to
// the most specific enclosing vault, falling back to the full path.
func (m *Model) linkChoiceLabel(path string) string {
	label := path
	best := ""
	for _, root := range m.vaultPaths() {
		relative, err := filepath.Rel(root, path)
		if err != nil || relative == ".." || strings.HasPrefix(relative, ".."+string(filepath.Separator)) {
			continue
		}
		if len(root) > len(best) {
			best = root
			label = filepath.ToSlash(relative)
		}
	}
	return label
}

func (m *Model) handleDetailKey(msg tea.KeyPressMsg) tea.Cmd {
	if m.detail == nil {
		m.mode = ModeNormal
		return nil
	}
	key := msg.Text
	if msg.Code == tea.KeyEscape || key == "q" {
		if m.detail != nil && (m.detail.kind == "conflict" || m.detail.kind == "draft") {
			kept := m.detail.path
			if m.detail.draft != nil {
				kept = m.detail.draft.DraftPath
			}
			m.setMessage("Draft kept at "+display.SanitizeLine(kept)+". Recover it from ctrl+p.", false)
		}
		m.mode = ModeNormal
		m.detail = nil
		return nil
	}
	if msg.Code == tea.KeySpace || key == " " {
		if m.detail.kind == "note" || m.detail.kind == "board" || m.detail.kind == "vault" {
			m.openActions()
			return nil
		}
		if m.detail.kind == "inbox" && m.detail.inboxItem != nil {
			m.inboxTarget = m.detail.inboxItem
			m.actionMenu = &actionMenuState{items: m.inboxActionsFor(*m.detail.inboxItem)}
			m.mode = ModeAction
			return nil
		}
	}
	switch msg.Code {
	case tea.KeyDown:
		m.detail.scroll++
	case tea.KeyUp:
		m.detail.scroll--
	case tea.KeyPgDown:
		m.detail.scroll += max(1, m.detailBodyHeight()-1)
	case tea.KeyPgUp:
		m.detail.scroll -= max(1, m.detailBodyHeight()-1)
	}
	switch key {
	case "j":
		m.detail.scroll++
	case "k":
		m.detail.scroll--
	case "g":
		m.detail.scroll = 0
	case "G":
		m.detail.scroll = 1 << 20
	case "e":
		return m.startEdit()
	case "l":
		m.openLinks()
	case "a":
		if m.detail != nil && (m.detail.kind == "vault" || m.detail.kind == "note") {
			if _, ok := m.workspaceContains(m.detail.path); !ok {
				if err := m.addAuthorizedPath(m.detail.path); err != nil {
					m.setMessage(err.Error(), true)
				}
			} else {
				m.setMessage("This note is already in the workspace.", false)
			}
		}
	case "o":
		if m.detail != nil && m.detail.kind == "inbox" && m.detail.inboxItem != nil {
			m.openInboxLink(*m.detail.inboxItem)
		} else if m.detail != nil && (m.detail.kind == "note" || m.detail.kind == "vault") {
			snapshot, err := safeio.Read(m.detail.path)
			if err == nil && markdown.IsKanbanBoard(snapshot.Text) {
				if err := m.openBoard(m.detail.path, true); err != nil {
					m.setMessage(err.Error(), true)
				}
			} else {
				m.setMessage("This note does not have the Obsidian Kanban marker.", false)
			}
		}
	case "u":
		if m.detail != nil && m.detail.kind == "inbox" && m.detail.inboxItem != nil {
			m.openInboxSource(*m.detail.inboxItem)
		}
	case "1", "2", "3", "4", "5", "6", "7", "8", "9":
		if m.detail != nil && m.detail.kind == "inbox" {
			var index int
			if _, err := fmt.Sscanf(key, "%d", &index); err == nil && index >= 1 && index <= len(m.detail.attachments) {
				m.openInboxAttachment(m.detail.attachments[index-1])
			}
		}
	case "r":
		if m.detail != nil && m.detail.kind == "conflict" {
			m.confirm = &confirmState{
				title:  "Reload disk version",
				body:   "Discard the retained draft and show the current disk version? The draft file will be deleted.",
				action: "reload-disk",
			}
			m.mode = ModeConfirm
		}
	case "x":
		if m.detail != nil && (m.detail.kind == "conflict" || m.detail.kind == "draft") && m.detail.draft != nil {
			m.confirm = &confirmState{
				title:  "Discard draft",
				body:   "Delete the retained draft file? The disk file will not be changed.",
				action: "discard-draft",
			}
			m.mode = ModeConfirm
		}
	}
	m.clampDetailScroll()
	return nil
}

func (m *Model) detailBodyHeight() int {
	height := m.height
	if height <= 0 {
		height = 30
	}
	return max(3, height-3)
}

func (m *Model) clampDetailScroll() {
	if m.detail == nil {
		return
	}
	lines := m.detailLines()
	m.detail.scroll = clamp(m.detail.scroll, 0, max(0, len(lines)-1))
}

func (m *Model) detailLines() []string {
	if m.detail == nil {
		return nil
	}
	width := max(20, m.width-2)
	text := display.Sanitize(m.detail.text)
	lines := strings.Split(text, "\n")
	var wrapped []string
	for _, line := range lines {
		wrapped = append(wrapped, wrapLine(line, width)...)
	}
	return wrapped
}

func (m *Model) openLinks() {
	if m.detail == nil || len(m.detail.links) == 0 {
		m.setMessage("This card has no wiki links.", false)
		return
	}
	m.links = &linksState{}
	m.mode = ModeLinks
}

func (m *Model) linksItems() []linkView {
	if m.detail == nil {
		return nil
	}
	return m.detail.links
}

func (m *Model) handleLinksKey(msg tea.KeyPressMsg) tea.Cmd {
	if m.links != nil && m.links.choosing {
		return m.handleLinkChoiceKey(msg)
	}
	items := m.linksItems()
	if len(items) == 0 {
		m.mode = ModeDetail
		return nil
	}
	switch {
	case msg.Code == tea.KeyEscape || msg.Text == "q":
		m.mode = ModeDetail
		return nil
	case msg.Code == tea.KeyUp || msg.Text == "k":
		m.links.cursor = (m.links.cursor - 1 + len(items)) % len(items)
	case msg.Code == tea.KeyDown || msg.Text == "j":
		m.links.cursor = (m.links.cursor + 1) % len(items)
	case msg.Code == tea.KeyEnter:
		link := items[m.links.cursor]
		switch link.status {
		case "found":
			if link.path == "" {
				m.setMessage("The link has no resolved path.", true)
				return nil
			}
			m.openLinkTarget(link, link.path)
		case "ambiguous":
			if len(link.choices) == 0 {
				m.setMessage("Link target is ambiguous; use a path-qualified wiki link.", true)
				return nil
			}
			m.links.choosing = true
			m.links.choiceCursor = 0
			m.links.choiceLink = link
			m.setMessage("This link is ambiguous; choose one authorized note. The choice is not guessed.", false)
		default:
			m.createMissingLinkTarget(link)
		}
	}
	return nil
}

func (m *Model) handleLinkChoiceKey(msg tea.KeyPressMsg) tea.Cmd {
	link := m.links.choiceLink
	choices := link.choices
	if len(choices) == 0 {
		m.links.choosing = false
		return nil
	}
	switch {
	case msg.Code == tea.KeyEscape || msg.Text == "q":
		m.links.choosing = false
		m.setMessage("Cancelled the ambiguous link choice; the source was not changed.", false)
	case msg.Code == tea.KeyUp || msg.Text == "k":
		m.links.choiceCursor = (m.links.choiceCursor - 1 + len(choices)) % len(choices)
	case msg.Code == tea.KeyDown || msg.Text == "j":
		m.links.choiceCursor = (m.links.choiceCursor + 1) % len(choices)
	case msg.Code == tea.KeyEnter:
		choice := choices[clamp(m.links.choiceCursor, 0, len(choices)-1)]
		m.links.choosing = false
		m.openLinkTarget(link, choice.path)
	case msg.Text >= "1" && msg.Text <= "9":
		index := int(msg.Text[0] - '1')
		if index < len(choices) {
			m.links.choosing = false
			m.openLinkTarget(link, choices[index].path)
		}
	}
	return nil
}

// openLinkTarget performs explicit activation of one resolved wiki link. Board
// targets focus a heading or block fragment instead of stopping at the first
// card; note targets scroll to the fragment inside the opened detail.
func (m *Model) openLinkTarget(link linkView, path string) {
	snapshot, err := safeio.Read(path)
	if err != nil {
		m.setMessage("The linked note could not be read: "+err.Error(), true)
		return
	}
	if markdown.IsKanbanBoard(snapshot.Text) {
		sameBoard := m.screen == ScreenBoard && m.board != nil && samePathish(m.board.path, path)
		if sameBoard {
			m.mode = ModeNormal
			m.detail = nil
		} else if err := m.openBoard(path, true); err != nil {
			m.setMessage(err.Error(), true)
			return
		}
		m.navigateBoardFragment(path, link.ref.Fragment)
		return
	}
	sameNote := m.detail != nil && samePathish(m.detail.path, path)
	if !sameNote {
		m.rememberDestination()
	}
	m.openVaultNote(path)
	m.navigateNoteFragment(path, link.ref.Fragment)
}

func (m *Model) navigateNoteFragment(path, fragment string) {
	if fragment == "" || m.detail == nil || !samePathish(m.detail.path, path) {
		return
	}
	line, ok := vaults.FragmentLine(fragment, m.detail.text)
	if !ok {
		m.setMessage("Opened "+display.SanitizeLine(filepath.Base(path))+", but #"+display.SanitizeLine(fragment)+" was not found.", true)
		return
	}
	m.detail.scroll = m.detailLineOffset(line)
	m.clampDetailScroll()
	m.setMessage("Opened "+display.SanitizeLine(filepath.Base(path))+" at #"+display.SanitizeLine(fragment)+".", false)
}

// detailLineOffset maps a source line to its wrapped position in the detail
// body so fragment navigation lands on the same text the user sees.
func (m *Model) detailLineOffset(rawLine int) int {
	if m.detail == nil || rawLine <= 0 {
		return 0
	}
	width := max(20, m.width-2)
	lines := strings.Split(display.Sanitize(m.detail.text), "\n")
	offset := 0
	for index := 0; index < rawLine && index < len(lines); index++ {
		offset += len(wrapLine(lines[index], width))
	}
	return offset
}

func (m *Model) navigateBoardFragment(path, fragment string) {
	if fragment == "" || m.board == nil || !samePathish(m.board.path, path) {
		return
	}
	location, ok := markdown.LocateBoardFragment(m.board.snapshot.Text, fragment)
	if !ok {
		m.setMessage("Opened "+display.SanitizeLine(filepath.Base(path))+", but #"+display.SanitizeLine(fragment)+" was not found on the board.", true)
		return
	}
	columns := m.board.board.Columns
	selection := position{Col: -1, Row: -1}
	if location.ColumnID >= 0 {
		for index, column := range columns {
			if column.ID == location.ColumnID {
				selection = position{Col: index, Row: 0}
				break
			}
		}
	}
	if selection.Col < 0 && location.ItemID >= 0 {
		for columnIndex, column := range columns {
			for row, card := range column.Cards {
				if card.ID == location.ItemID {
					selection = position{Col: columnIndex, Row: row}
					break
				}
			}
			if selection.Col >= 0 {
				break
			}
		}
	}
	if selection.Col < 0 {
		m.setMessage("Opened "+display.SanitizeLine(filepath.Base(path))+", but #"+display.SanitizeLine(fragment)+" could not be focused.", true)
		return
	}
	m.board.selection = selection
	m.adjustBoardColumns()
	m.clampSelection()
	m.setMessage("Opened "+display.SanitizeLine(filepath.Base(path))+" at #"+display.SanitizeLine(fragment)+".", false)
}

// createMissingLinkTarget implements explicit activation of a missing wiki
// link. Passive rendering never creates anything; this runs only from Enter on
// a listed reference. The containing note is never rewritten.
func (m *Model) createMissingLinkTarget(link linkView) {
	if m.detail == nil {
		return
	}
	sourcePath := m.detail.path
	path, created, err := vaults.CreateMissingTargetFor(sourcePath, link.ref, m.vaultPaths(), m.ws.NewNoteFolder)
	if err != nil {
		switch {
		case errors.Is(err, vaults.ErrUnsafeTarget):
			m.setMessage("That link points outside the authorized folder.", true)
		case errors.Is(err, vaults.ErrNoCreationRoot):
			m.setMessage("No authorized folder is available for the new note. Choose a capture folder, then activate the link again.", true)
			m.openPrompt("set-folder", "Capture folder", m.ws.NewNoteFolder, "Missing link targets are created here when no vault owns the source.")
		default:
			m.setMessage("The missing link target could not be created: "+err.Error(), true)
		}
		return
	}
	if created {
		if vault, ok := vaults.EnclosingVault(path); ok && !m.hasVault(vault) {
			m.ws.AddVault(newID(), vault)
			_ = m.ws.Save(m.workspacePath)
		}
		m.refresh()
		m.setMessage("Created missing link target "+display.SanitizeLine(filepath.Base(path))+". The containing note was not rewritten.", false)
	}
	data, err := os.ReadFile(path)
	if err != nil {
		m.setMessage("The link target could not be read: "+err.Error(), true)
		return
	}
	if markdown.IsKanbanBoard(string(data)) {
		if err := m.openBoard(path, true); err != nil {
			m.setMessage(err.Error(), true)
		}
		return
	}
	m.openVaultNote(path)
}

func (m *Model) startEdit() tea.Cmd {
	if m.detail == nil {
		return nil
	}
	if m.detail.kind == "conflict" || m.detail.kind == "draft" {
		if m.detail.draft == nil {
			m.setMessage("No retained draft is attached.", true)
			return nil
		}
		return m.startDraftRecovery(*m.detail.draft)
	}
	if !m.detail.editable {
		if m.detail.lock != nil {
			m.setMessage("Locked by "+display.SanitizeLine(m.detail.lock.Owner)+"; editing is disabled.", true)
		} else {
			m.setMessage("This note is read-only in the terminal until it is added to the workspace.", true)
		}
		return nil
	}
	switch m.detail.kind {
	case "note", "vault":
		return m.startNoteEdit()
	case "board":
		return m.startBoardEdit()
	default:
		return nil
	}
}

func (m *Model) startNoteEdit() tea.Cmd {
	if m.detail == nil {
		return nil
	}
	if m.detail.lock != nil {
		m.setMessage("Locked by "+display.SanitizeLine(m.detail.lock.Owner)+"; editing is disabled.", true)
		return nil
	}
	snapshot, err := safeio.Read(m.detail.path)
	if err != nil {
		m.setMessage("The note could not be read: "+err.Error(), true)
		return nil
	}
	draft, err := m.createDraft(snapshot.Text, m.detail.path, "note", 0, "")
	if err != nil {
		m.setMessage("The draft could not be created: "+err.Error(), true)
		return nil
	}
	m.pending = &pendingEdit{
		kind:            "note",
		targetPath:      m.detail.path,
		draftPath:       draft.DraftPath,
		draftID:         draft.ID,
		revision:        snapshot.Revision,
		baseline:        snapshot.Text,
		membershipID:    m.detail.membership,
		draftTextAtOpen: snapshot.Text,
	}
	m.setMessage("Editing an isolated draft. Save and exit the editor to apply a guarded save.", false)
	return m.editor(draft.DraftPath)
}

func (m *Model) startBoardEdit() tea.Cmd {
	if m.board == nil || m.detail == nil {
		return nil
	}
	if lock := m.boardLock(); lock != nil {
		m.setMessage("Board locked by "+display.SanitizeLine(lock.Owner)+"; editing is disabled.", true)
		return nil
	}
	item := m.boardItemByID(m.detail.boardItemID)
	if item == nil {
		m.setMessage("The board card is no longer present. Press r to reload.", true)
		return nil
	}
	snapshot, err := safeio.Read(m.board.path)
	if err != nil {
		m.setMessage("The board could not be read: "+err.Error(), true)
		return nil
	}
	if !markdown.IsKanbanBoard(snapshot.Text) {
		m.setMessage("The file no longer has the Obsidian Kanban marker.", true)
		return nil
	}
	board := markdown.ParseBoard(snapshot.Text)
	foundID := -1
	if snapshot.Revision == m.board.snapshot.Revision {
		for _, column := range board.Columns {
			for _, card := range column.Cards {
				if card.ID == m.detail.boardItemID {
					foundID = card.ID
				}
			}
		}
	}
	if foundID < 0 {
		count := 0
		for _, column := range board.Columns {
			for _, card := range column.Cards {
				if card.Text == item.Text {
					foundID = card.ID
					count++
				}
			}
		}
		if count != 1 {
			m.setMessage("The board changed on disk or the card text is duplicated. Press r to reload before editing.", true)
			return nil
		}
	}
	block, err := markdown.TaskMarkdown(snapshot.Text, foundID)
	if err != nil {
		m.setMessage("The board card could not be read: "+err.Error(), true)
		return nil
	}
	draft, err := m.createDraft(block, m.board.path, "board", foundID, item.Text)
	if err != nil {
		m.setMessage("The draft could not be created: "+err.Error(), true)
		return nil
	}
	m.pending = &pendingEdit{
		kind:            "board",
		targetPath:      m.board.path,
		draftPath:       draft.DraftPath,
		draftID:         draft.ID,
		revision:        snapshot.Revision,
		baseline:        snapshot.Text,
		boardItemID:     foundID,
		targetText:      item.Text,
		draftTextAtOpen: block,
	}
	m.setMessage("Editing this board card as an isolated draft. Only its block will be replaced.", false)
	return m.editor(draft.DraftPath)
}

func (m *Model) startDraftRecovery(record workspace.Draft) tea.Cmd {
	draftData, err := os.ReadFile(record.DraftPath)
	if err != nil {
		m.setMessage("The retained draft could not be read: "+err.Error(), true)
		return nil
	}
	target, err := safeio.Read(record.TargetPath)
	if err != nil {
		m.setMessage("The target could not be read: "+err.Error(), true)
		return nil
	}
	pending := &pendingEdit{
		targetPath:      record.TargetPath,
		draftPath:       record.DraftPath,
		draftID:         record.ID,
		revision:        target.Revision,
		baseline:        target.Text,
		recovery:        true,
		draftTextAtOpen: string(draftData),
	}
	if record.TargetKind == "board" {
		if !markdown.IsKanbanBoard(target.Text) {
			m.setMessage("The target is no longer an Obsidian board; the draft is retained.", true)
			return nil
		}
		board := markdown.ParseBoard(target.Text)
		candidates := []int{}
		for _, column := range board.Columns {
			for _, card := range column.Cards {
				if record.TargetText != "" && card.Text == record.TargetText {
					candidates = append(candidates, card.ID)
				}
			}
		}
		if len(candidates) != 1 {
			m.setMessage("The original board card text is missing or duplicated; the draft is retained. Fix the board and try again.", true)
			return nil
		}
		pending.kind = "board"
		pending.boardItemID = candidates[0]
		pending.targetText = record.TargetText
	} else {
		pending.kind = "note"
		if file, ok := m.workspaceContains(record.TargetPath); ok {
			pending.membershipID = file.ID
		}
	}
	m.pending = pending
	m.setMessage("Reconciling the retained draft against the current disk revision. Exiting without edits keeps the draft.", false)
	return m.editor(record.DraftPath)
}

func (m *Model) createDraft(content, targetPath, kind string, itemID int, targetText string) (workspace.Draft, error) {
	file, err := os.CreateTemp(m.draftsDir, "draft-*.md")
	if err != nil {
		return workspace.Draft{}, err
	}
	name := file.Name()
	cleanup := func() {
		file.Close()
		_ = os.Remove(name)
	}
	if err := file.Chmod(0o600); err != nil {
		cleanup()
		return workspace.Draft{}, err
	}
	if _, err := file.WriteString(content); err != nil {
		cleanup()
		return workspace.Draft{}, err
	}
	if err := file.Sync(); err != nil {
		cleanup()
		return workspace.Draft{}, err
	}
	if err := file.Close(); err != nil {
		_ = os.Remove(name)
		return workspace.Draft{}, err
	}
	record := workspace.Draft{
		ID:         newID(),
		TargetPath: targetPath,
		DraftPath:  name,
		TargetKind: kind,
		TargetText: targetText,
		ItemID:     itemID,
		CreatedAt:  m.now().Format("2006-01-02T15:04:05Z07:00"),
	}
	m.ws.AddDraft(record)
	if !m.saveWorkspace() {
		_ = os.Remove(name)
		return workspace.Draft{}, errors.New("the draft record could not be persisted")
	}
	return record, nil
}

func (m *Model) finishEdit(editorErr error) tea.Cmd {
	pending := m.pending
	if pending == nil {
		return nil
	}
	m.pending = nil
	if editorErr != nil {
		m.setMessage("Editor failed: "+editorErr.Error()+". The draft is kept at "+display.SanitizeLine(pending.draftPath)+".", true)
		return nil
	}
	draft, err := safeio.Read(pending.draftPath)
	if err != nil {
		m.setMessage("The draft could not be read: "+err.Error()+". It remains at "+display.SanitizeLine(pending.draftPath)+".", true)
		return nil
	}
	draftText := draft.Text
	if pending.recovery && safeio.EquivalentEditorText(draftText, pending.draftTextAtOpen) {
		m.setMessage("Draft was not changed; it remains retained at "+display.SanitizeLine(pending.draftPath)+".", false)
		return nil
	}
	if safeio.EquivalentEditorText(draftText, pending.baseline) {
		m.clearDraft(pending.draftID, pending.draftPath)
		m.refresh()
		m.setMessage("No changes to save.", false)
		return nil
	}
	if err := m.checkWriteLock(pending.targetPath); err != nil {
		m.refresh()
		m.setMessage("Save blocked: "+err.Error()+". The draft is kept at "+pending.draftPath+".", true)
		return nil
	}
	switch pending.kind {
	case "board":
		return m.finishBoardEdit(pending, draftText)
	default:
		return m.finishNoteEdit(pending, draftText)
	}
}

func (m *Model) finishNoteEdit(pending *pendingEdit, draftText string) tea.Cmd {
	text := safeio.PreservingLineEndings(draftText, pending.baseline)
	snapshot, err := safeio.Save(pending.targetPath, text, pending.revision)
	if err != nil {
		if errors.Is(err, safeio.ErrChanged) {
			m.showConflict(pending, draftText)
			return nil
		}
		m.setMessage("Save failed: "+err.Error()+". The draft is kept at "+display.SanitizeLine(pending.draftPath)+".", true)
		return nil
	}
	_ = snapshot
	m.clearDraft(pending.draftID, pending.draftPath)
	m.refresh()
	m.selectCardByPath(pending.targetPath)
	if card := m.cardByPath(pending.targetPath); card != nil {
		m.buildNoteDetail(card)
	}
	m.recordObservedNote(pending.targetPath)
	m.setMessage("Saved "+display.SanitizeLine(filepath.Base(pending.targetPath))+".", false)
	return nil
}

func (m *Model) finishBoardEdit(pending *pendingEdit, draftText string) tea.Cmd {
	updated, err := markdown.ReplaceTask(pending.baseline, pending.boardItemID, draftText)
	if err != nil {
		m.setMessage("The board card could not be updated: "+err.Error()+". The draft is kept at "+display.SanitizeLine(pending.draftPath)+".", true)
		return nil
	}
	text := safeio.PreservingLineEndings(updated, pending.baseline)
	if _, err := safeio.Save(pending.targetPath, text, pending.revision); err != nil {
		if errors.Is(err, safeio.ErrChanged) {
			m.showConflict(pending, draftText)
			return nil
		}
		m.setMessage("Board save failed: "+err.Error()+". The draft is kept at "+display.SanitizeLine(pending.draftPath)+".", true)
		return nil
	}
	m.clearDraft(pending.draftID, pending.draftPath)
	if m.board != nil && m.board.path == pending.targetPath {
		_ = m.rebuildBoard(pending.targetPath)
		m.board.selection = boardPositionForID(m.board.board, pending.boardItemID)
		m.adjustBoardColumns()
		if item := m.boardItemByID(pending.boardItemID); item != nil {
			m.detail = nil
			m.openBoardDetail()
			if m.detail != nil {
				m.detail.title = item.Text
			}
		}
	}
	m.refresh()
	m.recordObservedBoard()
	m.setMessage("Saved board card. Only its block in "+display.SanitizeLine(filepath.Base(pending.targetPath))+" changed.", false)
	return nil
}

func boardPositionForID(board markdown.Board, id int) position {
	for col, column := range board.Columns {
		for row, card := range column.Cards {
			if card.ID == id {
				return position{Col: col, Row: row}
			}
		}
	}
	return position{}
}

func (m *Model) showConflict(pending *pendingEdit, draftText string) {
	disk, err := safeio.Read(pending.targetPath)
	diskText := ""
	if err == nil {
		diskText = disk.Text
	}
	record := workspace.Draft{
		ID:         pending.draftID,
		TargetPath: pending.targetPath,
		DraftPath:  pending.draftPath,
		TargetKind: pending.kind,
		TargetText: pending.targetText,
		ItemID:     pending.boardItemID,
	}
	for _, draft := range m.ws.Drafts {
		if draft.ID == pending.draftID {
			record = draft
		}
	}
	text := "Conflict: the file changed on disk after the draft was opened.\n\n" +
		"Crow did not overwrite the disk file. The draft is retained at:\n" + pending.draftPath + "\n\n" +
		"CURRENT DISK VERSION\n" + diskText + "\n\n" +
		"RETAINED DRAFT\n" + draftText + "\n"
	m.detail = &detailState{
		kind:     "conflict",
		title:    "Conflict — draft retained",
		path:     pending.targetPath,
		subtitle: "Disk and draft differ · no write occurred",
		text:     text,
		editable: false,
		draft:    &record,
	}
	m.mode = ModeDetail
	m.detail.scroll = 0
	m.refresh()
	m.setMessage("Conflict: disk changed; the draft was kept and disk was not overwritten.", true)
}

func (m *Model) clearDraft(id, path string) {
	_ = os.Remove(path)
	m.ws.RemoveDraft(id)
	_ = m.ws.Save(m.workspacePath)
}

func (m *Model) cardByPath(path string) *Card {
	for i := range m.cards {
		if sameExistingFile(m.cards[i].Path, path) {
			return &m.cards[i]
		}
	}
	return nil
}

func (m *Model) discardDraftAction() {
	if m.detail == nil || m.detail.draft == nil {
		m.mode = ModeNormal
		return
	}
	draft := *m.detail.draft
	m.clearDraft(draft.ID, draft.DraftPath)
	m.mode = ModeNormal
	m.detail = nil
	m.refresh()
	m.setMessage("Discarded the retained draft. The disk file was not changed.", false)
}

func (m *Model) reloadDiskAction() {
	if m.detail == nil || m.detail.draft == nil {
		m.mode = ModeNormal
		return
	}
	draft := *m.detail.draft
	m.clearDraft(draft.ID, draft.DraftPath)
	m.mode = ModeNormal
	m.detail = nil
	m.refresh()
	if m.screen == ScreenBoard && m.board != nil && m.board.path == draft.TargetPath {
		_ = m.rebuildBoard(draft.TargetPath)
		m.setMessage("Reloaded the board from disk; the draft was discarded.", false)
		return
	}
	if card := m.cardByPath(draft.TargetPath); card != nil {
		m.buildNoteDetail(card)
		m.setMessage("Reloaded the disk version; the draft was discarded.", false)
	}
}

package ui

import (
	"fmt"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"

	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"

	"crow/tui/internal/display"
	"crow/tui/internal/markdown"
	"crow/tui/internal/safeio"
)

type leaderItem struct {
	key      string
	label    string
	action   string
	alias    string
	children []leaderItem
}

type leaderPage struct {
	path   string
	label  string
	items  []leaderItem
	cursor int
}

type leaderTarget struct {
	workspaceCard string
	boardPath     string
	task          int
	revision      safeio.Revision
	inboxItem     string
	inboxPending  string
	inboxReserved bool
	inboxTab      int
}

type leaderMenu struct {
	target leaderTarget
	pages  []leaderPage
}

func (m *Model) leaderTarget() leaderTarget {
	if m.screen == ScreenInbox {
		target := leaderTarget{inboxTab: m.inboxTab}
		if m.inboxTransfer != nil {
			target.inboxItem = m.inboxTransfer.itemID
			return target
		}
		row := m.selectedInboxRow()
		if row.item != nil {
			target.inboxItem = row.item.ID
		} else if row.pending != nil {
			target.inboxPending = row.pending.ID
			target.inboxReserved = row.pending.Reserved
		}
		return target
	}
	if m.screen == ScreenBoard && m.board != nil {
		target := leaderTarget{boardPath: m.board.path, revision: m.board.snapshot.Revision, task: -1}
		if item := m.selectedBoardItem(); item != nil {
			target.task = item.ID
		}
		return target
	}
	if card := m.focusedCard(); card != nil {
		return leaderTarget{workspaceCard: card.Membership.ID, revision: card.Snapshot.Revision}
	}
	return leaderTarget{}
}

func (m *Model) openLeader() {
	if m.screen == ScreenInbox {
		m.openInboxLeader()
		return
	}
	available := make(map[string]bool)
	for _, item := range m.contextActions() {
		available[item.ID] = item.Enabled
	}
	if _, err := m.agentSpecForSelection(); err == nil {
		available["agent-open"] = true
	}
	if _, err := m.agentTarget(); err == nil {
		available["join-prompt"] = true
		available["join-file"] = true
		available["join-remove-last"] = true
		available["join-clear"] = true
	}
	if m.screen == ScreenBoard && m.board != nil && m.boardLock() != nil {
		available["new-card"] = false
		available["new-markdown"] = false
		available["agent-new"] = false
		available["agent-intake"] = false
	}
	leaf := func(key, label, action string) leaderItem {
		if available[action] {
			return leaderItem{key: key, label: label, action: action}
		}
		return leaderItem{}
	}
	root := []leaderItem{
		leaf("e", "Edit card", "edit"),
		leaf("l", "Wiki links", "links"),
		leaf("r", "Reveal source", "reveal"),
		leaf("i", "Move to Inbox", "board-move-inbox"),
		leaf("t", "Move to board", "board-move-board"),
		leaf("A", "Open agent session", "agent-open"),
		{key: "j", label: "Join", children: leaderItems(
			leaf("p", "Prompt", "join-prompt"),
			leaf("f", "Join file…", "join-file"),
			leaf("x", "Remove last joined item", "join-remove-last"),
			leaf("c", "Clear joined items", "join-clear"),
		)},
		{key: "m", label: "Move", children: numberLeaderMoves(m.leaderMoves())},
		{key: "n", label: "New", children: leaderItems(
			leaf("t", "Create card", "new-card"),
			leaf("m", "Markdown note", "new-markdown"),
			leaf("w", "Card with agent", "agent-intake"),
			leaf("a", "Agent session", "agent-new"),
			leaf("f", "Change capture folder", "set-folder"),
		)},
		{key: "f", label: "Files", children: leaderItems(
			leaf("a", "Add Markdown file", "add-file"),
			leaf("v", "Add vault folder", "add-vault"),
			leaf("o", "Open Kanban board", "open-board-prompt"),
			leaf("r", "Reload from disk", "refresh"),
			leaf("l", "Relocate note", "relocate"),
		)},
		leaf("c", "Add column…", "add-column"),
		leaf("x", "Remove card…", "remove-card"),
		leaf("x", "Remove membership…", "remove-membership"),
		leaf("b", m.boardBackTitle(), "back"),
		leaf("?", "Keyboard help", "help"),
	}
	// Apps rows are context-filtered: only the applications that can receive
	// this card right now are listed.
	if apps := m.appLeaderItems(); len(apps) > 0 {
		root = append(root, leaderItem{key: "a", label: "Apps", children: apps})
	}
	root = append(root, leaderItem{key: "u", label: "Automations", children: leaderItems(
		leaf("s", "Automation status", "automation-status"),
		leaf("r", "Rules and scripts…", "automation-rules"),
		leaf("a", "Acknowledge changes…", "automation-acknowledge"),
		leaf("b", "Review column bindings…", "automation-bindings"),
	)})

	// Open boards are the terminal equivalent of Saved views → Open boards:
	// switch, close and retrace boards from the same menu.
	if boards := m.openBoardsLeaderItems(); len(boards) > 0 {
		root = append(root, leaderItem{key: "o", label: "Open boards", children: boards})
	}

	if len(m.leaderBoardTargets()) > 0 {
		root = append(root, leaderItem{key: "k", label: "Open as Kanban board", action: "leader-boards"})
	}
	m.leader = &leaderMenu{
		target: m.leaderTarget(),
		pages:  []leaderPage{{path: "Space", items: leaderItems(root...)}},
	}
	m.mode = ModeLeader
}

func leaderItems(items ...leaderItem) []leaderItem {
	var visible []leaderItem
	for _, item := range items {
		if item.action != "" || len(item.children) > 0 {
			visible = append(visible, item)
		}
	}
	return visible
}

func (m *Model) leaderMoves() []leaderItem {
	var items []leaderItem
	if m.screen == ScreenBoard && m.board != nil {
		if m.selectedBoardItem() == nil || m.boardLock() != nil {
			return nil
		}
		for index, column := range m.board.board.Columns {
			if index != m.board.selection.Col {
				items = append(items, leaderDestination(index+1, column.Title, fmt.Sprintf("board-col:%d", column.ID)))
			}
		}
	} else if card := m.focusedCard(); card != nil && card.Locked == nil {
		for index, workflow := range markdown.Workflows {
			if workflow != card.Status {
				items = append(items, leaderDestination(index+1, workflow.Label(), "move-to:"+string(workflow)))
			}
		}
	}
	return items
}

func leaderDestination(number int, label, action string) leaderItem {
	initial, _ := utf8.DecodeRuneInString(strings.TrimSpace(label))
	alias := ""
	if unicode.IsLetter(initial) {
		alias = string(unicode.ToLower(initial))
	}
	return leaderItem{key: strconv.Itoa(number), label: fmt.Sprintf("%d  %s", number, label), action: action, alias: alias}
}

func numberLeaderMoves(items []leaderItem) []leaderItem {
	return paginateNumberedLeader(items, "More columns")
}

// paginateNumberedLeader splits numbered rows into pages of nine original
// destinations. Later pages keep their original label numbers but use
// page-local shortcut keys 1–9 under a 0 More row.
func paginateNumberedLeader(items []leaderItem, moreLabel string) []leaderItem {
	if len(items) == 0 {
		return nil
	}
	var page []leaderItem
	for _, item := range items {
		number, err := strconv.Atoi(item.key)
		if err != nil || number <= 9 {
			page = append(page, item)
			continue
		}
		remaining := append([]leaderItem(nil), items[len(page):]...)
		for i := range remaining {
			n, _ := strconv.Atoi(remaining[i].key)
			remaining[i].key = strconv.Itoa(n - 9)
		}
		page = append(page, leaderItem{key: "0", label: moreLabel, children: paginateNumberedLeader(remaining, moreLabel)})
		break
	}
	return page
}

func (m *Model) closeLeader() {
	m.leader = nil
	m.inboxTransfer = nil
	m.boardTransfer = nil
	m.mode = ModeNormal
}

func (m *Model) handleLeaderKey(msg tea.KeyPressMsg) tea.Cmd {
	menu := m.leader
	if menu == nil || menu.target != m.leaderTarget() {
		m.closeLeader()
		m.setMessage("Selection changed. Press Space to reopen the leader menu.", true)
		return nil
	}
	page := &menu.pages[len(menu.pages)-1]
	if m.isLeaderKey(msg) {
		if len(menu.pages) == 1 && m.sessionsEnabled {
			m.closeLeader()
			return m.startHostEditCard()
		}
		m.closeLeader()
		return nil
	}
	switch msg.Code {
	case tea.KeyEscape:
		m.closeLeader()
	case tea.KeyBackspace:
		if len(menu.pages) == 1 {
			m.closeLeader()
		} else {
			menu.pages = menu.pages[:len(menu.pages)-1]
		}
	case tea.KeyUp:
		page.cursor = max(0, page.cursor-1)
	case tea.KeyDown:
		page.cursor = min(len(page.items)-1, page.cursor+1)
	case tea.KeyEnter:
		return m.selectLeaderItem(page.items[page.cursor], page.path)
	default:
		raw := msg.Text
		key := strings.ToLower(raw)
		if msg.Text == "" || msg.Mod&(tea.ModAlt|tea.ModCtrl|tea.ModSuper|tea.ModMeta) != 0 {
			return nil
		}
		if key == " " {
			m.closeLeader()
			return nil
		}
		// Preserve an explicit uppercase binding (A for the agent session)
		// before falling back to the lowercase destination initials.
		for _, item := range page.items {
			if raw != "" && raw == item.key {
				return m.selectLeaderItem(item, page.path)
			}
		}
		for _, item := range page.items {
			if key == item.key {
				return m.selectLeaderItem(item, page.path)
			}
		}
		matches := matchingLeaderAliases(page.items, key)
		switch len(matches) {
		case 0:
			m.closeLeader()
		case 1:
			return m.selectLeaderItem(matches[0], page.path)
		default:
			for index := range matches {
				matches[index].key = strconv.Itoa(index + 1)
				matches[index].alias = ""
			}
			menu.pages = append(menu.pages, leaderPage{
				path: page.path + " " + key, label: "Choose column", items: numberLeaderMoves(matches),
			})
		}
	}
	return nil
}

func matchingLeaderAliases(items []leaderItem, key string) []leaderItem {
	var matches []leaderItem
	for _, item := range items {
		if item.alias == key {
			matches = append(matches, item)
		}
		if item.key == "0" {
			matches = append(matches, matchingLeaderAliases(item.children, key)...)
		}
	}
	return matches
}

func (m *Model) selectLeaderItem(item leaderItem, path string) tea.Cmd {
	if len(item.children) > 0 {
		m.leader.pages = append(m.leader.pages, leaderPage{path: path + " " + item.key, label: item.label, items: item.children})
		return nil
	}
	switch {
	case strings.HasPrefix(item.action, "inbox-transfer-board:"):
		index, err := strconv.Atoi(strings.TrimPrefix(item.action, "inbox-transfer-board:"))
		if err != nil {
			return nil
		}
		return m.selectInboxTransferBoard(index, path, item.key)
	case strings.HasPrefix(item.action, "inbox-transfer-column:"):
		index, err := strconv.Atoi(strings.TrimPrefix(item.action, "inbox-transfer-column:"))
		if err != nil {
			return nil
		}
		return m.selectInboxTransferColumn(index)
	case strings.HasPrefix(item.action, "board-transfer-board:"):
		index, err := strconv.Atoi(strings.TrimPrefix(item.action, "board-transfer-board:"))
		if err != nil {
			return nil
		}
		return m.selectBoardTransferBoard(index, path, item.key)
	case strings.HasPrefix(item.action, "board-transfer-column:"):
		index, err := strconv.Atoi(strings.TrimPrefix(item.action, "board-transfer-column:"))
		if err != nil {
			return nil
		}
		return m.selectBoardTransferColumn(index)
	case item.action == "leader-boards":
		targets := m.leaderBoardTargets()
		if len(targets) == 0 {
			m.closeLeader()
			m.setMessage("The card changed. Reopen the command menu.", true)
			return nil
		}
		if len(targets) == 1 {
			return m.openLeaderBoard(targets[0].path)
		}
		m.leader.pages = append(m.leader.pages, leaderPage{
			path: path + " " + item.key, label: "Kanban boards", items: boardLeaderDestinations(targets),
		})
		return nil
	case strings.HasPrefix(item.action, "board-open:"):
		return m.openLeaderBoard(strings.TrimPrefix(item.action, "board-open:"))
	case item.action == "app-editor" || item.action == "app-obsidian":
		return m.selectLeaderApp(item.action)
	}
	m.closeLeader()
	if strings.HasPrefix(item.action, "move-to:") {
		if card := m.focusedCard(); card != nil {
			if err := m.checkWriteLock(card.Path); err != nil {
				m.setMessage("Move blocked: "+err.Error(), true)
				return nil
			}
		}
	}
	return m.runAction(item.action)
}

func (m *Model) renderLeader() string {
	var base string
	switch m.screen {
	case ScreenBoard:
		base = m.renderBoardScreen()
	case ScreenInbox:
		base = m.renderInbox()
	case ScreenLinkage:
		base = m.renderLinkage()
	default:
		base = m.renderWorkspaceScreen()
	}
	if m.leader == nil || m.width < 9 || m.height < 6 {
		return base
	}
	page := m.leader.pages[len(m.leader.pages)-1]
	width := min(m.width-4, 37)
	inner := width - 2
	maxRows := max(1, m.height-8)
	start := clamp(page.cursor-maxRows+1, 0, max(0, len(page.items)-maxRows))
	end := min(start+maxRows, len(page.items))
	// Keep the legacy path and spacing intact for muscle memory and narrow
	// terminals. Add the aviary wordmark only when the whole heading fits;
	// destination names such as "Choose column" take priority over decoration.
	header := " " + page.path
	if page.label != "" {
		header += "  ·  " + page.label
	} else {
		header += "  ·  Leader"
	}
	if branded := " ✦ Crow ·" + header; lipgloss.Width(branded) <= inner {
		header = branded
	}
	lines := []string{m.band(prismTitle, header, inner)}
	for index := start; index < end; index++ {
		item := page.items[index]
		marker, label := " ", item.label
		if index == page.cursor {
			marker = "›"
		}
		if len(item.children) > 0 {
			label = "+" + label
		}
		prefix := marker + " " + item.key + " → "
		if item.alias != "" {
			prefix = marker + " " + item.key + "/" + item.alias + " → "
		}
		line := padPlain(display.SanitizeLine(prefix+label), inner)
		if index == page.cursor {
			lines = append(lines, m.paint(prismSelectedCard, line))
		} else {
			prefix = truncatePlain(prefix, inner)
			rest := padPlain(display.SanitizeLine(label), inner-lipgloss.Width(prefix))
			lines = append(lines, m.paint(prismActiveLane, prefix)+m.paint(prismTitle, rest))
		}
	}
	hint := " Esc close   ↵ select"
	if len(m.leader.pages) > 1 {
		hint += "   ⌫ back"
	}
	if start > 0 || end < len(page.items) {
		hint += "   ↑↓"
	}
	lines = append(lines, m.band(prismFooter, hint, inner))
	border := lipgloss.NewStyle().Border(lipgloss.RoundedBorder())
	if m.color {
		// Soft violet keeps the popup distinct from cyan focus without the
		// retired neutral outline.
		border = border.BorderForeground(lipgloss.Color("#B79CFF"))
	}
	popup := border.Render(strings.Join(lines, "\n"))
	return lipgloss.NewCompositor(
		lipgloss.NewLayer(base),
		lipgloss.NewLayer(popup).X(m.width-width-2).Y(m.height-lipgloss.Height(popup)-2).Z(1),
	).Render()
}

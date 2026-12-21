package ui

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"

	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"

	"crow/tui/internal/capture"
	"crow/tui/internal/display"
	"crow/tui/internal/linkage"
)

// Flight Deck result accents. Sky and Mint extend the Midnight Aviary palette
// for secondary surfaces; Night text stays on every bright band.
const (
	midnightSky  = "#8EB8FF"
	midnightMint = "#A9E5BB"
)

var (
	flightSection     = lipgloss.NewStyle().Foreground(lipgloss.Color(midnightViolet)).Bold(true)
	flightAvailable   = lipgloss.NewStyle().Foreground(lipgloss.Color(midnightMint)).Bold(true)
	flightUnavailable = lipgloss.NewStyle().Foreground(lipgloss.Color(midnightCoral)).Bold(true)
	flightLoop        = lipgloss.NewStyle().Foreground(lipgloss.Color(midnightSky))
)

func (m *Model) openLinkage() {
	if m.mode != ModeNormal {
		return
	}
	if m.screen != ScreenLinkage {
		m.linkageReturn = m.screen
	}
	m.screen = ScreenLinkage
	m.mode = ModeNormal
	m.linkageCursor = 0
	m.setMessage("Linkage history · Enter opens. 1-5 copy or loop, m opens all actions, s sends to Inbox.", false)
}

func (m *Model) handleLinkageKey(msg tea.KeyPressMsg) tea.Cmd {
	if isPaletteShortcut(msg) {
		return m.openPalette()
	}
	switch msg.Code {
	case tea.KeyEscape:
		if m.linkageFilter != "" {
			m.linkageFilter = ""
			m.linkageCursor = 0
			m.setMessage("Cleared the Linkage search.", false)
			return nil
		}
		m.returnFromLinkage()
		return nil
	case tea.KeyUp:
		m.moveLinkageCursor(-1)
		return nil
	case tea.KeyDown:
		m.moveLinkageCursor(1)
		return nil
	case tea.KeyEnter:
		if entry, ok := m.selectedLinkageEntry(); ok {
			m.openLinkageEntry(entry)
		}
		return nil
	}
	switch msg.Text {
	case "q":
		m.returnFromLinkage()
	case "j":
		m.moveLinkageCursor(1)
	case "k":
		m.moveLinkageCursor(-1)
	case "g":
		m.linkageCursor = 0
	case "G":
		m.linkageCursor = max(0, len(m.linkageEntries())-1)
	case "o":
		if entry, ok := m.selectedLinkageEntry(); ok {
			m.openLinkageEntry(entry)
		}
	case "m", " ":
		m.openLinkageActions()
	case "s":
		if entry, ok := m.selectedLinkageEntry(); ok {
			m.sendLinkageToInbox(entry)
		}
	case "i":
		m.importLinkage()
	case "/":
		m.openPrompt("linkage-filter", "Search Linkage history", m.linkageFilter, "Type a title, plugin or target. Matching is fuzzy. Enter applies the search.")
	case "r":
		m.reloadWorkspaceFromDisk()
		m.setMessage("Reloaded Linkage history from the workspace.", false)
	case "?":
		m.mode = ModeHelp
	case "1", "2", "3", "4", "5":
		if entry, ok := m.selectedLinkageEntry(); ok {
			action, _ := linkage.ParseAction(msg.Text)
			if action == linkage.ActionLoop {
				m.loopLinkageEntry(entry)
			} else {
				m.copyLinkageAction(action, entry)
			}
		}
	}
	return nil
}

func (m *Model) moveLinkageCursor(delta int) {
	entries := m.linkageEntries()
	if len(entries) == 0 {
		m.linkageCursor = 0
		return
	}
	m.linkageCursor = clamp(m.linkageCursor+delta, 0, len(entries)-1)
}

func (m *Model) returnFromLinkage() {
	m.mode = ModeNormal
	m.detail = nil
	m.linkageTarget = nil
	if m.linkageReturn == ScreenBoard && m.board != nil {
		m.screen = ScreenBoard
		return
	}
	if m.linkageReturn == ScreenInbox {
		m.screen = ScreenInbox
		return
	}
	if m.linkageReturn == ScreenWorkspace {
		m.screen = ScreenWorkspace
		m.clampSelection()
		m.adjustColumns()
		return
	}
	m.screen = ScreenInbox
}

func (m *Model) linkageEntries() []linkage.Entry {
	return linkage.Search(m.ws.LinkageEntries, m.linkageFilter)
}

func (m *Model) selectedLinkageEntry() (linkage.Entry, bool) {
	entries := m.linkageEntries()
	if len(entries) == 0 {
		return linkage.Entry{}, false
	}
	return entries[clamp(m.linkageCursor, 0, len(entries)-1)], true
}

func (m *Model) activateLinkageEntry() {
	if entry, ok := m.selectedLinkageEntry(); ok {
		m.openLinkageEntry(entry)
	}
}

func (m *Model) openLinkageEntry(entry linkage.Entry) {
	reference := linkage.DescribeWith(entry.Reference, m.bookmarks)
	reference.EntryID = entry.ID
	if err := linkage.OpenWith(reference, m.opener, m.bookmarks); err != nil {
		m.setMessage(err.Error(), true)
		return
	}
	m.setMessage("Opened “"+display.SanitizeLine(reference.Title)+"”.", false)
}

func (m *Model) openLinkageActions() {
	entry, ok := m.selectedLinkageEntry()
	if !ok {
		m.setMessage("No Linkage entry is selected.", false)
		return
	}
	m.linkageTarget = &entry
	m.actionMenu = &actionMenuState{items: m.linkageActionItems(entry)}
	m.mode = ModeAction
}

func (m *Model) linkageActionItems(entry linkage.Entry) []actionItem {
	description := linkage.DescribeWith(entry.Reference, m.bookmarks)
	state := "available"
	if !description.Available {
		state = "unavailable · " + description.Problem
	}
	items := []actionItem{
		{ID: "linkage-open", Title: "Open reference", Detail: state, Enabled: true},
		{ID: "linkage-copy:" + string(linkage.ActionCopyLinkage), Title: linkage.ActionCopyLinkage.Label(), Detail: "linkage://open URL", Key: "1", Enabled: true},
		{ID: "linkage-copy:" + string(linkage.ActionCopyMarkdown), Title: linkage.ActionCopyMarkdown.Label(), Detail: "Markdown link with the entry UUID", Key: "2", Enabled: true},
		{ID: "linkage-copy:" + string(linkage.ActionCopyFolder), Title: linkage.ActionCopyFolder.Label(), Detail: "Finder entries only", Key: "3", Enabled: entry.Reference.PluginID == "finder"},
		{ID: "linkage-copy:" + string(linkage.ActionCopyFile), Title: linkage.ActionCopyFile.Label(), Detail: "Finder entries only", Key: "4", Enabled: entry.Reference.PluginID == "finder"},
		{ID: "linkage-loop", Title: linkage.ActionLoop.Label(), Detail: "Uses an id-based linkage URL on the clipboard", Key: "5", Enabled: true},
		{ID: "linkage-inbox", Title: "Send to Inbox", Detail: "Records the reference as an Inbox capture", Enabled: true},
	}
	if entry.Reference.PluginID == "finder" && !description.Available {
		items = append(items, actionItem{
			ID:      "linkage-relink",
			Title:   "Relink unavailable file…",
			Detail:  "Keeps the UUID and loops",
			Enabled: true,
		})
	}
	return items
}

func (m *Model) runLinkageAction(id string) tea.Cmd {
	entry, ok := m.selectedLinkageEntry()
	if m.linkageTarget != nil {
		entry = *m.linkageTarget
		ok = true
	}
	if !ok {
		return nil
	}
	switch {
	case strings.HasPrefix(id, "linkage-copy:"):
		action, parsed := linkage.ParseAction(strings.TrimPrefix(id, "linkage-copy:"))
		if !parsed {
			m.setMessage("Unknown Linkage action.", true)
			return nil
		}
		m.copyLinkageAction(action, entry)
		return nil
	}
	switch id {
	case "linkage-open":
		m.openLinkageEntry(entry)
	case "linkage-loop":
		m.loopLinkageEntry(entry)
	case "linkage-inbox":
		m.sendLinkageToInbox(entry)
	case "linkage-relink":
		m.openPrompt("linkage-relink", "Relink Linkage entry", "", "Enter an existing file path. The UUID, loops and copied links are preserved.")
		if m.prompt != nil {
			m.prompt.pendingID = entry.ID
		}
	}
	return nil
}

func (m *Model) copyLinkageAction(action linkage.Action, entry linkage.Entry) {
	if action == linkage.ActionLoop {
		m.loopLinkageEntry(entry)
		return
	}
	result, err := linkage.Copy(action, entry, m.now())
	if err != nil {
		m.setMessage(err.Error(), true)
		return
	}
	if m.clipboard == nil {
		m.setMessage(linkage.ErrNoClipboard.Error(), true)
		return
	}
	if err := m.clipboard.WriteText(result.Clipboard); err != nil {
		m.setMessage("The clipboard could not be written: "+err.Error(), true)
		return
	}
	message := "Copied " + strings.ToLower(action.Label()) + "."
	if result.IsFileURL {
		message = "Copied the file URL."
	}
	if err := m.storeLinkageEntry(result.Entry, result.New); err != nil {
		m.setMessage(message+" Linkage history could not be saved: "+err.Error(), true)
		return
	}
	m.setMessage(message, false)
}

func (m *Model) loopLinkageEntry(entry linkage.Entry) {
	if m.clipboard == nil {
		m.setMessage(linkage.ErrNoClipboard.Error(), true)
		return
	}
	text, err := m.clipboard.ReadText()
	if err != nil {
		m.setMessage("The clipboard could not be read: "+err.Error(), true)
		return
	}
	updated, targetID, err := linkage.Loop(m.ws.LinkageEntries, entry.ID, text, m.now())
	if err != nil {
		if err == linkage.ErrNoLinkageLink {
			m.setMessage("Copy an id-based linkage link first; path and url links cannot be looped.", true)
			return
		}
		m.setMessage(err.Error(), true)
		return
	}
	m.ws.LinkageEntries = updated
	if err := m.ws.Save(m.workspacePath); err != nil {
		m.setMessage("The loop was not saved: "+err.Error(), true)
		return
	}
	target := entryLabel(m.ws.LinkageEntries, targetID)
	m.setMessage("Looped “"+display.SanitizeLine(entryLabel(m.ws.LinkageEntries, entry.ID))+"” ↔ “"+display.SanitizeLine(target)+"”.", false)
}

func (m *Model) storeLinkageEntry(entry linkage.Entry, isNew bool) error {
	for index := range m.ws.LinkageEntries {
		if strings.EqualFold(m.ws.LinkageEntries[index].ID, entry.ID) {
			m.ws.LinkageEntries[index] = entry
			return m.ws.Save(m.workspacePath)
		}
	}
	if isNew || len(m.ws.LinkageEntries) == 0 {
		m.ws.LinkageEntries = append([]linkage.Entry{entry}, m.ws.LinkageEntries...)
	} else {
		m.ws.LinkageEntries = append(m.ws.LinkageEntries, entry)
	}
	return m.ws.Save(m.workspacePath)
}

func (m *Model) sendLinkageToInbox(entry linkage.Entry) {
	reference := linkage.DescribeWith(entry.Reference, m.bookmarks)
	reference.EntryID = entry.ID
	title := strings.TrimSpace(reference.Title)
	if title == "" {
		title = entry.ID
	}
	request := capture.Request{
		Title:     title,
		Origin:    "Linkage",
		RawLink:   linkage.MakeOpenURL(entry.ID),
		Link:      &reference,
		RequestID: linkage.InboxRequestID(entry.ID),
	}
	result, err := m.inboxService().CaptureRequest(request)
	if err != nil {
		m.setMessage("The Linkage reference could not be sent to Inbox: "+err.Error(), true)
		return
	}
	if result.Pending != nil {
		m.setMessage(result.Message, false)
		return
	}
	m.reloadWorkspaceFromDisk()
	m.linkageTarget = nil
	m.linkageCursor = clamp(m.linkageCursor, 0, max(0, len(m.linkageEntries())-1))
	m.setMessage(result.Message, false)
}

func (m *Model) importLinkage() {
	path := strings.TrimSpace(os.Getenv("CROW_LINKAGE_PLIST"))
	if path == "" {
		home, err := os.UserHomeDir()
		if err != nil {
			m.setMessage(err.Error(), true)
			return
		}
		path = filepath.Join(home, "Library", "Preferences", "com.linkage.Linkage.plist")
	}
	snapshot, err := linkage.ImportPlist(path)
	if err != nil {
		m.setMessage(err.Error(), true)
		return
	}
	if snapshot.Problem != "" && len(snapshot.Entries) == 0 {
		m.setMessage(snapshot.Problem, true)
		return
	}
	added := m.ws.MergeLinkage(snapshot)
	if err := m.ws.Save(m.workspacePath); err != nil {
		m.setMessage("Linkage import could not be saved: "+err.Error(), true)
		return
	}
	m.linkageCursor = 0
	message := fmt.Sprintf("Imported %d Linkage entries (%d new).", len(snapshot.Entries), added)
	if snapshot.Problem != "" {
		message += " " + snapshot.Problem
	}
	m.setMessage(message, false)
}

func (m *Model) renderLinkage() string {
	entries := m.linkageEntries()
	title := "Crow · Linkage history"
	status := fmt.Sprintf("%d of %d entries", len(entries), len(m.ws.LinkageEntries))
	if m.linkageFilter != "" {
		status += " · search “" + m.linkageFilter + "”"
	}
	var preferences []string
	if m.ws.LinkageActionHotkey != nil {
		preferences = append(preferences, "capture "+m.ws.LinkageActionHotkey.DisplayString())
	}
	if m.ws.LinkageHistoryHotkey != nil {
		preferences = append(preferences, "history "+m.ws.LinkageHistoryHotkey.DisplayString())
	}
	if m.ws.LinkageLaunchAtLogin != nil && *m.ws.LinkageLaunchAtLogin {
		preferences = append(preferences, "launch at login")
	}
	if m.message != "" {
		status = m.message + " · " + status
	}
	width := max(10, m.width-2)
	section := func(body *strings.Builder, label string) int {
		body.WriteString(m.paint(flightSection, "✦ "+label) + "\n")
		return 1
	}
	var body strings.Builder
	used := section(&body, "Linkage history")
	if len(preferences) > 0 {
		used += section(&body, "Preferences")
		body.WriteString(truncatePlain(display.SanitizeLine(strings.Join(preferences, " · ")), width) + "\n")
		used++
	}
	if len(entries) == 0 {
		if len(m.ws.LinkageEntries) > 0 {
			used += section(&body, "No Linkage entries match this search")
			body.WriteString("Press / to change it, or Esc to clear.\n")
		} else {
			used += section(&body, "No Linkage entries yet")
			body.WriteString("Press i to import the standalone Linkage preferences plist.\n")
			body.WriteString("The original store is never modified.\n")
		}
	} else {
		used += section(&body, "Entries")
	}
	visible := max(1, m.bodyHeight()-used-1)
	start := 0
	if m.linkageCursor >= visible {
		start = m.linkageCursor - visible + 1
	}
	for index := start; index < min(start+visible, len(entries)); index++ {
		entry := entries[index]
		description := linkage.DescribeWith(entry.Reference, m.bookmarks)
		marker := "  "
		if index == m.linkageCursor {
			marker = "▶ "
		}
		titleLine := truncatePlain(marker+display.SanitizeLine(description.Title), width)
		if index == m.linkageCursor {
			titleLine = m.paint(prismSelectedCard, padPlain(titleLine, width))
		}
		body.WriteString(titleLine + "\n")
		stateText := "✓ available"
		stateStyle := flightAvailable
		if !description.Available {
			stateText = "! unavailable"
			stateStyle = flightUnavailable
		}
		meta := "   " + display.SanitizeLine(entry.Reference.PluginID) + " · " + m.paint(stateStyle, stateText)
		if len(entry.LinkedIDs) > 0 {
			loops := fmt.Sprintf("↔ %d loop", len(entry.LinkedIDs))
			if len(entry.LinkedIDs) > 1 {
				loops += "s"
			}
			meta += " · " + m.paint(flightLoop, loops)
		}
		if !entry.LastCopiedAt.IsZero() {
			meta += " · copied " + entry.LastCopiedAt.Format("2006-01-02 15:04")
		}
		if description.Problem != "" {
			meta += " · " + display.SanitizeLine(description.Problem)
		}
		body.WriteString(fitBlock(meta, width) + "\n")
		target := entry.Reference.Payload["url"]
		if target == "" {
			target = entry.Reference.Payload["path"]
		}
		if target == "" {
			target = entry.Reference.Payload["file"]
		}
		if target != "" {
			body.WriteString("   " + truncatePlain(display.SanitizeLine(homePath(target)), width-3) + "\n")
		}
		if len(entry.LinkedIDs) > 0 {
			var labels []string
			for _, linked := range entry.LinkedIDs {
				labels = append(labels, entryLabel(m.ws.LinkageEntries, linked))
			}
			body.WriteString("   " + truncatePlain(display.SanitizeLine("↔ linked: "+strings.Join(labels, ", ")), width-3) + "\n")
		}
		body.WriteString("\n")
	}
	footer := "enter open   1-5 copy/loop   m actions   s Inbox   i import   / search   r reload   esc back"
	return m.frame(title, status, body.String(), footer)
}

// compactPath keeps a location recognizable in one terminal cell range. It
// prefers a home-relative parent/file form, never hides the file name and
// leaves URLs and short relative names untouched.
func compactPath(path, home string) string {
	path = strings.TrimSpace(path)
	if path == "" {
		return ""
	}
	slash := filepath.ToSlash(path)
	if strings.Contains(slash, "://") {
		return path
	}
	home = strings.TrimSuffix(filepath.ToSlash(strings.TrimSpace(home)), "/")
	if home != "" {
		if slash == home {
			return "~"
		}
		if rest, found := strings.CutPrefix(slash, home+"/"); found {
			return "~/" + compactPathTail(rest)
		}
	}
	if strings.HasPrefix(slash, "/") {
		return compactPathTail(strings.TrimPrefix(slash, "/"))
	}
	return path
}

// compactPathTail keeps at most the last two segments of a long location so
// the parent folder and file name remain visible.
func compactPathTail(rest string) string {
	parts := strings.Split(rest, "/")
	if len(parts) <= 3 {
		return rest
	}
	return "…/" + strings.Join(parts[len(parts)-2:], "/")
}

// homePath shortens a path against the current user's home directory.
func homePath(path string) string {
	home, err := os.UserHomeDir()
	if err != nil {
		return path
	}
	return compactPath(path, home)
}

func entryLabel(entries []linkage.Entry, id string) string {
	for _, entry := range entries {
		if strings.EqualFold(entry.ID, id) {
			if title := strings.TrimSpace(linkage.Describe(entry.Reference).Title); title != "" {
				return title
			}
			return entry.ID
		}
	}
	return id
}

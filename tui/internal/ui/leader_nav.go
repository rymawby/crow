package ui

import (
	"fmt"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"

	tea "charm.land/bubbletea/v2"

	"crow/tui/internal/display"
	"crow/tui/internal/markdown"
	"crow/tui/internal/safeio"
	"crow/tui/internal/vaults"
)

// boardTarget is one read-only Kanban destination reachable from the focused
// card or task. It is resolved when the leader menu opens and revalidated
// before it is opened.
type boardTarget struct {
	path  string
	title string
}

// leaderBoardTargets resolves the linked Kanban destinations for the current
// selection. A workspace card that is itself a board is its own destination;
// otherwise resolved wiki links in the note or task are candidates. The current
// board is never offered for an opened task.
func (m *Model) leaderBoardTargets() []boardTarget {
	if m.screen == ScreenBoard && m.board != nil {
		item := m.selectedBoardItem()
		if item == nil {
			return nil
		}
		text := append([]string{item.Text}, item.Details...)
		return m.boardTargetsFromText(strings.Join(text, "\n"), m.board.path, m.board.path)
	}
	card := m.focusedCard()
	if card == nil || card.Missing {
		return nil
	}
	if markdown.IsKanbanBoard(card.Snapshot.Text) && len(markdown.ParseBoard(card.Snapshot.Text).Columns) > 0 {
		title := strings.TrimSpace(card.Projection.Title)
		if title == "" {
			title = titleFor(card.Path)
		}
		return []boardTarget{{path: card.Path, title: title}}
	}
	return m.boardTargetsFromText(card.Snapshot.Text, card.Path, "")
}

// boardTargetsFromText resolves wiki references in source order. Ambiguous or
// missing links are omitted because they cannot be opened reliably. A
// reference to the source file or the current board is skipped.
func (m *Model) boardTargetsFromText(text, source, currentBoard string) []boardTarget {
	if m.vaultIndex == nil {
		return nil
	}
	sourcePath, err := canonicalPath(source)
	if err != nil {
		sourcePath = filepath.Clean(source)
	}
	currentPath := ""
	if currentBoard != "" {
		if canonical, err := canonicalPath(currentBoard); err == nil {
			currentPath = canonical
		}
	}
	var targets []boardTarget
	seen := map[string]bool{}
	for _, reference := range vaults.ParseReferences(text) {
		resolution := m.vaultIndex.Resolve(reference, source)
		if resolution.Status != vaults.Found || resolution.Path == "" {
			continue
		}
		path, err := canonicalPath(resolution.Path)
		if err != nil {
			continue
		}
		if path == sourcePath || (currentPath != "" && path == currentPath) || seen[path] {
			continue
		}
		info, err := os.Stat(path)
		if err != nil || !info.Mode().IsRegular() {
			continue
		}
		snapshot, err := safeio.Read(path)
		if err != nil || !markdown.IsKanbanBoard(snapshot.Text) {
			continue
		}
		parsed := markdown.ParseBoard(snapshot.Text)
		if len(parsed.Columns) == 0 {
			continue
		}
		title := strings.TrimSpace(reference.Label)
		if title == "" {
			title = strings.TrimSpace(markdown.Parse(snapshot.Text, filepath.Base(path)).Title)
		}
		if title == "" {
			title = titleFor(path)
		}
		seen[path] = true
		targets = append(targets, boardTarget{path: resolution.Path, title: title})
	}
	return targets
}

// boardLeaderDestinations renders a numbered shortlist with page-local keys,
// retaining each target's original board-order number.
func boardLeaderDestinations(targets []boardTarget) []leaderItem {
	items := make([]leaderItem, 0, len(targets))
	for index, target := range targets {
		number := index + 1
		items = append(items, leaderItem{
			key:    strconv.Itoa(number),
			label:  fmt.Sprintf("%d  %s", number, display.SanitizeLine(target.title)),
			action: "board-open:" + target.path,
		})
	}
	return paginateNumberedLeader(items, "More boards")
}

// openLeaderBoard revalidates the captured card or task revision and the
// resolved target before opening the board read-only.
func (m *Model) openLeaderBoard(path string) tea.Cmd {
	if m.leader == nil {
		return nil
	}
	if !m.leaderTargetFresh() {
		m.closeLeader()
		m.setMessage("The card changed. Reopen the command menu.", true)
		return nil
	}
	targets := m.leaderBoardTargets()
	selected := ""
	for _, target := range targets {
		if samePathish(target.path, path) {
			selected = target.path
			break
		}
	}
	if selected == "" {
		m.closeLeader()
		m.setMessage("The card changed. Reopen the command menu.", true)
		return nil
	}
	m.closeLeader()
	if err := m.openBoard(selected, true); err != nil {
		m.setMessage(err.Error(), true)
	}
	return nil
}

// leaderTargetFresh re-reads the captured source so a board or note that
// changed after the menu opened cannot dispatch against a stale selection.
func (m *Model) leaderTargetFresh() bool {
	if m.leader == nil {
		return false
	}
	target := m.leader.target
	if target.boardPath != "" {
		snapshot, err := safeio.Read(target.boardPath)
		if err != nil || snapshot.Revision != target.revision {
			return false
		}
		if target.task >= 0 {
			for _, column := range markdown.ParseBoard(snapshot.Text).Columns {
				for _, card := range column.Cards {
					if card.ID == target.task {
						return true
					}
				}
			}
			return false
		}
		return true
	}
	if target.workspaceCard == "" {
		return false
	}
	for _, file := range m.ws.Files {
		if file.ID != target.workspaceCard {
			continue
		}
		snapshot, err := safeio.Read(file.Path)
		if err != nil {
			return false
		}
		return snapshot.Revision == target.revision
	}
	return false
}

// appLeaderItems returns the applicable Apps rows for the focused card. Rows
// are omitted rather than shown as dead entries.
func (m *Model) appLeaderItems() []leaderItem {
	var items []leaderItem
	target, selected := m.t3SelectionTarget()
	if selected {
		children := leaderItems(
			leaderItem{key: "s", label: "Start and track", action: "t3-mode:startAndTrack"},
			leaderItem{key: "d", label: "Prepare draft", action: "t3-mode:prepareDraft"},
		)
		if trackedManualRun(m, target) {
			children = append(children, leaderItem{key: "c", label: "Mark T3 Code complete", action: "t3-complete"})
		}
		children = append(children, leaderItem{key: "r", label: "Refresh T3 thread status", action: "t3-refresh"})
		items = append(items, leaderItem{key: "t", label: "T3 Code", children: children})
	}
	source, hasSource := m.appSourcePath()
	if hasSource {
		if _, ok := m.obsidianAppURL(source); ok && m.obsidianAppAvailable() {
			items = append(items, leaderItem{key: "o", label: "Obsidian", action: "app-obsidian"})
		}
		if !m.appSourceLocked() && regularFile(source) {
			items = append(items, leaderItem{key: "e", label: "Open in default editor", action: "app-editor"})
		}
	}
	return items
}

// obsidianAppAvailable reports whether an installed application can handle an
// obsidian:// URL. The zero-value model falls back to the non-launching probe.
func (m *Model) obsidianAppAvailable() bool {
	if m.obsidianAvailable == nil {
		return systemObsidianAvailable()
	}
	return m.obsidianAvailable()
}

// appSourcePath returns the file an app action receives. A workspace card is
// its Markdown note; a board task is its owning board, matching the native
// Apps rows. The selection must exist and be available.
func (m *Model) appSourcePath() (string, bool) {
	if m.screen == ScreenBoard && m.board != nil {
		if m.selectedBoardItem() == nil {
			return "", false
		}
		return m.board.path, true
	}
	card := m.focusedCard()
	if card == nil || card.Missing {
		return "", false
	}
	return card.Path, true
}

func (m *Model) appSourceLocked() bool {
	if m.screen == ScreenBoard && m.board != nil {
		return m.boardLock() != nil
	}
	card := m.focusedCard()
	return card != nil && card.Locked != nil
}

// selectLeaderApp revalidates the captured target before dismissing the menu
// and handing control to the explicit app action.
func (m *Model) selectLeaderApp(action string) tea.Cmd {
	if m.leader == nil {
		return nil
	}
	if !m.leaderTargetFresh() {
		m.closeLeader()
		m.setMessage("The card changed. Reopen the command menu.", true)
		return nil
	}
	m.closeLeader()
	return m.runAction(action)
}

func (m *Model) openAppEditor() {
	path, ok := m.appSourcePath()
	if !ok {
		m.setMessage("No card source is selected.", true)
		return
	}
	if m.appSourceLocked() {
		m.setMessage("The source is locked; opening it is disabled.", true)
		return
	}
	if !regularFile(path) {
		m.setMessage("The source file is missing or inaccessible.", true)
		return
	}
	if err := m.opener.OpenPath(path); err != nil {
		m.setMessage("The source could not be opened: "+err.Error(), true)
		return
	}
	m.setMessage("Opened "+display.SanitizeLine(filepath.Base(path))+" in the default editor.", false)
}

func (m *Model) openAppObsidian() {
	path, ok := m.appSourcePath()
	if !ok {
		m.setMessage("No card source is selected.", true)
		return
	}
	rawURL, ok := m.obsidianAppURL(path)
	if !ok {
		m.setMessage("This card is not inside an Obsidian vault Crow can open.", true)
		return
	}
	if !m.obsidianAppAvailable() {
		m.setMessage("Obsidian is not installed or cannot handle this note.", true)
		return
	}
	if err := m.opener.OpenURL(rawURL); err != nil {
		m.setMessage("Obsidian could not open this note: "+err.Error(), true)
		return
	}
	m.setMessage("Opened "+display.SanitizeLine(filepath.Base(path))+" in Obsidian.", false)
}

// obsidianAppURL resolves the owning vault and the note path relative to it.
// The nearest enclosing .obsidian directory wins; otherwise the longest
// connected vault containing the file is used.
func (m *Model) obsidianAppURL(path string) (string, bool) {
	if !regularFile(path) {
		return "", false
	}
	canonical, err := canonicalPath(path)
	if err != nil {
		canonical = filepath.Clean(path)
	}
	root, ok := vaults.EnclosingVault(canonical)
	if !ok {
		root, ok = vaults.OwningRoot(canonical, m.vaultPaths())
	}
	if !ok {
		return "", false
	}
	if resolved, err := canonicalPath(root); err == nil {
		root = resolved
	}
	relative, err := filepath.Rel(root, canonical)
	if err != nil || relative == "." || relative == ".." ||
		strings.HasPrefix(relative, ".."+string(filepath.Separator)) {
		return "", false
	}
	note := strings.TrimSuffix(filepath.ToSlash(relative), filepath.Ext(relative))
	return "obsidian://open?vault=" + obsidianQueryValue(filepath.Base(root)) +
		"&file=" + obsidianQueryValue(note), true
}

// obsidianQueryValue percent-encodes a vault name or relative note path while
// keeping path separators readable.
func obsidianQueryValue(value string) string {
	escaped := url.QueryEscape(value)
	escaped = strings.ReplaceAll(escaped, "+", "%20")
	escaped = strings.ReplaceAll(escaped, "%2F", "/")
	return escaped
}

// systemObsidianAvailable inspects installed application paths without
// launching Obsidian.
func systemObsidianAvailable() bool {
	if configured := strings.TrimSpace(os.Getenv("CROW_OBSIDIAN_APP")); configured != "" {
		return regularFile(configured) || isDirectory(configured)
	}
	switch runtime.GOOS {
	case "darwin":
		home, _ := os.UserHomeDir()
		candidates := []string{"/Applications/Obsidian.app"}
		if home != "" {
			candidates = append(candidates, filepath.Join(home, "Applications", "Obsidian.app"))
		}
		for _, candidate := range candidates {
			if isDirectory(candidate) {
				return true
			}
		}
	case "linux":
		if _, err := exec.LookPath("obsidian"); err == nil {
			return true
		}
		roots := []string{"/usr/share/applications", "/usr/local/share/applications"}
		if home, err := os.UserHomeDir(); err == nil {
			roots = append(roots, filepath.Join(home, ".local", "share", "applications"))
		}
		for _, root := range roots {
			data, err := os.ReadFile(filepath.Join(root, "obsidian.desktop"))
			if err == nil && strings.Contains(string(data), "obsidian://") {
				return true
			}
		}
	}
	return false
}

func regularFile(path string) bool {
	info, err := os.Stat(path)
	return err == nil && info.Mode().IsRegular()
}

func isDirectory(path string) bool {
	info, err := os.Stat(path)
	return err == nil && info.IsDir()
}

// openBoardsLeaderItems returns switch, close and history rows for the boards
// recorded in the workspace.
func (m *Model) openBoardsLeaderItems() []leaderItem {
	var items []leaderItem
	var closing []leaderItem
	for index, board := range m.ws.OpenBoards {
		number := index + 1
		title := strings.TrimSpace(board.Title)
		if title == "" {
			title = titleFor(board.Path)
		}
		label := fmt.Sprintf("%d  %s", number, display.SanitizeLine(title))
		items = append(items, leaderItem{key: strconv.Itoa(number), label: label, action: "board-switch:" + board.Path})
		closing = append(closing, leaderItem{key: strconv.Itoa(number), label: label, action: "board-close:" + board.Path})
	}
	items = paginateNumberedLeader(items, "More boards")
	closing = paginateNumberedLeader(closing, "More boards")
	if len(m.history) > 0 {
		items = append(items, leaderItem{key: "b", label: "Go back", action: "board-back"})
	}
	if m.screen == ScreenBoard && m.board != nil {
		items = append(items, leaderItem{key: "x", label: "Close current board", action: "board-close-current"})
	}
	if len(closing) > 0 {
		items = append(items, leaderItem{key: "c", label: "Close board…", children: closing})
	}
	return items
}

// switchOpenBoard selects a recorded open board. The list is checked again at
// dispatch so a stale row cannot open a board that is no longer recorded.
func (m *Model) switchOpenBoard(path string) {
	found := ""
	for _, board := range m.ws.OpenBoards {
		if samePathish(board.Path, path) {
			found = board.Path
			break
		}
	}
	if found == "" {
		m.setMessage("That board is no longer in the open list.", false)
		return
	}
	if m.screen == ScreenBoard && m.board != nil && samePathish(m.board.path, found) {
		m.setMessage("Already on "+display.SanitizeLine(filepath.Base(found))+".", false)
		return
	}
	if err := m.openBoard(found, true); err != nil {
		m.setMessage(err.Error(), true)
	}
}

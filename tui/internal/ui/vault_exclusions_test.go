package ui

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"

	"crow/tui/internal/workspace"
)

func TestPaletteAndBoardJumpExcludeObsidianArchivedAndIgnoredItems(t *testing.T) {
	dir := t.TempDir()
	vault := filepath.Join(dir, "vault")
	if err := os.MkdirAll(filepath.Join(vault, ".obsidian"), 0o700); err != nil {
		t.Fatal(err)
	}
	// Obsidian stores Excluded files in .obsidian/app.json as
	// userIgnoreFilters: plain path fragments and "/regex/" patterns.
	appConfig := `{"userIgnoreFilters":["Excluded/","/[/","/^Regex (Note|Board)\\.md$/"]}`
	if err := os.WriteFile(filepath.Join(vault, ".obsidian", "app.json"), []byte(appConfig), 0o600); err != nil {
		t.Fatal(err)
	}
	boardBody := "---\nkanban-plugin: board\n---\n## To do\n- [ ] Task\n"
	activeBoard := writeNote(t, vault, "Active Board.md", boardBody)
	archivedBoard := writeNote(t, vault, "Archived/Old Board.md", boardBody)
	archiveBoard := writeNote(t, vault, "Projects/archive/Deep Board.md", boardBody)
	excludedBoard := writeNote(t, vault, "Excluded/Ignored Board.md", boardBody)
	regexBoard := writeNote(t, vault, "Regex Board.md", boardBody)
	activeNote := writeNote(t, vault, "Active Note.md", "# Active Note\n")
	archivedNote := writeNote(t, vault, "Archived/Old Note.md", "# Old Note\n")
	excludedNote := writeNote(t, vault, "Excluded/Ignored Note.md", "# Ignored Note\n")
	regexNote := writeNote(t, vault, "Regex Note.md", "# Regex Note\n")

	ws := workspace.New()
	ws.AddVault("vault-1", vault)
	// Even a recorded open/recent board must stay out of listings once it is
	// archived or matches Obsidian's Excluded files setting.
	ws.RecordOpenBoard(archivedBoard, "Old Board")
	ws.RecordRecentBoard(archiveBoard, "Deep Board")
	ws.RecordRecentBoard(excludedBoard, "Ignored Board")
	workspacePath := filepath.Join(dir, "workspace.json")
	if err := ws.Save(workspacePath); err != nil {
		t.Fatal(err)
	}
	beforeWorkspace := readFile(t, workspacePath)

	m := newTestModelAt(t, workspacePath, Options{})
	if m.screen != ScreenInbox {
		t.Fatalf("startup screen = %v, want Inbox", m.screen)
	}
	cmd := press(m, tea.KeyPressMsg{Code: 'b', Text: "b"})
	if m.mode != ModePalette || m.palette == nil || !m.palette.boardsOnly {
		t.Fatalf("b did not open the board jump: mode=%v palette=%#v", m.mode, m.palette)
	}
	drivePaletteDiscovery(t, m, cmd)
	if !rankedPaletteHasBoard(m, activeBoard) {
		t.Fatalf("board jump omitted the active board: %#v", m.rankedPaletteItems())
	}
	for _, path := range []string{archivedBoard, archiveBoard, excludedBoard, regexBoard} {
		if rankedPaletteHasBoard(m, path) {
			t.Errorf("board jump listed archived/excluded board %s: %#v", filepath.Base(path), m.rankedPaletteItems())
		}
		if hasPaletteItem(m, "board:"+canonical(t, path)) {
			t.Errorf("board jump catalog contains archived/excluded board %s", filepath.Base(path))
		}
	}
	if len(m.rankedPaletteItems()) != 1 {
		t.Fatalf("board jump rows = %#v, want only the active board", m.rankedPaletteItems())
	}

	// Leaving the jump list without choosing is still read-only.
	press(m, tea.KeyPressMsg{Code: tea.KeyEscape})
	if got := readFile(t, workspacePath); got != beforeWorkspace {
		t.Errorf("cancelling board jump rewrote workspace JSON:\nbefore=%s\nafter=%s", beforeWorkspace, got)
	}

	cmd = press(m, tea.KeyPressMsg{Code: 'p', Mod: tea.ModCtrl})
	if m.mode != ModePalette || m.palette == nil || m.palette.boardsOnly {
		t.Fatalf("Ctrl+P did not open the command palette: mode=%v palette=%#v", m.mode, m.palette)
	}
	drivePaletteDiscovery(t, m, cmd)
	for _, item := range m.rankedPaletteItems() {
		if item.Kind == "Note" {
			t.Fatalf("empty-query palette listed an authorized note: %#v", item)
		}
	}
	for _, path := range []string{archivedBoard, archiveBoard, excludedBoard, regexBoard} {
		if rankedPaletteHasBoard(m, path) {
			t.Errorf("empty palette listed archived/excluded board %s", filepath.Base(path))
		}
	}

	// Typed searches must not surface archived/excluded notes or boards either.
	for _, query := range []string{"Old", "Deep", "Ignored", "Regex"} {
		m.palette.query = query
		m.palette.cursor = firstEnabledPaletteItem(m.rankedPaletteItems())
		for _, item := range m.rankedPaletteItems() {
			switch item.Kind {
			case "Note":
				for _, path := range []string{archivedNote, excludedNote, regexNote} {
					if canonicalPathOrClean(strings.TrimPrefix(item.ID, "note:")) == canonicalPathOrClean(path) {
						t.Errorf("query %q listed archived/excluded note %s", query, filepath.Base(path))
					}
				}
			case "Board":
				for _, path := range []string{archivedBoard, archiveBoard, excludedBoard, regexBoard} {
					if canonicalPathOrClean(strings.TrimPrefix(item.ID, "board:")) == canonicalPathOrClean(path) {
						t.Errorf("query %q listed archived/excluded board %s", query, filepath.Base(path))
					}
				}
			}
		}
	}

	m.palette.query = "Active"
	m.palette.cursor = firstEnabledPaletteItem(m.rankedPaletteItems())
	if !rankedPaletteHasBoard(m, activeBoard) {
		t.Fatalf("query Active omitted the active board: %#v", m.rankedPaletteItems())
	}
	if !rankedPaletteHas(m, "note:"+canonical(t, activeNote)) {
		t.Fatalf("query Active omitted the active note: %#v", m.rankedPaletteItems())
	}
	if got := readFile(t, workspacePath); got != beforeWorkspace {
		t.Errorf("exclusion filtering rewrote workspace JSON:\nbefore=%s\nafter=%s", beforeWorkspace, got)
	}
}

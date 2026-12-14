package ui

import (
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"

	"crow/tui/internal/display"
)

// revealSelectedSource shows the selected card's source file in the platform
// file manager: Finder selection on macOS, the containing folder on Linux. It
// performs no writes and rechecks that the source still exists.
func (m *Model) revealSelectedSource() {
	path := ""
	if m.screen == ScreenBoard && m.board != nil {
		path = m.board.path
	} else if card := m.focusedCard(); card != nil {
		if card.Missing {
			m.setMessage("The source file is missing or inaccessible.", true)
			return
		}
		path = card.Path
	}
	if path == "" {
		m.setMessage("No card source is selected.", false)
		return
	}
	path, err := canonicalPath(path)
	if err != nil {
		m.setMessage("The source file could not be resolved: "+err.Error(), true)
		return
	}
	if _, err := os.Stat(path); err != nil {
		m.setMessage("The source file is missing or inaccessible: "+err.Error(), true)
		return
	}
	reveal := m.reveal
	if reveal == nil {
		reveal = systemReveal
	}
	if err := reveal(path); err != nil {
		m.setMessage("The source could not be revealed: "+err.Error(), true)
		return
	}
	m.setMessage("Revealed "+display.SanitizeLine(filepath.Base(path))+" in the file manager.", false)
}

// systemReveal is the platform equivalent of Reveal in Finder. macOS selects
// the exact file; Linux opens the containing folder because there is no
// portable file-manager selection API.
func systemReveal(path string) error {
	switch runtime.GOOS {
	case "darwin":
		return exec.Command("open", "-R", path).Run()
	default:
		folder := filepath.Dir(path)
		if folder == "" {
			return errors.New("no containing folder")
		}
		if err := exec.Command("xdg-open", folder).Run(); err != nil {
			return fmt.Errorf("open %s: %w", folder, err)
		}
		return nil
	}
}

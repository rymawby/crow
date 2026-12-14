package workspace

import (
	"crypto/rand"
	"fmt"
	"path/filepath"
	"strings"
)

// RecentBoardLimit is the number of distinct recent standalone boards retained.
const RecentBoardLimit = 20

// RecordRecentBoard moves path to the front of the recent list, adding it when
// it is new, and enforces the retention limit. Reopening a board never changes
// workspace membership or board bytes.
func (w *Workspace) RecordRecentBoard(path, title string) RecentBoard {
	clean := filepath.Clean(path)
	entry := RecentBoard{Path: clean, Title: title}
	if strings.TrimSpace(entry.Title) == "" {
		entry.Title = strings.TrimSuffix(filepath.Base(clean), filepath.Ext(clean))
	}
	filtered := make([]RecentBoard, 0, len(w.RecentBoards)+1)
	filtered = append(filtered, entry)
	for _, recent := range w.RecentBoards {
		if samePath(recent.Path, clean) {
			continue
		}
		filtered = append(filtered, recent)
	}
	if len(filtered) > RecentBoardLimit {
		filtered = filtered[:RecentBoardLimit]
	}
	w.RecentBoards = filtered
	return entry
}

// RemoveRecentBoard drops one recent entry without deleting its file.
func (w *Workspace) RemoveRecentBoard(path string) bool {
	for index, recent := range w.RecentBoards {
		if samePath(recent.Path, path) {
			w.RecentBoards = append(w.RecentBoards[:index], w.RecentBoards[index+1:]...)
			return true
		}
	}
	return false
}

// ReplaceRecentBoard repoints a recent entry after an explicit Locate action.
func (w *Workspace) ReplaceRecentBoard(oldPath, newPath, title string) bool {
	for _, recent := range w.RecentBoards {
		if samePath(recent.Path, oldPath) {
			w.RemoveRecentBoard(oldPath)
			w.RecordRecentBoard(newPath, title)
			return true
		}
	}
	return false
}

// AddStandaloneView appends a named board text view. Duplicate names are valid;
// identity is the stable ID.
func (w *Workspace) AddStandaloneView(view StandaloneView) StandaloneView {
	if view.ID == "" {
		view.ID = newViewID()
	}
	w.RemoveStandaloneView(view.ID)
	w.StandaloneViews = append(w.StandaloneViews, view)
	return view
}

// StandaloneView returns the view with id.
func (w *Workspace) StandaloneView(id string) (StandaloneView, bool) {
	for _, view := range w.StandaloneViews {
		if view.ID == id {
			return view, true
		}
	}
	return StandaloneView{}, false
}

// RenameStandaloneView changes only the display name.
func (w *Workspace) RenameStandaloneView(id, name string) bool {
	name = strings.TrimSpace(name)
	if name == "" {
		return false
	}
	for index := range w.StandaloneViews {
		if w.StandaloneViews[index].ID == id {
			w.StandaloneViews[index].Name = name
			return true
		}
	}
	return false
}

// UpdateStandaloneView replaces an existing view's name and text in place,
// preserving its stable identity, board reference and order.
func (w *Workspace) UpdateStandaloneView(view StandaloneView) bool {
	view.Name = strings.TrimSpace(view.Name)
	if view.ID == "" || view.Name == "" {
		return false
	}
	for index := range w.StandaloneViews {
		if w.StandaloneViews[index].ID != view.ID {
			continue
		}
		view.BoardPath = w.StandaloneViews[index].BoardPath
		w.StandaloneViews[index] = view
		return true
	}
	return false
}

// RemoveStandaloneView deletes the definition, never the board file.
func (w *Workspace) RemoveStandaloneView(id string) bool {
	for index, view := range w.StandaloneViews {
		if view.ID == id {
			w.StandaloneViews = append(w.StandaloneViews[:index], w.StandaloneViews[index+1:]...)
			return true
		}
	}
	return false
}

func newViewID() string {
	data := make([]byte, 16)
	if _, err := rand.Read(data); err != nil {
		return fmt.Sprintf("%d", len(data))
	}
	return fmt.Sprintf("%x-%x-%x-%x-%x", data[0:4], data[4:6], data[6:8], data[8:10], data[10:16])
}

func samePath(first, second string) bool {
	if first == "" || second == "" {
		return false
	}
	a := filepath.Clean(first)
	b := filepath.Clean(second)
	if a == b {
		return true
	}
	resolvedA, errA := filepath.EvalSymlinks(a)
	resolvedB, errB := filepath.EvalSymlinks(b)
	return errA == nil && errB == nil && resolvedA == resolvedB
}

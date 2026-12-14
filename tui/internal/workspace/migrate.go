package workspace

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"crow/tui/internal/capture"
	"crow/tui/internal/filters"
	"crow/tui/internal/linkage"
	"crow/tui/internal/markdown"
)

// NativeImportReport summarizes an explicit native workspace import. Nothing is
// written here; the caller chooses the output path.
type NativeImportReport struct {
	Files      int      `json:"files"`
	Vaults     int      `json:"vaults"`
	Boards     int      `json:"boards"`
	Inbox      int      `json:"inbox"`
	Linkage    int      `json:"linkage"`
	Filters    int      `json:"filters"`
	BoardViews int      `json:"boardViews"`
	Recents    int      `json:"recents"`
	Unresolved []string `json:"unresolved,omitempty"`
	Skipped    []string `json:"skipped,omitempty"`
}

type nativeWorkspace struct {
	Files                 []nativeFile                     `json:"files"`
	Filters               []json.RawMessage                `json:"filters"`
	ActiveView            string                           `json:"activeView"`
	Vaults                []nativeVault                    `json:"vaults"`
	VaultBookmark         string                           `json:"vaultBookmark"`
	VaultPath             string                           `json:"vaultPath"`
	OpenBoards            []nativeBoard                    `json:"openBoards"`
	CurrentBoardPath      string                           `json:"currentBoardPath"`
	StandaloneViews       []json.RawMessage                `json:"standaloneViews"`
	RecentBoards          []json.RawMessage                `json:"recentBoards"`
	CaptureFolderPath     string                           `json:"captureFolderPath"`
	CaptureFolderBookmark string                           `json:"captureFolderBookmark"`
	InboxItems            []capture.Item                   `json:"inboxItems"`
	InboxRequests         map[string]capture.RequestRecord `json:"inboxRequests"`
	StagedCaptureTokens   map[string]string                `json:"stagedCaptureTokens"`
	LinkageEntries        []linkage.Entry                  `json:"linkageEntries"`
	LinkageActionHotkey   *linkage.Hotkey                  `json:"linkageActionHotkey"`
	LinkageHistoryHotkey  *linkage.Hotkey                  `json:"linkageHistoryHotkey"`
	LinkageLaunchAtLogin  *bool                            `json:"linkageLaunchAtLogin"`
}

type nativeFile struct {
	ID                string `json:"id"`
	Bookmark          string `json:"bookmark"`
	Path              string `json:"path"`
	Override          string `json:"override"`
	LargeFileApproved bool   `json:"largeFileApproved"`
}

type nativeVault struct {
	ID       string `json:"id"`
	Bookmark string `json:"bookmark"`
	Path     string `json:"path"`
}

type nativeBoard struct {
	Path   string `json:"path"`
	CardID string `json:"cardID"`
	Title  string `json:"title"`
}

type nativeBoardReference struct {
	Path     string `json:"path"`
	Name     string `json:"name"`
	Bookmark string `json:"bookmark"`
}

// ImportNative translates a copied native Crow workspace without modifying the
// source bytes. Bookmark-only or missing records remain visible in Unresolved.
func ImportNative(data []byte) (*Workspace, NativeImportReport, error) {
	var raw any
	if err := json.Unmarshal(data, &raw); err != nil {
		return nil, NativeImportReport{}, fmt.Errorf("the native workspace is not valid JSON: %w", err)
	}
	object, ok := raw.(map[string]any)
	if !ok {
		return nil, NativeImportReport{}, fmt.Errorf("the native workspace root is not an object")
	}
	if _, hasSchema := object["schema"]; hasSchema {
		return nil, NativeImportReport{}, fmt.Errorf("the source is not a native Crow workspace")
	}
	var native nativeWorkspace
	if err := json.Unmarshal(data, &native); err != nil {
		return nil, NativeImportReport{}, fmt.Errorf("the native workspace could not be read: %w", err)
	}
	w := New()
	var report NativeImportReport
	unresolved := func(kind, path, bookmark, problem string) {
		w.Unresolved = append(w.Unresolved, Unresolved{Kind: kind, Path: path, Bookmark: bookmark, Problem: problem})
		label := problem
		if path != "" {
			label += ": " + path
		}
		report.Unresolved = append(report.Unresolved, label)
	}

	fileIDs := map[string]bool{}
	seenPaths := map[string]bool{}
	for _, file := range native.Files {
		id := strings.TrimSpace(file.ID)
		path := strings.TrimSpace(file.Path)
		if path == "" {
			unresolved("file", "", file.Bookmark, "bookmark-only file record cannot be resolved by the portable runtime")
			continue
		}
		canonical := filepath.Clean(path)
		if id == "" || fileIDs[id] || seenPaths[canonical] {
			report.Skipped = append(report.Skipped, "duplicate or missing file membership: "+path)
			continue
		}
		fileIDs[id] = true
		seenPaths[canonical] = true
		var override markdown.Workflow
		if strings.TrimSpace(file.Override) != "" {
			parsed, ok := markdown.ParseWorkflow(file.Override)
			if !ok {
				report.Skipped = append(report.Skipped, "unknown workflow override "+file.Override+" for "+path)
			} else {
				override = parsed
			}
		}
		w.Files = append(w.Files, File{ID: id, Path: canonical, Override: override, Bookmark: file.Bookmark, LargeFileApproved: file.LargeFileApproved})
		report.Files++
		if _, err := os.Stat(canonical); err != nil {
			unresolved("file", canonical, file.Bookmark, "membership path was not found")
		}
	}

	vaultIDs := map[string]bool{}
	addVault := func(id, path, bookmark string) {
		path = strings.TrimSpace(path)
		if path == "" {
			unresolved("vault", "", bookmark, "bookmark-only vault record cannot be resolved by the portable runtime")
			return
		}
		if id == "" {
			id = capture.NewID()
		}
		if vaultIDs[id] {
			report.Skipped = append(report.Skipped, "duplicate vault identifier: "+path)
			return
		}
		vaultIDs[id] = true
		w.Vaults = append(w.Vaults, Vault{ID: id, Path: filepath.Clean(path)})
		report.Vaults++
		if _, err := os.Stat(path); err != nil {
			unresolved("vault", path, bookmark, "vault path was not found")
		}
	}
	for _, vault := range native.Vaults {
		addVault(vault.ID, vault.Path, vault.Bookmark)
	}
	if len(native.Vaults) == 0 && native.VaultPath != "" {
		addVault("", native.VaultPath, native.VaultBookmark)
	}

	seenBoards := map[string]bool{}
	for _, board := range native.OpenBoards {
		path := strings.TrimSpace(board.Path)
		if path == "" {
			report.Skipped = append(report.Skipped, "open board without a path")
			continue
		}
		canonical := filepath.Clean(path)
		if seenBoards[canonical] {
			continue
		}
		seenBoards[canonical] = true
		title := strings.TrimSpace(board.Title)
		if title == "" {
			title = strings.TrimSuffix(filepath.Base(path), filepath.Ext(path))
		}
		w.OpenBoards = append(w.OpenBoards, OpenBoard{Path: canonical, Title: title})
		report.Boards++
		if _, err := os.Stat(canonical); err != nil {
			unresolved("board", canonical, "", "open board path was not found")
		}
	}
	if current := strings.TrimSpace(native.CurrentBoardPath); current != "" {
		w.CurrentBoardPath = filepath.Clean(current)
	}

	for index, rawFilter := range native.Filters {
		var filter filters.Filter
		if err := json.Unmarshal(rawFilter, &filter); err != nil || strings.TrimSpace(filter.ID) == "" {
			report.Skipped = append(report.Skipped, fmt.Sprintf("saved filter %d has invalid data or no identifier", index+1))
			continue
		}
		if _, err := w.Filters.Add(filter); err != nil {
			report.Skipped = append(report.Skipped, fmt.Sprintf("saved filter %d: %v", index+1, err))
		}
	}
	report.Filters = len(w.Filters)
	for index, rawView := range native.StandaloneViews {
		var view struct {
			ID    string               `json:"id"`
			Name  string               `json:"name"`
			Text  string               `json:"text"`
			Board nativeBoardReference `json:"board"`
		}
		if err := json.Unmarshal(rawView, &view); err != nil || strings.TrimSpace(view.ID) == "" || strings.TrimSpace(view.Name) == "" {
			report.Skipped = append(report.Skipped, fmt.Sprintf("standalone view %d has invalid data, name or identifier", index+1))
			continue
		}
		path := strings.TrimSpace(view.Board.Path)
		if path == "" {
			unresolved("board-view", "", view.Board.Bookmark, "standalone view "+view.Name+" has no board path")
			continue
		}
		if _, exists := w.StandaloneView(view.ID); exists {
			report.Skipped = append(report.Skipped, "duplicate standalone view identifier: "+view.ID)
			continue
		}
		path = filepath.Clean(path)
		w.AddStandaloneView(StandaloneView{ID: view.ID, Name: view.Name, Text: view.Text, BoardPath: path})
		if _, err := os.Stat(path); err != nil {
			unresolved("board-view", path, view.Board.Bookmark, "standalone view "+view.Name+" has a missing board")
		}
	}
	report.BoardViews = len(w.StandaloneViews)
	// Native recents are already newest first. Replay in reverse order through
	// the terminal canonical-path dedupe and retention policy.
	for index := len(native.RecentBoards) - 1; index >= 0; index-- {
		var recent struct {
			Reference nativeBoardReference `json:"reference"`
		}
		if err := json.Unmarshal(native.RecentBoards[index], &recent); err != nil {
			report.Skipped = append(report.Skipped, fmt.Sprintf("recent board %d has invalid data", index+1))
			continue
		}
		path := strings.TrimSpace(recent.Reference.Path)
		if path == "" {
			unresolved("recent-board", "", recent.Reference.Bookmark, "recent board has no path")
			continue
		}
		w.RecordRecentBoard(path, recent.Reference.Name)
	}
	report.Recents = len(w.RecentBoards)

	switch native.ActiveView {
	case "", "All work", "Triage", "Backlog", "Work", "Done", "Archive":
		if native.ActiveView != "" {
			w.LastView = native.ActiveView
		}
	default:
		if filter, exists := w.Filters.ByID(native.ActiveView); exists {
			w.LastView = filter.ID
		} else {
			report.Skipped = append(report.Skipped, "active view "+native.ActiveView+" is not a terminal view")
		}
	}
	if strings.TrimSpace(native.CaptureFolderPath) != "" {
		w.CaptureFolder = filepath.Clean(native.CaptureFolderPath)
	}

	for _, item := range native.InboxItems {
		w.InboxItems = append(w.InboxItems, item)
		report.Inbox++
		for _, attachment := range item.Attachments {
			if _, err := os.Stat(attachment.Path); err != nil {
				unresolved("attachment", attachment.Path, "", "Inbox attachment "+attachment.Name+" was not found")
			}
		}
		if item.NotePath != "" {
			if _, err := os.Stat(item.NotePath); err != nil {
				unresolved("note", item.NotePath, "", "Inbox backing note was not found")
			}
		}
	}
	if native.InboxRequests != nil {
		w.InboxRequests = native.InboxRequests
	}
	for token, itemID := range native.StagedCaptureTokens {
		w.StagedCaptures[strings.ToLower(token)] = itemID
	}
	if len(native.LinkageEntries) > 0 {
		w.LinkageEntries = linkage.Merge(native.LinkageEntries, nil)
		report.Linkage = len(w.LinkageEntries)
		for _, entry := range w.LinkageEntries {
			description := linkage.Describe(entry.Reference)
			if !description.Available {
				unresolved("linkage", linkage.ResolvedFilePath(entry.Reference), entry.Reference.Payload["bookmark"], "Linkage entry "+entry.ID+": "+description.Problem)
			}
		}
	}
	w.LinkageActionHotkey = native.LinkageActionHotkey
	w.LinkageHistoryHotkey = native.LinkageHistoryHotkey
	w.LinkageLaunchAtLogin = native.LinkageLaunchAtLogin

	if err := w.validate(); err != nil {
		return nil, report, fmt.Errorf("the imported workspace is invalid: %w", err)
	}
	return w, report, nil
}

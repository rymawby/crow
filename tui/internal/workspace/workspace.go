package workspace

import (
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"crow/tui/internal/agents"
	"crow/tui/internal/automation"
	"crow/tui/internal/capture"
	"crow/tui/internal/filters"
	"crow/tui/internal/linkage"
	"crow/tui/internal/markdown"
	"crow/tui/internal/safeio"
)

const Schema = "crow.terminal.workspace.v1"

var ErrWorkspaceChanged = errors.New("the workspace changed in another process; restart Crow to load its latest state")

var ErrNativeWorkspace = errors.New("this file is a Crow macOS workspace; the terminal app will not replace it. Point CROW_WORKSPACE_PATH at a separate terminal workspace")
var ErrUnrecognizedWorkspace = errors.New("this file is not a Crow terminal workspace; it was left untouched")

type File struct {
	ID       string            `json:"id"`
	Path     string            `json:"path"`
	Override markdown.Workflow `json:"override,omitempty"`
	// Bookmark retains a native macOS bookmark when a path cannot be resolved.
	// The portable runtime never treats it as authorization.
	Bookmark          string `json:"bookmark,omitempty"`
	LargeFileApproved bool   `json:"largeFileApproved,omitempty"`
}

type Vault struct {
	ID   string `json:"id"`
	Path string `json:"path"`
}

type OpenBoard struct {
	Path  string `json:"path"`
	Title string `json:"title"`
}

// RecentBoard is one entry in the device-local Recent Boards list. It is a
// navigation convenience only; it never adds workspace membership and never
// authorizes a path by itself.
type RecentBoard struct {
	Path  string `json:"path"`
	Title string `json:"title"`
}

// StandaloneView is a named, reusable text filter for one standalone Obsidian
// board. It never writes to the board file.
type StandaloneView struct {
	ID        string `json:"id"`
	BoardPath string `json:"boardPath"`
	Name      string `json:"name"`
	Text      string `json:"text"`
}

// Draft is a durable record of an editor draft retained after a guarded save
// failed or found an external change.
type Draft struct {
	ID         string `json:"id"`
	TargetPath string `json:"targetPath"`
	DraftPath  string `json:"draftPath"`
	TargetKind string `json:"targetKind"`
	TargetText string `json:"targetText,omitempty"`
	ItemID     int    `json:"itemID,omitempty"`
	CreatedAt  string `json:"createdAt"`
}

// PendingCapture is an incomplete capture whose supplied values are retained
// so the TUI or CLI can finish it later without creating an Inbox row.
type PendingCapture struct {
	ID             string          `json:"id"`
	Request        capture.Request `json:"request"`
	CreatedAt      linkage.Time    `json:"createdAt"`
	Message        string          `json:"message,omitempty"`
	RequiresFolder bool            `json:"requiresFolder,omitempty"`
}

// Unresolved is a native record that could not be fully translated. It stays
// visible instead of silently disappearing during migration.
type Unresolved struct {
	Kind     string `json:"kind"`
	Path     string `json:"path,omitempty"`
	Bookmark string `json:"bookmark,omitempty"`
	Problem  string `json:"problem"`
}

type Workspace struct {
	Schema           string      `json:"schema"`
	Files            []File      `json:"files"`
	Vaults           []Vault     `json:"vaults"`
	OpenBoards       []OpenBoard `json:"openBoards"`
	CurrentBoardPath string      `json:"currentBoardPath,omitempty"`
	LastView         string      `json:"lastView,omitempty"`
	NewNoteFolder    string      `json:"newNoteFolder,omitempty"`
	Drafts           []Draft     `json:"drafts,omitempty"`

	Filters         filters.Collection `json:"filters,omitempty"`
	StandaloneViews []StandaloneView   `json:"standaloneViews,omitempty"`
	RecentBoards    []RecentBoard      `json:"recentBoards,omitempty"`

	CaptureFolder string `json:"captureFolder,omitempty"`

	InboxItems            []capture.Item                   `json:"inboxItems,omitempty"`
	InboxRequests         map[string]capture.RequestRecord `json:"inboxRequests,omitempty"`
	StagedCaptures        map[string]string                `json:"stagedCaptureTokens,omitempty"`
	PendingCaptures       []PendingCapture                 `json:"pendingCaptures,omitempty"`
	PendingBoardTransfers []BoardTransfer                  `json:"pendingBoardTransfers,omitempty"`

	LinkageEntries       []linkage.Entry `json:"linkageEntries,omitempty"`
	LinkageActionHotkey  *linkage.Hotkey `json:"linkageActionHotkey,omitempty"`
	LinkageHistoryHotkey *linkage.Hotkey `json:"linkageHistoryHotkey,omitempty"`
	LinkageLaunchAtLogin *bool           `json:"linkageLaunchAtLogin,omitempty"`

	// Automation is the durable rule acknowledgment, tracked runs and
	// committed-event claims. It is orthogonal to board and filter state.
	Automation automation.Ledger `json:"automation,omitempty"`

	// AgentState holds joined prompts and files, provider conversation history
	// and T3 restore albums keyed by stable card identity.
	AgentState agents.State `json:"agentState,omitempty"`

	// AgentPromptFolder is the local Markdown prompt catalog folder. An empty
	// value still exposes the built-in prompt.
	AgentPromptFolder string `json:"agentPromptFolder,omitempty"`

	// AgentDefaultProvider selects the provider for a new agent session. An
	// empty value keeps the portable Codex default. An unavailable default is
	// reported and requires an explicit choice; it never falls back silently.
	AgentDefaultProvider agents.ProviderID `json:"agentDefaultProvider,omitempty"`

	// Portable automation configuration. Empty values resolve to platform
	// defaults or explicit environment overrides.
	AutomationFolder string `json:"automationFolder,omitempty"`
	T3ProjectsPath   string `json:"t3ProjectsPath,omitempty"`
	T3CLIPath        string `json:"t3CLIPath,omitempty"`

	Unresolved []Unresolved `json:"unresolved,omitempty"`

	revision safeio.Revision
}

func New() *Workspace {
	return &Workspace{
		Schema:         Schema,
		LastView:       "All work",
		InboxRequests:  map[string]capture.RequestRecord{},
		StagedCaptures: map[string]string{},
		Automation:     *automation.NewLedger(),
		AgentState:     *agents.NewState(),
	}
}

// DefaultPath resolves the separate terminal workspace location. CROW_WORKSPACE_PATH
// wins (so isolated fixtures can point at a disposable file), otherwise the
// platform application/state directory is used.
func DefaultPath(getenv func(string) string, goos string) (string, error) {
	if value := strings.TrimSpace(getenv("CROW_WORKSPACE_PATH")); value != "" {
		return expand(value)
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return "", err
	}
	if goos == "darwin" {
		return filepath.Join(home, "Library", "Application Support", "CrowTerminal", "workspace.json"), nil
	}
	if state := strings.TrimSpace(getenv("XDG_STATE_HOME")); state != "" {
		return filepath.Join(state, "crow", "workspace.json"), nil
	}
	return filepath.Join(home, ".local", "state", "crow", "workspace.json"), nil
}

func expand(value string) (string, error) {
	if value == "~" || strings.HasPrefix(value, "~/") {
		home, err := os.UserHomeDir()
		if err != nil {
			return "", err
		}
		value = filepath.Join(home, strings.TrimPrefix(value, "~"))
	}
	return filepath.Abs(value)
}

// Load reads the terminal workspace. Existing non-terminal workspaces are
// rejected rather than migrated or replaced.
func Load(path string) (*Workspace, error) {
	data, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return New(), nil
	}
	if err != nil {
		return nil, err
	}
	trimmed := strings.TrimSpace(string(data))
	if trimmed == "" {
		workspace := New()
		workspace.revision = sha256.Sum256(data)
		return workspace, nil
	}
	var raw map[string]json.RawMessage
	if err := json.Unmarshal(data, &raw); err != nil {
		return nil, fmt.Errorf("%w: %v", ErrUnrecognizedWorkspace, err)
	}
	schemaRaw, hasSchema := raw["schema"]
	if !hasSchema {
		if looksNative(raw) {
			return nil, ErrNativeWorkspace
		}
		return nil, ErrUnrecognizedWorkspace
	}
	var schema string
	if err := json.Unmarshal(schemaRaw, &schema); err != nil || schema != Schema {
		return nil, fmt.Errorf("%w (schema %q)", ErrUnrecognizedWorkspace, schema)
	}
	var decoded Workspace
	if err := json.Unmarshal(data, &decoded); err != nil {
		return nil, fmt.Errorf("%w: %v", ErrUnrecognizedWorkspace, err)
	}
	if decoded.Schema != Schema {
		decoded.Schema = Schema
	}
	for index := range decoded.Filters {
		decoded.Filters[index] = decoded.Filters[index].Normalized()
	}
	if err := decoded.validate(); err != nil {
		return nil, fmt.Errorf("%w: %v", ErrUnrecognizedWorkspace, err)
	}
	if decoded.LastView == "" {
		decoded.LastView = "All work"
	}
	if decoded.InboxRequests == nil {
		decoded.InboxRequests = map[string]capture.RequestRecord{}
	}
	if decoded.StagedCaptures == nil {
		decoded.StagedCaptures = map[string]string{}
	}
	if decoded.Automation.DispatchedEvents == nil {
		decoded.Automation.DispatchedEvents = map[string]string{}
	}
	if decoded.Automation.Acknowledgment.ScriptRevisions == nil {
		decoded.Automation.Acknowledgment.ScriptRevisions = map[string]string{}
	}
	if decoded.AgentState.Targets == nil {
		decoded.AgentState = *agents.NewState()
	}
	decoded.revision = sha256.Sum256(data)
	return &decoded, nil
}

func looksNative(raw map[string]json.RawMessage) bool {
	for _, key := range []string{"vaultBookmark", "joinsByCard", "agentSessionsByCard", "automationRuns", "recentBoards", "standaloneViews", "filters", "defaultBoardID", "captureFolderPath", "inboxItems", "inboxRequests", "linkageEntries"} {
		if _, ok := raw[key]; ok {
			return true
		}
	}
	var files []map[string]json.RawMessage
	if err := json.Unmarshal(raw["files"], &files); err == nil {
		for _, file := range files {
			if _, ok := file["bookmark"]; ok {
				return true
			}
		}
	}
	var vaults []map[string]json.RawMessage
	if err := json.Unmarshal(raw["vaults"], &vaults); err == nil {
		for _, vault := range vaults {
			if _, ok := vault["bookmark"]; ok {
				return true
			}
		}
	}
	return false
}

func (w *Workspace) validate() error {
	if w.Schema != Schema {
		return fmt.Errorf("unexpected schema %q", w.Schema)
	}
	ids := map[string]bool{}
	paths := map[string]bool{}
	for _, file := range w.Files {
		if file.ID == "" || file.Path == "" {
			return errors.New("a file membership is missing its identifier or path")
		}
		if ids[file.ID] {
			return fmt.Errorf("duplicate membership identifier %q", file.ID)
		}
		ids[file.ID] = true
		if paths[filepath.Clean(file.Path)] {
			return fmt.Errorf("duplicate membership path %q", file.Path)
		}
		paths[filepath.Clean(file.Path)] = true
	}
	vaultIDs := map[string]bool{}
	for _, vault := range w.Vaults {
		if vault.ID == "" || vault.Path == "" || vaultIDs[vault.ID] {
			return errors.New("a vault reference is missing an identifier or path")
		}
		vaultIDs[vault.ID] = true
	}
	inboxIDs := map[string]bool{}
	for _, item := range w.InboxItems {
		if item.ID == "" || inboxIDs[item.ID] {
			return errors.New("an Inbox item is missing its identifier")
		}
		inboxIDs[item.ID] = true
	}
	pendingIDs := map[string]bool{}
	for _, pending := range w.PendingCaptures {
		if pending.ID == "" || pendingIDs[pending.ID] {
			return errors.New("a pending capture is missing its identifier")
		}
		pendingIDs[pending.ID] = true
	}
	filterIDs := map[string]bool{}
	for _, filter := range w.Filters {
		if filter.ID == "" {
			return errors.New("a saved filter is missing its identifier")
		}
		if filterIDs[filter.ID] {
			return fmt.Errorf("duplicate saved filter identifier %q", filter.ID)
		}
		filterIDs[filter.ID] = true
		if err := filter.Validate(); err != nil {
			return fmt.Errorf("saved filter %q: %w", filter.ID, err)
		}
	}
	viewIDs := map[string]bool{}
	for _, view := range w.StandaloneViews {
		if view.ID == "" || view.BoardPath == "" || strings.TrimSpace(view.Name) == "" {
			return errors.New("a saved board view is missing its identifier, board or name")
		}
		if viewIDs[view.ID] {
			return fmt.Errorf("duplicate saved board view identifier %q", view.ID)
		}
		viewIDs[view.ID] = true
	}
	recentPaths := map[string]bool{}
	for _, recent := range w.RecentBoards {
		if strings.TrimSpace(recent.Path) == "" {
			return errors.New("a recent board is missing its path")
		}
		clean := filepath.Clean(recent.Path)
		if recentPaths[clean] {
			return fmt.Errorf("duplicate recent board %q", recent.Path)
		}
		recentPaths[clean] = true
	}
	return nil
}

// Save writes the workspace atomically with owner-only permissions.
func (w *Workspace) Save(path string) error {
	return w.save(path, true)
}

// SaveReplacing is the explicit --force migration path: it accepts the current
// file revision before writing, so an unrelated concurrent edit still wins.
func (w *Workspace) SaveReplacing(path string) error {
	// Verify the destination belongs to the terminal app even when the
	// caller requests replacement. Keep the loaded revision for CAS.
	current, err := Load(path)
	if err != nil {
		return err
	}
	w.revision = current.revision
	return w.Save(path)
}

func (w *Workspace) save(path string, takeLock bool) error {
	if w.Schema == "" {
		w.Schema = Schema
	}
	if err := w.validate(); err != nil {
		return err
	}
	data, err := json.MarshalIndent(w, "", "  ")
	if err != nil {
		return err
	}
	data = append(data, '\n')
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return err
	}
	if takeLock {
		unlock, err := safeio.LockFile(path)
		if err != nil {
			return err
		}
		defer unlock()
	}
	current, err := os.ReadFile(path)
	var revision safeio.Revision
	switch {
	case err == nil:
		revision = sha256.Sum256(current)
	case !errors.Is(err, os.ErrNotExist):
		return err
	}
	if revision != w.revision {
		return ErrWorkspaceChanged
	}
	temp, err := os.CreateTemp(filepath.Dir(path), ".crow-terminal-*.tmp")
	if err != nil {
		return err
	}
	name := temp.Name()
	defer os.Remove(name)
	if err := temp.Chmod(0o600); err != nil {
		temp.Close()
		return err
	}
	if _, err := temp.Write(data); err != nil {
		temp.Close()
		return err
	}
	if err := temp.Sync(); err != nil {
		temp.Close()
		return err
	}
	if err := temp.Close(); err != nil {
		return err
	}
	if err := os.Rename(name, path); err != nil {
		return err
	}
	w.revision = sha256.Sum256(data)
	return nil
}

// AddFile records a canonical Markdown path once. It returns added=false when
// the path is already represented.
func (w *Workspace) AddFile(id, path string, override markdown.Workflow) (File, bool) {
	clean := filepath.Clean(path)
	for _, file := range w.Files {
		if filepath.Clean(file.Path) == clean {
			return file, false
		}
	}
	file := File{ID: id, Path: clean, Override: override}
	w.Files = append(w.Files, file)
	return file, true
}

func (w *Workspace) RemoveFile(id string) bool {
	for i, file := range w.Files {
		if file.ID == id {
			w.Files = append(w.Files[:i], w.Files[i+1:]...)
			return true
		}
	}
	return false
}

func (w *Workspace) File(id string) (File, bool) {
	for _, file := range w.Files {
		if file.ID == id {
			return file, true
		}
	}
	return File{}, false
}

func (w *Workspace) AddVault(id, path string) (Vault, bool) {
	clean := filepath.Clean(path)
	for _, vault := range w.Vaults {
		if filepath.Clean(vault.Path) == clean {
			return vault, false
		}
	}
	vault := Vault{ID: id, Path: clean}
	w.Vaults = append(w.Vaults, vault)
	return vault, true
}

func (w *Workspace) RemoveVault(id string) bool {
	for i, vault := range w.Vaults {
		if vault.ID == id {
			w.Vaults = append(w.Vaults[:i], w.Vaults[i+1:]...)
			return true
		}
	}
	return false
}

func (w *Workspace) RecordOpenBoard(path, title string) OpenBoard {
	clean := filepath.Clean(path)
	for _, board := range w.OpenBoards {
		if samePath(board.Path, clean) {
			return board
		}
	}
	board := OpenBoard{Path: clean, Title: title}
	w.OpenBoards = append(w.OpenBoards, board)
	return board
}

func (w *Workspace) RemoveOpenBoard(path string) bool {
	clean := filepath.Clean(path)
	for i, board := range w.OpenBoards {
		if samePath(board.Path, clean) {
			w.OpenBoards = append(w.OpenBoards[:i], w.OpenBoards[i+1:]...)
			if samePath(w.CurrentBoardPath, clean) {
				w.CurrentBoardPath = ""
			}
			return true
		}
	}
	return false
}

func (w *Workspace) AddDraft(draft Draft) {
	w.RemoveDraft(draft.ID)
	w.Drafts = append(w.Drafts, draft)
}

func (w *Workspace) RemoveDraft(id string) {
	for i, draft := range w.Drafts {
		if draft.ID == id {
			w.Drafts = append(w.Drafts[:i], w.Drafts[i+1:]...)
			return
		}
	}
}

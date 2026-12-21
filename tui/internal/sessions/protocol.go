// Package sessions owns Crow's detached interactive session host: real
// Neovim and agent CLI PTYs that survive TUI navigation and restarts, plus
// configurable keybindings, activity signals, resets, history and concurrent
// edit conflict preservation.
package sessions

import (
	"crypto/sha256"
	"encoding/hex"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"crow/tui/internal/agents"
)

const (
	ModeEditorFull = "editor-full"
	ModeSplit      = "split"
	ModeAgent      = "agent"
)

// SessionKind distinguishes note-backed sessions from agent-only provisional
// intake conversations that do not yet own a note.
type SessionKind string

const (
	SessionKindNote        SessionKind = "note"
	SessionKindProvisional SessionKind = "provisional"
)

// PromptState is the durable delivery state of a provisional intake prompt.
// Delivering is persisted before writing so a crash leaves an uncertain record
// rather than silently replaying the first turn.
type PromptState string

const (
	PromptPending    PromptState = "pending"
	PromptDelivering PromptState = "delivering"
	PromptDelivered  PromptState = "delivered"
	PromptUncertain  PromptState = "uncertain"
)

// Intake holds durable provisional-session request, delivery and association
// state. The supplied prompt is retained for recovery without duplicating the
// provider conversation. Note-backed sessions leave this nil.
type Intake struct {
	ProvisionalKey    string      `json:"provisionalKey,omitempty"`
	InitialPrompt     string      `json:"initialPrompt,omitempty"`
	PromptState       PromptState `json:"promptState,omitempty"`
	PromptAttempts    int         `json:"promptAttempts,omitempty"`
	PromptError       string      `json:"promptError,omitempty"`
	PromptDeliveredAt time.Time   `json:"promptDeliveredAt,omitempty"`
	Associated        bool        `json:"associated,omitempty"`
	AssociatedAt      time.Time   `json:"associatedAt,omitempty"`
}

func cloneIntake(value *Intake) *Intake {
	if value == nil {
		return nil
	}
	copy := *value
	return &copy
}

const (
	PaneEditor = "editor"
	PaneAgent  = "agent"
)

type Activity string

const (
	ActivityNeutral   Activity = "neutral"
	ActivityWorking   Activity = "working"
	ActivityWaiting   Activity = "waiting"
	ActivityCompleted Activity = "completed"
	ActivityError     Activity = "error"
)

type Cursor struct {
	Col    int    `json:"col"`
	Row    int    `json:"row"`
	Hidden bool   `json:"hidden"`
	OK     bool   `json:"ok"`
	Shape  string `json:"shape,omitempty"`
	Blink  bool   `json:"blink,omitempty"`
}

// MouseInput is a pane-local pointer event forwarded to the focused child.
type MouseInput struct {
	X      int      `json:"x"`
	Y      int      `json:"y"`
	Button string   `json:"button,omitempty"`
	Action string   `json:"action"`
	Mods   []string `json:"mods,omitempty"`
}

type Conversation struct {
	ID             string    `json:"id"`
	Provider       string    `json:"provider"`
	ConversationID string    `json:"conversationID,omitempty"`
	StartedAt      time.Time `json:"startedAt"`
	EndedAt        time.Time `json:"endedAt"`
	TranscriptPath string    `json:"transcriptPath,omitempty"`
	Restorable     bool      `json:"restorable"`
	Note           string    `json:"note,omitempty"`
}

type Conflict struct {
	Path              string    `json:"path"`
	DiskRevision      string    `json:"diskRevision"`
	DiskText          string    `json:"diskText"`
	LocalText         string    `json:"localText"`
	DiskSnapshotPath  string    `json:"diskSnapshotPath"`
	LocalSnapshotPath string    `json:"localSnapshotPath"`
	DetectedAt        time.Time `json:"detectedAt"`
	QueryError        string    `json:"queryError,omitempty"`
}

type SessionView struct {
	Key            string         `json:"key"`
	Kind           SessionKind    `json:"kind,omitempty"`
	CardKey        string         `json:"cardKey,omitempty"`
	Title          string         `json:"title,omitempty"`
	NotePath       string         `json:"notePath"`
	Intake         *Intake        `json:"intake,omitempty"`
	BoardPath      string         `json:"boardPath,omitempty"`
	ColumnKey      string         `json:"columnKey,omitempty"`
	BoardColumn    int            `json:"boardColumn,omitempty"`
	WorkingFolder  string         `json:"workingFolder,omitempty"`
	Project        string         `json:"project,omitempty"`
	Provider       string         `json:"provider,omitempty"`
	ConversationID string         `json:"conversationID,omitempty"`
	History        []Conversation `json:"history,omitempty"`
	Mode           string         `json:"mode"`
	Focus          string         `json:"focus"`
	Interrupted    bool           `json:"interrupted,omitempty"`
	EditorLive     bool           `json:"editorLive"`
	AgentLive      bool           `json:"agentLive"`
	EditorLines    []string       `json:"editorLines,omitempty"`
	EditorCursor   Cursor         `json:"editorCursor"`
	EditorMouse    bool           `json:"editorMouse,omitempty"`
	AgentLines     []string       `json:"agentLines,omitempty"`
	AgentCursor    Cursor         `json:"agentCursor"`
	AgentMouse     bool           `json:"agentMouse,omitempty"`
	Activity       Activity       `json:"activity"`
	ActivityAt     time.Time      `json:"activityAt,omitempty"`
	ActivityDetail string         `json:"activityDetail,omitempty"`
	StatusMessage  string         `json:"statusMessage,omitempty"`
	Conflict       *Conflict      `json:"conflict,omitempty"`
	EditorExitCode *int32         `json:"editorExitCode,omitempty"`
	AgentExitCode  *int32         `json:"agentExitCode,omitempty"`
	UpdatedAt      time.Time      `json:"updatedAt"`
}

type Snapshot struct {
	Sessions []SessionView `json:"sessions"`
	Message  string        `json:"message,omitempty"`
}

// NoteEditorState reports whether a detached session owns a Neovim editor for
// one note and whether any loaded buffer for that note has unsaved changes.
type NoteEditorState struct {
	Found    bool `json:"found"`
	Live     bool `json:"live"`
	Modified bool `json:"modified"`
	Conflict bool `json:"conflict,omitempty"`
}

type Request struct {
	Op            string            `json:"op"`
	Key           string            `json:"key,omitempty"`
	CardKey       string            `json:"cardKey,omitempty"`
	Title         string            `json:"title,omitempty"`
	NotePath      string            `json:"notePath,omitempty"`
	InitialPrompt string            `json:"initialPrompt,omitempty"`
	BoardPath     string            `json:"boardPath,omitempty"`
	ColumnKey     string            `json:"columnKey,omitempty"`
	BoardColumn   int               `json:"boardColumn,omitempty"`
	WorkingFolder string            `json:"workingFolder,omitempty"`
	Project       string            `json:"project,omitempty"`
	Provider      agents.ProviderID `json:"provider,omitempty"`
	Pane          string            `json:"pane,omitempty"`
	Mode          string            `json:"mode,omitempty"`
	Data          []byte            `json:"data,omitempty"`
	EditorCols    int               `json:"editorCols,omitempty"`
	EditorRows    int               `json:"editorRows,omitempty"`
	AgentCols     int               `json:"agentCols,omitempty"`
	AgentRows     int               `json:"agentRows,omitempty"`
	HistoryID     string            `json:"historyID,omitempty"`
	Resolution    string            `json:"resolution,omitempty"`
	Mouse         *MouseInput       `json:"mouse,omitempty"`
}

type Response struct {
	Snapshot Snapshot         `json:"snapshot"`
	Editor   *NoteEditorState `json:"editor,omitempty"`
	Session  *SessionView     `json:"session,omitempty"`
	Error    string           `json:"error,omitempty"`
	Message  string           `json:"message,omitempty"`
}

func NoteKey(path string) string {
	absolute, err := filepath.Abs(path)
	if err != nil {
		absolute = filepath.Clean(path)
	}
	if resolved, err := filepath.EvalSymlinks(absolute); err == nil {
		absolute = resolved
	}
	return "note:" + filepath.Clean(absolute)
}

func shortHash(value string) string {
	sum := sha256.Sum256([]byte(value))
	return hex.EncodeToString(sum[:8])
}

func sortedKeys[V any](values map[string]V) []string {
	keys := make([]string, 0, len(values))
	for key := range values {
		keys = append(keys, key)
	}
	sort.Strings(keys)
	return keys
}

func normalizeMode(mode string) string {
	if mode == ModeEditorFull {
		return ModeEditorFull
	}
	if mode == ModeAgent {
		return ModeAgent
	}
	return ModeSplit
}

func normalizePane(pane string) string {
	if pane == PaneEditor {
		return PaneEditor
	}
	return PaneAgent
}

func bindingsName(value string) string {
	return strings.ToLower(strings.TrimSpace(value))
}

package ui

import (
	"fmt"
	"strings"

	tea "charm.land/bubbletea/v2"

	"crow/tui/internal/display"
	"crow/tui/internal/filing"
	"crow/tui/internal/safeio"
)

type noteCollisionState struct {
	kind        string
	itemID      string
	boardPath   string
	columnIndex int
	reviewed    safeio.Revision
	collision   *filing.NoteCollisionError
}

type mergeChoiceState struct {
	collision   *noteCollisionState
	choices     []filing.MergeChoice
	index       int
	resolutions map[string]string
}

func (m *Model) handleNoteCollisionKey(msg tea.KeyPressMsg) tea.Cmd {
	state := m.noteCollision
	if state == nil {
		m.mode = ModeNormal
		return nil
	}
	if msg.Code == tea.KeyEscape || msg.Text == "q" || msg.Text == "n" && msg.Mod != 0 {
		m.noteCollision = nil
		m.mergeResolve = nil
		m.mode = ModeNormal
		m.setMessage("Cancelled the note move; the source note, destination note and board were left unchanged.", false)
		return nil
	}
	switch strings.ToLower(msg.Text) {
	case "r":
		m.noteCollision = nil
		m.mode = ModeNormal
		m.commitInboxTransferWithOptions(state.kind, state.itemID, state.boardPath, state.columnIndex, state.reviewed, filing.MoveOptions{Collision: filing.CollisionReplace})
	case "m":
		choices, err := filing.MoveFrontMatterDiff(state.collision.ExistingContent, state.collision.IncomingContent)
		if err != nil {
			m.setMessage("The destination or incoming front matter cannot be merged: "+err.Error(), true)
			return nil
		}
		m.mergeResolve = &mergeChoiceState{collision: state, choices: choices, resolutions: map[string]string{}}
		if len(choices) == 0 {
			m.finishMerge()
			return nil
		}
		m.openMergeKeyPrompt()
	case "n":
		m.noteCollision = nil
		m.mode = ModeNormal
		m.commitInboxTransferWithOptions(state.kind, state.itemID, state.boardPath, state.columnIndex, state.reviewed, filing.MoveOptions{Collision: filing.CollisionNew})
	}
	return nil
}

func (m *Model) openMergeKeyPrompt() {
	state := m.mergeResolve
	if state == nil || state.index >= len(state.choices) {
		return
	}
	choice := state.choices[state.index]
	existing := display.SanitizeLine(choice.Existing)
	incoming := display.SanitizeLine(choice.Incoming)
	if existing == "" {
		existing = "(absent)"
	}
	if incoming == "" {
		incoming = "(absent)"
	}
	m.prompt = &promptState{
		kind:  "merge-key",
		title: fmt.Sprintf("Merge %s (%d/%d)", display.SanitizeLine(choice.Key), state.index+1, len(state.choices)),
		hint:  "existing: " + existing + " · incoming: " + incoming + " · enter 1 keep existing, 2 use incoming, or type a value",
	}
	m.mode = ModePrompt
}

func (m *Model) submitMergeKey(value string) bool {
	state := m.mergeResolve
	if state == nil || state.index >= len(state.choices) {
		return true
	}
	trimmed := strings.TrimSpace(value)
	choice := state.choices[state.index]
	switch trimmed {
	case "1":
		state.resolutions[choice.Key] = "existing"
	case "2":
		state.resolutions[choice.Key] = "incoming"
	case "":
		return false
	default:
		state.resolutions[choice.Key] = trimmed
	}
	state.index++
	return state.index >= len(state.choices)
}

func (m *Model) finishMerge() {
	state := m.mergeResolve
	if state == nil {
		return
	}
	resolutions := state.resolutions
	collisionState := state.collision
	m.mergeResolve = nil
	m.noteCollision = nil
	m.prompt = nil
	m.mode = ModeNormal
	resolver := func(key, existing, incoming string) (string, error) {
		switch resolutions[key] {
		case "existing":
			return existing, nil
		case "incoming":
			return incoming, nil
		default:
			return resolutions[key], nil
		}
	}
	m.commitInboxTransferWithOptions(collisionState.kind, collisionState.itemID, collisionState.boardPath, collisionState.columnIndex, collisionState.reviewed, filing.MoveOptions{
		Collision: filing.CollisionMerge, MergeResolver: resolver,
	})
}

func (m *Model) renderNoteCollision() string {
	state := m.noteCollision
	if state == nil {
		return m.frame("Crow · Note collision", "No collision is open.", "", "esc cancel")
	}
	width := max(20, m.width-4)
	var body []string
	body = append(body, "A note already exists beside the board at:")
	body = append(body, "  "+display.SanitizeLine(state.collision.DestinationPath))
	body = append(body, "")
	body = append(body, "Incoming Crow-owned Inbox note: "+display.SanitizeLine(state.collision.SourcePath))
	body = append(body, strings.Split(wrapText("--- Existing destination ---\n"+display.Sanitize(state.collision.ExistingContent), width), "\n")[:min(4, len(strings.Split(wrapText("--- Existing destination ---\n"+display.Sanitize(state.collision.ExistingContent), width), "\n")))]...)
	body = append(body, "--- Incoming note ---")
	body = append(body, strings.Split(wrapText(display.Sanitize(state.collision.IncomingContent), width), "\n")[:min(4, len(strings.Split(wrapText(display.Sanitize(state.collision.IncomingContent), width), "\n")))]...)
	body = append(body, "")
	body = append(body, "r  Replace: use the incoming note as the destination note")
	body = append(body, "m  Merge: resolve differing front matter values; existing body, ---, incoming body")
	body = append(body, "n  Create new: give the incoming note a unique filename and link it")
	body = append(body, "Esc  Cancel: leave both notes and the board unchanged")
	return m.frame("Crow · Note collision", "Choose how to resolve the destination filename collision.", strings.Join(body, "\n"), "r replace · m merge · n new file · esc cancel")
}

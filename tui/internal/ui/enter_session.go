package ui

import (
	"errors"
	"strings"

	tea "charm.land/bubbletea/v2"

	"crow/tui/internal/sessions"
)

type enterSessionLookup int

const (
	enterSessionNone enterSessionLookup = iota
	enterSessionActive
	enterSessionNotice
)

// openSelectedOrActiveSession handles Enter on a selected card. A unique live
// attached agent session with the same stable note association reconnects to
// its existing Neovim + agent split; every other case keeps the existing
// detail behavior and never starts or restarts a provider.
func (m *Model) openSelectedOrActiveSession() tea.Cmd {
	notePath, ok := m.selectedCardNotePath()
	if !ok || !m.sessionsEnabled {
		m.openSelectedDetail()
		return nil
	}
	snapshot, unavailableNotice, checked := m.sessionSnapshotForEnter()
	if !checked {
		m.openSelectedDetail()
		if unavailableNotice != "" {
			m.setMessage(unavailableNotice, true)
		}
		return nil
	}
	view, state, notice := matchEnterSession(snapshot, notePath)
	if state == enterSessionNotice {
		m.openSelectedDetail()
		if notice != "" {
			m.setMessage(notice, true)
		}
		return nil
	}
	if state != enterSessionActive {
		m.openSelectedDetail()
		return nil
	}
	target, err := m.enterSessionTarget(view, notePath)
	if err != nil {
		m.openSelectedDetail()
		m.setMessage("The existing agent session could not be reconnected: "+err.Error()+". Press Space+A to open or recover it.", true)
		return nil
	}
	return m.openHostAgentWithFolder(target, strings.TrimSpace(view.WorkingFolder))
}

func (m *Model) selectedCardNotePath() (string, bool) {
	switch m.screen {
	case ScreenBoard:
		if m.board == nil {
			return "", false
		}
		item := m.selectedBoardItem()
		if item == nil {
			return "", false
		}
		path, linked, err := m.boardTaskLinkedNote(*item)
		if err != nil || !linked {
			return "", false
		}
		canonical, err := canonicalPath(path)
		if err != nil {
			return "", false
		}
		return canonical, true
	case ScreenWorkspace:
		card := m.focusedCard()
		if card == nil || card.Missing || strings.TrimSpace(card.Path) == "" {
			return "", false
		}
		canonical, err := canonicalPath(card.Path)
		if err != nil {
			return "", false
		}
		return canonical, true
	default:
		return "", false
	}
}

// sessionSnapshotForEnter queries the currently running session host without
// starting one. Cached snapshots are never treated as proof of live sessions:
// stale cache is used only to explain why state could not be verified when no
// host is reachable. When state cannot be checked it returns checked=false
// with an actionable notice so Enter falls back to existing behavior and
// never claims an unknown session is active.
func (m *Model) sessionSnapshotForEnter() (sessions.Snapshot, string, bool) {
	client := m.sessionClient
	if client == nil {
		attached, ok := sessions.AttachExisting(m.sessionRoot)
		if !ok {
			if m.sessionSnapshot != nil && len(m.sessionSnapshot.Sessions) > 0 {
				return sessions.Snapshot{}, "Session host unavailable: live session state could not be verified; cached session state is not trusted. Press Space+A to reopen or recover the session.", false
			}
			return sessions.Snapshot{}, "", true
		}
		client = attached
	}
	response, err := client.Do(sessions.Request{Op: "snapshot"})
	if err != nil {
		return sessions.Snapshot{}, "Session status could not be checked: " + err.Error() + ". Press Space+A to open or recover the session.", false
	}
	if response.Error != "" {
		return sessions.Snapshot{}, "Session status unavailable: " + response.Error + ". Press Space+A to open or recover the session.", false
	}
	if m.sessionClient == nil {
		m.sessionClient = client
	}
	m.sessionSnapshotVersion++
	m.applySessionHostSnapshot(response.Snapshot)
	return response.Snapshot, "", true
}

func matchEnterSession(snapshot sessions.Snapshot, notePath string) (sessions.SessionView, enterSessionLookup, string) {
	key := sessions.NoteKey(notePath)
	var matches []sessions.SessionView
	for _, view := range snapshot.Sessions {
		sameKey := view.Key == key
		sameNote := strings.TrimSpace(view.NotePath) != "" && sessions.NoteKey(view.NotePath) == key
		if !sameKey && !sameNote {
			continue
		}
		matches = append(matches, view)
	}
	if len(matches) == 0 {
		return sessions.SessionView{}, enterSessionNone, ""
	}
	if len(matches) > 1 {
		return sessions.SessionView{}, enterSessionNotice, "Multiple Crow sessions are attached to this card; not guessing which to reconnect. Press Space+A to choose or recover the session."
	}
	view := matches[0]
	if view.Interrupted {
		return view, enterSessionNotice, "This card's session is interrupted; not reconnecting automatically. Press Space+A to open or recover it."
	}
	if !view.AgentLive {
		return view, enterSessionNone, ""
	}
	if strings.TrimSpace(view.Key) == "" {
		return view, enterSessionNotice, "The existing agent session has no usable identity; not reconnecting automatically. Press Space+A to open or recover it."
	}
	return view, enterSessionActive, ""
}

func (m *Model) enterSessionTarget(view sessions.SessionView, notePath string) (sessionTarget, error) {
	notePath = strings.TrimSpace(notePath)
	if notePath == "" {
		notePath = strings.TrimSpace(view.NotePath)
	}
	if notePath == "" {
		return sessionTarget{}, errors.New("the card note path is unavailable")
	}
	title := strings.TrimSpace(view.Title)
	if title == "" {
		title = titleFor(notePath)
	}
	key := strings.TrimSpace(view.Key)
	if key == "" {
		key = sessions.NoteKey(notePath)
	}
	return sessionTarget{
		Key: key, CardKey: view.CardKey, Title: title, NotePath: notePath,
		BoardPath: view.BoardPath, ColumnKey: view.ColumnKey,
		BoardColumn: view.BoardColumn, Project: view.Project,
	}, nil
}

package ui

import (
	"charm.land/lipgloss/v2"

	"crow/tui/internal/markdown"
	"crow/tui/internal/sessions"
)

// agentStatusTone is the presentation class for an agent-status card surface.
// Neutral follows the quiet Elevated card surface; every other tone carries
// Night text on a bright background while the card is unselected. Selection
// always takes the turquoise highlight so the cursor is unmistakable.
type agentStatusTone int

const (
	agentStatusNeutral agentStatusTone = iota
	agentStatusWorking
	agentStatusNeedsInput
	agentStatusError
	agentStatusCompleted
)

var (
	agentStatusWorkingBody = lipgloss.NewStyle().
				Foreground(lipgloss.Color(midnightNight)).
				Background(lipgloss.Color(midnightMint))
	agentStatusNeedsInputBody = lipgloss.NewStyle().
					Foreground(lipgloss.Color(midnightNight)).
					Background(lipgloss.Color(midnightOrange))
	agentStatusErrorBody = lipgloss.NewStyle().
				Foreground(lipgloss.Color(midnightNight)).
				Background(lipgloss.Color(midnightCoral))
	agentStatusCompletedBody = lipgloss.NewStyle().
					Foreground(lipgloss.Color(midnightNight)).
					Background(lipgloss.Color(midnightMango))
)

func agentStatusCardStyles(tone agentStatusTone) (title, body lipgloss.Style) {
	switch tone {
	case agentStatusWorking:
		body = agentStatusWorkingBody
	case agentStatusNeedsInput:
		body = agentStatusNeedsInputBody
	case agentStatusError:
		body = agentStatusErrorBody
	case agentStatusCompleted:
		body = agentStatusCompletedBody
	default:
		return prismCardTitle, prismCardBody
	}
	return body.Bold(true), body
}

// agentCardSurfaceStyles applies selection precedence for every card surface:
// a selected card is always Night-on-Cyan and bold on every row, regardless of
// agent status. Unselected cards keep their status tone.
func agentCardSurfaceStyles(tone agentStatusTone, selected bool) (title, body lipgloss.Style) {
	if selected {
		selectedStyle := prismSelectedCard.Bold(true)
		return selectedStyle, selectedStyle
	}
	return agentStatusCardStyles(tone)
}

// hostSessionStatusTone maps one persistent-host view to its status tone. The
// second result reports whether the view carries a cue; a neutral non-live
// view does not, matching hostAgentIndicator's fallback to legacy records.
func hostSessionStatusTone(view *sessions.SessionView) (agentStatusTone, bool) {
	if view == nil {
		return agentStatusNeutral, false
	}
	if view.Interrupted {
		return agentStatusError, true
	}
	if view.Conflict != nil {
		return agentStatusNeedsInput, true
	}
	switch view.Activity {
	case sessions.ActivityWorking:
		return agentStatusWorking, true
	case sessions.ActivityWaiting:
		return agentStatusNeedsInput, true
	case sessions.ActivityError:
		return agentStatusError, true
	case sessions.ActivityCompleted:
		return agentStatusCompleted, true
	case sessions.ActivityNeutral:
		if view.AgentLive {
			return agentStatusNeutral, true
		}
		return agentStatusNeutral, false
	default:
		if view.AgentLive {
			return agentStatusNeutral, true
		}
		return agentStatusNeutral, false
	}
}

func sessionViewStatusTone(view *sessions.SessionView) agentStatusTone {
	tone, _ := hostSessionStatusTone(view)
	return tone
}

func legacyAgentStatusTone(state agentCardState) agentStatusTone {
	switch state.kind {
	case agentCardWorking:
		return agentStatusWorking
	case agentCardActive, agentCardDirty:
		return agentStatusNeedsInput
	case agentCardAttention:
		return agentStatusError
	case agentCardFinished:
		return agentStatusCompleted
	default:
		return agentStatusNeutral
	}
}

func (m *Model) hostAgentStatusTone(notePath, cardKey string) (agentStatusTone, bool) {
	return hostSessionStatusTone(m.hostSessionView(notePath, cardKey))
}

func (m *Model) agentCardStatusTone(cardID string, itemID *int) agentStatusTone {
	if itemID == nil {
		notePath := ""
		if file, ok := m.ws.File(cardID); ok {
			notePath = file.Path
		} else {
			for _, card := range m.cards {
				if card.Membership.ID == cardID {
					notePath = card.Path
					break
				}
			}
		}
		if notePath != "" {
			if tone, ok := m.hostAgentStatusTone(notePath, cardID); ok {
				return tone
			}
		}
	}
	return legacyAgentStatusTone(m.agentCardState(cardID, itemID))
}

func (m *Model) agentBoardItemStatusTone(item markdown.Item) agentStatusTone {
	if path, linked, err := m.boardTaskLinkedNote(item); err == nil && linked {
		target := m.agentTargetForBoardItem(item)
		if tone, ok := m.hostAgentStatusTone(path, target.CardID); ok {
			return tone
		}
	}
	target := m.agentTargetForBoardItem(item)
	return m.agentCardStatusTone(target.CardID, target.ItemID)
}

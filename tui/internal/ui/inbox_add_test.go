package ui

import (
	tea "charm.land/bubbletea/v2"
	"crow/tui/internal/workspace"
	"testing"
)

func TestInboxAddCardFromKeyboard(t *testing.T) {
	m := newLegacyTestModel(t, Options{})
	m.screen = ScreenInbox
	m.inboxTab = 1
	press(m, tea.KeyPressMsg{Code: 'n', Text: "n"})
	if m.prompt == nil || m.prompt.kind != "inbox-new" {
		t.Fatal("n did not open an Inbox card prompt")
	}
	press(m, tea.KeyPressMsg{Code: tea.KeyEnter})
	if m.prompt == nil || m.prompt.err == "" {
		t.Fatal("empty title was accepted")
	}
	typeText(m, "A new card")
	press(m, tea.KeyPressMsg{Code: tea.KeyEnter})
	if m.prompt != nil || m.inboxTab != 0 || len(m.ws.ActiveInbox()) != 1 {
		t.Fatal("card was not added to Active Inbox")
	}
	ws, err := workspace.Load(m.workspacePath)
	if err != nil || len(ws.ActiveInbox()) != 1 || ws.ActiveInbox()[0].Title != "A new card" {
		t.Fatalf("persisted card: %#v, %v", ws, err)
	}
	press(m, tea.KeyPressMsg{Code: 'n', Text: "n"})
	press(m, tea.KeyPressMsg{Code: tea.KeyEscape})
	if len(m.ws.ActiveInbox()) != 1 {
		t.Fatal("cancel created a card")
	}
}

package agents

import "testing"

func TestSetActiveSessionKeepsProviderScopedHistory(t *testing.T) {
	state := NewState()
	target := Target{CardID: "card-1"}
	first := state.NewSession(target, ProviderCodex, "codex-conversation", "First")
	second := state.NewSession(target, ProviderOpenCode, "ses_second", "Second")
	if state.ActiveSession(target).ID != second.ID {
		t.Fatal("the newest session was not active")
	}
	if !state.SetActiveSession(target, first.ID) {
		t.Fatal("switching to the earlier session was refused")
	}
	active := state.ActiveSession(target)
	if active == nil || active.ID != first.ID {
		t.Fatalf("active session = %+v, want the earlier record", active)
	}
	if active.Provider != ProviderCodex || active.ConversationID != "codex-conversation" {
		t.Fatalf("recorded provider identity was changed: %+v", active)
	}
	sessions := state.Sessions(target)
	if len(sessions) != 2 || sessions[0].ID != second.ID || sessions[1].ID != first.ID {
		t.Fatalf("history = %+v, want both conversations newest first", sessions)
	}
}

func TestSetActiveSessionRefusesAnotherTarget(t *testing.T) {
	state := NewState()
	first := state.NewSession(Target{CardID: "card-1"}, ProviderCodex, "one", "One")
	other := Target{CardID: "card-2"}
	state.NewSession(other, ProviderOpenCode, "two", "Two")
	if state.SetActiveSession(other, first.ID) {
		t.Fatal("a session from another card became active")
	}
	if active := state.ActiveSession(other); active == nil || active.CardID != "card-2" {
		t.Fatalf("other card's active session changed: %+v", active)
	}
}

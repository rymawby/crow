package ui

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"

	"crow/tui/internal/agents"
)

// setWorkspaceProviderSettings edits the durable workspace document directly so
// the behavior under test starts from persisted settings rather than Options.
func setWorkspaceProviderSettings(t *testing.T, path, provider string) {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	var document map[string]any
	if err := json.Unmarshal(data, &document); err != nil {
		t.Fatal(err)
	}
	document["agentDefaultProvider"] = provider
	updated, err := json.MarshalIndent(document, "", "  ")
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, append(updated, '\n'), 0o600); err != nil {
		t.Fatal(err)
	}
}

func workspaceDefaultProvider(t *testing.T, path string) string {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	var document map[string]any
	if err := json.Unmarshal(data, &document); err != nil {
		t.Fatal(err)
	}
	value, _ := document["agentDefaultProvider"].(string)
	return value
}

func launchProvider(t *testing.T, starter *fakeAgentStarter, index int) string {
	t.Helper()
	launch := starter.StartAt(index)
	for _, argument := range launch.Args {
		switch argument {
		case "codex", "claude", "opencode":
			return argument
		}
	}
	t.Fatalf("launch %d has no provider executable: %+v", index, launch.Args)
	return ""
}

type providerExecutables map[string]bool

func (p providerExecutables) exists(name string) bool { return p[name] }

func TestWorkspaceDefaultProviderSelectsTheNextSession(t *testing.T) {
	dir := t.TempDir()
	note := writeNote(t, dir, "Alpha.md", "# Alpha\n")
	workspacePath := filepath.Join(dir, "workspace.json")
	starter := &fakeAgentStarter{}
	options := Options{
		AgentStarter:      starter,
		AgentExecutable:   func(string) bool { return true },
		AgentIsolationEnv: testAgentIsolationEnv(),
	}
	newLegacyTestModelAt(t, workspacePath, Options{
		Paths:             []string{note},
		AgentStarter:      starter,
		AgentExecutable:   func(string) bool { return true },
		AgentIsolationEnv: testAgentIsolationEnv(),
	})
	setWorkspaceProviderSettings(t, workspacePath, "opencode")

	m := newLegacyTestModelAt(t, workspacePath, options)
	openAgentKey(t, m)
	if starter.StartCount() != 1 {
		t.Fatalf("provider starts = %d, want one", starter.StartCount())
	}
	if got := launchProvider(t, starter, 0); got != "opencode" {
		t.Fatalf("provider = %q, want the persisted default opencode", got)
	}
}

func TestUnavailableDefaultProviderRequiresExplicitSelection(t *testing.T) {
	dir := t.TempDir()
	note := writeNote(t, dir, "Alpha.md", "# Alpha\n")
	workspacePath := filepath.Join(dir, "workspace.json")
	starter := &fakeAgentStarter{}
	newLegacyTestModelAt(t, workspacePath, Options{
		Paths:             []string{note},
		AgentStarter:      starter,
		AgentExecutable:   func(string) bool { return true },
		AgentIsolationEnv: testAgentIsolationEnv(),
	})
	setWorkspaceProviderSettings(t, workspacePath, "claude")

	m := newLegacyTestModelAt(t, workspacePath, Options{
		AgentStarter:      starter,
		AgentExecutable:   providerExecutables{"codex": true, "opencode": true}.exists,
		AgentIsolationEnv: testAgentIsolationEnv(),
	})
	openAgentKey(t, m)
	if starter.StartCount() != 0 {
		t.Fatalf("an unavailable default silently started %d provider(s)", starter.StartCount())
	}
	if m.agent != nil {
		t.Fatal("an unavailable default opened a session")
	}
	if !strings.Contains(strings.ToLower(m.message), "claude") || !strings.Contains(strings.ToLower(m.message), "not installed") {
		t.Fatalf("message = %q, want the specific Claude reason", m.message)
	}
	view := m.View().Content
	for _, want := range []string{"Claude", "not installed", "OpenCode"} {
		if !strings.Contains(view, want) {
			t.Fatalf("provider chooser is missing %q:\n%s", want, view)
		}
	}
	m.Update(tea.WindowSizeMsg{Width: 40, Height: 16})
	narrow := m.View().Content
	if !strings.Contains(narrow, "not installed") || !strings.Contains(narrow, "Unavailable") {
		t.Fatalf("the narrow provider chooser hid the specific reason:\n%s", narrow)
	}
}

func TestProviderSwitchPreservesHistoryDraftAndJoins(t *testing.T) {
	dir := t.TempDir()
	note := writeNote(t, dir, "Alpha.md", "# Alpha\n")
	m, starter := newAgentTestModel(t, note)
	target := agents.Target{CardID: m.ws.Files[0].ID}
	m.ws.AgentState.AddJoinPrompt(target, "Spec", "prompt text")
	openAgentKey(t, m)
	readyAgent(t, m, starter.Last())
	firstID := m.agent.record.ID
	m.ws.AgentState.SetConversation(firstID, agents.ProviderCodex, "codex-conversation")
	m.agent.draft = "# Alpha\nLocal unsaved edit.\n"

	press(m, tea.KeyPressMsg{Code: tea.KeyTab})
	press(m, tea.KeyPressMsg{Code: 'p', Text: "p"})
	if starter.StartCount() != 1 {
		t.Fatal("opening the provider chooser started a provider")
	}
	press(m, tea.KeyPressMsg{Code: 'j', Text: "j"})
	press(m, tea.KeyPressMsg{Code: tea.KeyEnter})
	if m.agent == nil {
		t.Fatal("the provider switch closed the session")
	}
	if m.agent.record.Provider != agents.ProviderOpenCode {
		t.Fatalf("provider = %q, want opencode", m.agent.record.Provider)
	}
	sessions := m.ws.AgentState.Sessions(target)
	if len(sessions) != 2 {
		t.Fatalf("session history = %d records, want the previous record preserved", len(sessions))
	}
	var previous *agents.SessionRecord
	for index := range sessions {
		if sessions[index].ID == firstID {
			previous = &sessions[index]
		}
	}
	if previous == nil || previous.Provider != agents.ProviderCodex || previous.ConversationID != "codex-conversation" {
		t.Fatalf("previous provider history = %+v", previous)
	}
	if !strings.Contains(m.agent.draft, "Local unsaved edit.") {
		t.Fatalf("draft = %q, want the unsaved draft preserved", m.agent.draft)
	}
	if len(m.ws.AgentState.Joins(target).Items) != 1 {
		t.Fatal("the provider switch discarded joined items")
	}
	if starter.StartCount() != 2 {
		t.Fatalf("provider starts = %d, want one switch", starter.StartCount())
	}
}

func TestSessionHistorySwitchResumesRecordedProvider(t *testing.T) {
	dir := t.TempDir()
	note := writeNote(t, dir, "Alpha.md", "# Alpha\n")
	m, starter := newAgentTestModel(t, note)
	target := agents.Target{CardID: m.ws.Files[0].ID}
	older := m.ws.AgentState.NewSession(target, agents.ProviderCodex, "codex-conversation", "Alpha")
	newer := m.ws.AgentState.NewSession(target, agents.ProviderOpenCode, "ses_existing", "Alpha")
	if err := m.ws.Save(m.workspacePath); err != nil {
		t.Fatal(err)
	}

	openAgentKey(t, m)
	readyAgent(t, m, starter.Last())
	if m.agent.record.ID != newer.ID {
		t.Fatalf("active session = %q, want the newest %q", m.agent.record.ID, newer.ID)
	}
	m.agent.draft = "# Alpha\nDraft kept across sessions.\n"

	press(m, tea.KeyPressMsg{Code: tea.KeyTab})
	press(m, tea.KeyPressMsg{Code: 'h', Text: "h"})
	view := m.View().Content
	if !strings.Contains(view, "Codex") || !strings.Contains(view, "OpenCode") {
		t.Fatalf("session chooser is missing provider-scoped history:\n%s", view)
	}
	press(m, tea.KeyPressMsg{Code: 'j', Text: "j"})
	press(m, tea.KeyPressMsg{Code: tea.KeyEnter})

	if starter.StartCount() != 2 {
		t.Fatalf("provider starts = %d, want a resumed session", starter.StartCount())
	}
	launch := starter.StartAt(1)
	joined := strings.Join(launch.Args, " ")
	if !strings.Contains(joined, "resume") || !strings.Contains(joined, "codex-conversation") {
		t.Fatalf("resume args = %v, want the recorded Codex conversation", launch.Args)
	}
	if m.agent == nil || m.agent.record.ID != older.ID || m.agent.record.Provider != agents.ProviderCodex {
		t.Fatalf("active session after switch = %+v", m.agent)
	}
	if !strings.Contains(m.agent.draft, "Draft kept across sessions.") {
		t.Fatalf("draft = %q, want the unsaved draft preserved", m.agent.draft)
	}
	if m.agentRuntimesLive() != 1 {
		t.Fatalf("live runtimes = %d, want one per target", m.agentRuntimesLive())
	}
	if len(m.ws.AgentState.Sessions(target)) != 2 {
		t.Fatal("switching sessions discarded provider-scoped history")
	}
}

func TestUnavailableHistoricalProviderKeepsItsRowAndIsNotSubstituted(t *testing.T) {
	dir := t.TempDir()
	note := writeNote(t, dir, "Alpha.md", "# Alpha\n")
	starter := &fakeAgentStarter{}
	m := newLegacyTestModel(t, Options{
		Paths:             []string{note},
		AgentStarter:      starter,
		AgentExecutable:   providerExecutables{"codex": true, "opencode": true}.exists,
		AgentIsolationEnv: testAgentIsolationEnv(),
	})
	target := agents.Target{CardID: m.ws.Files[0].ID}
	codex := m.ws.AgentState.NewSession(target, agents.ProviderCodex, "codex-conversation", "Alpha")
	m.ws.AgentState.NewSession(target, agents.ProviderClaude, "claude-conversation", "Alpha")
	m.ws.AgentState.SetActiveSession(target, codex.ID)
	if err := m.ws.Save(m.workspacePath); err != nil {
		t.Fatal(err)
	}

	openAgentKey(t, m)
	readyAgent(t, m, starter.Last())
	press(m, tea.KeyPressMsg{Code: tea.KeyTab})
	press(m, tea.KeyPressMsg{Code: 'h', Text: "h"})
	if !strings.Contains(m.View().Content, "Claude") {
		t.Fatal("the unavailable recorded provider is missing from session history")
	}
	press(m, tea.KeyPressMsg{Code: 'j', Text: "j"})
	press(m, tea.KeyPressMsg{Code: tea.KeyEnter})
	if starter.StartCount() != 1 {
		t.Fatalf("provider starts = %d, an unavailable historical provider was silently substituted", starter.StartCount())
	}
	if m.agentPicker == nil || m.agentPicker.kind != agentPickerProviders {
		t.Fatal("the unavailable history entry did not open the explicit provider chooser")
	}
	message := strings.ToLower(m.message)
	if !strings.Contains(message, "claude") || (!strings.Contains(message, "not installed") && !strings.Contains(message, "verified")) {
		t.Fatalf("message = %q, want the specific Claude adapter reason", m.message)
	}
	if sessions := m.ws.AgentState.Sessions(target); len(sessions) != 2 {
		t.Fatal("the unavailable history entry was discarded")
	}
}

func TestProviderSwitchIsRefusedWhileRunning(t *testing.T) {
	dir := t.TempDir()
	note := writeNote(t, dir, "Alpha.md", "# Alpha\n")
	m, starter := newAgentTestModel(t, note)
	openAgentKey(t, m)
	readyAgent(t, m, starter.Last())
	m.agent.record.Status = agents.SessionRunning
	m.ws.AgentState.SetSessionStatus(m.agent.record.ID, agents.SessionRunning)

	press(m, tea.KeyPressMsg{Code: tea.KeyTab})
	press(m, tea.KeyPressMsg{Code: 'p', Text: "p"})
	if m.agentPicker != nil {
		t.Fatal("the provider chooser opened during an active turn")
	}
	if starter.StartCount() != 1 {
		t.Fatalf("provider starts = %d, want no switch during an active turn", starter.StartCount())
	}
	if !strings.Contains(m.agent.status, "running") {
		t.Fatalf("status = %q, want the active-turn refusal", m.agent.status)
	}
}

func TestDefaultProviderPaletteCommandPersistsWithoutLaunching(t *testing.T) {
	dir := t.TempDir()
	note := writeNote(t, dir, "Alpha.md", "# Alpha\n")
	m, starter := newAgentTestModel(t, note)
	m.openPalette()
	if paletteItemByID(m, "cmd:agent-default-provider") == nil {
		t.Fatal("the palette has no default agent provider command")
	}
	m.dispatchPalette("cmd:agent-default-provider")
	if starter.StartCount() != 0 {
		t.Fatal("opening default provider settings started a provider")
	}
	press(m, tea.KeyPressMsg{Code: 'j', Text: "j"})
	press(m, tea.KeyPressMsg{Code: tea.KeyEnter})
	if got := workspaceDefaultProvider(t, m.workspacePath); got != "opencode" {
		t.Fatalf("workspace default = %q, want opencode", got)
	}
	if starter.StartCount() != 0 {
		t.Fatal("choosing the default provider launched it")
	}
	reloaded := newLegacyTestModelAt(t, m.workspacePath, Options{
		AgentExecutable:   func(string) bool { return true },
		AgentIsolationEnv: testAgentIsolationEnv(),
	})
	if reloaded.agentDefaultProvider != agents.ProviderOpenCode {
		t.Fatalf("reloaded default = %q, want opencode", reloaded.agentDefaultProvider)
	}
}

func TestFailedDefaultProviderSaveKeepsExistingPreference(t *testing.T) {
	m := newLegacyTestModel(t, Options{})
	previous := m.agentDefaultProvider
	previousStored := m.ws.AgentDefaultProvider
	m.workspacePath = t.TempDir()
	m.setAgentDefaultProvider(agents.ProviderOpenCode)
	if m.agentDefaultProvider != previous || m.ws.AgentDefaultProvider != previousStored {
		t.Fatal("a rejected workspace save changed the live default provider")
	}
}

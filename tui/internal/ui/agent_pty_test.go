package ui

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"

	"crow/tui/internal/agents"
)

// Bubblewrap replaces /tmp, where Go normally puts the test binary. Run the
// fixture through the system shell, which is visible in the read-only root.
func launchUIAgentPTYFixture(agents.ProviderID, string, bool, bool) (string, []string) {
	return "/bin/sh", []string{"-c", `
set -eu
if [ "${CROW_UI_PTY_EDIT_AT_START:-}" = 1 ]; then
    printf '%s\n' '# Alpha' 'PTY start edit.' > "$CROW_AGENT_DRAFT"
fi
printf 'PROVIDER:%s\n' "$CROW_AGENT_PROVIDER"
printf '\033[?2004hUI fixture ready\n'
while IFS= read -r line; do
    case "$line" in
        exit) exit 0 ;;
        edit)
            printf '%s\n' '# Alpha' 'PTY agent conclusion.' > "$CROW_AGENT_DRAFT"
            printf 'EDITED\n'
            ;;
        *) printf 'ECHO:%s\n' "$line" ;;
    esac
done
`}
}

func TestUIAgentPTYDraftSurvivesRelaunchWithoutProviderStart(t *testing.T) {
	dir := t.TempDir()
	note := writeNote(t, dir, "Alpha.md", "# Alpha\nOriginal conclusion.\n")
	probeStaging := filepath.Join(t.TempDir(), "probe-staging")
	if err := os.MkdirAll(probeStaging, 0o700); err != nil {
		t.Fatal(err)
	}
	probe := agents.PlanIsolation(agents.IsolationRequest{
		Originals:   []string{note},
		WritableDir: probeStaging,
		ProfilePath: filepath.Join(probeStaging, "isolation.sb"),
	}, agents.DefaultIsolationEnv())
	if !probe.Enforced {
		t.Skipf("this host cannot enforce agent process isolation: %s", probe.Reason)
	}
	m := newLegacyTestModel(t, Options{
		Paths:           []string{note},
		AgentStarter:    agents.PTYStarter{},
		AgentExecutable: func(string) bool { return true },
		AgentLauncher:   launchUIAgentPTYFixture,
	})
	openAgentKey(t, m)
	if m.agent == nil {
		t.Fatalf("agent panel did not open: %q", m.message)
	}
	target := m.agent.spec.Target
	defer m.stopAllAgentRuntimes()

	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		m.pollAgents()
		if m.agent.host.State().Kind == agents.ProcessReady {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	if m.agent.host.State().Kind != agents.ProcessReady {
		t.Fatalf("PTY fixture never became ready: %+v\n%s", m.agent.host.State(), m.agent.host.Render())
	}
	for _, char := range "edit" {
		press(m, tea.KeyPressMsg{Code: char, Text: string(char)})
	}
	press(m, tea.KeyPressMsg{Code: tea.KeyEnter})
	deadline = time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		m.pollAgents()
		if strings.Contains(m.agent.draft, "PTY agent conclusion.") {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	if !strings.Contains(m.agent.draft, "PTY agent conclusion.") {
		t.Fatalf("the fixture edit was not merged into the draft: %q", m.agent.draft)
	}
	if got := readFile(t, note); got != "# Alpha\nOriginal conclusion.\n" {
		t.Fatalf("the source note changed before Save: %q", got)
	}
	record := m.ws.AgentState.Draft(target)
	if record == nil {
		t.Fatal("the real PTY edit was not recorded durably")
	}
	m.stopAllAgentRuntimes()

	relaunchStarter := &fakeAgentStarter{}
	reloaded := newLegacyTestModelAt(t, m.workspacePath, Options{
		Paths:             []string{note},
		AgentStarter:      relaunchStarter,
		AgentExecutable:   func(string) bool { return true },
		AgentIsolationEnv: testAgentIsolationEnv(),
	})
	if relaunchStarter.StartCount() != 0 {
		t.Fatalf("relaunch started %d provider process(es)", relaunchStarter.StartCount())
	}
	if got := readFile(t, note); got != "# Alpha\nOriginal conclusion.\n" {
		t.Fatalf("relaunch changed the source note: %q", got)
	}
	reloaded.dispatchPalette("agent-draft:" + target.Key())
	if reloaded.agent == nil || !reloaded.agent.recovered || reloaded.agent.host != nil {
		t.Fatalf("recovered panel = %#v", reloaded.agent)
	}
	if !strings.Contains(reloaded.agent.draft, "PTY agent conclusion.") {
		t.Fatalf("recovered real PTY draft = %q", reloaded.agent.draft)
	}
	press(reloaded, tea.KeyPressMsg{Code: 's', Mod: tea.ModCtrl})
	if got := readFile(t, note); got != "# Alpha\nPTY agent conclusion.\n" {
		t.Fatalf("explicit Save after relaunch = %q", got)
	}
	if reloaded.ws.AgentState.Draft(target) != nil {
		t.Fatal("the successful save left the recovery record")
	}
}

func TestUIAgentProviderSwitchUsesOneRealPTYPerTarget(t *testing.T) {
	t.Setenv("CROW_UI_PTY_EDIT_AT_START", "1")
	dir := t.TempDir()
	note := writeNote(t, dir, "Alpha.md", "# Alpha\nOriginal conclusion.\n")
	probeStaging := filepath.Join(t.TempDir(), "probe-staging")
	if err := os.MkdirAll(probeStaging, 0o700); err != nil {
		t.Fatal(err)
	}
	probe := agents.PlanIsolation(agents.IsolationRequest{
		Originals:   []string{note},
		WritableDir: probeStaging,
		ProfilePath: filepath.Join(probeStaging, "isolation.sb"),
	}, agents.DefaultIsolationEnv())
	if !probe.Enforced {
		t.Skipf("this host cannot enforce agent process isolation: %s", probe.Reason)
	}
	m := newLegacyTestModel(t, Options{
		Paths:           []string{note},
		AgentStarter:    agents.PTYStarter{},
		AgentExecutable: func(string) bool { return true },
		AgentLauncher:   launchUIAgentPTYFixture,
	})
	openAgentKey(t, m)
	if m.agent == nil {
		t.Fatalf("agent panel did not open: %q", m.message)
	}
	target := m.agent.spec.Target
	defer m.stopAllAgentRuntimes()

	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		m.pollAgents()
		if m.agent.host.State().Kind == agents.ProcessReady {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	if m.agent.host.State().Kind != agents.ProcessReady {
		t.Fatalf("first PTY fixture never became ready: %+v\n%s", m.agent.host.State(), m.agent.host.Render())
	}
	deadline = time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		m.pollAgents()
		if strings.Contains(m.agent.draft, "PTY start edit.") {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	if !strings.Contains(m.agent.draft, "PTY start edit.") {
		t.Fatalf("the first PTY fixture did not edit the draft: %q", m.agent.draft)
	}
	first := m.agent
	firstID := first.record.ID

	press(m, tea.KeyPressMsg{Code: tea.KeyTab})
	press(m, tea.KeyPressMsg{Code: 'p', Text: "p"})
	press(m, tea.KeyPressMsg{Code: 'j', Text: "j"})
	press(m, tea.KeyPressMsg{Code: tea.KeyEnter})
	if m.agent == nil || m.agent == first {
		t.Fatal("the provider switch did not replace the session")
	}
	if m.agent.record.Provider != agents.ProviderOpenCode {
		t.Fatalf("provider = %q, want opencode", m.agent.record.Provider)
	}
	deadline = time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		m.pollAgents()
		if m.agent.host.State().Kind == agents.ProcessReady {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	if m.agent.host.State().Kind != agents.ProcessReady {
		t.Fatalf("second PTY fixture never became ready: %+v\n%s", m.agent.host.State(), m.agent.host.Render())
	}
	if !strings.Contains(m.agent.host.Render(), "PROVIDER:opencode") {
		t.Fatalf("the replacement process did not receive the selected provider: %q", m.agent.host.Render())
	}
	if first.host.State().Live() {
		t.Fatal("the previous provider process is still live for the same target")
	}
	if live := m.agentRuntimesLive(); live != 1 {
		t.Fatalf("live runtimes = %d, want one per target", live)
	}
	if !strings.Contains(m.agent.draft, "PTY start edit.") {
		t.Fatalf("the unsaved draft was not preserved across the switch: %q", m.agent.draft)
	}
	sessions := m.ws.AgentState.Sessions(target)
	if len(sessions) != 2 {
		t.Fatalf("session history = %d, want the previous conversation kept", len(sessions))
	}
	found := false
	for _, record := range sessions {
		if record.ID == firstID && record.Provider == agents.ProviderCodex {
			found = true
		}
	}
	if !found {
		t.Fatalf("previous Codex session missing from history: %+v", sessions)
	}
	if got := readFile(t, note); got != "# Alpha\nOriginal conclusion.\n" {
		t.Fatalf("the provider switch changed the source note: %q", got)
	}
}

func TestUIAgentPanelRunsARealPTYFixtureAndAppliesAnEdit(t *testing.T) {
	dir := t.TempDir()
	note := writeNote(t, dir, "Alpha.md", "# Alpha\nOriginal conclusion.\n")
	probeStaging := filepath.Join(t.TempDir(), "probe-staging")
	if err := os.MkdirAll(probeStaging, 0o700); err != nil {
		t.Fatal(err)
	}
	probe := agents.PlanIsolation(agents.IsolationRequest{
		Originals:   []string{note},
		WritableDir: probeStaging,
		ProfilePath: filepath.Join(probeStaging, "isolation.sb"),
	}, agents.DefaultIsolationEnv())
	if !probe.Enforced {
		t.Skipf("this host cannot enforce agent process isolation: %s", probe.Reason)
	}
	m := newLegacyTestModel(t, Options{
		Paths:           []string{note},
		AgentStarter:    agents.PTYStarter{},
		AgentExecutable: func(string) bool { return true },
		AgentLauncher:   launchUIAgentPTYFixture,
	})
	openAgentKey(t, m)
	if m.agent == nil {
		t.Fatalf("agent panel did not open: %q", m.message)
	}
	defer m.stopAllAgentRuntimes()

	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		m.pollAgents()
		if m.agent.host.State().Kind == agents.ProcessReady {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	if m.agent.host.State().Kind != agents.ProcessReady {
		t.Fatalf("PTY fixture never became ready: %+v\n%s", m.agent.host.State(), m.agent.host.Render())
	}
	if !strings.Contains(m.agent.host.Render(), "UI fixture ready") {
		t.Fatalf("PTY output was not rendered: %q", m.agent.host.Render())
	}

	for _, char := range "edit" {
		press(m, tea.KeyPressMsg{Code: char, Text: string(char)})
	}
	press(m, tea.KeyPressMsg{Code: tea.KeyEnter})

	deadline = time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		m.pollAgents()
		if strings.Contains(m.agent.draft, "PTY agent conclusion.") {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	if !strings.Contains(m.agent.draft, "PTY agent conclusion.") {
		t.Fatalf("the fixture edit was not merged into the draft: %q", m.agent.draft)
	}
	if got := readFile(t, note); got != "# Alpha\nOriginal conclusion.\n" {
		t.Fatalf("the source note changed before Save: %q", got)
	}
	press(m, tea.KeyPressMsg{Code: 's', Mod: tea.ModCtrl})
	if got := readFile(t, note); got != "# Alpha\nPTY agent conclusion.\n" {
		t.Fatalf("explicit Save did not write the merged draft: %q", got)
	}
}

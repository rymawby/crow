package ui

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"

	"crow/tui/internal/agents"
	"crow/tui/internal/projects"
	"crow/tui/internal/sessions"
)

func projectIntakeBoard(t *testing.T, dir, project string) string {
	t.Helper()
	content := "---\nkanban-plugin: board\n"
	if project != "" {
		content += "project: " + project + "\n"
	}
	content += "---\n## Doing\n"
	return writeNote(t, dir, "Board.md", content)
}

func assertNoIntakeStarted(t *testing.T, server *sessions.Server, starter *fakeAgentStarter) {
	t.Helper()
	if snap := server.Handle(sessions.Request{Op: "snapshot"}).Snapshot; len(snap.Sessions) != 0 {
		t.Fatalf("rejected intake created sessions: %+v", snap.Sessions)
	}
	if starter.StartCount() != 0 {
		t.Fatalf("rejected intake started %d provider(s)", starter.StartCount())
	}
}

func TestBoardIntakeMappedProjectLaunchesInProjectFolder(t *testing.T) {
	root := t.TempDir()
	boardDir := filepath.Join(root, "Vault", "Boards")
	if err := os.MkdirAll(boardDir, 0o700); err != nil {
		t.Fatal(err)
	}
	boardPath := projectIntakeBoard(t, boardDir, "PopScreen")
	boardBefore := readFile(t, boardPath)
	projectDir := filepath.Join(root, "Checkouts", "Pop Screen")
	if err := os.MkdirAll(projectDir, 0o700); err != nil {
		t.Fatal(err)
	}
	config := filepath.Join(root, "project-folders.json")
	if err := projects.Set(config, "PopScreen", projectDir); err != nil {
		t.Fatal(err)
	}
	starter := &fakeAgentStarter{}
	server, client, _ := newRealIntakeHost(t, starter)
	m := newTestModel(t, Options{
		Paths:                []string{boardPath},
		SessionHost:          client,
		ProjectsPath:         config,
		AgentDefaultProvider: agents.ProviderCodex,
	})
	request := "Fix the login redirect after the session expires"
	submitIntake(t, m, request)
	if m.mode != ModeSession || m.prompt != nil {
		t.Fatalf("mode=%v prompt=%#v message=%q, want the live session", m.mode, m.prompt, m.message)
	}
	if starter.StartCount() != 1 {
		t.Fatalf("provider starts = %d, want exactly one", starter.StartCount())
	}
	launch := starter.StartAt(0)
	if canonical(t, launch.Dir) != canonical(t, projectDir) {
		t.Fatalf("working folder = %q, want mapped project folder %q (not board folder %q)", launch.Dir, projectDir, boardDir)
	}
	view, ok := m.currentSessionView()
	if !ok {
		t.Fatal("intake session is missing from the current view")
	}
	if view.Project != "PopScreen" {
		t.Fatalf("session project = %q, want PopScreen", view.Project)
	}
	if canonical(t, view.WorkingFolder) != canonical(t, projectDir) {
		t.Fatalf("view working folder = %q, want %q", view.WorkingFolder, projectDir)
	}
	if view.Intake == nil || view.Intake.InitialPrompt != request || view.Intake.PromptState != sessions.PromptPending {
		t.Fatalf("intake state = %+v, want pending request %q", view.Intake, request)
	}
	if snap := server.Handle(sessions.Request{Op: "snapshot"}).Snapshot; len(snap.Sessions) != 1 {
		t.Fatalf("host sessions = %d, want one provisional session", len(snap.Sessions))
	}
	if got := readFile(t, boardPath); got != boardBefore {
		t.Fatalf("starting intake rewrote the board:\n%s", got)
	}
}

func TestBoardIntakeMissingMappingPreservesRequestAndRetriesAfterCorrection(t *testing.T) {
	root := t.TempDir()
	boardDir := filepath.Join(root, "Vault")
	if err := os.MkdirAll(boardDir, 0o700); err != nil {
		t.Fatal(err)
	}
	boardPath := projectIntakeBoard(t, boardDir, "PopScreen")
	boardBefore := readFile(t, boardPath)
	config := filepath.Join(root, "project-folders.json")
	starter := &fakeAgentStarter{}
	server, client, _ := newRealIntakeHost(t, starter)
	m := newTestModel(t, Options{
		Paths:                []string{boardPath},
		SessionHost:          client,
		ProjectsPath:         config,
		AgentDefaultProvider: agents.ProviderCodex,
	})
	request := "Draft a spec for session intake"
	m.dispatchPalette("cmd:agent-intake")
	expectPromptKind(t, m, "agent-intake")
	initialKey := m.intake.key
	if initialKey == "" {
		t.Fatal("composer did not allocate a provisional key")
	}
	m.Update(tea.PasteMsg{Content: request})
	press(m, tea.KeyPressMsg{Code: tea.KeyEnter})
	if m.mode != ModePrompt || m.prompt == nil {
		t.Fatalf("missing mapping did not retain the composer: mode=%v prompt=%#v message=%q", m.mode, m.prompt, m.message)
	}
	if m.prompt.value != request {
		t.Fatalf("missing mapping lost the request: %q, want %q", m.prompt.value, request)
	}
	if !strings.Contains(m.prompt.err, "PopScreen") || !strings.Contains(strings.ToLower(m.prompt.err), "folder") {
		t.Fatalf("missing mapping error = %q, want an actionable project folder error", m.prompt.err)
	}
	if m.intake == nil || m.intake.key != initialKey {
		t.Fatalf("missing mapping changed the provisional identity: %#v, want %q", m.intake, initialKey)
	}
	assertNoIntakeStarted(t, server, starter)
	if got := readFile(t, boardPath); got != boardBefore {
		t.Fatalf("missing mapping rewrote the board:\n%s", got)
	}

	projectDir := filepath.Join(root, "Checkout")
	if err := os.MkdirAll(projectDir, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := projects.Set(config, "PopScreen", projectDir); err != nil {
		t.Fatal(err)
	}
	press(m, tea.KeyPressMsg{Code: tea.KeyEnter})
	if m.mode != ModeSession || m.prompt != nil {
		t.Fatalf("retry mode=%v prompt=%#v message=%q, want the live session", m.mode, m.prompt, m.message)
	}
	if starter.StartCount() != 1 {
		t.Fatalf("successful retry starts = %d, want one", starter.StartCount())
	}
	if launch := starter.StartAt(0); canonical(t, launch.Dir) != canonical(t, projectDir) {
		t.Fatalf("retry working folder = %q, want %q", launch.Dir, projectDir)
	}
	view, ok := m.currentSessionView()
	if !ok {
		t.Fatal("retried intake is missing from the snapshot")
	}
	if view.Key != initialKey {
		t.Fatalf("retry changed the provisional key: %q -> %q", initialKey, view.Key)
	}
	if view.Project != "PopScreen" || view.Intake == nil || view.Intake.InitialPrompt != request {
		t.Fatalf("retried session = %+v intake=%+v, want PopScreen and %q", view, view.Intake, request)
	}
}

func TestBoardIntakeInvalidMappingPreservesRequestAndFailsClosed(t *testing.T) {
	root := t.TempDir()
	boardDir := filepath.Join(root, "Vault")
	if err := os.MkdirAll(boardDir, 0o700); err != nil {
		t.Fatal(err)
	}
	boardPath := projectIntakeBoard(t, boardDir, "Broken")
	config := filepath.Join(root, "project-folders.json")
	if err := projects.Set(config, "Broken", filepath.Join(root, "missing-checkout")); err != nil {
		t.Fatal(err)
	}
	starter := &fakeAgentStarter{}
	server, client, _ := newRealIntakeHost(t, starter)
	m := newTestModel(t, Options{
		Paths:                []string{boardPath},
		SessionHost:          client,
		ProjectsPath:         config,
		AgentDefaultProvider: agents.ProviderCodex,
	})
	request := "Fix the broken checkout mapping"
	m.dispatchPalette("cmd:agent-intake")
	expectPromptKind(t, m, "agent-intake")
	m.Update(tea.PasteMsg{Content: request})
	press(m, tea.KeyPressMsg{Code: tea.KeyEnter})
	if m.mode != ModePrompt || m.prompt == nil {
		t.Fatalf("invalid mapping did not retain the composer: mode=%v prompt=%#v message=%q", m.mode, m.prompt, m.message)
	}
	if m.prompt.value != request {
		t.Fatalf("invalid mapping lost the request: %q, want %q", m.prompt.value, request)
	}
	if !strings.Contains(m.prompt.err, "Broken") || !strings.Contains(m.prompt.err, "project-folders.json") {
		t.Fatalf("invalid mapping error = %q, want the mapping file and project named", m.prompt.err)
	}
	assertNoIntakeStarted(t, server, starter)
}

func TestBoardIntakeMalformedProjectFailsClosedInsteadOfNoProjectFallback(t *testing.T) {
	cases := []struct {
		name    string
		content string
	}{
		{
			name:    "invalid project type",
			content: "---\nkanban-plugin: board\nproject: [PopScreen]\n---\n## Doing\n",
		},
		{
			name:    "duplicate project",
			content: "---\nkanban-plugin: board\nproject: PopScreen\nproject: Other\n---\n## Doing\n",
		},
		{
			name:    "empty project",
			content: "---\nkanban-plugin: board\nproject: \"\"\n---\n## Doing\n",
		},
		{
			name:    "project scalar is not a string",
			content: "---\nkanban-plugin: board\nproject: 42\n---\n## Doing\n",
		},
		{
			name:    "project map is not a string",
			content: "---\nkanban-plugin: board\nproject:\n  name: PopScreen\n---\n## Doing\n",
		},
		{
			name:    "project bool is not a string",
			content: "---\nkanban-plugin: board\nproject: true\n---\n## Doing\n",
		},
		{
			name:    "project null is not a string",
			content: "---\nkanban-plugin: board\nproject: null\n---\n## Doing\n",
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			root := t.TempDir()
			boardDir := filepath.Join(root, "Vault")
			if err := os.MkdirAll(boardDir, 0o700); err != nil {
				t.Fatal(err)
			}
			boardPath := writeNote(t, boardDir, "Board.md", tc.content)
			projectDir := filepath.Join(root, "Checkout")
			if err := os.MkdirAll(projectDir, 0o700); err != nil {
				t.Fatal(err)
			}
			config := filepath.Join(root, "project-folders.json")
			if err := projects.Set(config, "PopScreen", projectDir); err != nil {
				t.Fatal(err)
			}
			starter := &fakeAgentStarter{}
			server, client, _ := newRealIntakeHost(t, starter)
			m := newTestModel(t, Options{
				Paths:                []string{boardPath},
				SessionHost:          client,
				ProjectsPath:         config,
				AgentDefaultProvider: agents.ProviderCodex,
			})
			request := "Do not silently treat malformed project metadata as absent"
			m.dispatchPalette("cmd:agent-intake")
			expectPromptKind(t, m, "agent-intake")
			m.Update(tea.PasteMsg{Content: request})
			press(m, tea.KeyPressMsg{Code: tea.KeyEnter})
			if m.mode != ModePrompt || m.prompt == nil {
				t.Fatalf("malformed project did not retain the composer: mode=%v prompt=%#v message=%q", m.mode, m.prompt, m.message)
			}
			if m.prompt.value != request {
				t.Fatalf("malformed project lost the request: %q, want %q", m.prompt.value, request)
			}
			if !strings.Contains(strings.ToLower(m.prompt.err), "project") {
				t.Fatalf("malformed project error = %q, want a project metadata error", m.prompt.err)
			}
			assertNoIntakeStarted(t, server, starter)
		})
	}
}

func TestBoardIntakeStaleBoardChangePreservesRequestUntilReviewedRetry(t *testing.T) {
	root := t.TempDir()
	boardDir := filepath.Join(root, "Vault")
	if err := os.MkdirAll(boardDir, 0o700); err != nil {
		t.Fatal(err)
	}
	boardPath := projectIntakeBoard(t, boardDir, "First")
	firstDir := filepath.Join(root, "FirstCheckout")
	secondDir := filepath.Join(root, "SecondCheckout")
	for _, dir := range []string{firstDir, secondDir} {
		if err := os.MkdirAll(dir, 0o700); err != nil {
			t.Fatal(err)
		}
	}
	config := filepath.Join(root, "project-folders.json")
	if err := projects.Set(config, "First", firstDir); err != nil {
		t.Fatal(err)
	}
	if err := projects.Set(config, "Second", secondDir); err != nil {
		t.Fatal(err)
	}
	starter := &fakeAgentStarter{}
	server, client, _ := newRealIntakeHost(t, starter)
	m := newTestModel(t, Options{
		Paths:                []string{boardPath},
		SessionHost:          client,
		ProjectsPath:         config,
		AgentDefaultProvider: agents.ProviderCodex,
	})
	request := "Use the reviewed board project, not stale launch context"
	m.dispatchPalette("cmd:agent-intake")
	expectPromptKind(t, m, "agent-intake")
	initialKey := m.intake.key
	m.Update(tea.PasteMsg{Content: request})

	// The board changes on disk while the composer is open.
	changed := "---\nkanban-plugin: board\nproject: Second\n---\n## Doing\n- [ ] Added elsewhere\n"
	if err := os.WriteFile(boardPath, []byte(changed), 0o600); err != nil {
		t.Fatal(err)
	}
	press(m, tea.KeyPressMsg{Code: tea.KeyEnter})
	if m.mode != ModePrompt || m.prompt == nil {
		t.Fatalf("stale board submission did not retain the composer: mode=%v prompt=%#v message=%q", m.mode, m.prompt, m.message)
	}
	if m.prompt.value != request {
		t.Fatalf("stale board submission lost the request: %q, want %q", m.prompt.value, request)
	}
	if !strings.Contains(strings.ToLower(m.prompt.err), "changed") || !strings.Contains(strings.ToLower(m.prompt.err), "retry") {
		t.Fatalf("stale board error = %q, want it to explain the change and ask for retry", m.prompt.err)
	}
	if m.intake == nil || m.intake.key != initialKey {
		t.Fatalf("stale board submission changed the provisional identity: %#v", m.intake)
	}
	assertNoIntakeStarted(t, server, starter)
	if got := readFile(t, boardPath); got != changed {
		t.Fatalf("stale board submission overwrote the external change:\n%s", got)
	}

	// After review, an explicit retry uses the current board's project.
	press(m, tea.KeyPressMsg{Code: tea.KeyEnter})
	if m.mode != ModeSession || m.prompt != nil {
		t.Fatalf("reviewed retry mode=%v prompt=%#v message=%q, want the live session", m.mode, m.prompt, m.message)
	}
	if starter.StartCount() != 1 {
		t.Fatalf("reviewed retry starts = %d, want one", starter.StartCount())
	}
	if launch := starter.StartAt(0); canonical(t, launch.Dir) != canonical(t, secondDir) {
		t.Fatalf("reviewed retry working folder = %q, want %q (not stale %q)", launch.Dir, secondDir, firstDir)
	}
	view, ok := m.currentSessionView()
	if !ok {
		t.Fatal("reviewed retry session is missing from the snapshot")
	}
	if view.Key != initialKey || view.Project != "Second" || view.Intake == nil || view.Intake.InitialPrompt != request {
		t.Fatalf("reviewed retry session = %+v intake=%+v, want key %q, project Second, request %q", view, view.Intake, initialKey, request)
	}
}

func TestBoardIntakeWithoutProjectKeepsBoardFolderFallback(t *testing.T) {
	root := t.TempDir()
	boardDir := filepath.Join(root, "Vault")
	if err := os.MkdirAll(boardDir, 0o700); err != nil {
		t.Fatal(err)
	}
	boardPath := projectIntakeBoard(t, boardDir, "")
	config := filepath.Join(root, "project-folders.json")
	starter := &fakeAgentStarter{}
	_, client, _ := newRealIntakeHost(t, starter)
	m := newTestModel(t, Options{
		Paths:                []string{boardPath},
		SessionHost:          client,
		ProjectsPath:         config,
		AgentDefaultProvider: agents.ProviderCodex,
	})
	request := "Summarize the board without inventing a project"
	submitIntake(t, m, request)
	if m.mode != ModeSession || m.prompt != nil {
		t.Fatalf("no-project intake mode=%v prompt=%#v message=%q", m.mode, m.prompt, m.message)
	}
	if starter.StartCount() != 1 {
		t.Fatalf("no-project starts = %d, want one", starter.StartCount())
	}
	if launch := starter.StartAt(0); canonical(t, launch.Dir) != canonical(t, boardDir) {
		t.Fatalf("no-project working folder = %q, want board folder %q", launch.Dir, boardDir)
	}
	view, ok := m.currentSessionView()
	if !ok {
		t.Fatal("no-project session is missing from the snapshot")
	}
	if view.Project != "" {
		t.Fatalf("no-project session invented project %q", view.Project)
	}
	if canonical(t, view.WorkingFolder) != canonical(t, boardDir) {
		t.Fatalf("no-project view working folder = %q, want %q", view.WorkingFolder, boardDir)
	}
	if view.Intake == nil || view.Intake.InitialPrompt != request {
		t.Fatalf("no-project intake = %+v, want request %q", view.Intake, request)
	}
}

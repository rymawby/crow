package ui

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"

	"crow/tui/internal/agents"
	"crow/tui/internal/capture"
	"crow/tui/internal/markdown"
	"crow/tui/internal/sessions"
	"crow/tui/internal/workspace"
)

const (
	statusNeutralBg  = "48;2;32;42;70"
	statusWorkingBg  = "48;2;169;229;187"
	statusInputBg    = "48;2;255;184;107"
	statusErrorBg    = "48;2;255;143;163"
	statusCompleteBg = "48;2;255;209;102"
	statusCyanBg     = "48;2;99;230;226"
	statusNightFg    = "38;2;16;20;38"
	statusPaperFg    = "38;2;247;244;255"
	statusMistFg     = "38;2;184;194;224"
)

func statusBoardModel(t *testing.T, columns string) *Model {
	t.Helper()
	board := flightDeckBoard(t, columns)
	m := newTestModel(t, Options{Paths: []string{board}})
	m.color = true
	m.Update(tea.WindowSizeMsg{Width: 120, Height: 40})
	return m
}

func statusBoardItems(t *testing.T, m *Model) []markdown.Item {
	t.Helper()
	if m.board == nil || len(m.board.board.Columns) == 0 {
		t.Fatalf("board fixture has no columns: %#v", m.board)
	}
	return m.board.board.Columns[0].Cards
}

func assertCardLineStyle(t *testing.T, view, needle, bg, fg string, wantBold bool) {
	t.Helper()
	line := flightLineContaining(t, view, needle)
	style := flightStyleContaining(t, line, needle)
	if got := flightBackgroundOf(t, style); got != bg {
		t.Errorf("card segment %q background = %q, want %q: style=%q line=%q", needle, got, bg, style, line)
	}
	if !strings.Contains(style, fg) {
		t.Errorf("card segment %q foreground missing %q: style=%q line=%q", needle, fg, style, line)
	}
	bold := style == "1" || strings.HasPrefix(style, "1;") || strings.Contains(style, ";1;") || strings.HasSuffix(style, ";1")
	if wantBold && !bold {
		t.Errorf("card segment %q lost bold styling: style=%q", needle, style)
	}
}

func TestAgentStatusCardBackgroundsLegacyBoardStates(t *testing.T) {
	type stateCase struct {
		name    string
		seed    func(m *Model, target agents.Target)
		bg      string
		titleFg string
		bodyFg  string
	}
	cases := []stateCase{
		{
			name:    "no agent",
			seed:    func(*Model, agents.Target) {},
			bg:      statusNeutralBg,
			titleFg: statusPaperFg,
			bodyFg:  statusMistFg,
		},
		{
			name: "idle",
			seed: func(m *Model, target agents.Target) {
				record := m.ws.AgentState.NewSession(target, agents.ProviderCodex, "conversation-idle", "Alpha task")
				m.ws.AgentState.SetSessionStatus(record.ID, agents.SessionIdle)
			},
			bg:      statusNeutralBg,
			titleFg: statusPaperFg,
			bodyFg:  statusMistFg,
		},
		{
			name: "dirty draft",
			seed: func(m *Model, target agents.Target) {
				m.ws.AgentState.SetDraft(target, agents.DraftRecord{
					ID: "draft-dirty", Path: filepath.Join(t.TempDir(), "draft.md"),
					TargetPath: target.CardID, TargetKind: "board", Title: "Alpha task",
				})
			},
			bg:      statusInputBg,
			titleFg: statusNightFg,
			bodyFg:  statusNightFg,
		},
		{
			name: "finished",
			seed: func(m *Model, target agents.Target) {
				record := m.ws.AgentState.NewSession(target, agents.ProviderCodex, "conversation-finished", "Alpha task")
				m.ws.AgentState.SetSessionStatus(record.ID, agents.SessionFinished)
			},
			bg:      statusCompleteBg,
			titleFg: statusNightFg,
			bodyFg:  statusNightFg,
		},
		{
			name: "failed",
			seed: func(m *Model, target agents.Target) {
				record := m.ws.AgentState.NewSession(target, agents.ProviderCodex, "conversation-failed", "Alpha task")
				m.ws.AgentState.SetSessionStatus(record.ID, agents.SessionFailed)
			},
			bg:      statusErrorBg,
			titleFg: statusNightFg,
			bodyFg:  statusNightFg,
		},
		{
			name: "interrupted",
			seed: func(m *Model, target agents.Target) {
				record := m.ws.AgentState.NewSession(target, agents.ProviderCodex, "conversation-interrupted", "Alpha task")
				m.ws.AgentState.SetSessionStatus(record.ID, agents.SessionInterrupted)
			},
			bg:      statusErrorBg,
			titleFg: statusNightFg,
			bodyFg:  statusNightFg,
		},
		{
			name: "stopped run",
			seed: func(m *Model, target agents.Target) {
				record := m.ws.AgentState.NewSession(target, agents.ProviderCodex, "conversation-stopped", "Alpha task")
				m.ws.AgentState.SetSessionStatus(record.ID, agents.SessionRunning)
			},
			bg:      statusErrorBg,
			titleFg: statusNightFg,
			bodyFg:  statusNightFg,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			m := statusBoardModel(t, "## Todo\n- [ ] Alpha task\n  alpha unique detail\n- [ ] Beta task\n  beta unique detail\n")
			items := statusBoardItems(t, m)
			if len(items) != 2 {
				t.Fatalf("items = %d, want 2", len(items))
			}
			for _, item := range items {
				tc.seed(m, m.agentTargetForBoardItem(item))
			}
			view := m.View().Content
			if !strings.Contains(ansi.Strip(view), "▶ Alpha task") {
				t.Fatalf("selected title marker missing:\n%s", ansi.Strip(view))
			}
			if strings.Contains(ansi.Strip(view), "▶ Beta task") {
				t.Fatalf("unselected card unexpectedly has the selection marker:\n%s", ansi.Strip(view))
			}
			// Selected cards always use the turquoise highlight; the unselected
			// card keeps its agent-status surface.
			assertCardLineStyle(t, view, "Alpha task", statusCyanBg, statusNightFg, true)
			assertCardLineStyle(t, view, "Beta task", tc.bg, tc.titleFg, true)
			assertCardLineStyle(t, view, "alpha unique detail", statusCyanBg, statusNightFg, true)
			assertCardLineStyle(t, view, "beta unique detail", tc.bg, tc.bodyFg, false)
		})
	}
}

func TestAgentStatusCardBackgroundsLegacyLiveWorkingAndActive(t *testing.T) {
	dir := t.TempDir()
	note := writeNote(t, dir, "alpha.md", "# Alpha card\nAlpha preview\n")
	m, _ := newAgentTestModel(t, note)
	m.color = true
	m.Update(tea.WindowSizeMsg{Width: 120, Height: 30})
	openAgentKey(t, m)
	if m.agent == nil {
		t.Fatalf("agent panel did not open: %q", m.message)
	}
	defer m.stopAllAgentRuntimes()
	m.mode = ModeNormal
	recordID := m.agent.record.ID

	m.ws.AgentState.SetSessionStatus(recordID, agents.SessionRunning)
	view := m.View().Content
	assertCardLineStyle(t, view, "▶ Alpha card", statusCyanBg, statusNightFg, true)
	assertCardLineStyle(t, view, "Alpha preview", statusCyanBg, statusNightFg, true)

	m.ws.AgentState.SetSessionStatus(recordID, agents.SessionIdle)
	view = m.View().Content
	assertCardLineStyle(t, view, "▶ Alpha card", statusCyanBg, statusNightFg, true)
	assertCardLineStyle(t, view, "Alpha preview", statusCyanBg, statusNightFg, true)
}

func statusVaultBoardModel(t *testing.T, boardText string) (*Model, map[string]string) {
	t.Helper()
	dir := t.TempDir()
	if err := os.MkdirAll(filepath.Join(dir, ".obsidian"), 0o700); err != nil {
		t.Fatal(err)
	}
	board := writeNote(t, dir, "Board.md", boardText)
	notes := map[string]string{
		"Alpha.md": writeNote(t, dir, "Alpha.md", "# Alpha note\n"),
		"Beta.md":  writeNote(t, dir, "Beta.md", "# Beta note\n"),
	}
	ws := workspace.New()
	ws.AddVault("vault-1", dir)
	workspacePath := filepath.Join(dir, "workspace.json")
	if err := ws.Save(workspacePath); err != nil {
		t.Fatal(err)
	}
	m := newLegacyTestModelAt(t, workspacePath, Options{Paths: []string{board}})
	m.color = true
	m.Update(tea.WindowSizeMsg{Width: 120, Height: 40})
	return m, notes
}

func TestAgentStatusCardBackgroundsHostSessionStatesOnLinkedBoardCards(t *testing.T) {
	now := time.Date(2026, 12, 21, 12, 0, 0, 0, time.UTC)
	conflict := &sessions.Conflict{Path: "Alpha.md", DiskText: "disk", LocalText: "local", DetectedAt: now}
	type hostCase struct {
		name       string
		view       func(key, title, notePath string) sessions.SessionView
		seedLegacy bool
		bg         string
		titleFg    string
		bodyFg     string
	}
	base := func(key, title, notePath string) sessions.SessionView {
		return sessions.SessionView{Key: key, Title: title, NotePath: notePath, Provider: "codex", UpdatedAt: now}
	}
	cases := []hostCase{
		{
			name:    "no host session",
			view:    func(string, string, string) sessions.SessionView { return sessions.SessionView{} },
			bg:      statusNeutralBg,
			titleFg: statusPaperFg,
			bodyFg:  statusMistFg,
		},
		{
			name: "neutral non-live falls back to legacy finished",
			view: func(key, title, notePath string) sessions.SessionView {
				v := base(key, title, notePath)
				v.Activity = sessions.ActivityNeutral
				return v
			},
			seedLegacy: true,
			bg:         statusCompleteBg,
			titleFg:    statusNightFg,
			bodyFg:     statusNightFg,
		},
		{
			name: "neutral live is neutral even with legacy finished",
			view: func(key, title, notePath string) sessions.SessionView {
				v := base(key, title, notePath)
				v.Activity = sessions.ActivityNeutral
				v.AgentLive = true
				return v
			},
			seedLegacy: true,
			bg:         statusNeutralBg,
			titleFg:    statusPaperFg,
			bodyFg:     statusMistFg,
		},
		{
			name: "working overrides legacy finished",
			view: func(key, title, notePath string) sessions.SessionView {
				v := base(key, title, notePath)
				v.Activity = sessions.ActivityWorking
				v.AgentLive = true
				return v
			},
			seedLegacy: true,
			bg:         statusWorkingBg,
			titleFg:    statusNightFg,
			bodyFg:     statusNightFg,
		},
		{
			name: "waiting is needs input",
			view: func(key, title, notePath string) sessions.SessionView {
				v := base(key, title, notePath)
				v.Activity = sessions.ActivityWaiting
				v.AgentLive = true
				return v
			},
			seedLegacy: true,
			bg:         statusInputBg,
			titleFg:    statusNightFg,
			bodyFg:     statusNightFg,
		},
		{
			name: "error is coral",
			view: func(key, title, notePath string) sessions.SessionView {
				v := base(key, title, notePath)
				v.Activity = sessions.ActivityError
				return v
			},
			seedLegacy: true,
			bg:         statusErrorBg,
			titleFg:    statusNightFg,
			bodyFg:     statusNightFg,
		},
		{
			name: "completed is mango",
			view: func(key, title, notePath string) sessions.SessionView {
				v := base(key, title, notePath)
				v.Activity = sessions.ActivityCompleted
				return v
			},
			seedLegacy: true,
			bg:         statusCompleteBg,
			titleFg:    statusNightFg,
			bodyFg:     statusNightFg,
		},
		{
			name: "interrupted wins over working activity",
			view: func(key, title, notePath string) sessions.SessionView {
				v := base(key, title, notePath)
				v.Activity = sessions.ActivityWorking
				v.AgentLive = true
				v.Interrupted = true
				return v
			},
			seedLegacy: true,
			bg:         statusErrorBg,
			titleFg:    statusNightFg,
			bodyFg:     statusNightFg,
		},
		{
			name: "conflict is orange even while working",
			view: func(key, title, notePath string) sessions.SessionView {
				v := base(key, title, notePath)
				v.Activity = sessions.ActivityWorking
				v.AgentLive = true
				v.Conflict = conflict
				return v
			},
			seedLegacy: true,
			bg:         statusInputBg,
			titleFg:    statusNightFg,
			bodyFg:     statusNightFg,
		},
		{
			name: "conflict is needs input rather than provider error",
			view: func(key, title, notePath string) sessions.SessionView {
				v := base(key, title, notePath)
				v.Activity = sessions.ActivityError
				v.Conflict = conflict
				return v
			},
			seedLegacy: true,
			bg:         statusInputBg,
			titleFg:    statusNightFg,
			bodyFg:     statusNightFg,
		},
		{
			name: "unknown activity live is neutral",
			view: func(key, title, notePath string) sessions.SessionView {
				v := base(key, title, notePath)
				v.Activity = sessions.Activity("unrecognized")
				v.AgentLive = true
				return v
			},
			seedLegacy: true,
			bg:         statusNeutralBg,
			titleFg:    statusPaperFg,
			bodyFg:     statusMistFg,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			m, notes := statusVaultBoardModel(t, "---\nkanban-plugin: board\n---\n## Todo\n- [ ] [[Alpha]]\n  alpha unique detail\n- [ ] [[Beta]]\n  beta unique detail\n")
			board := markdown.ParseBoard(readFile(t, m.board.path))
			for _, item := range board.Columns[0].Cards {
				target := m.agentTargetForBoardItem(item)
				if tc.seedLegacy {
					record := m.ws.AgentState.NewSession(target, agents.ProviderCodex, "legacy-finished-"+target.Key(), item.Text)
					m.ws.AgentState.SetSessionStatus(record.ID, agents.SessionFinished)
				}
			}
			if tc.name != "no host session" {
				var views []sessions.SessionView
				for _, name := range []string{"Alpha", "Beta"} {
					view := tc.view("session-"+name, name, notes[name+".md"])
					views = append(views, view)
				}
				m.finishSessionPoll(sessionPollMsg{snapshot: sessions.Snapshot{Sessions: views}})
			}
			view := m.View().Content
			if !strings.Contains(ansi.Strip(view), "▶ [[Alpha]]") {
				t.Fatalf("selected linked card marker missing:\n%s", ansi.Strip(view))
			}
			if strings.Contains(ansi.Strip(view), "▶ [[Beta]]") {
				t.Fatalf("unselected linked card has selection marker:\n%s", ansi.Strip(view))
			}
			assertCardLineStyle(t, view, "[[Alpha]]", statusCyanBg, statusNightFg, true)
			assertCardLineStyle(t, view, "[[Beta]]", tc.bg, tc.titleFg, true)
			assertCardLineStyle(t, view, "alpha unique detail", statusCyanBg, statusNightFg, true)
			assertCardLineStyle(t, view, "beta unique detail", tc.bg, tc.bodyFg, false)
		})
	}
}

func TestAgentStatusCardBackgroundsHostSessionOverridesLegacyOnWorkspaceCards(t *testing.T) {
	now := time.Date(2026, 12, 21, 12, 0, 0, 0, time.UTC)
	dir := t.TempDir()
	alpha := writeNote(t, dir, "alpha.md", "# Alpha card\nAlpha preview\n")
	beta := writeNote(t, dir, "beta.md", "# Beta card\nBeta preview\n")
	m := newLegacyTestModel(t, Options{Paths: []string{alpha, beta}})
	m.color = true
	m.Update(tea.WindowSizeMsg{Width: 120, Height: 30})
	for _, card := range m.ws.Files {
		record := m.ws.AgentState.NewSession(agents.Target{CardID: card.ID}, agents.ProviderCodex, "legacy-finished-"+card.ID, "Finished")
		m.ws.AgentState.SetSessionStatus(record.ID, agents.SessionFinished)
	}
	alphaKey := sessions.NoteKey(canonicalPathForTest(t, alpha))
	betaKey := sessions.NoteKey(canonicalPathForTest(t, beta))
	m.finishSessionPoll(sessionPollMsg{snapshot: sessions.Snapshot{Sessions: []sessions.SessionView{
		{Key: alphaKey, Title: "Alpha card", NotePath: alpha, Provider: "codex", Activity: sessions.ActivityWaiting, AgentLive: true, UpdatedAt: now},
		{Key: betaKey, Title: "Beta card", NotePath: beta, Provider: "codex", Activity: sessions.ActivityNeutral, UpdatedAt: now},
	}}})
	view := m.View().Content
	if !strings.Contains(ansi.Strip(view), "▶ Alpha card") {
		t.Fatalf("selected workspace card marker missing:\n%s", ansi.Strip(view))
	}
	if strings.Contains(ansi.Strip(view), "▶ Beta card") {
		t.Fatalf("unselected workspace card has selection marker:\n%s", ansi.Strip(view))
	}
	// Selected Alpha always uses Cyan; its host waiting tone is hidden only
	// while selected, while unselected Beta keeps its finished Mango surface.
	assertCardLineStyle(t, view, "Alpha card", statusCyanBg, statusNightFg, true)
	assertCardLineStyle(t, view, "Alpha preview", statusCyanBg, statusNightFg, true)
	// Beta's host neutral non-live view has no cue, matching the indicator
	// fallback to the legacy finished record.
	assertCardLineStyle(t, view, "Beta card", statusCompleteBg, statusNightFg, true)
	assertCardLineStyle(t, view, "Beta preview", statusCompleteBg, statusNightFg, false)
}

func canonicalPathForTest(t *testing.T, path string) string {
	t.Helper()
	canonical, err := canonicalPath(path)
	if err != nil {
		t.Fatal(err)
	}
	return canonical
}

func TestAgentStatusCardBackgroundsInboxSessionCards(t *testing.T) {
	now := time.Date(2026, 12, 21, 12, 0, 0, 0, time.UTC)
	conflict := &sessions.Conflict{Path: "note.md", DiskText: "disk", LocalText: "local", DetectedAt: now}
	type inboxCase struct {
		name      string
		view      sessions.SessionView
		bg        string
		titleFg   string
		bodyFg    string
		wantLabel string
	}
	base := sessions.SessionView{Key: "session", Title: "Session card", NotePath: "note.md", Provider: "codex", UpdatedAt: now}
	cases := []inboxCase{
		{
			name: "neutral non-live",
			view: base,
			bg:   statusNeutralBg, titleFg: statusPaperFg, bodyFg: statusMistFg, wantLabel: "· neutral",
		},
		{
			name: "neutral live",
			view: func() sessions.SessionView {
				v := base
				v.Activity = sessions.ActivityNeutral
				v.AgentLive = true
				return v
			}(),
			bg: statusNeutralBg, titleFg: statusPaperFg, bodyFg: statusMistFg, wantLabel: "○ active",
		},
		{
			name: "unknown activity live",
			view: func() sessions.SessionView {
				v := base
				v.Activity = sessions.Activity("unknown")
				v.AgentLive = true
				return v
			}(),
			bg: statusNeutralBg, titleFg: statusPaperFg, bodyFg: statusMistFg, wantLabel: "○ active",
		},
		{
			name: "working",
			view: func() sessions.SessionView {
				v := base
				v.Activity = sessions.ActivityWorking
				v.AgentLive = true
				return v
			}(),
			bg: statusWorkingBg, titleFg: statusNightFg, bodyFg: statusNightFg, wantLabel: "● working",
		},
		{
			name: "waiting",
			view: func() sessions.SessionView {
				v := base
				v.Activity = sessions.ActivityWaiting
				v.AgentLive = true
				return v
			}(),
			bg: statusInputBg, titleFg: statusNightFg, bodyFg: statusNightFg, wantLabel: "◆ waiting for input",
		},
		{
			name: "error",
			view: func() sessions.SessionView { v := base; v.Activity = sessions.ActivityError; return v }(),
			bg:   statusErrorBg, titleFg: statusNightFg, bodyFg: statusNightFg, wantLabel: "! error",
		},
		{
			name: "completed",
			view: func() sessions.SessionView { v := base; v.Activity = sessions.ActivityCompleted; return v }(),
			bg:   statusCompleteBg, titleFg: statusNightFg, bodyFg: statusNightFg, wantLabel: "✓ completed",
		},
		{
			name: "interrupted wins over working",
			view: func() sessions.SessionView {
				v := base
				v.Activity = sessions.ActivityWorking
				v.AgentLive = true
				v.Interrupted = true
				return v
			}(),
			bg: statusErrorBg, titleFg: statusNightFg, bodyFg: statusNightFg, wantLabel: "! interrupted",
		},
		{
			name: "conflict is orange even while working",
			view: func() sessions.SessionView {
				v := base
				v.Activity = sessions.ActivityWorking
				v.AgentLive = true
				v.Conflict = conflict
				return v
			}(),
			bg: statusInputBg, titleFg: statusNightFg, bodyFg: statusNightFg, wantLabel: "! edit conflict",
		},
		{
			name: "conflict is needs input rather than provider error",
			view: func() sessions.SessionView {
				v := base
				v.Activity = sessions.ActivityError
				v.Conflict = conflict
				return v
			}(),
			bg: statusInputBg, titleFg: statusNightFg, bodyFg: statusNightFg, wantLabel: "! edit conflict",
		},
	}

	m := newLegacyTestModel(t, Options{Now: func() time.Time { return now }})
	m.color = true
	for _, tc := range cases {
		for _, selected := range []bool{true, false} {
			t.Run(tc.name+"/selected="+map[bool]string{true: "yes", false: "no"}[selected], func(t *testing.T) {
				view := tc.view
				tile := m.inboxSessionCardTile(&view, selected, 44)
				if len(tile) != inboxTileHeight {
					t.Fatalf("tile height = %d, want %d", len(tile), inboxTileHeight)
				}
				for index, line := range tile {
					if got := ansi.StringWidth(line); got != 44 {
						t.Errorf("tile line %d width = %d, want 44: %q", index, got, ansi.Strip(line))
					}
				}
				titleLine := tile[0]
				plainTitle := ansi.Strip(titleLine)
				if selected {
					if !strings.Contains(plainTitle, "▶ Session card") {
						t.Errorf("selected tile missing marker: %q", plainTitle)
					}
				} else if strings.Contains(plainTitle, "▶") {
					t.Errorf("unselected tile has selection marker: %q", plainTitle)
				}
				wantBg, wantTitleFg, wantBodyFg, wantBodyBold := tc.bg, tc.titleFg, tc.bodyFg, false
				if selected {
					wantBg, wantTitleFg, wantBodyFg, wantBodyBold = statusCyanBg, statusNightFg, statusNightFg, true
				}
				assertCardLineStyle(t, titleLine, "Session card", wantBg, wantTitleFg, true)
				statusLine := tile[1]
				if !strings.Contains(ansi.Strip(statusLine), tc.wantLabel) {
					t.Errorf("status line = %q, want label %q", ansi.Strip(statusLine), tc.wantLabel)
				}
				assertCardLineStyle(t, statusLine, tc.wantLabel, wantBg, wantBodyFg, wantBodyBold)
				// The blank canvas row stays on the Inbox canvas instead of
				// inheriting the card's status surface.
				if got := flightBackgroundOf(t, flightSegments(tile[len(tile)-1])[0].style); got != "48;2;16;20;38" {
					t.Errorf("canvas row background = %q, want Night canvas", got)
				}
			})
		}
	}
}

func TestAgentStatusCardBackgroundsInboxDashboardSelectedAndUnselected(t *testing.T) {
	now := time.Date(2026, 12, 21, 12, 0, 0, 0, time.UTC)
	m := newLegacyTestModel(t, Options{Now: func() time.Time { return now }})
	m.openInbox()
	m.width, m.height = 100, 30
	m.color = true
	m.finishSessionPoll(sessionPollMsg{snapshot: sessions.Snapshot{Sessions: []sessions.SessionView{
		{Key: "working", Title: "Running card", Activity: sessions.ActivityWorking, AgentLive: true, Provider: "codex", UpdatedAt: now},
		{Key: "waiting", Title: "Blocked card", Activity: sessions.ActivityWaiting, AgentLive: true, Provider: "codex", UpdatedAt: now.Add(-time.Second)},
		{Key: "error", Title: "Failed card", Activity: sessions.ActivityError, Provider: "codex", UpdatedAt: now.Add(-2 * time.Second)},
		{Key: "completed", Title: "Finished card", Activity: sessions.ActivityCompleted, Provider: "codex", UpdatedAt: now.Add(-3 * time.Second)},
	}}})
	view := m.View().Content
	if !strings.Contains(ansi.Strip(view), "▶ Running card") {
		t.Fatalf("selected Inbox session card missing marker:\n%s", ansi.Strip(view))
	}
	if strings.Contains(ansi.Strip(view), "▶ Blocked card") {
		t.Fatalf("unselected Inbox session card has selection marker:\n%s", ansi.Strip(view))
	}
	assertCardLineStyle(t, view, "Running card", statusCyanBg, statusNightFg, true)
	assertCardLineStyle(t, view, "Blocked card", statusInputBg, statusNightFg, true)
	assertCardLineStyle(t, view, "Failed card", statusErrorBg, statusNightFg, true)
	assertCardLineStyle(t, view, "Finished card", statusCompleteBg, statusNightFg, true)
}

func TestAgentStatusCardBackgroundsMoveSelectionRestoresPreviousStatus(t *testing.T) {
	now := time.Date(2026, 12, 21, 12, 0, 0, 0, time.UTC)
	dir := t.TempDir()
	if err := os.MkdirAll(filepath.Join(dir, ".obsidian"), 0o700); err != nil {
		t.Fatal(err)
	}
	board := writeNote(t, dir, "Board.md", "---\nkanban-plugin: board\n---\n## Todo\n- [ ] [[Alpha]]\n  alpha unique detail\n- [ ] [[Beta]]\n  beta unique detail\n")
	alpha := writeNote(t, dir, "Alpha.md", "# Alpha note\n")
	beta := writeNote(t, dir, "Beta.md", "# Beta note\n")
	ws := workspace.New()
	ws.AddVault("vault-1", dir)
	workspacePath := filepath.Join(dir, "workspace.json")
	if err := ws.Save(workspacePath); err != nil {
		t.Fatal(err)
	}
	m := newLegacyTestModelAt(t, workspacePath, Options{Paths: []string{board}})
	m.color = true
	m.Update(tea.WindowSizeMsg{Width: 120, Height: 40})
	alphaKey := sessions.NoteKey(canonicalPathForTest(t, alpha))
	betaKey := sessions.NoteKey(canonicalPathForTest(t, beta))
	m.finishSessionPoll(sessionPollMsg{snapshot: sessions.Snapshot{Sessions: []sessions.SessionView{
		{Key: alphaKey, Title: "Alpha", NotePath: alpha, Provider: "codex", Activity: sessions.ActivityWorking, AgentLive: true, UpdatedAt: now},
		{Key: betaKey, Title: "Beta", NotePath: beta, Provider: "codex", Activity: sessions.ActivityWaiting, AgentLive: true, UpdatedAt: now},
	}}})

	before := m.View().Content
	assertCardLineStyle(t, before, "▶ [[Alpha]]", statusCyanBg, statusNightFg, true)
	assertCardLineStyle(t, before, "[[Beta]]", statusInputBg, statusNightFg, true)

	press(m, tea.KeyPressMsg{Code: tea.KeyDown})
	after := m.View().Content
	assertCardLineStyle(t, after, "[[Alpha]]", statusWorkingBg, statusNightFg, true)
	assertCardLineStyle(t, after, "▶ [[Beta]]", statusCyanBg, statusNightFg, true)
}

func TestInboxCaptureSelectedCardUsesTurquoiseBoldEveryRow(t *testing.T) {
	now := time.Date(2026, 12, 21, 12, 0, 0, 0, time.UTC)
	dir := t.TempDir()
	note := writeNote(t, dir, "Fresh capture.md", "# Fresh capture\n")
	m := newLegacyTestModel(t, Options{Now: func() time.Time { return now }})
	m.color = true
	m.width, m.height = 100, 30
	m.ws.CommitCapture(capture.Request{
		Title:  "Fresh capture",
		Origin: "Terminal",
		Body:   "Preview line for the selected capture.",
	}, "Fresh capture", note, nil, nil, now)
	m.openInbox()
	view := m.View().Content
	assertCardLineStyle(t, view, "▶ Fresh capture", statusCyanBg, statusNightFg, true)
	assertCardLineStyle(t, view, "Preview line for the selected capture.", statusCyanBg, statusNightFg, true)
}

func TestAgentPickerSelectedRowUsesTurquoiseHighlight(t *testing.T) {
	m := &Model{width: 100, height: 30, color: true, mode: ModeAgentPicker}
	m.agentPicker = &agentPickerState{
		kind:   agentPickerProviders,
		rows:   []agentPickerRow{{ID: "claude", Title: "Claude", Detail: "unavailable", Enabled: false}, {ID: "codex", Title: "Codex", Detail: "available", Enabled: true}},
		cursor: 1,
	}
	view := m.View().Content
	selectedLine := flightLineContaining(t, view, "▶ 2  Codex")
	selectedStyle := flightStyleContaining(t, selectedLine, "▶ 2  Codex")
	if !strings.Contains(selectedStyle, flightCyanBg) || !strings.Contains(selectedStyle, flightNightFg) {
		t.Errorf("selected agent picker row is not Night on Cyan: style=%q", selectedStyle)
	}
	unselectedLine := flightLineContaining(t, view, "1  Claude")
	if strings.Contains(flightStyleContaining(t, unselectedLine, "1  Claude"), flightCyanBg) {
		t.Errorf("unselected agent picker row uses the selection surface: %q", unselectedLine)
	}
}

func TestAgentStatusCardBackgroundsNoColorPreservesTextAndMarkers(t *testing.T) {
	board := flightDeckBoard(t, "## Todo\n- [ ] Alpha task\n  alpha detail\n- [ ] Beta task\n  beta detail\n")
	m := newTestModel(t, Options{Paths: []string{board}})
	if m.color {
		t.Fatal("test model should start without color")
	}
	items := statusBoardItems(t, m)
	if len(items) != 2 {
		t.Fatalf("items = %d, want 2", len(items))
	}
	for _, item := range items {
		target := m.agentTargetForBoardItem(item)
		record := m.ws.AgentState.NewSession(target, agents.ProviderCodex, "conversation-"+target.Key(), item.Text)
		m.ws.AgentState.SetSessionStatus(record.ID, agents.SessionFinished)
	}
	for _, width := range []int{32, 120} {
		m.Update(tea.WindowSizeMsg{Width: width, Height: 24})
		view := m.View().Content
		if strings.Contains(view, "\x1b") {
			t.Errorf("width %d: NO_COLOR status board emitted ANSI: %q", width, view)
		}
		for _, want := range []string{"▶ Alpha task", "✓ Agent · Codex finished"} {
			if !strings.Contains(view, want) {
				t.Errorf("width %d: NO_COLOR status board missing %q:\n%s", width, want, view)
			}
		}
		if width == 120 && !strings.Contains(view, "Beta task") {
			t.Errorf("width 120: NO_COLOR status board missing unselected card:\n%s", view)
		}
		for _, line := range strings.Split(view, "\n") {
			if got := ansi.StringWidth(line); got > width {
				t.Errorf("width %d: NO_COLOR line width = %d > %d: %q", width, got, width, line)
			}
		}
	}

	inbox := newLegacyTestModel(t, Options{})
	inbox.color = false
	now := time.Date(2026, 12, 21, 12, 0, 0, 0, time.UTC)
	session := sessions.SessionView{Key: "finished", Title: "Finished card", Activity: sessions.ActivityCompleted, Provider: "codex", UpdatedAt: now}
	tile := inbox.inboxSessionCardTile(&session, true, 44)
	for _, line := range tile {
		if strings.Contains(line, "\x1b") {
			t.Errorf("NO_COLOR Inbox tile emitted ANSI: %q", line)
		}
		if got := ansi.StringWidth(line); got != 44 {
			t.Errorf("NO_COLOR Inbox tile width = %d, want 44: %q", got, line)
		}
	}
	plainTile := strings.Join(tile, "\n")
	if !strings.Contains(plainTile, "▶ Finished card") || !strings.Contains(plainTile, "✓ completed") {
		t.Errorf("NO_COLOR Inbox tile lost marker or glyph:\n%s", plainTile)
	}
}

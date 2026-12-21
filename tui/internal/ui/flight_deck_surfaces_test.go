package ui

import (
	"os"
	"strings"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"

	"crow/tui/internal/filing"
	"crow/tui/internal/linkage"
	"crow/tui/internal/sessions"
)

// TestFlightDeckCompactPathShortensLongLocations pins the safe shortening
// helper used by secondary surfaces. It must keep the parent folder and file
// name, never hide a URL, and leave short relative names alone.
func TestFlightDeckCompactPathShortensLongLocations(t *testing.T) {
	home := "/Users/ada"
	cases := []struct{ path, want string }{
		{"/Users/ada/Projects/tiny-tools/crow/Crow Kanban.md", "~/…/crow/Crow Kanban.md"},
		{"/Users/ada/Notes.md", "~/Notes.md"},
		{"/opt/shared/reports/2026/Annual.md", "…/2026/Annual.md"},
		{"inbox.sh", "inbox.sh"},
		{"https://example.test/alpha", "https://example.test/alpha"},
	}
	for _, test := range cases {
		if got := compactPath(test.path, home); got != test.want {
			t.Errorf("compactPath(%q) = %q, want %q", test.path, got, test.want)
		}
	}
}

// TestFlightDeckLinkageSurfacesAvailabilityLoopsAndSections keeps Linkage
// scannable: an explicit section heading, distinguishable available and
// unavailable rows, and an explicit loop marker instead of a bare count.
func TestFlightDeckLinkageSurfacesAvailabilityLoopsAndSections(t *testing.T) {
	m := newLegacyTestModel(t, Options{Clipboard: &fakeClipboard{}, NoColor: true})
	m.Update(tea.WindowSizeMsg{Width: 100, Height: 30})
	m.ws.LinkageEntries = []linkage.Entry{
		{
			ID:           "53BAE4F1-3F1A-446A-85B3-865CB83DA928",
			Reference:    linkage.Reference{PluginID: "url", Payload: map[string]string{"url": "https://example.test/a", "title": "Alpha article"}},
			LastCopiedAt: linkage.Time{Time: time.Unix(10, 0)},
			LinkedIDs:    []string{"B3B2C1D0-0000-0000-0000-000000000001"},
		},
		{
			ID:        "B3B2C1D0-0000-0000-0000-000000000001",
			Reference: linkage.Reference{PluginID: "finder", Payload: map[string]string{"path": "/nonexistent/missing.pdf", "title": "Missing file"}},
		},
	}
	press(m, tea.KeyPressMsg{Code: 'l', Mod: tea.ModCtrl})

	view := m.View().Content
	for _, want := range []string{
		"✦ Linkage history",
		"▶ Alpha article",
		"✓ available",
		"↔ 1 loop",
		"! unavailable",
	} {
		if !strings.Contains(view, want) {
			t.Errorf("Linkage view is missing %q:\n%s", want, view)
		}
	}
	if strings.Contains(view, "\x1b") {
		t.Fatalf("NO_COLOR Linkage view emitted ANSI styling:\n%q", view)
	}
}

// TestFlightDeckLinkageUsesSkyAndMintAccents pins the Flight Deck palette on
// the Linkage surface: Mint for available, Coral for unavailable, Sky for
// loops and Violet for section headings, while keeping textual markers.
func TestFlightDeckLinkageUsesSkyAndMintAccents(t *testing.T) {
	m := newLegacyTestModel(t, Options{Clipboard: &fakeClipboard{}})
	m.color = true
	m.Update(tea.WindowSizeMsg{Width: 100, Height: 30})
	m.ws.LinkageEntries = []linkage.Entry{
		{
			ID:        "53BAE4F1-3F1A-446A-85B3-865CB83DA928",
			Reference: linkage.Reference{PluginID: "url", Payload: map[string]string{"url": "https://example.test/a", "title": "Alpha article"}},
			LinkedIDs: []string{"B3B2C1D0-0000-0000-0000-000000000001"},
		},
		{
			ID:        "B3B2C1D0-0000-0000-0000-000000000001",
			Reference: linkage.Reference{PluginID: "finder", Payload: map[string]string{"path": "/nonexistent/missing.pdf", "title": "Missing file"}},
		},
	}
	press(m, tea.KeyPressMsg{Code: 'l', Mod: tea.ModCtrl})
	view := m.View().Content
	for _, want := range []string{
		"38;2;169;229;187", // Mint available
		"38;2;255;143;163", // Coral unavailable
		"38;2;142;184;255", // Sky loop
		"38;2;183;156;255", // Violet section heading
	} {
		if !strings.Contains(view, want) {
			t.Errorf("colored Linkage view is missing accent %q:\n%q", want, view)
		}
	}
}

// TestFlightDeckLinkageEmptyStateOffersTheNextAction keeps the empty Linkage
// screen friendly and actionable rather than a dead end.
func TestFlightDeckLinkageEmptyStateOffersTheNextAction(t *testing.T) {
	m := newLegacyTestModel(t, Options{Clipboard: &fakeClipboard{}, NoColor: true})
	press(m, tea.KeyPressMsg{Code: 'l', Mod: tea.ModCtrl})

	view := m.View().Content
	for _, want := range []string{"✦ No Linkage entries yet", "Press i"} {
		if !strings.Contains(view, want) {
			t.Errorf("empty Linkage view is missing %q:\n%s", want, view)
		}
	}
}

// TestFlightDeckLinkageFitsNarrowMonochromeOutput protects exact widths at the
// smallest supported terminal size.
func TestFlightDeckLinkageFitsNarrowMonochromeOutput(t *testing.T) {
	m := newLegacyTestModel(t, Options{Clipboard: &fakeClipboard{}, NoColor: true})
	m.Update(tea.WindowSizeMsg{Width: 32, Height: 14})
	m.ws.LinkageEntries = []linkage.Entry{{
		ID:        "53BAE4F1-3F1A-446A-85B3-865CB83DA928",
		Reference: linkage.Reference{PluginID: "url", Payload: map[string]string{"url": "https://example.test/alpha", "title": "A very long Alpha article title that should not leak"}},
	}}
	press(m, tea.KeyPressMsg{Code: 'l', Mod: tea.ModCtrl})

	view := m.View().Content
	if strings.Contains(view, "\x1b") {
		t.Fatalf("narrow NO_COLOR Linkage view emitted ANSI styling:\n%q", view)
	}
	for _, line := range strings.Split(view, "\n") {
		if got := ansi.StringWidth(line); got > 32 {
			t.Errorf("narrow Linkage line is %d cells wide: %q", got, line)
		}
	}
}

// TestFlightDeckRulesUsesSectionGrammarAndStatusRows distinguishes the
// configuration block, the selected rule, and the pending acknowledgment state
// without hiding any existing rule detail.
func TestFlightDeckRulesUsesSectionGrammarAndStatusRows(t *testing.T) {
	dir := t.TempDir()
	folder := dir + "/automation"
	writeUIScript(t, folder, "inbox.sh", "#!/bin/sh\n")
	writeUIRules(t, folder, uiScriptRule)
	t.Setenv("CROW_AUTOMATION_FOLDER", folder)
	model := uiRulesModel(t, dir, &uiScripts{})

	if !model.runAutomationAction("automation-rules") {
		t.Fatal("the rules and scripts action was not routed")
	}
	view := model.View().Content
	for _, want := range []string{
		"✦ Configured automations",
		"✦ Selected rule",
		"! disabled until acknowledged",
		"Inbox script",
		"inbox.sh",
	} {
		if !strings.Contains(view, want) {
			t.Errorf("rules view is missing %q:\n%s", want, view)
		}
	}
}

// TestFlightDeckBindingReviewUsesSectionGrammarAndStateIcons keeps the review
// rows scannable and marks the stale selector with an explicit status icon.
func TestFlightDeckBindingReviewUsesSectionGrammarAndStateIcons(t *testing.T) {
	before := "---\nkanban-plugin: board\n---\n## To do\n- [ ] Alpha\n## Done\n- [ ] Beta\n## Done\n- [ ] Gamma\n"
	model, board, _ := uiBindingModel(t, before)
	after := "---\nkanban-plugin: board\n---\n## To do\n- [ ] Alpha\n## Middle\n- [ ] Mid\n## Done\n- [ ] Beta\n## Done\n- [ ] Gamma\n"
	if err := os.WriteFile(board, []byte(after), 0o600); err != nil {
		t.Fatal(err)
	}
	if !model.runAutomationAction("automation-bindings") {
		t.Fatal("the binding review action was not routed")
	}
	view := model.View().Content
	for _, want := range []string{
		"✦ Bindings needing review",
		"! Build handoff · duplicate headings",
		"now resolves to",
	} {
		if !strings.Contains(view, want) {
			t.Errorf("binding review is missing %q:\n%s", want, view)
		}
	}
}

// TestFlightDeckSessionHistoryIsScannable gives the history list a section
// heading and distinguishes resumable from transcript-only entries.
func TestFlightDeckSessionHistoryIsScannable(t *testing.T) {
	m := newLegacyTestModel(t, Options{NoColor: true})
	view := sessions.SessionView{History: []sessions.Conversation{
		{Provider: "codex", StartedAt: time.Unix(10, 0), Restorable: true, ConversationID: "c1", TranscriptPath: "/tmp/one.jsonl", Note: "first"},
		{Provider: "pi", StartedAt: time.Unix(20, 0), Restorable: false, TranscriptPath: "/tmp/two.jsonl", Note: "second"},
	}}
	lines := m.renderSessionHistoryList(view, 60, 12)
	rendered := strings.Join(lines, "\n")
	for _, want := range []string{"✦ Previous conversations", "✓ resumable", "○ transcript only"} {
		if !strings.Contains(rendered, want) {
			t.Errorf("session history is missing %q:\n%s", want, rendered)
		}
	}
	for _, line := range lines {
		if got := ansi.StringWidth(line); got > 60 {
			t.Errorf("history line is %d cells wide: %q", got, line)
		}
	}
}

// TestFlightDeckSessionHeaderNamesItsSurface keeps the session header clearer
// while preserving the exact three-row geometry the pane layout depends on.
func TestFlightDeckSessionHeaderNamesItsSurface(t *testing.T) {
	dir := t.TempDir()
	note := writeNote(t, dir, "Alpha.md", "# Alpha\n")
	starter := &fakeAgentStarter{}
	_, client := uiSessionHost(t, dir, starter, sessions.Options{})
	m := newLegacyTestModel(t, Options{Paths: []string{note}, SessionHost: client, AgentExecutable: func(string) bool { return true }})
	m.Update(tea.WindowSizeMsg{Width: 120, Height: 30})
	press(m, tea.KeyPressMsg{Code: tea.KeySpace, Text: " "})
	press(m, tea.KeyPressMsg{Code: tea.KeySpace, Text: " "})
	if m.mode != ModeSession {
		t.Fatalf("session mode = %v message=%q", m.mode, m.message)
	}
	view, ok := m.currentSessionView()
	if !ok {
		t.Fatal("session view is unavailable")
	}
	wantRows := 3
	if m.message != "" {
		wantRows++
	}
	if got := m.sessionHeaderRows(view); got != wantRows {
		t.Fatalf("session header rows = %d, want the unchanged %d rows", got, wantRows)
	}
	if rendered := m.View().Content; !strings.Contains(rendered, "✦ Session · Alpha") {
		t.Errorf("session header is missing its section label:\n%s", rendered)
	}
}

// TestFlightDeckNoteCollisionUsesSectionGrammar keeps every safety option and
// separates the destination, incoming note and resolution choices.
func TestFlightDeckNoteCollisionUsesSectionGrammar(t *testing.T) {
	m := newLegacyTestModel(t, Options{NoColor: true})
	m.Update(tea.WindowSizeMsg{Width: 80, Height: 30})
	m.noteCollision = &noteCollisionState{collision: &filing.NoteCollisionError{
		SourcePath:      "/vault/Inbox/Note.md",
		DestinationPath: "/vault/Board/Note.md",
		ExistingContent: "---\ntitle: Note\n---\n# Note\n\nExisting body.\n",
		IncomingContent: "---\ntitle: Note\n---\n# Note\n\nIncoming body.\n",
	}}
	m.mode = ModeNoteCollision
	view := m.View().Content
	for _, want := range []string{
		"✦ Existing destination",
		"✦ Incoming note",
		"✦ Choose a resolution",
		"Replace",
		"Merge",
		"Create new",
		"Cancel",
	} {
		if !strings.Contains(view, want) {
			t.Errorf("note collision view is missing %q:\n%s", want, view)
		}
	}
}

// TestFlightDeckScriptHeaderUsesSectionGrammar names the script surface and
// keeps the existing revision, focus and terminal hints.
func TestFlightDeckScriptHeaderUsesSectionGrammar(t *testing.T) {
	dir := t.TempDir()
	folder := dir + "/automation"
	writeUIScript(t, folder, "inbox.sh", "#!/bin/sh\n")
	writeUIRules(t, folder, uiScriptRule)
	t.Setenv("CROW_AUTOMATION_FOLDER", folder)
	model := scriptSplitModel(t, dir, &uiScripts{}, &fakeAgentStarter{})
	openScriptSplit(t, model)
	view := model.View().Content
	for _, want := range []string{"✦ Script · inbox.sh", "not started", "ctrl+t", "ctrl+s"} {
		if !strings.Contains(view, want) {
			t.Errorf("script split view is missing %q:\n%s", want, view)
		}
	}
}

// TestFlightDeckAgentHeaderUsesSectionGrammar names the agent surface while
// preserving the status and joined labels other tests rely on.
func TestFlightDeckAgentHeaderUsesSectionGrammar(t *testing.T) {
	dir := t.TempDir()
	note := writeNote(t, dir, "Alpha.md", "# Alpha\n")
	m, _ := newAgentTestModel(t, note)
	openAgentKey(t, m)
	view := m.View().Content
	for _, want := range []string{"✦ Agent session", "Status:", "Joined:"} {
		if !strings.Contains(view, want) {
			t.Errorf("agent view is missing %q:\n%s", want, view)
		}
	}
}

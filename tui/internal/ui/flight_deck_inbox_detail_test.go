package ui

import (
	"path/filepath"
	"strings"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"

	"crow/tui/internal/capture"
	"crow/tui/internal/locks"
	"crow/tui/internal/workspace"
)

func mustContainInOrder(t *testing.T, text string, parts ...string) {
	t.Helper()
	position := 0
	for _, part := range parts {
		offset := strings.Index(text[position:], part)
		if offset < 0 {
			t.Fatalf("missing or out of order %q after offset %d:\n%s", part, position, text)
		}
		position += offset + len(part)
	}
}

func TestFlightDeckInboxDetailHierarchyAndMetadata(t *testing.T) {
	now := time.Date(2026, 12, 21, 9, 30, 0, 0, time.UTC)
	dir := t.TempDir()
	notePath := writeNote(t, dir, "Reading.md", "# Reading\n")
	m := newLegacyTestModel(t, Options{Now: func() time.Time { return now }})
	m.width, m.height = 100, 30
	item := m.ws.CommitCapture(capture.Request{
		Title:     "Reading",
		Origin:    "Alfred",
		RawLink:   "linkage://open?id=EXAMPLE-1",
		SourceURL: "https://example.test/article",
		Body:      "Captured body text",
	}, "Reading", notePath, nil, []capture.Attachment{{Name: "proof.png", Path: filepath.Join(dir, "proof.png")}}, now)
	for i := range m.ws.InboxItems {
		if m.ws.InboxItems[i].ID != item.ID {
			continue
		}
		m.ws.InboxItems[i].Copies = []capture.TransferRecord{{BoardPath: filepath.Join(dir, "Board.md"), ColumnTitle: "Done"}}
		m.ws.InboxItems[i].PendingTransfer = &capture.PendingTransfer{Kind: "move", BoardPath: filepath.Join(dir, "Board.md"), ColumnTitle: "Done"}
		item = m.ws.InboxItems[i]
	}
	m.openInboxDetail(item)
	m.color = true
	raw := m.View().Content
	plain := ansi.Strip(raw)
	mustContainInOrder(t, plain,
		"✦ Details",
		"Inbox: active",
		"Origin: Alfred",
		"Captured: 2026-12-21 09:30",
		"Linkage: linkage://open?id=EXAMPLE-1 (available)",
		"Source: https://example.test/article",
		"Note:",
		"(Crow-owned note)",
		"Copied: Board · Done",
		"! Pending transfer:",
		"Attachment 1: proof.png",
		"✦ Content",
		"# Reading",
		"Captured body text",
	)
	if !strings.Contains(raw, "38;2;183;156;255") {
		t.Fatalf("detail section headings lack the violet accent:\n%q", raw)
	}

	m.color = false
	mono := m.View().Content
	if strings.Contains(mono, "\x1b") {
		t.Fatalf("monochrome inbox detail emitted ANSI:\n%q", mono)
	}
	for _, want := range []string{
		"✦ Details",
		"✦ Content",
		"Inbox: active",
		"Origin: Alfred",
		"Source: https://example.test/article",
		"! Pending transfer:",
		"Captured body text",
	} {
		if !strings.Contains(mono, want) {
			t.Fatalf("monochrome inbox detail missing %q:\n%s", want, mono)
		}
	}

	m.width, m.height = 32, 14
	narrow := m.View().Content
	for _, line := range strings.Split(narrow, "\n") {
		if width := ansi.StringWidth(line); width > 32 {
			t.Fatalf("narrow inbox detail line width = %d > 32: %q", width, line)
		}
	}
	narrowPlain := ansi.Strip(narrow)
	for _, want := range []string{"✦ Details", "Inbox: active", "Origin: Alfred"} {
		if !strings.Contains(narrowPlain, want) {
			t.Fatalf("narrow inbox detail missing %q:\n%s", want, narrowPlain)
		}
	}
}

func TestFlightDeckDetailRecoveryAlertsAndLinks(t *testing.T) {
	m := &Model{width: 100, height: 30, color: true, mode: ModeDetail}
	m.detail = &detailState{
		kind:      "note",
		title:     "Locked note",
		path:      "/tmp/note.md",
		subtitle:  "Locked by Fixture",
		text:      "Body alpha\nBody beta\n",
		lock:      &locks.Lock{Owner: "Fixture agent", Updated: "today"},
		draft:     &workspace.Draft{DraftPath: "/tmp/draft.md"},
		sourceURL: "https://example.test/source",
		warnings:  []string{"front matter is malformed"},
		links: []linkView{
			{reference: "Alpha", status: "found", detail: "note.md"},
			{reference: "Beta", status: "ambiguous", detail: "two matches"},
			{reference: "Gamma", status: "missing", detail: "create target"},
		},
	}
	raw := m.View().Content
	plain := ansi.Strip(raw)
	mustContainInOrder(t, plain,
		"✦ Recovery",
		"Locked by Fixture agent",
		"Draft retained: /tmp/draft.md",
		"Warning: front matter is malformed",
		"✦ Details",
		"Source: https://example.test/source",
		"Links: 1 found · 1 ambiguous · 1 missing",
		"✓ [[Alpha]] → found",
		"◆ [[Beta]] → ambiguous",
		"! [[Gamma]] → missing",
		"✦ Content",
		"Body alpha",
	)
	for name, sequence := range map[string]string{
		"Violet heading": "38;2;183;156;255",
		"Mango warning":  "38;2;255;209;102",
		"Coral alert":    "38;2;255;143;163",
	} {
		if !strings.Contains(raw, sequence) {
			t.Fatalf("detail missing %s palette sequence %q:\n%q", name, sequence, raw)
		}
	}

	m.color = false
	mono := m.View().Content
	if strings.Contains(mono, "\x1b") {
		t.Fatalf("monochrome detail emitted ANSI:\n%q", mono)
	}
	for _, want := range []string{
		"✦ Recovery",
		"Locked by Fixture agent",
		"Draft retained: /tmp/draft.md",
		"Warning: front matter is malformed",
		"✦ Details",
		"Source: https://example.test/source",
		"✓ [[Alpha]] → found",
		"◆ [[Beta]] → ambiguous",
		"! [[Gamma]] → missing",
		"✦ Content",
		"Body alpha",
	} {
		if !strings.Contains(mono, want) {
			t.Fatalf("monochrome detail missing %q:\n%s", want, mono)
		}
	}

	m.width, m.height = 32, 14
	narrow := m.View().Content
	for _, line := range strings.Split(narrow, "\n") {
		if width := ansi.StringWidth(line); width > 32 {
			t.Fatalf("narrow detail line width = %d > 32: %q", width, line)
		}
	}
	narrowPlain := ansi.Strip(narrow)
	for _, want := range []string{"✦ Recovery", "Locked by Fixture agent", "✦ Content", "Body alpha"} {
		if !strings.Contains(narrowPlain, want) {
			t.Fatalf("narrow detail missing %q:\n%s", want, narrowPlain)
		}
	}
}

func TestFlightDeckInboxFiledSectionAndCardSymbols(t *testing.T) {
	now := time.Date(2026, 12, 21, 10, 0, 0, 0, time.UTC)
	m := newLegacyTestModel(t, Options{Now: func() time.Time { return now }})
	m.openInbox()
	m.width, m.height = 100, 30
	m.ws.CommitCapture(capture.Request{
		Title:     "Active capture",
		Origin:    "Alfred",
		SourceURL: "https://example.test/a",
		Body:      "Body preview",
	}, "Active capture", "", nil, nil, now)
	filed := m.ws.CommitCapture(capture.Request{
		Title:  "Filed capture",
		Origin: "CLI",
		Body:   "Filed body",
	}, "Filed capture", "", nil, nil, now.Add(-time.Hour))
	m.ws.MarkInboxFiled(filed.ID, "Board · Done", true, filepath.Join(t.TempDir(), "Board.md"), "", nil, "", "", now)
	m.color = true

	rows := m.inboxRows()
	if len(rows) == 0 || rows[0].item == nil {
		t.Fatalf("rows = %#v, want an active capture row", rows)
	}
	tile := m.inboxCardTile(rows[0], true, 100)
	if len(tile) != inboxTileHeight {
		t.Fatalf("inbox tile height = %d, want %d", len(tile), inboxTileHeight)
	}
	tilePlain := ansi.Strip(strings.Join(tile, "\n"))
	for _, want := range []string{"▶ Active capture", "› Alfred", "◆ captured", "› web source"} {
		if !strings.Contains(tilePlain, want) {
			t.Fatalf("active card tile missing %q:\n%s", want, tilePlain)
		}
	}

	press(m, tea.KeyPressMsg{Code: tea.KeyTab})
	if m.inboxTab != 1 || m.inboxCursor != 0 {
		t.Fatalf("tab=%d cursor=%d, want Filed 0", m.inboxTab, m.inboxCursor)
	}
	filedRaw := m.View().Content
	filedPlain := ansi.Strip(filedRaw)
	for _, want := range []string{"✓ Filed", "▶ Filed capture", "✓ filed: Board · Done"} {
		if !strings.Contains(filedPlain, want) {
			t.Fatalf("Filed view missing %q:\n%s", want, filedPlain)
		}
	}
	var filedHeading string
	for _, line := range strings.Split(filedRaw, "\n") {
		if strings.Contains(ansi.Strip(line), "✓ Filed") {
			filedHeading = line
			if ansi.StringWidth(line) != 100 {
				t.Fatalf("Filed heading width = %d, want 100: %q", ansi.StringWidth(line), ansi.Strip(line))
			}
			break
		}
	}
	if filedHeading == "" {
		t.Fatalf("Filed heading line not found:\n%s", filedRaw)
	}
	for name, sequence := range map[string]string{
		"Mint band": "48;2;169;229;187",
		"Night ink": "38;2;16;20;38",
	} {
		if !strings.Contains(filedHeading, sequence) {
			t.Fatalf("Filed heading lacks %s %q: %q", name, sequence, filedHeading)
		}
	}

	m.color = false
	filedMono := m.View().Content
	if strings.Contains(filedMono, "\x1b") {
		t.Fatalf("monochrome Filed view emitted ANSI:\n%q", filedMono)
	}
	for _, want := range []string{"✓ Filed", "▶ Filed capture", "✓ filed: Board · Done"} {
		if !strings.Contains(filedMono, want) {
			t.Fatalf("monochrome Filed view missing %q:\n%s", want, filedMono)
		}
	}

	m.width, m.height = 32, 14
	narrow := m.View().Content
	for _, line := range strings.Split(narrow, "\n") {
		if width := ansi.StringWidth(line); width > 32 {
			t.Fatalf("narrow Filed line width = %d > 32: %q", width, line)
		}
	}
	narrowPlain := ansi.Strip(narrow)
	for _, want := range []string{"✓ Filed", "Filed capture", "filed: Board"} {
		if !strings.Contains(narrowPlain, want) {
			t.Fatalf("narrow Filed view missing %q:\n%s", want, narrowPlain)
		}
	}

	empty := newLegacyTestModel(t, Options{})
	empty.openInbox()
	empty.width, empty.height = 100, 30
	emptyView := empty.View().Content
	for _, want := range []string{
		"● No active Inbox cards.",
		"◆ Working · No active agents",
		"! Needs attention · No sessions to review",
		"▤ Recent boards · No recent boards",
	} {
		if !strings.Contains(emptyView, want) {
			t.Fatalf("empty Inbox missing %q:\n%s", want, emptyView)
		}
	}
	press(empty, tea.KeyPressMsg{Code: tea.KeyTab})
	filedEmpty := empty.View().Content
	for _, want := range []string{"✓ No filed Inbox cards yet.", "File an active card"} {
		if !strings.Contains(filedEmpty, want) {
			t.Fatalf("empty Filed view missing %q:\n%s", want, filedEmpty)
		}
	}
}

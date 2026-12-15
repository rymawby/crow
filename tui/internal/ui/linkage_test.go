package ui

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"

	"crow/tui/internal/linkage"
)

type fakeClipboard struct {
	text     string
	writes   []string
	readErr  error
	writeErr error
}

func (f *fakeClipboard) ReadText() (string, error) { return f.text, f.readErr }
func (f *fakeClipboard) WriteText(text string) error {
	if f.writeErr != nil {
		return f.writeErr
	}
	f.writes = append(f.writes, text)
	f.text = text
	return nil
}

type fakeBookmarkResolver struct {
	path string
	err  error
	seen []string
}

func (f *fakeBookmarkResolver) ResolveBookmark(data string) (string, error) {
	f.seen = append(f.seen, data)
	return f.path, f.err
}

func linkageTestEntry(t *testing.T, id string, reference linkage.Reference) linkage.Entry {
	t.Helper()
	return linkage.Entry{ID: id, Reference: reference, LastCopiedAt: linkage.Time{Time: time.Unix(10, 0)}, LinkedIDs: []string{}}
}

func TestLinkageSearchFiltersAndCopyPreservesUUID(t *testing.T) {
	dir := t.TempDir()
	report := writeNote(t, dir, "Quarterly report.pdf", "pdf")
	other := writeNote(t, dir, "notes.md", "# notes")
	clipboard := &fakeClipboard{}
	m := newLegacyTestModel(t, Options{Clipboard: clipboard})
	m.ws.LinkageEntries = []linkage.Entry{
		linkageTestEntry(t, "53BAE4F1-3F1A-446A-85B3-865CB83DA928", linkage.Reference{PluginID: "finder", Payload: map[string]string{"path": report}}),
		linkageTestEntry(t, "B3B2C1D0-0000-0000-0000-000000000001", linkage.Reference{PluginID: "finder", Payload: map[string]string{"path": other}}),
	}
	press(m, tea.KeyPressMsg{Code: 'l', Mod: tea.ModCtrl})
	press(m, tea.KeyPressMsg{Code: '/', Text: "/"})
	typeText(m, "qtr")
	press(m, tea.KeyPressMsg{Code: tea.KeyEnter})
	if m.linkageFilter != "qtr" {
		t.Fatalf("filter = %q", m.linkageFilter)
	}
	if entries := m.linkageEntries(); len(entries) != 1 || entries[0].ID != m.ws.LinkageEntries[0].ID {
		t.Fatalf("search = %#v", entries)
	}
	if view := m.View().Content; !strings.Contains(view, "Quarterly") || strings.Contains(view, "notes.md") {
		t.Errorf("search view = %q", view)
	}
	press(m, tea.KeyPressMsg{Code: '1', Text: "1"})
	if len(clipboard.writes) != 1 || clipboard.writes[0] != "linkage://open?id=53BAE4F1-3F1A-446A-85B3-865CB83DA928" {
		t.Fatalf("clipboard writes = %v", clipboard.writes)
	}
	if len(m.ws.LinkageEntries) != 2 || m.ws.LinkageEntries[0].ID != "53BAE4F1-3F1A-446A-85B3-865CB83DA928" {
		t.Errorf("history = %#v", m.ws.LinkageEntries)
	}
	reloaded, err := os.ReadFile(m.workspacePath)
	if err != nil || !strings.Contains(string(reloaded), "53BAE4F1-3F1A-446A-85B3-865CB83DA928") {
		t.Errorf("saved workspace = %q, %v", reloaded, err)
	}
	if !strings.Contains(m.message, "Copied") {
		t.Errorf("message = %q", m.message)
	}
}

func TestLinkageChooserDisablesFinderOnlyActionsAndCopiesMarkdown(t *testing.T) {
	dir := t.TempDir()
	file := writeNote(t, dir, "Report [final].pdf", "pdf")
	clipboard := &fakeClipboard{}
	m := newLegacyTestModel(t, Options{Clipboard: clipboard})
	m.ws.LinkageEntries = []linkage.Entry{
		linkageTestEntry(t, "53BAE4F1-3F1A-446A-85B3-865CB83DA928", linkage.Reference{PluginID: "finder", Payload: map[string]string{"path": file}}),
		linkageTestEntry(t, "B3B2C1D0-0000-0000-0000-000000000001", linkage.Reference{PluginID: "url", Payload: map[string]string{"url": "https://example.test", "title": "Example"}}),
	}
	press(m, tea.KeyPressMsg{Code: 'l', Mod: tea.ModCtrl})
	press(m, tea.KeyPressMsg{Code: 'm', Text: "m"})
	if !selectActionById(t, m, "linkage-copy:"+string(linkage.ActionCopyFolder)) {
		t.Fatal("folder action missing")
	}
	if !m.actionMenu.items[m.actionMenu.cursor].Enabled {
		t.Error("folder action is disabled for a Finder entry")
	}
	if !selectActionById(t, m, "linkage-copy:"+string(linkage.ActionCopyMarkdown)) {
		t.Fatal("markdown action missing")
	}
	press(m, tea.KeyPressMsg{Code: tea.KeyEnter})
	want := "[Report \\[final\\].pdf](linkage://open?id=53BAE4F1-3F1A-446A-85B3-865CB83DA928)"
	if len(clipboard.writes) != 1 || clipboard.writes[0] != want {
		t.Errorf("clipboard = %v, want %q", clipboard.writes, want)
	}

	m.linkageCursor = 1
	m.openLinkageActions()
	if !selectActionById(t, m, "linkage-copy:"+string(linkage.ActionCopyFolder)) {
		t.Fatal("folder action missing")
	}
	if m.actionMenu.items[m.actionMenu.cursor].Enabled {
		t.Error("folder action is enabled for a URL entry")
	}
}

func TestLinkageLoopUsesClipboardAndUnionsBothEntries(t *testing.T) {
	clipboard := &fakeClipboard{text: "see [other](linkage://open?id=B3B2C1D0-0000-0000-0000-000000000001)"}
	m := newLegacyTestModel(t, Options{Clipboard: clipboard})
	m.ws.LinkageEntries = []linkage.Entry{
		linkageTestEntry(t, "53BAE4F1-3F1A-446A-85B3-865CB83DA928", linkage.Reference{PluginID: "url", Payload: map[string]string{"url": "https://a.test"}}),
		linkageTestEntry(t, "B3B2C1D0-0000-0000-0000-000000000001", linkage.Reference{PluginID: "url", Payload: map[string]string{"url": "https://b.test"}}),
	}
	press(m, tea.KeyPressMsg{Code: 'l', Mod: tea.ModCtrl})
	press(m, tea.KeyPressMsg{Code: '5', Text: "5"})
	if len(m.ws.LinkageEntries[0].LinkedIDs) != 1 || m.ws.LinkageEntries[0].LinkedIDs[0] != "B3B2C1D0-0000-0000-0000-000000000001" ||
		len(m.ws.LinkageEntries[1].LinkedIDs) != 1 || m.ws.LinkageEntries[1].LinkedIDs[0] != "53BAE4F1-3F1A-446A-85B3-865CB83DA928" {
		t.Errorf("loops = %#v", m.ws.LinkageEntries)
	}
	if !strings.Contains(m.message, "Looped") {
		t.Errorf("message = %q", m.message)
	}
}

func TestLinkageSendToInboxIsAStableCapture(t *testing.T) {
	clipboard := &fakeClipboard{}
	m := newLegacyTestModel(t, Options{Clipboard: clipboard, StagingRoot: t.TempDir()})
	m.ws.LinkageEntries = []linkage.Entry{
		linkageTestEntry(t, "53BAE4F1-3F1A-446A-85B3-865CB83DA928", linkage.Reference{PluginID: "url", Payload: map[string]string{"url": "https://example.test/a", "title": "Example Article"}}),
	}
	press(m, tea.KeyPressMsg{Code: 'l', Mod: tea.ModCtrl})
	press(m, tea.KeyPressMsg{Code: 's', Text: "s"})
	active := m.ws.ActiveInbox()
	if len(active) != 1 {
		t.Fatalf("inbox = %#v", active)
	}
	item := active[0]
	if item.Title != "Example" && item.Title != "Example Article" {
		t.Errorf("title = %q", item.Title)
	}
	if item.Origin != "Linkage" || item.RawLink != "linkage://open?id=53BAE4F1-3F1A-446A-85B3-865CB83DA928" ||
		item.RequestID != "linkage-53BAE4F1-3F1A-446A-85B3-865CB83DA928" || !item.ReferenceAvailable {
		t.Errorf("item = %#v", item)
	}
	press(m, tea.KeyPressMsg{Code: 's', Text: "s"})
	if len(m.ws.ActiveInbox()) != 1 {
		t.Errorf("a repeated Send to Inbox duplicated the card: %#v", m.ws.ActiveInbox())
	}
}

func TestLinkageRelinkKeepsUUIDAndClearsStaleBookmark(t *testing.T) {
	dir := t.TempDir()
	current := writeNote(t, dir, "current.md", "# current")
	m := newLegacyTestModel(t, Options{Clipboard: &fakeClipboard{}})
	m.ws.LinkageEntries = []linkage.Entry{
		linkageTestEntry(t, "53BAE4F1-3F1A-446A-85B3-865CB83DA928", linkage.Reference{PluginID: "finder", Payload: map[string]string{
			"path":     filepath.Join(dir, "gone.md"),
			"bookmark": "Ym9va21hcms=",
		}}),
	}
	press(m, tea.KeyPressMsg{Code: 'l', Mod: tea.ModCtrl})
	press(m, tea.KeyPressMsg{Code: 'm', Text: "m"})
	if !selectActionById(t, m, "linkage-relink") {
		t.Fatal("relink action missing")
	}
	press(m, tea.KeyPressMsg{Code: tea.KeyEnter})
	if m.mode != ModePrompt || m.prompt == nil || m.prompt.pendingID == "" {
		t.Fatalf("relink prompt = %#v", m.prompt)
	}
	typeText(m, current)
	press(m, tea.KeyPressMsg{Code: tea.KeyEnter})
	entry := m.ws.LinkageEntries[0]
	if entry.ID != "53BAE4F1-3F1A-446A-85B3-865CB83DA928" {
		t.Errorf("uuid = %q", entry.ID)
	}
	if entry.Reference.Payload["bookmark"] != "" {
		t.Errorf("stale bookmark retained: %#v", entry.Reference.Payload)
	}
	canonical, _ := canonicalPath(current)
	if entry.Reference.Payload["path"] != canonical {
		t.Errorf("path = %q, want %q", entry.Reference.Payload["path"], canonical)
	}
	if !strings.Contains(m.message, "Relinked") {
		t.Errorf("message = %q", m.message)
	}
}

func TestLinkageOpenUsesBookmarkResolverAndReportsMissingReasons(t *testing.T) {
	dir := t.TempDir()
	moved := writeNote(t, dir, "moved.pdf", "pdf")
	opener := &uiFakeOpener{}
	resolver := &fakeBookmarkResolver{path: moved}
	m := newLegacyTestModel(t, Options{Opener: opener, Bookmarks: resolver, Clipboard: &fakeClipboard{}})
	m.ws.LinkageEntries = []linkage.Entry{
		linkageTestEntry(t, "53BAE4F1-3F1A-446A-85B3-865CB83DA928", linkage.Reference{PluginID: "finder", Payload: map[string]string{
			"path":     filepath.Join(dir, "old.pdf"),
			"bookmark": "Ym9va21hcms=",
		}}),
	}
	press(m, tea.KeyPressMsg{Code: 'l', Mod: tea.ModCtrl})
	press(m, tea.KeyPressMsg{Code: tea.KeyEnter})
	if len(opener.calls) != 1 || opener.calls[0] != "path:"+moved {
		t.Errorf("opener calls = %v", opener.calls)
	}
	if len(resolver.seen) != 1 {
		t.Errorf("resolver calls = %v", resolver.seen)
	}

	missing := newLegacyTestModel(t, Options{Opener: &uiFakeOpener{}, Clipboard: &fakeClipboard{}})
	missing.ws.LinkageEntries = []linkage.Entry{
		linkageTestEntry(t, "B3B2C1D0-0000-0000-0000-000000000002", linkage.Reference{PluginID: "finder", Payload: map[string]string{"path": filepath.Join(dir, "gone.pdf")}}),
	}
	press(missing, tea.KeyPressMsg{Code: 'l', Mod: tea.ModCtrl})
	press(missing, tea.KeyPressMsg{Code: tea.KeyEnter})
	if !strings.Contains(strings.ToLower(missing.message), "relink") {
		t.Errorf("missing message = %q, want actionable relink guidance", missing.message)
	}
}

func TestLinkageCanStartDirectlyAndEscapeClearsSearch(t *testing.T) {
	t.Setenv("CROW_START_SCREEN", "linkage")
	m := newLegacyTestModel(t, Options{Clipboard: &fakeClipboard{}})
	if m.screen != ScreenLinkage {
		t.Fatalf("start screen = %v, want Linkage", m.screen)
	}
	m.ws.LinkageEntries = []linkage.Entry{
		linkageTestEntry(t, "53BAE4F1-3F1A-446A-85B3-865CB83DA928", linkage.Reference{PluginID: "url", Payload: map[string]string{"url": "https://a.test", "title": "Alpha"}}),
		linkageTestEntry(t, "B3B2C1D0-0000-0000-0000-000000000001", linkage.Reference{PluginID: "url", Payload: map[string]string{"url": "https://b.test", "title": "Beta"}}),
	}
	m.linkageFilter = "alpha"
	press(m, tea.KeyPressMsg{Code: tea.KeyEscape})
	if m.linkageFilter != "" || m.screen != ScreenLinkage {
		t.Fatalf("escape: filter=%q screen=%v", m.linkageFilter, m.screen)
	}
	press(m, tea.KeyPressMsg{Code: tea.KeyEscape})
	if m.screen != ScreenWorkspace {
		t.Errorf("second escape screen = %v", m.screen)
	}
}

func TestLinkageHistoryShowsPreservedHotkeyPreferences(t *testing.T) {
	m := newLegacyTestModel(t, Options{Clipboard: &fakeClipboard{}})
	launch := true
	m.ws.LinkageActionHotkey = &linkage.Hotkey{KeyCode: 8, ModifierFlagsRaw: 1<<17 | 1<<20}
	m.ws.LinkageHistoryHotkey = &linkage.Hotkey{KeyCode: 0x25, ModifierFlagsRaw: 1<<17 | 1<<20}
	m.ws.LinkageLaunchAtLogin = &launch
	press(m, tea.KeyPressMsg{Code: 'l', Mod: tea.ModCtrl})
	view := m.View().Content
	for _, want := range []string{"capture ⇧⌘C", "history ⇧⌘L", "launch at login"} {
		if !strings.Contains(view, want) {
			t.Errorf("view missing %q: %q", want, view)
		}
	}
}

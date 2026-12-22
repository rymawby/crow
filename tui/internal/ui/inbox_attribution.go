package ui

import (
	"path/filepath"
	"sort"
	"strings"
	"time"

	tea "charm.land/bubbletea/v2"

	"crow/tui/internal/capture"
	"crow/tui/internal/display"
	"crow/tui/internal/inboxattr"
	"crow/tui/internal/sessions"
)

// inboxAttributionRefreshInterval bounds how often periodic observation
// re-reads every linked note and originating board. Explicit refresh and detail
// opens are not throttled, and newly observed sources are loaded immediately.
const inboxAttributionRefreshInterval = 5 * time.Second

// inboxAttributionSource is the identity of one bounded attribution lookup.
// It contains only paths already recorded on an Inbox item, a session view or
// explicitly authorized by the workspace.
type inboxAttributionSource struct {
	NotePath          string
	RecordedBoardPath string
	AuthorizedBoards  string
}

func (s inboxAttributionSource) source() inboxattr.Source {
	return inboxattr.Source{
		NotePath:             s.NotePath,
		RecordedBoardPath:    s.RecordedBoardPath,
		AuthorizedBoardPaths: decodeInboxBoardPaths(s.AuthorizedBoards),
	}
}

func encodeInboxBoardPaths(paths []string) string {
	seen := map[string]bool{}
	normalized := make([]string, 0, len(paths))
	for _, raw := range paths {
		path := strings.TrimSpace(raw)
		if path == "" {
			continue
		}
		path = filepath.Clean(path)
		if seen[path] {
			continue
		}
		seen[path] = true
		normalized = append(normalized, path)
	}
	sort.Strings(normalized)
	return strings.Join(normalized, "\x00")
}

func decodeInboxBoardPaths(encoded string) []string {
	if encoded == "" {
		return nil
	}
	return strings.Split(encoded, "\x00")
}

// inboxAuthorizedBoardPaths lists boards the workspace explicitly records.
// Recent boards are a navigation convenience and never authorize a path by
// themselves.
func (m *Model) inboxAuthorizedBoardPaths() []string {
	var paths []string
	add := func(path string) {
		if strings.TrimSpace(path) != "" {
			paths = append(paths, path)
		}
	}
	add(m.ws.CurrentBoardPath)
	for _, board := range m.ws.OpenBoards {
		add(board.Path)
	}
	for _, view := range m.ws.StandaloneViews {
		add(view.BoardPath)
	}
	for _, file := range m.ws.Files {
		add(file.Path)
	}
	return paths
}

func (m *Model) newInboxAttributionSource(notePath, recordedBoardPath string) inboxAttributionSource {
	return inboxAttributionSource{
		NotePath:          strings.TrimSpace(notePath),
		RecordedBoardPath: strings.TrimSpace(recordedBoardPath),
		AuthorizedBoards:  encodeInboxBoardPaths(m.inboxAuthorizedBoardPaths()),
	}
}

func (m *Model) captureAttributionSource(item capture.Item) inboxAttributionSource {
	return m.newInboxAttributionSource(item.NotePath, "")
}

func (m *Model) sessionAttributionSource(view *sessions.SessionView) inboxAttributionSource {
	if view == nil {
		return inboxAttributionSource{}
	}
	return m.newInboxAttributionSource(view.NotePath, view.BoardPath)
}

type inboxAttributionMsg struct {
	generation int
	partial    bool
	results    map[inboxAttributionSource]inboxattr.Context
}

func (m *Model) inboxAttributionSources() []inboxAttributionSource {
	seen := map[inboxAttributionSource]bool{}
	var sources []inboxAttributionSource
	add := func(source inboxAttributionSource) {
		if seen[source] {
			return
		}
		seen[source] = true
		sources = append(sources, source)
	}
	for _, item := range m.ws.InboxItems {
		add(m.captureAttributionSource(item))
	}
	if m.sessionSnapshot != nil {
		for index := range m.sessionSnapshot.Sessions {
			add(m.sessionAttributionSource(&m.sessionSnapshot.Sessions[index]))
		}
	}
	sort.Slice(sources, func(i, j int) bool {
		if sources[i].NotePath != sources[j].NotePath {
			return sources[i].NotePath < sources[j].NotePath
		}
		if sources[i].RecordedBoardPath != sources[j].RecordedBoardPath {
			return sources[i].RecordedBoardPath < sources[j].RecordedBoardPath
		}
		return sources[i].AuthorizedBoards < sources[j].AuthorizedBoards
	})
	return sources
}

func (m *Model) loadInboxAttribution(sources []inboxAttributionSource) map[inboxAttributionSource]inboxattr.Context {
	return loadInboxAttributionWith(m.inboxAttrRead, sources)
}

func loadInboxAttributionWith(read func(string) (string, error), sources []inboxAttributionSource) map[inboxAttributionSource]inboxattr.Context {
	loader := inboxattr.NewLoaderWithRead(read)
	results := make(map[inboxAttributionSource]inboxattr.Context, len(sources))
	for _, source := range sources {
		results[source] = loader.Resolve(source.source())
	}
	return results
}

// refreshInboxAttribution marks attribution stale. It never reads files on the
// UI goroutine; callers schedule inboxAttributionCmd() as a tea.Cmd.
func (m *Model) refreshInboxAttribution() {
	m.inboxAttrGeneration++
	m.inboxAttrDirty = true
}

func (m *Model) refreshInboxAttributionCmd() tea.Cmd {
	m.refreshInboxAttribution()
	return m.inboxAttributionCmd()
}

// ensureInboxAttribution marks newly observed source identities for a bounded
// asynchronous lookup. It never reads files on the UI goroutine; unchanged
// periodic polls do not mark or re-read existing sources.
func (m *Model) ensureInboxAttribution() {
	for _, source := range m.inboxAttributionSources() {
		if _, ok := m.inboxAttr[source]; !ok {
			m.inboxAttrEnsurePending = true
			return
		}
	}
}

// refreshCaptureAttribution reads one capture's linked note/origin when its
// detail opens and keeps the tile cache aligned with the detail. It is one
// bounded source read, not a multi-item pass.
func (m *Model) refreshCaptureAttribution(item capture.Item) inboxattr.Context {
	source := m.captureAttributionSource(item)
	context := inboxattr.NewLoaderWithRead(m.inboxAttrRead).Resolve(source.source())
	if m.inboxAttr == nil {
		m.inboxAttr = map[inboxAttributionSource]inboxattr.Context{}
	}
	m.inboxAttr[source] = context
	// A fresh detail read supersedes any older asynchronous attribution pass.
	m.inboxAttrGeneration++
	return context
}

// inboxAttributionCmd schedules attribution work off the UI goroutine.
// Explicit stale sources or newly observed sources start immediately; ordinary
// ticks are throttled to inboxAttributionRefreshInterval and single-flight.
func (m *Model) inboxAttributionCmd() tea.Cmd {
	if m.inboxAttrScanning {
		return nil
	}
	if m.inboxAttrDirty {
		return m.startInboxAttributionFull()
	}
	if m.inboxAttrEnsurePending {
		return m.startInboxAttributionMissing()
	}
	if !m.inboxAttrLastScan.IsZero() && m.now().Sub(m.inboxAttrLastScan) < inboxAttributionRefreshInterval {
		return nil
	}
	return m.startInboxAttributionFull()
}

func (m *Model) startInboxAttributionFull() tea.Cmd {
	sources := m.inboxAttributionSources()
	if len(sources) == 0 {
		m.inboxAttr = map[inboxAttributionSource]inboxattr.Context{}
		m.inboxAttrDirty = false
		m.inboxAttrEnsurePending = false
		return nil
	}
	m.inboxAttrDirty = false
	m.inboxAttrEnsurePending = false
	m.inboxAttrScanning = true
	m.inboxAttrLastScan = m.now()
	generation := m.inboxAttrGeneration
	read := m.inboxAttrRead
	return func() tea.Msg {
		return inboxAttributionMsg{generation: generation, results: loadInboxAttributionWith(read, sources)}
	}
}

func (m *Model) startInboxAttributionMissing() tea.Cmd {
	var missing []inboxAttributionSource
	for _, source := range m.inboxAttributionSources() {
		if _, ok := m.inboxAttr[source]; !ok {
			missing = append(missing, source)
		}
	}
	if len(missing) == 0 {
		m.inboxAttrEnsurePending = false
		return nil
	}
	m.inboxAttrEnsurePending = false
	m.inboxAttrScanning = true
	m.inboxAttrLastScan = m.now()
	generation := m.inboxAttrGeneration
	read := m.inboxAttrRead
	return func() tea.Msg {
		return inboxAttributionMsg{generation: generation, partial: true, results: loadInboxAttributionWith(read, missing)}
	}
}

func (m *Model) finishInboxAttribution(msg inboxAttributionMsg) tea.Cmd {
	m.inboxAttrScanning = false
	if msg.generation != m.inboxAttrGeneration {
		if m.inboxAttrDirty {
			return m.startInboxAttributionFull()
		}
		if m.inboxAttrEnsurePending {
			return m.startInboxAttributionMissing()
		}
		return nil
	}
	if msg.partial {
		if m.inboxAttr == nil {
			m.inboxAttr = map[inboxAttributionSource]inboxattr.Context{}
		}
		for source, context := range msg.results {
			m.inboxAttr[source] = context
		}
	} else {
		m.inboxAttr = msg.results
	}
	m.updateInboxDetailAttribution()
	if m.inboxAttrDirty {
		return m.startInboxAttributionFull()
	}
	if m.inboxAttrEnsurePending {
		return m.startInboxAttributionMissing()
	}
	return nil
}

func (m *Model) inboxCaptureAttribution(item capture.Item) inboxattr.Context {
	if context, ok := m.inboxAttr[m.captureAttributionSource(item)]; ok {
		return context
	}
	return inboxattr.Context{}
}

func (m *Model) inboxSessionAttribution(view *sessions.SessionView) inboxattr.Context {
	if context, ok := m.inboxAttr[m.sessionAttributionSource(view)]; ok {
		return context
	}
	return inboxattr.Context{}
}

func inboxAttributionLabel(context inboxattr.Context) string {
	return display.SanitizeLine(context.Label())
}

func (m *Model) updateInboxDetailAttribution() {
	if m.detail == nil || m.detail.kind != "inbox" || m.detail.inboxItem == nil {
		return
	}
	scroll := m.detail.scroll
	m.detail.text = inboxDetailText(*m.detail.inboxItem, m.inboxCaptureAttribution(*m.detail.inboxItem))
	m.detail.scroll = scroll
}

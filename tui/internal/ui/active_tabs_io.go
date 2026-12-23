package ui

import (
	"os"

	"crow/tui/internal/safeio"
	"crow/tui/internal/sessions"
)

// activeTabIOHooks are the filesystem and session-host boundaries used by the
// active-tab projection and activation paths. Production uses the defaults;
// tests inject deterministic blocking or failure points without touching real
// notes or running a real host.
type activeTabIOHooks struct {
	readBoard      func(string) (safeio.Snapshot, error)
	stat           func(string) (os.FileInfo, error)
	canonical      func(string) (string, error)
	sessionDo      func(*sessions.Client, sessions.Request) (sessions.Response, error)
	attachExisting func(string) (*sessions.Client, bool)
}

func (m *Model) activeTabHooks() activeTabIOHooks {
	hooks := m.activeTabIO
	if hooks.readBoard == nil {
		hooks.readBoard = safeio.Read
	}
	if hooks.stat == nil {
		hooks.stat = os.Stat
	}
	if hooks.canonical == nil {
		hooks.canonical = canonicalPath
	}
	if hooks.sessionDo == nil {
		hooks.sessionDo = func(client *sessions.Client, req sessions.Request) (sessions.Response, error) {
			return client.Do(req)
		}
	}
	if hooks.attachExisting == nil {
		hooks.attachExisting = sessions.AttachExisting
	}
	return hooks
}

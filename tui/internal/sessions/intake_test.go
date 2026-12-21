package sessions

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"crow/tui/internal/agents"
)

type failOnceStarter struct {
	inner   *testStarter
	mu      sync.Mutex
	started int
}

func (s *failOnceStarter) Start(launch agents.Launch) (agents.Process, error) {
	s.mu.Lock()
	s.started++
	if s.started == 1 {
		s.mu.Unlock()
		return nil, errors.New("provider start refused")
	}
	s.mu.Unlock()
	return s.inner.Start(launch)
}

func (s *failOnceStarter) attempts() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.started
}

func findSessionView(t *testing.T, snap Snapshot, key string) SessionView {
	t.Helper()
	for _, view := range snap.Sessions {
		if view.Key == key {
			return view
		}
	}
	t.Fatalf("session %q not found in %+v", key, snap.Sessions)
	return SessionView{}
}

func TestProvisionalAgentSessionIsAgentOnlyAndDeliversInitialPromptOnce(t *testing.T) {
	server, starter, _, dir := testHost(t)
	board := filepath.Join(dir, "Board.md")
	key := "provisional:test-1"
	prompt := "Investigate why the login button does nothing"

	response := server.Handle(Request{
		Op:            "open-provisional-agent",
		Key:           key,
		InitialPrompt: prompt,
		Title:         "Login button",
		BoardPath:     board,
		CardKey:       "board:" + board + "#7",
		ColumnKey:     "board:" + board + "#3",
		BoardColumn:   2,
		WorkingFolder: dir,
		Project:       "PopScreen",
		Provider:      agents.ProviderCodex,
	})
	if response.Error != "" {
		t.Fatal(response.Error)
	}
	if starter.count() != 1 {
		t.Fatalf("provisional session started %d processes, want only one agent and no editor", starter.count())
	}
	launch := starter.launch(0)
	if launch.Executable == "nvim" || launch.Dir != dir {
		t.Fatalf("provisional launch = %+v", launch)
	}
	for _, want := range []string{
		"CROW_SESSION_KEY=" + key,
		"CROW_BOARD_PATH=" + board,
		"CROW_CARD_KEY=board:" + board + "#7",
		"CROW_COLUMN_KEY=board:" + board + "#3",
		"CROW_BOARD_COLUMN=2",
		"CROW_WORKSPACE_PATH=" + filepath.Join(dir, "workspace.json"),
		"CROW_AGENT_SKILL=crow-board",
	} {
		if !hasEnv(launch.Env, want) {
			t.Errorf("provisional agent environment missing %q", want)
		}
	}
	view := findSessionView(t, response.Snapshot, key)
	if view.Mode != ModeAgent || view.Focus != PaneAgent || view.EditorLive || !view.AgentLive {
		t.Fatalf("provisional view = %+v, want agent-only live agent", view)
	}
	if view.NotePath != "" || view.Kind != SessionKindProvisional {
		t.Fatalf("provisional identity = %+v", view)
	}
	if view.Intake == nil {
		t.Fatal("provisional session lacks intake state")
	}
	if view.Intake.ProvisionalKey != key || view.Intake.InitialPrompt != prompt ||
		view.Intake.PromptState != PromptPending || view.Intake.PromptAttempts != 0 {
		t.Fatalf("initial intake = %+v", view.Intake)
	}
	if view.BoardPath != board || view.CardKey != "board:"+board+"#7" ||
		view.ColumnKey != "board:"+board+"#3" || view.BoardColumn != 2 ||
		view.Title != "Login button" || view.Project != "PopScreen" {
		t.Fatalf("board/card context not retained: %+v", view)
	}

	// Retrying the same open before readiness must not start a second provider
	// or duplicate the initial prompt.
	retry := server.Handle(Request{
		Op: "open-provisional-agent", Key: key, InitialPrompt: prompt,
		BoardPath: board, WorkingFolder: dir, Provider: agents.ProviderCodex,
	})
	if retry.Error != "" || starter.count() != 1 {
		t.Fatalf("idempotent open started another process: err=%q starts=%d", retry.Error, starter.count())
	}
	proc := starter.proc(0)
	if got := proc.Written(); got != "" {
		t.Fatalf("prompt was written before provider readiness: %q", got)
	}

	proc.Feed("\x1b[?2004h")
	eventually(t, func() bool {
		v := findSessionView(t, server.Handle(Request{Op: "snapshot"}).Snapshot, key)
		return v.Intake != nil && v.Intake.PromptState == PromptDelivered
	}, "initial prompt was not delivered after readiness")
	wantWrite := "\x1b[200~" + prompt + "\x1b[201~\r"
	if got := proc.Written(); got != wantWrite {
		t.Fatalf("initial prompt write = %q, want %q", got, wantWrite)
	}
	view = findSessionView(t, server.Handle(Request{Op: "snapshot"}).Snapshot, key)
	if view.Intake.PromptAttempts != 1 || view.Intake.PromptDeliveredAt.IsZero() ||
		view.Intake.PromptError != "" || view.Intake.Associated {
		t.Fatalf("delivered intake = %+v", view.Intake)
	}

	// Repeated snapshots and repeated open requests never replay the turn.
	for index := 0; index < 3; index++ {
		_ = server.Handle(Request{Op: "snapshot"})
		_ = server.Handle(Request{Op: "open-provisional-agent", Key: key, InitialPrompt: prompt,
			WorkingFolder: dir, Provider: agents.ProviderCodex})
	}
	time.Sleep(30 * time.Millisecond)
	if starter.count() != 1 || proc.Written() != wantWrite {
		t.Fatalf("delivered prompt was replayed: starts=%d write=%q", starter.count(), proc.Written())
	}

	// Durable host state records the provisional identity, prompt delivery and
	// board/card context without any note path.
	data, err := os.ReadFile(filepath.Join(dir, "sessions", "state.json"))
	if err != nil {
		t.Fatal(err)
	}
	var stored persistedState
	if err := json.Unmarshal(data, &stored); err != nil {
		t.Fatal(err)
	}
	entry := stored.Sessions[key]
	if entry == nil || entry.Kind != SessionKindProvisional || entry.Intake == nil ||
		entry.Intake.PromptState != PromptDelivered || entry.Intake.InitialPrompt != prompt ||
		entry.BoardPath != board || entry.CardKey != "board:"+board+"#7" || entry.NotePath != "" {
		t.Fatalf("persisted provisional entry = %+v", entry)
	}
}

func TestProvisionalPendingPromptSurvivesRestartAndDeliversOnceAfterFreshStart(t *testing.T) {
	server, _, _, dir := testHost(t)
	root := filepath.Join(dir, "sessions")
	key := "provisional:recover-pending"
	prompt := "Draft a concise implementation brief"

	response := server.Handle(Request{
		Op: "open-provisional-agent", Key: key, InitialPrompt: prompt,
		Title: "Pending intake", WorkingFolder: dir, Provider: agents.ProviderCodex,
	})
	if response.Error != "" {
		t.Fatal(response.Error)
	}
	stateBeforeDeath, err := os.ReadFile(filepath.Join(root, "state.json"))
	if err != nil {
		t.Fatal(err)
	}
	server.Shutdown()
	if err := os.WriteFile(filepath.Join(root, "state.json"), stateBeforeDeath, 0o600); err != nil {
		t.Fatal(err)
	}

	starter := &testStarter{}
	restarted := NewServer(Options{
		Root: root, WorkspacePath: filepath.Join(dir, "workspace.json"),
		Starter: starter, NvimExecutable: "nvim",
		ExecutableExists: func(string) bool { return true }, Now: time.Now,
	})
	defer restarted.Shutdown()
	loaded := findSessionView(t, restarted.Handle(Request{Op: "snapshot"}).Snapshot, key)
	if !loaded.Interrupted || loaded.AgentLive || loaded.EditorLive {
		t.Fatalf("restored provisional session = %+v", loaded)
	}
	if loaded.Intake == nil || loaded.Intake.PromptState != PromptPending || loaded.Intake.PromptAttempts != 0 {
		t.Fatalf("restored pending intake = %+v", loaded.Intake)
	}
	if starter.count() != 0 {
		t.Fatalf("restart automatically launched %d providers", starter.count())
	}

	fresh := restarted.Handle(Request{Op: "fresh-start", Key: key})
	if fresh.Error != "" {
		t.Fatal(fresh.Error)
	}
	if starter.count() != 1 {
		t.Fatalf("fresh-start launched %d processes, want agent only", starter.count())
	}
	if launch := starter.launch(0); launch.Executable == "nvim" {
		t.Fatalf("provisional fresh-start launched an editor: %+v", launch)
	}
	view := findSessionView(t, fresh.Snapshot, key)
	if view.Interrupted || view.Mode != ModeAgent || view.EditorLive || !view.AgentLive {
		t.Fatalf("fresh provisional view = %+v", view)
	}
	if got := starter.proc(0).Written(); got != "" {
		t.Fatalf("pending prompt was written before readiness after restart: %q", got)
	}
	starter.proc(0).Feed("\x1b[?2004h")
	eventually(t, func() bool {
		v := findSessionView(t, restarted.Handle(Request{Op: "snapshot"}).Snapshot, key)
		return v.Intake != nil && v.Intake.PromptState == PromptDelivered
	}, "recovered pending prompt was not delivered")
	wantWrite := "\x1b[200~" + prompt + "\x1b[201~\r"
	if got := starter.proc(0).Written(); got != wantWrite {
		t.Fatalf("recovered prompt write = %q, want %q", got, wantWrite)
	}

	// A second fresh start keeps the recorded delivery and does not replay it.
	second := restarted.Handle(Request{Op: "fresh-start", Key: key})
	if second.Error != "" || starter.count() != 2 {
		t.Fatalf("second fresh-start err=%q starts=%d", second.Error, starter.count())
	}
	starter.proc(1).Feed("\x1b[?2004h")
	time.Sleep(40 * time.Millisecond)
	if got := starter.proc(1).Written(); got != "" {
		t.Fatalf("delivered prompt was replayed after fresh start: %q", got)
	}
	view = findSessionView(t, restarted.Handle(Request{Op: "snapshot"}).Snapshot, key)
	if view.Intake.PromptState != PromptDelivered || view.Intake.PromptAttempts != 1 {
		t.Fatalf("delivered intake changed after fresh start: %+v", view.Intake)
	}
}

func TestInterruptedPromptDeliveryBecomesUncertainAndRequiresReconciliation(t *testing.T) {
	dir := t.TempDir()
	root := filepath.Join(dir, "sessions")
	if err := os.MkdirAll(root, 0o700); err != nil {
		t.Fatal(err)
	}
	key := "provisional:uncertain"
	confirmKey := "provisional:confirm"
	prompt := "Retry-safe initial request"
	state := map[string]any{
		"version": 2,
		"sessions": map[string]any{
			key: map[string]any{
				"key": key, "kind": "provisional", "title": "Uncertain intake",
				"boardPath": filepath.Join(dir, "Board.md"), "workingFolder": dir,
				"provider": "codex", "mode": "agent", "focus": "agent",
				"state": "running", "activity": "neutral",
				"intake": map[string]any{
					"provisionalKey": key, "initialPrompt": prompt,
					"promptState": "delivering", "promptAttempts": 1,
				},
			},
			confirmKey: map[string]any{
				"key": confirmKey, "kind": "provisional", "title": "Confirm intake",
				"workingFolder": dir, "provider": "codex", "mode": "agent", "focus": "agent",
				"state": "running", "activity": "neutral",
				"intake": map[string]any{
					"provisionalKey": confirmKey, "initialPrompt": "Already delivered outline",
					"promptState": "delivering", "promptAttempts": 1,
				},
			},
		},
	}
	encoded, err := json.MarshalIndent(state, "", "  ")
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "state.json"), encoded, 0o600); err != nil {
		t.Fatal(err)
	}

	starter := &testStarter{}
	server := NewServer(Options{
		Root: root, WorkspacePath: filepath.Join(dir, "workspace.json"),
		Starter: starter, NvimExecutable: "nvim",
		ExecutableExists: func(string) bool { return true }, Now: time.Now,
	})
	defer server.Shutdown()
	snap := server.Handle(Request{Op: "snapshot"}).Snapshot
	view := findSessionView(t, snap, key)
	if view.Intake == nil || view.Intake.PromptState != PromptUncertain ||
		view.Intake.PromptError == "" || view.Intake.PromptAttempts != 1 {
		t.Fatalf("interrupted delivery state = %+v", view.Intake)
	}
	if starter.count() != 0 {
		t.Fatalf("uncertain intake auto-started %d providers", starter.count())
	}

	// Without a live agent, explicit retry fails without changing the uncertain
	// state or starting a replacement provider.
	noAgent := server.Handle(Request{Op: "reconcile-intake", Key: key, Resolution: "retry-prompt"})
	if noAgent.Error == "" {
		t.Fatal("retry-prompt succeeded without a live agent")
	}
	view = findSessionView(t, server.Handle(Request{Op: "snapshot"}).Snapshot, key)
	if view.Intake.PromptState != PromptUncertain || starter.count() != 0 {
		t.Fatalf("failed retry changed uncertain intake: %+v starts=%d", view.Intake, starter.count())
	}

	// Explicit fresh-start starts one agent but still does not replay uncertain
	// delivery.
	fresh := server.Handle(Request{Op: "fresh-start", Key: key})
	if fresh.Error != "" || starter.count() != 1 {
		t.Fatalf("fresh-start err=%q starts=%d", fresh.Error, starter.count())
	}
	starter.proc(0).Feed("\x1b[2004h") // not a readiness marker
	time.Sleep(30 * time.Millisecond)
	if got := starter.proc(0).Written(); got != "" {
		t.Fatalf("uncertain prompt was auto-replayed after fresh-start: %q", got)
	}

	// Once the user explicitly chooses retry with a ready agent, it is sent once.
	starter.proc(0).Feed("\x1b[?2004h")
	ready := server.Handle(Request{Op: "reconcile-intake", Key: key, Resolution: "retry-prompt"})
	if ready.Error != "" {
		t.Fatal(ready.Error)
	}
	eventually(t, func() bool {
		v := findSessionView(t, server.Handle(Request{Op: "snapshot"}).Snapshot, key)
		return v.Intake != nil && v.Intake.PromptState == PromptDelivered
	}, "explicit retry did not deliver the prompt")
	wantWrite := "\x1b[200~" + prompt + "\x1b[201~\r"
	if got := starter.proc(0).Written(); got != wantWrite {
		t.Fatalf("explicit retry write = %q, want %q", got, wantWrite)
	}
	view = findSessionView(t, server.Handle(Request{Op: "snapshot"}).Snapshot, key)
	if view.Intake.PromptAttempts != 2 || view.Intake.PromptDeliveredAt.IsZero() {
		t.Fatalf("retried intake = %+v", view.Intake)
	}
	again := server.Handle(Request{Op: "reconcile-intake", Key: key, Resolution: "retry-prompt"})
	if again.Error == "" || starter.proc(0).Written() != wantWrite {
		t.Fatalf("retry after delivered = err=%q write=%q", again.Error, starter.proc(0).Written())
	}

	// Confirming delivery records completion without writing to or starting any
	// provider.
	confirmed := server.Handle(Request{Op: "reconcile-intake", Key: confirmKey, Resolution: "confirm-delivered"})
	if confirmed.Error != "" {
		t.Fatal(confirmed.Error)
	}
	view = findSessionView(t, confirmed.Snapshot, confirmKey)
	if view.Intake.PromptState != PromptDelivered || view.Intake.PromptDeliveredAt.IsZero() ||
		view.Intake.PromptError != "" || view.Intake.PromptAttempts != 1 {
		t.Fatalf("confirmed intake = %+v", view.Intake)
	}
	if starter.count() != 1 {
		t.Fatalf("confirm-delivered launched a provider: starts=%d", starter.count())
	}
}

func TestAssociateProvisionalSessionWithExistingNoteUnderUniqueIdentity(t *testing.T) {
	server, starter, _, dir := testHost(t)
	root := filepath.Join(dir, "sessions")
	provKey := "provisional:assoc-1"
	prompt := "Fix the flaky logout redirect"
	board := filepath.Join(dir, "Board.md")
	opened := server.Handle(Request{
		Op: "open-provisional-agent", Key: provKey, InitialPrompt: prompt,
		Title: "Logout redirect", BoardPath: board, CardKey: "board:" + board + "#1",
		ColumnKey: "board:" + board + "#2", BoardColumn: 1, WorkingFolder: dir,
		Project: "Original", Provider: agents.ProviderOpenCode,
	})
	if opened.Error != "" {
		t.Fatal(opened.Error)
	}
	starter.proc(0).Feed("\x1b[?2004h")
	eventually(t, func() bool {
		v := findSessionView(t, server.Handle(Request{Op: "snapshot"}).Snapshot, provKey)
		return v.Intake != nil && v.Intake.PromptState == PromptDelivered
	}, "provisional prompt not delivered before association")
	before := findSessionView(t, server.Handle(Request{Op: "snapshot"}).Snapshot, provKey)
	conversationID := before.ConversationID
	if conversationID == "" {
		t.Fatal("provisional agent has no conversation id")
	}

	note := filepath.Join(dir, "Supporting note.md")
	original := []byte("# Supporting note\r\n\r\nKeep this text.\r\n")
	if err := os.WriteFile(note, original, 0o600); err != nil {
		t.Fatal(err)
	}
	assoc := server.Handle(Request{
		Op: "associate-note", Key: provKey, NotePath: note,
		CardKey: "board:" + board + "#9", ColumnKey: "board:" + board + "#2",
		BoardColumn: 1, Title: "Logout redirect bug", Project: "Corrected",
	})
	if assoc.Error != "" {
		t.Fatal(assoc.Error)
	}
	if starter.count() != 1 {
		t.Fatalf("association changed process count to %d", starter.count())
	}
	view := findSessionView(t, assoc.Snapshot, NoteKey(note))
	if view.Key != NoteKey(note) || NoteKey(view.NotePath) != NoteKey(note) {
		t.Fatalf("associated identity = key %q note %q want %q", view.Key, view.NotePath, NoteKey(note))
	}
	if view.Kind != SessionKindProvisional || view.Intake == nil {
		t.Fatalf("associated intake disappeared: %+v", view)
	}
	if !view.Intake.Associated || view.Intake.AssociatedAt.IsZero() ||
		view.Intake.ProvisionalKey != provKey ||
		view.Intake.PromptState != PromptDelivered || view.Intake.InitialPrompt != prompt {
		t.Fatalf("associated intake = %+v", view.Intake)
	}
	if view.ConversationID != conversationID || view.Mode != ModeAgent || view.EditorLive || !view.AgentLive {
		t.Fatalf("association changed the live conversation: %+v", view)
	}
	if view.Title != "Logout redirect bug" || view.CardKey != "board:"+board+"#9" ||
		view.Project != "Corrected" || view.BoardColumn != 1 {
		t.Fatalf("association metadata = %+v", view)
	}
	if len(assoc.Snapshot.Sessions) != 1 {
		t.Fatalf("association duplicated sessions: %+v", assoc.Snapshot.Sessions)
	}
	if afterBytes, _ := os.ReadFile(note); string(afterBytes) != string(original) {
		t.Fatalf("association modified note bytes: %q", afterBytes)
	}

	for _, lookupReq := range []Request{
		{Op: "lookup-session", Key: provKey},
		{Op: "lookup-session", Key: NoteKey(note)},
		{Op: "lookup-session", NotePath: note},
	} {
		lookup := server.Handle(lookupReq)
		if lookup.Error != "" || lookup.Session == nil || lookup.Session.Key != NoteKey(note) {
			t.Fatalf("lookup %+v = %+v err=%q", lookupReq, lookup.Session, lookup.Error)
		}
		if lookup.Session.Intake == nil || !lookup.Session.Intake.Associated {
			t.Fatalf("lookup lost association: %+v", lookup.Session)
		}
	}
	missing := server.Handle(Request{Op: "lookup-session", NotePath: filepath.Join(dir, "missing.md")})
	if missing.Error != "" || missing.Session != nil {
		t.Fatalf("missing lookup = %+v err=%q", missing.Session, missing.Error)
	}

	// Retrying association through the old provisional key is idempotent and can
	// refresh launch metadata without another provider or note write.
	retry := server.Handle(Request{
		Op: "associate-note", Key: provKey, NotePath: note, Title: "Final title",
	})
	if retry.Error != "" || starter.count() != 1 {
		t.Fatalf("idempotent association err=%q starts=%d", retry.Error, starter.count())
	}
	retried := findSessionView(t, retry.Snapshot, NoteKey(note))
	if retried.Title != "Final title" || len(retry.Snapshot.Sessions) != 1 {
		t.Fatalf("retried association = %+v", retried)
	}
	if afterBytes, _ := os.ReadFile(note); string(afterBytes) != string(original) {
		t.Fatalf("retry association modified note bytes: %q", afterBytes)
	}

	otherNote := filepath.Join(dir, "Other.md")
	if err := os.WriteFile(otherNote, []byte("# Other\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	conflict := server.Handle(Request{Op: "associate-note", Key: provKey, NotePath: otherNote})
	if conflict.Error == "" {
		t.Fatal("associated session was silently redirected to another note")
	}
	still := findSessionView(t, server.Handle(Request{Op: "snapshot"}).Snapshot, NoteKey(note))
	if NoteKey(still.NotePath) != NoteKey(note) || still.Intake.ProvisionalKey != provKey {
		t.Fatalf("conflicting association changed session: %+v", still)
	}

	// Persisted alias and intake state recover after restart; no provider starts.
	stateBeforeDeath, err := os.ReadFile(filepath.Join(root, "state.json"))
	if err != nil {
		t.Fatal(err)
	}
	server.Shutdown()
	if err := os.WriteFile(filepath.Join(root, "state.json"), stateBeforeDeath, 0o600); err != nil {
		t.Fatal(err)
	}
	starter2 := &testStarter{}
	restarted := NewServer(Options{
		Root: root, WorkspacePath: filepath.Join(dir, "workspace.json"),
		Starter: starter2, NvimExecutable: "nvim",
		ExecutableExists: func(string) bool { return true }, Now: time.Now,
	})
	defer restarted.Shutdown()
	restored := restarted.Handle(Request{Op: "lookup-session", Key: provKey})
	if restored.Error != "" || restored.Session == nil || restored.Session.Key != NoteKey(note) {
		t.Fatalf("restored lookup = %+v err=%q", restored.Session, restored.Error)
	}
	if !restored.Session.Interrupted || restored.Session.Intake == nil ||
		!restored.Session.Intake.Associated || restored.Session.Intake.PromptState != PromptDelivered {
		t.Fatalf("restored associated session = %+v intake=%+v", restored.Session, restored.Session.Intake)
	}
	if starter2.count() != 0 {
		t.Fatalf("restart of associated session auto-started %d providers", starter2.count())
	}
}

func TestAssociationRejectsOwnedNotesMissingFilesAndNonProvisionalSessions(t *testing.T) {
	server, starter, note, dir := testHost(t)
	existingNote := filepath.Join(dir, "existing.md")
	if err := os.WriteFile(existingNote, []byte("# Existing\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	opened := server.Handle(Request{
		Op: "open-agent", Key: NoteKey(existingNote), NotePath: existingNote,
		Title: "Existing", WorkingFolder: dir, Provider: agents.ProviderCodex,
	})
	if opened.Error != "" {
		t.Fatal(opened.Error)
	}
	starts := starter.count()

	provKey := "provisional:ownership"
	if response := server.Handle(Request{
		Op: "open-provisional-agent", Key: provKey, InitialPrompt: "Start work",
		WorkingFolder: dir, Provider: agents.ProviderCodex,
	}); response.Error != "" {
		t.Fatal(response.Error)
	}
	if starter.count() != starts+1 {
		t.Fatalf("provisional did not start one agent: %d -> %d", starts, starter.count())
	}
	owned := server.Handle(Request{Op: "associate-note", Key: provKey, NotePath: existingNote})
	if owned.Error == "" {
		t.Fatal("provisional session associated with a note owned by another session")
	}
	view := findSessionView(t, server.Handle(Request{Op: "snapshot"}).Snapshot, provKey)
	if view.NotePath != "" || view.Intake == nil || view.Intake.Associated {
		t.Fatalf("failed ownership association mutated provisional: %+v", view)
	}
	other := findSessionView(t, server.Handle(Request{Op: "snapshot"}).Snapshot, NoteKey(existingNote))
	if other.NotePath != existingNote || other.Title != "Existing" {
		t.Fatalf("failed ownership association mutated owner: %+v", other)
	}

	missingNote := filepath.Join(dir, "not-created.md")
	missing := server.Handle(Request{Op: "associate-note", Key: provKey, NotePath: missingNote})
	if missing.Error == "" {
		t.Fatal("association accepted a missing note file")
	}
	if _, err := os.Stat(missingNote); !os.IsNotExist(err) {
		t.Fatalf("association created a missing note: %v", err)
	}
	still := findSessionView(t, server.Handle(Request{Op: "snapshot"}).Snapshot, provKey)
	if still.NotePath != "" || still.Key != provKey || still.Intake.Associated {
		t.Fatalf("failed missing-note association mutated session: %+v", still)
	}

	notProvisional := server.Handle(Request{Op: "associate-note", Key: NoteKey(existingNote), NotePath: existingNote})
	if notProvisional.Error == "" {
		t.Fatal("ordinary note session was treated as provisional association")
	}
	_ = note // shared fixture note remains untouched outside the temporary directory

	sharedNote := filepath.Join(dir, "shared.md")
	if err := os.WriteFile(sharedNote, []byte("# Shared\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	secondKey := "provisional:second"
	if response := server.Handle(Request{
		Op: "open-provisional-agent", Key: secondKey, InitialPrompt: "Second intake",
		WorkingFolder: dir, Provider: agents.ProviderCodex,
	}); response.Error != "" {
		t.Fatal(response.Error)
	}
	first := server.Handle(Request{Op: "associate-note", Key: provKey, NotePath: sharedNote})
	if first.Error != "" {
		t.Fatal(first.Error)
	}
	second := server.Handle(Request{Op: "associate-note", Key: secondKey, NotePath: sharedNote})
	if second.Error == "" {
		t.Fatal("two provisional sessions associated with the same note")
	}
	secondView := findSessionView(t, second.Snapshot, secondKey)
	if secondView.NotePath != "" || secondView.Intake.Associated {
		t.Fatalf("rejected second association mutated session: %+v", secondView)
	}
}

func TestProvisionalDeliveryIsNotWrittenWhenDurableTransitionCannotBePersisted(t *testing.T) {
	server, starter, _, dir := testHost(t)
	key := "provisional:persist-failure"
	prompt := "Do not send without durable state"
	response := server.Handle(Request{
		Op: "open-provisional-agent", Key: key, InitialPrompt: prompt,
		WorkingFolder: dir, Provider: agents.ProviderCodex,
	})
	if response.Error != "" {
		t.Fatal(response.Error)
	}
	statePath := filepath.Join(dir, "sessions", "state.json")
	if err := os.Remove(statePath); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(statePath, 0o700); err != nil {
		t.Fatal(err)
	}
	proc := starter.proc(0)
	proc.Feed("\x1b[?2004h")
	time.Sleep(80 * time.Millisecond)
	if got := proc.Written(); got != "" {
		t.Fatalf("prompt was written without a durable delivering marker: %q", got)
	}
	view := findSessionView(t, server.Handle(Request{Op: "snapshot"}).Snapshot, key)
	if view.Intake == nil || view.Intake.PromptState != PromptPending || view.Intake.PromptAttempts != 0 {
		t.Fatalf("failed durable transition mutated pending intake: %+v", view.Intake)
	}

	if err := os.Remove(statePath); err != nil {
		t.Fatal(err)
	}
	fresh := server.Handle(Request{Op: "fresh-start", Key: key})
	if fresh.Error != "" {
		t.Fatal(fresh.Error)
	}
	if starter.count() != 2 {
		t.Fatalf("fresh-start after persistence failure started %d processes, want replacement agent", starter.count())
	}
	starter.proc(1).Feed("\x1b[?2004h")
	eventually(t, func() bool {
		v := findSessionView(t, server.Handle(Request{Op: "snapshot"}).Snapshot, key)
		return v.Intake != nil && v.Intake.PromptState == PromptDelivered
	}, "pending prompt was not delivered once durable state recovered")
	wantWrite := "\x1b[200~" + prompt + "\x1b[201~\r"
	if got := starter.proc(1).Written(); got != wantWrite {
		t.Fatalf("recovered prompt write = %q, want %q", got, wantWrite)
	}
	if got := proc.Written(); got != "" {
		t.Fatalf("old provider received the recovered prompt: %q", got)
	}
}

func TestAssociationRollsBackWhenDurableStateCannotBeWritten(t *testing.T) {
	server, starter, _, dir := testHost(t)
	key := "provisional:rollback"
	response := server.Handle(Request{
		Op: "open-provisional-agent", Key: key, InitialPrompt: "Associate safely",
		WorkingFolder: dir, Provider: agents.ProviderCodex,
	})
	if response.Error != "" {
		t.Fatal(response.Error)
	}
	note := filepath.Join(dir, "Target.md")
	if err := os.WriteFile(note, []byte("# Target\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	statePath := filepath.Join(dir, "sessions", "state.json")
	if err := os.Remove(statePath); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(statePath, 0o700); err != nil {
		t.Fatal(err)
	}
	failed := server.Handle(Request{Op: "associate-note", Key: key, NotePath: note})
	if failed.Error == "" {
		t.Fatal("association succeeded despite durable state write failure")
	}
	snap := server.Handle(Request{Op: "snapshot"}).Snapshot
	if len(snap.Sessions) != 1 {
		t.Fatalf("failed association changed session count: %+v", snap.Sessions)
	}
	view := findSessionView(t, snap, key)
	if view.NotePath != "" || view.Intake == nil || view.Intake.Associated {
		t.Fatalf("failed association was not rolled back: %+v", view)
	}
	lookupNote := server.Handle(Request{Op: "lookup-session", NotePath: note})
	if lookupNote.Error != "" || lookupNote.Session != nil {
		t.Fatalf("failed association left note ownership: %+v err=%q", lookupNote.Session, lookupNote.Error)
	}
	if starter.count() != 1 {
		t.Fatalf("failed association changed process count: %d", starter.count())
	}

	if err := os.Remove(statePath); err != nil {
		t.Fatal(err)
	}
	retried := server.Handle(Request{Op: "associate-note", Key: key, NotePath: note})
	if retried.Error != "" {
		t.Fatal(retried.Error)
	}
	view = findSessionView(t, retried.Snapshot, NoteKey(note))
	if view.Intake == nil || !view.Intake.Associated || NoteKey(view.NotePath) != NoteKey(note) {
		t.Fatalf("retried association = %+v", view)
	}
}

func TestProvisionalIntakeValidationHasNoSideEffects(t *testing.T) {
	server, starter, note, dir := testHost(t)
	invalid := []Request{
		{Op: "open-provisional-agent", Key: "provisional:blank", InitialPrompt: "  \n\t ", WorkingFolder: dir, Provider: agents.ProviderCodex},
		{Op: "open-provisional-agent", Key: "note:forbidden", InitialPrompt: "request", WorkingFolder: dir, Provider: agents.ProviderCodex},
		{Op: "open-provisional-agent", Key: "provisional:missing-folder", InitialPrompt: "request", WorkingFolder: filepath.Join(dir, "gone"), Provider: agents.ProviderCodex},
		{Op: "open-provisional-agent", Key: "provisional:with-note", InitialPrompt: "request", NotePath: note, WorkingFolder: dir, Provider: agents.ProviderCodex},
	}
	for _, request := range invalid {
		if response := server.Handle(request); response.Error == "" {
			t.Fatalf("invalid request succeeded: %+v", request)
		}
	}
	if snap := server.Handle(Request{Op: "snapshot"}).Snapshot; len(snap.Sessions) != 0 {
		t.Fatalf("invalid requests created sessions: %+v", snap.Sessions)
	}
	if starter.count() != 0 {
		t.Fatalf("invalid requests started %d processes", starter.count())
	}

	opened := server.Handle(Request{
		Op: "open-agent", Key: NoteKey(note), CardKey: "card-1", Title: "Card",
		NotePath: note, WorkingFolder: dir, Provider: agents.ProviderCodex,
	})
	if opened.Error != "" {
		t.Fatal(opened.Error)
	}
	starts := starter.count()
	collision := server.Handle(Request{
		Op: "open-provisional-agent", Key: NoteKey(note), InitialPrompt: "Hijack",
		WorkingFolder: dir, Provider: agents.ProviderCodex,
	})
	if collision.Error == "" {
		t.Fatal("provisional open reused an ordinary note session key")
	}
	if starter.count() != starts {
		t.Fatalf("key collision started another process: %d -> %d", starts, starter.count())
	}
	existing := findSessionView(t, server.Handle(Request{Op: "snapshot"}).Snapshot, NoteKey(note))
	if existing.CardKey != "card-1" || existing.Title != "Card" || existing.NotePath != note || existing.Intake != nil {
		t.Fatalf("key collision mutated note session: %+v", existing)
	}

	key := "provisional:duplicate-key"
	created := server.Handle(Request{
		Op: "open-provisional-agent", Key: key, InitialPrompt: "Original request",
		WorkingFolder: dir, Provider: agents.ProviderCodex,
	})
	if created.Error != "" {
		t.Fatal(created.Error)
	}
	starts = starter.count()
	changed := server.Handle(Request{
		Op: "open-provisional-agent", Key: key, InitialPrompt: "Different request",
		WorkingFolder: dir, Provider: agents.ProviderCodex,
	})
	if changed.Error == "" || starter.count() != starts {
		t.Fatalf("same provisional key with different prompt = err=%q starts=%d", changed.Error, starter.count())
	}
	view := findSessionView(t, server.Handle(Request{Op: "snapshot"}).Snapshot, key)
	if view.Intake == nil || view.Intake.InitialPrompt != "Original request" || view.Title != "" {
		t.Fatalf("duplicate-key rejection mutated session: %+v", view)
	}
	// Unrelated lookups never guess by title or card context.
	lookup := server.Handle(Request{Op: "lookup-session", Key: "provisional:absent"})
	if lookup.Error != "" || lookup.Session != nil {
		t.Fatalf("absent lookup = %+v err=%q", lookup.Session, lookup.Error)
	}
}

func TestProvisionalOpenMissingProviderPersistsNothingAndRetryStartsProvider(t *testing.T) {
	dir := t.TempDir()
	root := filepath.Join(dir, "sessions")
	starter := &testStarter{}
	installed := false
	server := NewServer(Options{
		Root: root, WorkspacePath: filepath.Join(dir, "workspace.json"),
		Starter: starter, NvimExecutable: "nvim",
		ExecutableExists: func(string) bool { return installed }, Now: time.Now,
	})
	defer server.Shutdown()
	key := "provisional:missing-cli"
	prompt := "Keep this request until the provider exists"
	request := Request{
		Op: "open-provisional-agent", Key: key, InitialPrompt: prompt,
		WorkingFolder: dir, Provider: agents.ProviderCodex,
	}

	failed := server.Handle(request)
	if failed.Error == "" || !strings.Contains(strings.ToLower(failed.Error), "not installed") {
		t.Fatalf("missing provider response = %+v, want not-installed error", failed)
	}
	if starter.count() != 0 {
		t.Fatalf("missing provider started %d processes", starter.count())
	}
	if snap := server.Handle(Request{Op: "snapshot"}).Snapshot; len(snap.Sessions) != 0 {
		t.Fatalf("missing provider left sessions: %+v", snap.Sessions)
	}
	if data, err := os.ReadFile(filepath.Join(root, "state.json")); err == nil {
		var stored persistedState
		if err := json.Unmarshal(data, &stored); err != nil {
			t.Fatal(err)
		}
		if stored.Sessions[key] != nil {
			t.Fatalf("missing provider persisted provisional session: %+v", stored.Sessions[key])
		}
	}

	installed = true
	retried := server.Handle(request)
	if retried.Error != "" {
		t.Fatal(retried.Error)
	}
	if starter.count() != 1 {
		t.Fatalf("retry after provider installed started %d processes, want 1", starter.count())
	}
	view := findSessionView(t, retried.Snapshot, key)
	if view.Intake == nil || view.Intake.InitialPrompt != prompt || view.Intake.PromptState != PromptPending {
		t.Fatalf("retried provisional intake = %+v", view.Intake)
	}
	proc := starter.proc(0)
	proc.Feed("\x1b[?2004h")
	eventually(t, func() bool {
		v := findSessionView(t, server.Handle(Request{Op: "snapshot"}).Snapshot, key)
		return v.Intake != nil && v.Intake.PromptState == PromptDelivered
	}, "retried pending prompt was not delivered")
	wantWrite := "\x1b[200~" + prompt + "\x1b[201~\r"
	if got := proc.Written(); got != wantWrite {
		t.Fatalf("delivered prompt = %q, want %q", got, wantWrite)
	}
	data, err := os.ReadFile(filepath.Join(root, "state.json"))
	if err != nil {
		t.Fatal(err)
	}
	var stored persistedState
	if err := json.Unmarshal(data, &stored); err != nil {
		t.Fatal(err)
	}
	entry := stored.Sessions[key]
	if entry == nil || entry.Intake == nil || entry.Intake.PromptState != PromptDelivered ||
		entry.Intake.InitialPrompt != prompt {
		t.Fatalf("persisted retried intake = %+v", entry)
	}
}

func TestProvisionalOpenStartFailureRollsBackAndRetryStartsOnce(t *testing.T) {
	dir := t.TempDir()
	root := filepath.Join(dir, "sessions")
	inner := &testStarter{}
	starter := &failOnceStarter{inner: inner}
	server := NewServer(Options{
		Root: root, WorkspacePath: filepath.Join(dir, "workspace.json"),
		Starter: starter, NvimExecutable: "nvim",
		ExecutableExists: func(string) bool { return true }, Now: time.Now,
	})
	defer server.Shutdown()
	key := "provisional:start-failure"
	prompt := "Do not lose or replay this request"
	request := Request{
		Op: "open-provisional-agent", Key: key, InitialPrompt: prompt,
		WorkingFolder: dir, Provider: agents.ProviderCodex,
	}

	failed := server.Handle(request)
	if failed.Error == "" || !strings.Contains(failed.Error, "provider start refused") {
		t.Fatalf("start failure response = %+v, want start error", failed)
	}
	if starter.attempts() != 1 || inner.count() != 0 {
		t.Fatalf("start attempts=%d processes=%d, want one failed attempt", starter.attempts(), inner.count())
	}
	if snap := server.Handle(Request{Op: "snapshot"}).Snapshot; len(snap.Sessions) != 0 {
		t.Fatalf("failed start left sessions: %+v", snap.Sessions)
	}
	if data, err := os.ReadFile(filepath.Join(root, "state.json")); err == nil {
		var stored persistedState
		if err := json.Unmarshal(data, &stored); err != nil {
			t.Fatal(err)
		}
		if stored.Sessions[key] != nil {
			t.Fatalf("failed start persisted provisional session: %+v", stored.Sessions[key])
		}
	}

	retried := server.Handle(request)
	if retried.Error != "" {
		t.Fatal(retried.Error)
	}
	if starter.attempts() != 2 || inner.count() != 1 {
		t.Fatalf("retry attempts=%d processes=%d, want one new provider", starter.attempts(), inner.count())
	}
	view := findSessionView(t, retried.Snapshot, key)
	if view.Intake == nil || view.Intake.InitialPrompt != prompt || view.Intake.PromptState != PromptPending {
		t.Fatalf("retried provisional intake = %+v", view.Intake)
	}
	proc := inner.proc(0)
	if got := proc.Written(); got != "" {
		t.Fatalf("prompt was written before readiness: %q", got)
	}
	proc.Feed("\x1b[?2004h")
	eventually(t, func() bool {
		v := findSessionView(t, server.Handle(Request{Op: "snapshot"}).Snapshot, key)
		return v.Intake != nil && v.Intake.PromptState == PromptDelivered
	}, "retried prompt was not delivered after start failure")
	wantWrite := "\x1b[200~" + prompt + "\x1b[201~\r"
	if got := proc.Written(); got != wantWrite {
		t.Fatalf("delivered prompt = %q, want %q", got, wantWrite)
	}
	view = findSessionView(t, server.Handle(Request{Op: "snapshot"}).Snapshot, key)
	if view.Intake.PromptAttempts != 1 {
		t.Fatalf("prompt attempts = %d, want one delivery", view.Intake.PromptAttempts)
	}
}

func TestProvisionalOpenExistingPendingNonLiveStartsReplacementWithoutReplay(t *testing.T) {
	server, starter, _, dir := testHost(t)
	key := "provisional:exited-before-ready"
	prompt := "Deliver once to a live replacement"
	request := Request{
		Op: "open-provisional-agent", Key: key, InitialPrompt: prompt,
		WorkingFolder: dir, Provider: agents.ProviderCodex,
	}
	opened := server.Handle(request)
	if opened.Error != "" {
		t.Fatal(opened.Error)
	}
	if starter.count() != 1 {
		t.Fatalf("initial starts = %d, want 1", starter.count())
	}
	first := starter.proc(0)
	first.Exit(1)
	eventually(t, func() bool {
		v := findSessionView(t, server.Handle(Request{Op: "snapshot"}).Snapshot, key)
		return !v.AgentLive
	}, "failed provider did not become non-live")

	retried := server.Handle(request)
	if retried.Error != "" {
		t.Fatal(retried.Error)
	}
	if starter.count() != 2 {
		t.Fatalf("retry starts = %d, want replacement provider", starter.count())
	}
	view := findSessionView(t, retried.Snapshot, key)
	if !view.AgentLive || view.Intake == nil || view.Intake.PromptState != PromptPending {
		t.Fatalf("replacement view = %+v intake=%+v", view, view.Intake)
	}
	replacement := starter.proc(1)
	if got := replacement.Written(); got != "" {
		t.Fatalf("prompt was written before replacement readiness: %q", got)
	}
	replacement.Feed("\x1b[?2004h")
	eventually(t, func() bool {
		v := findSessionView(t, server.Handle(Request{Op: "snapshot"}).Snapshot, key)
		return v.Intake != nil && v.Intake.PromptState == PromptDelivered
	}, "pending prompt was not delivered to replacement")
	wantWrite := "\x1b[200~" + prompt + "\x1b[201~\r"
	if got := replacement.Written(); got != wantWrite {
		t.Fatalf("replacement prompt write = %q, want %q", got, wantWrite)
	}
	if got := first.Written(); got != "" {
		t.Fatalf("failed provider received prompt bytes: %q", got)
	}
	again := server.Handle(request)
	if again.Error != "" || starter.count() != 2 {
		t.Fatalf("idempotent retry err=%q starts=%d, want no duplicate", again.Error, starter.count())
	}
	time.Sleep(30 * time.Millisecond)
	if got := replacement.Written(); got != wantWrite {
		t.Fatalf("delivered prompt was replayed: %q", got)
	}
}

func TestProvisionalOpenRetriesPendingPromptAfterHostRestart(t *testing.T) {
	dir := t.TempDir()
	root := filepath.Join(dir, "sessions")
	key := "provisional:retry-after-restart"
	prompt := "Resume this pending request once"
	starter := &testStarter{}
	server := NewServer(Options{
		Root: root, WorkspacePath: filepath.Join(dir, "workspace.json"),
		Starter: starter, NvimExecutable: "nvim",
		ExecutableExists: func(string) bool { return true }, Now: time.Now,
	})
	request := Request{
		Op: "open-provisional-agent", Key: key, InitialPrompt: prompt,
		WorkingFolder: dir, Provider: agents.ProviderCodex,
	}
	if response := server.Handle(request); response.Error != "" {
		t.Fatal(response.Error)
	}
	stateBeforeDeath, err := os.ReadFile(filepath.Join(root, "state.json"))
	if err != nil {
		t.Fatal(err)
	}
	server.Shutdown()
	if err := os.WriteFile(filepath.Join(root, "state.json"), stateBeforeDeath, 0o600); err != nil {
		t.Fatal(err)
	}

	restartedStarter := &testStarter{}
	restarted := NewServer(Options{
		Root: root, WorkspacePath: filepath.Join(dir, "workspace.json"),
		Starter: restartedStarter, NvimExecutable: "nvim",
		ExecutableExists: func(string) bool { return true }, Now: time.Now,
	})
	defer restarted.Shutdown()
	loaded := findSessionView(t, restarted.Handle(Request{Op: "snapshot"}).Snapshot, key)
	if !loaded.Interrupted || loaded.Intake == nil || loaded.Intake.PromptState != PromptPending {
		t.Fatalf("restored provisional session = %+v intake=%+v", loaded, loaded.Intake)
	}
	if restartedStarter.count() != 0 {
		t.Fatalf("restart auto-started %d providers", restartedStarter.count())
	}
	retried := restarted.Handle(request)
	if retried.Error != "" {
		t.Fatal(retried.Error)
	}
	if restartedStarter.count() != 1 {
		t.Fatalf("explicit retry after restart started %d providers, want 1", restartedStarter.count())
	}
	view := findSessionView(t, retried.Snapshot, key)
	if view.Interrupted || !view.AgentLive || view.Intake == nil || view.Intake.PromptState != PromptPending {
		t.Fatalf("retried restored session = %+v intake=%+v", view, view.Intake)
	}
	proc := restartedStarter.proc(0)
	proc.Feed("\x1b[?2004h")
	eventually(t, func() bool {
		v := findSessionView(t, restarted.Handle(Request{Op: "snapshot"}).Snapshot, key)
		return v.Intake != nil && v.Intake.PromptState == PromptDelivered
	}, "restored pending prompt was not delivered after explicit retry")
	wantWrite := "\x1b[200~" + prompt + "\x1b[201~\r"
	if got := proc.Written(); got != wantWrite {
		t.Fatalf("restored prompt write = %q, want %q", got, wantWrite)
	}
}

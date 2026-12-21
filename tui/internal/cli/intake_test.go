package cli

import (
	"bufio"
	"encoding/json"
	"io"
	"net"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"crow/tui/internal/agents"
	"crow/tui/internal/safeio"
	"crow/tui/internal/sessions"
)

type intakeTestProcess struct {
	done chan struct{}
	once sync.Once
}

func (p *intakeTestProcess) Read([]byte) (int, error) {
	<-p.done
	return 0, io.EOF
}

func (p *intakeTestProcess) Write(data []byte) (int, error) { return len(data), nil }
func (p *intakeTestProcess) Resize(int, int) error          { return nil }

func (p *intakeTestProcess) Wait() (int32, error) {
	<-p.done
	return 0, nil
}

func (p *intakeTestProcess) Close() error {
	p.once.Do(func() { close(p.done) })
	return nil
}

type intakeTestStarter struct{}

func (intakeTestStarter) Start(agents.Launch) (agents.Process, error) {
	return &intakeTestProcess{done: make(chan struct{})}, nil
}

func startIntakeSessionHost(t *testing.T, dir string) string {
	t.Helper()
	root := filepath.Join(dir, "sessions")
	server := sessions.NewServer(sessions.Options{
		Root:             root,
		WorkspacePath:    filepath.Join(dir, "workspace.json"),
		Starter:          intakeTestStarter{},
		ExecutableExists: func(string) bool { return true },
		Now:              time.Now,
	})
	socket := sessions.HostSocketPath(root)
	errCh := make(chan error, 1)
	go func() { errCh <- server.Serve(socket) }()
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		if _, ok := sessions.AttachExisting(root); ok {
			t.Cleanup(func() {
				server.Shutdown()
				select {
				case err := <-errCh:
					if err != nil {
						t.Errorf("session host serve: %v", err)
					}
				case <-time.After(time.Second):
					t.Error("session host did not stop")
				}
			})
			return root
		}
		time.Sleep(10 * time.Millisecond)
	}
	server.Shutdown()
	t.Fatalf("session host did not start (err=%v)", <-errCh)
	return root
}

func openIntakeProvisional(t *testing.T, root, key, board, prompt string) {
	t.Helper()
	client, ok := sessions.AttachExisting(root)
	if !ok {
		t.Fatal("session host unavailable")
	}
	resp, err := client.Do(sessions.Request{
		Op: "open-provisional-agent", Key: key, InitialPrompt: prompt,
		BoardPath: board, WorkingFolder: filepath.Dir(board),
		Provider: agents.ProviderPi,
	})
	if err != nil || resp.Error != "" {
		t.Fatalf("open provisional: err=%v response=%q", err, resp.Error)
	}
}

func intakeBoardFixture(t *testing.T, dir string) (string, string) {
	t.Helper()
	board := filepath.Join(dir, "Board.md")
	text := "---\r\nkanban-plugin: board\r\n---\r\n## Doing\r\n- [ ] Existing\r\n## Doing\r\n- [ ] Later\r\n## Spec\r\n- [ ] Draft\r\n"
	if err := os.WriteFile(board, []byte(text), 0o600); err != nil {
		t.Fatal(err)
	}
	return board, text
}

func decodeJSONOutput(t *testing.T, out string) map[string]any {
	t.Helper()
	var decoded map[string]any
	if err := json.Unmarshal([]byte(out), &decoded); err != nil {
		t.Fatalf("JSON output %q: %v", out, err)
	}
	return decoded
}

func TestCardCLIIntakeContextUsesAuthenticatedHostSessionAndValidatesBoard(t *testing.T) {
	dir := t.TempDir()
	board, _ := intakeBoardFixture(t, dir)
	otherBoard := filepath.Join(dir, "Other.md")
	if err := os.WriteFile(otherBoard, []byte("---\nkanban-plugin: board\n---\n## Todo\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	key := "intake:context-1"
	prompt := "Write a specification for the rollout."

	// No host is running: the command must fail instead of starting or guessing.
	noHostEnv := automationEnv(t, dir, map[string]string{
		"CROW_SESSION_ROOT": filepath.Join(dir, "missing-host"),
		"CROW_SESSION_KEY":  key,
	})
	code, _, errOut := run(t, noHostEnv, "card", "intake-context", "--json")
	if code == 0 || !strings.Contains(strings.ToLower(errOut), "host") {
		t.Fatalf("missing host = %d err=%q", code, errOut)
	}

	root := startIntakeSessionHost(t, dir)
	openIntakeProvisional(t, root, key, board, prompt)
	env := automationEnv(t, dir, map[string]string{
		"CROW_SESSION_ROOT": root,
		"CROW_SESSION_KEY":  key,
		"CROW_BOARD_PATH":   board,
	})

	code, out, errOut := run(t, env, "card", "intake-context", "--json")
	if code != 0 {
		t.Fatalf("intake-context = %d out=%s err=%s", code, out, errOut)
	}
	ctx := decodeJSONOutput(t, out)
	snapshot, err := safeio.Read(board)
	if err != nil {
		t.Fatal(err)
	}
	if ctx["sessionKey"] != key || ctx["boardPath"] != board || ctx["boardRevision"] != snapshot.Revision.String() ||
		ctx["request"] != prompt || ctx["associated"] != false {
		t.Fatalf("intake context = %#v", ctx)
	}
	columns, ok := ctx["columns"].([]any)
	if !ok || len(columns) != 3 {
		t.Fatalf("columns = %#v", ctx["columns"])
	}
	for index, want := range []string{"Doing", "Doing", "Spec"} {
		column := columns[index].(map[string]any)
		if int(column["ordinal"].(float64)) != index+1 || column["title"] != want {
			t.Errorf("column %d = %#v, want ordinal %d title %q", index, column, index+1, want)
		}
	}

	// An explicit board or key that does not match the authenticated session is
	// refused rather than reading another path.
	code, _, errOut = run(t, env, "card", "intake-context", "--board", otherBoard, "--json")
	if code == 0 || !strings.Contains(errOut, "board") {
		t.Fatalf("mismatched board = %d err=%q", code, errOut)
	}
	code, _, errOut = run(t, env, "card", "intake-context", "--session", "intake:other", "--json")
	if code == 0 || !strings.Contains(strings.ToLower(errOut), "not found") {
		t.Fatalf("mismatched key = %d err=%q", code, errOut)
	}
	// A missing session key is refused before touching the host or files.
	noKeyEnv := automationEnv(t, dir, map[string]string{"CROW_SESSION_ROOT": root})
	code, _, errOut = run(t, noKeyEnv, "card", "intake-context", "--json")
	if code == 0 || !strings.Contains(strings.ToLower(errOut), "session key") {
		t.Fatalf("missing key = %d err=%q", code, errOut)
	}
}

func TestCardCLIIntakeCreateJournalsAndAssociatesIdempotently(t *testing.T) {
	dir := t.TempDir()
	board, _ := intakeBoardFixture(t, dir)
	key := "intake:create-1"
	prompt := "Write a specification for the rollout, including open questions."
	root := startIntakeSessionHost(t, dir)
	openIntakeProvisional(t, root, key, board, prompt)
	journalDir := filepath.Join(dir, "intake-journal")
	env := automationEnv(t, dir, map[string]string{
		"CROW_SESSION_ROOT":   root,
		"CROW_SESSION_KEY":    key,
		"CROW_BOARD_PATH":     board,
		"CROW_INTAKE_JOURNAL": journalDir,
	})
	snapshot, err := safeio.Read(board)
	if err != nil {
		t.Fatal(err)
	}
	baseArgs := []string{
		"card", "intake-create", "--session", key, "--operation-key", "op-spec-1",
		"--revision", snapshot.Revision.String(), "--column", "2",
		"--column-title", "Doing", "--title", "Rollout specification",
		"--intent", "specification", "--json",
	}

	// Stale revision is refused before creating a note, journal record or task.
	stale := append([]string(nil), baseArgs...)
	stale[7] = strings.Repeat("0", 63) + "1"
	code, _, errOut := run(t, env, stale...)
	if code == 0 || !strings.Contains(strings.ToLower(errOut), "changed") {
		t.Fatalf("stale revision = %d err=%q", code, errOut)
	}
	if got, _ := os.ReadFile(board); string(got) != string([]byte("---\r\nkanban-plugin: board\r\n---\r\n## Doing\r\n- [ ] Existing\r\n## Doing\r\n- [ ] Later\r\n## Spec\r\n- [ ] Draft\r\n")) {
		t.Fatalf("stale revision changed board:\n%s", got)
	}
	if _, err := os.Stat(filepath.Join(dir, "Rollout specification.md")); !os.IsNotExist(err) {
		t.Fatalf("stale revision created note: %v", err)
	}
	if entries, err := os.ReadDir(journalDir); err == nil && len(entries) != 0 {
		t.Fatalf("stale revision wrote journal entries: %v", entries)
	}

	// Column title, request and session board must match the reviewed inputs.
	wrongColumn := append([]string(nil), baseArgs...)
	wrongColumn[11] = "Wrong"
	code, _, errOut = run(t, env, wrongColumn...)
	if code == 0 || !strings.Contains(errOut, "column") {
		t.Fatalf("wrong column title = %d err=%q", code, errOut)
	}
	wrongRequest := append(append([]string(nil), baseArgs...), "--request", "A different request")
	code, _, errOut = run(t, env, wrongRequest...)
	if code == 0 || !strings.Contains(strings.ToLower(errOut), "request") {
		t.Fatalf("mismatched request = %d err=%q", code, errOut)
	}
	otherBoard := filepath.Join(dir, "Other.md")
	if err := os.WriteFile(otherBoard, []byte("---\nkanban-plugin: board\n---\n## Anything\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	code, _, errOut = run(t, env, append(append([]string(nil), baseArgs...), "--board", otherBoard)...)
	if code == 0 || !strings.Contains(errOut, "board") {
		t.Fatalf("mismatched board = %d err=%q", code, errOut)
	}

	// Once enough context exists the guarded creation commits exactly once.
	code, out, errOut := run(t, env, baseArgs...)
	if code != 0 {
		t.Fatalf("intake-create = %d out=%s err=%s", code, out, errOut)
	}
	created := decodeJSONOutput(t, out)
	if created["operationID"] != "op-spec-1" || created["associated"] != true ||
		created["columnOrdinal"] != float64(2) || created["columnTitle"] != "Doing" ||
		created["intent"] != "specification" {
		t.Fatalf("created = %#v", created)
	}
	notePath, _ := created["notePath"].(string)
	cardKey, _ := created["cardKey"].(string)
	columnKey, _ := created["columnKey"].(string)
	if notePath != filepath.Join(dir, "Rollout specification.md") || cardKey == "" || columnKey == "" {
		t.Fatalf("created identity = %#v", created)
	}
	note, err := os.ReadFile(notePath)
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"title: Rollout specification\n", "origin: board\n", "agent_status: working\n"} {
		if !strings.Contains(string(note), want) {
			t.Errorf("note missing %q:\n%s", want, note)
		}
	}
	updatedBoard, _ := os.ReadFile(board)
	wantBoard := "## Doing\r\n- [ ] Existing\r\n## Doing\r\n- [ ] [[Rollout specification]]\r\n- [ ] Later\r\n"
	if !strings.Contains(string(updatedBoard), wantBoard) {
		t.Fatalf("board did not use the exact duplicate column occurrence:\n%s", updatedBoard)
	}
	if strings.Contains(strings.ReplaceAll(string(updatedBoard), "\r\n", ""), "\n") {
		t.Fatalf("board line endings changed:\n%s", updatedBoard)
	}

	// Host session is durably associated with the new note and metadata.
	client, ok := sessions.AttachExisting(root)
	if !ok {
		t.Fatal("session host unavailable after association")
	}
	lookup, err := client.Do(sessions.Request{Op: "lookup-session", Key: key})
	if err != nil || lookup.Error != "" || lookup.Session == nil {
		t.Fatalf("lookup after association: err=%v response=%+v", err, lookup)
	}
	if lookup.Session.Key != sessions.NoteKey(notePath) || !sameIntakePath(lookup.Session.NotePath, notePath) ||
		lookup.Session.Intake == nil || !lookup.Session.Intake.Associated ||
		lookup.Session.Title != "Rollout specification" || lookup.Session.CardKey != cardKey ||
		lookup.Session.ColumnKey != columnKey || lookup.Session.BoardColumn != 2 {
		t.Fatalf("associated session = %+v intake=%+v", lookup.Session, lookup.Session.Intake)
	}
	record, err := os.ReadFile(filepath.Join(intakeTestJournalDir(root, key), "intake-op-spec-1.json"))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(record), `"phase": "completed"`) || !strings.Contains(string(record), notePath) {
		t.Fatalf("journal record = %s", record)
	}

	// Exact retry returns the journaled result and retries association
	// idempotently without another note, task, provider or board write.
	code, againOut, errOut := run(t, env, baseArgs...)
	if code != 0 {
		t.Fatalf("repeat intake-create = %d out=%s err=%s", code, againOut, errOut)
	}
	again := decodeJSONOutput(t, againOut)
	if again["notePath"] != notePath || again["cardKey"] != cardKey || again["associated"] != true {
		t.Fatalf("repeated result = %#v", again)
	}
	if got, _ := os.ReadFile(board); string(got) != string(updatedBoard) {
		t.Fatalf("repeat changed board:\n%s", got)
	}
	if got, _ := os.ReadFile(notePath); string(got) != string(note) {
		t.Fatalf("repeat changed note:\n%s", got)
	}
	if count := strings.Count(string(updatedBoard), "[[Rollout specification]]"); count != 1 {
		t.Fatalf("linked task count = %d, want 1", count)
	}

	// The same stable operation key cannot be rebound to another request.
	conflict := append([]string(nil), baseArgs...)
	conflict[13] = "Another title"
	code, _, errOut = run(t, env, conflict...)
	if code == 0 || !strings.Contains(strings.ToLower(errOut), "bound") && !strings.Contains(errOut, "conflict") {
		t.Fatalf("operation conflict = %d err=%q", code, errOut)
	}
	// An already associated session refuses a new operation key.
	freshOp := append([]string(nil), baseArgs...)
	freshOp[5] = "op-spec-2"
	code, _, errOut = run(t, env, freshOp...)
	if code == 0 || !strings.Contains(strings.ToLower(errOut), "associated") {
		t.Fatalf("new operation on associated session = %d err=%q", code, errOut)
	}
	if got, _ := os.ReadFile(board); string(got) != string(updatedBoard) {
		t.Fatalf("refused repeat changed board:\n%s", got)
	}
}

type intakeFakeHost struct {
	mu               sync.Mutex
	session          sessions.SessionView
	associateCalls   int
	failFirstAttempt bool
}

func startIntakeFakeHost(t *testing.T, root string, view sessions.SessionView, failFirst bool) *intakeFakeHost {
	t.Helper()
	fake := &intakeFakeHost{session: view, failFirstAttempt: failFirst}
	socket := sessions.HostSocketPath(root)
	if err := os.MkdirAll(filepath.Dir(socket), 0o700); err != nil {
		t.Fatal(err)
	}
	_ = os.Remove(socket)
	listener, err := net.Listen("unix", socket)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_ = listener.Close()
		_ = os.Remove(socket)
	})
	go func() {
		for {
			conn, err := listener.Accept()
			if err != nil {
				return
			}
			go fake.serve(conn)
		}
	}()
	return fake
}

func (f *intakeFakeHost) serve(conn net.Conn) {
	defer conn.Close()
	var req sessions.Request
	if err := json.NewDecoder(bufio.NewReader(conn)).Decode(&req); err != nil {
		return
	}
	_ = json.NewEncoder(conn).Encode(f.handle(req))
}

func (f *intakeFakeHost) handle(req sessions.Request) sessions.Response {
	f.mu.Lock()
	defer f.mu.Unlock()
	switch req.Op {
	case "editor-state":
		return sessions.Response{Editor: &sessions.NoteEditorState{}}
	case "lookup-session":
		if req.Key != f.session.Key && req.Key != f.session.Intake.ProvisionalKey {
			return sessions.Response{}
		}
		view := f.session
		if view.Intake != nil {
			intake := *view.Intake
			view.Intake = &intake
		}
		return sessions.Response{Session: &view}
	case "associate-note":
		f.associateCalls++
		if f.failFirstAttempt && f.associateCalls == 1 {
			return sessions.Response{Error: "simulated association failure"}
		}
		note, err := filepath.Abs(req.NotePath)
		if err != nil {
			return sessions.Response{Error: err.Error()}
		}
		intake := *f.session.Intake
		intake.Associated = true
		f.session.Key = sessions.NoteKey(note)
		f.session.NotePath = note
		f.session.Intake = &intake
		if req.Title != "" {
			f.session.Title = req.Title
		}
		f.session.CardKey = req.CardKey
		f.session.ColumnKey = req.ColumnKey
		f.session.BoardColumn = req.BoardColumn
		view := f.session
		return sessions.Response{Session: &view, Snapshot: sessions.Snapshot{Sessions: []sessions.SessionView{view}}}
	default:
		return sessions.Response{Error: "unexpected operation " + req.Op}
	}
}

func TestCardCLIIntakeCreateRetriesAssociationAfterCreationFailure(t *testing.T) {
	dir := t.TempDir()
	board, _ := intakeBoardFixture(t, dir)
	key := "intake:retry-1"
	prompt := "Fix the intermittent launch failure."
	root := filepath.Join(dir, "sessions")
	view := sessions.SessionView{
		Key: key, Kind: sessions.SessionKindProvisional, BoardPath: board,
		Intake: &sessions.Intake{
			ProvisionalKey: key, InitialPrompt: prompt,
			PromptState: sessions.PromptDelivered,
		},
	}
	fake := startIntakeFakeHost(t, root, view, true)
	journalDir := filepath.Join(dir, "intake-journal")
	env := automationEnv(t, dir, map[string]string{
		"CROW_SESSION_ROOT":   root,
		"CROW_SESSION_KEY":    key,
		"CROW_BOARD_PATH":     board,
		"CROW_INTAKE_JOURNAL": journalDir,
	})
	snapshot, err := safeio.Read(board)
	if err != nil {
		t.Fatal(err)
	}
	args := []string{
		"card", "intake-create", "--operation-key", "op-retry-1",
		"--revision", snapshot.Revision.String(), "--column", "2",
		"--column-title", "Doing", "--title", "Fix launch failure",
		"--intent", "implementation", "--json",
	}

	code, out, errOut := run(t, env, args...)
	if code == 0 {
		t.Fatalf("first attempt unexpectedly succeeded: %s", out)
	}
	if !strings.Contains(strings.ToLower(errOut), "associat") || !strings.Contains(errOut, "op-retry-1") && !strings.Contains(strings.ToLower(errOut), "operation-key") {
		t.Fatalf("first attempt stderr = %q", errOut)
	}
	partial := decodeJSONOutput(t, out)
	notePath, _ := partial["notePath"].(string)
	if notePath == "" || partial["associated"] != false || partial["error"] == nil {
		t.Fatalf("partial result = %#v", partial)
	}
	firstBoard, _ := os.ReadFile(board)
	if strings.Count(string(firstBoard), "[[Fix launch failure]]") != 1 {
		t.Fatalf("first attempt did not create exactly one task:\n%s", firstBoard)
	}
	firstNote, err := os.ReadFile(notePath)
	if err != nil {
		t.Fatal(err)
	}
	record, err := os.ReadFile(filepath.Join(intakeTestJournalDir(root, key), "intake-op-retry-1.json"))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(record), `"phase": "completed"`) {
		t.Fatalf("journal was not completed after card creation:\n%s", record)
	}

	// Retry with the same stable operation key retries association only.
	code, out, errOut = run(t, env, args...)
	if code != 0 {
		t.Fatalf("retry intake-create = %d out=%s err=%s", code, out, errOut)
	}
	completed := decodeJSONOutput(t, out)
	if completed["notePath"] != notePath || completed["associated"] != true {
		t.Fatalf("retry result = %#v", completed)
	}
	if fake.associateCalls != 2 {
		t.Fatalf("association calls = %d, want 2", fake.associateCalls)
	}
	if got, _ := os.ReadFile(board); string(got) != string(firstBoard) {
		t.Fatalf("retry changed the board:\n%s", got)
	}
	if got, _ := os.ReadFile(notePath); string(got) != string(firstNote) {
		t.Fatalf("retry changed the note:\n%s", got)
	}
	client, ok := sessions.AttachExisting(root)
	if !ok {
		t.Fatal("fake host unavailable")
	}
	lookup, err := client.Do(sessions.Request{Op: "lookup-session", Key: key})
	if err != nil || lookup.Error != "" || lookup.Session == nil || lookup.Session.Intake == nil || !lookup.Session.Intake.Associated {
		t.Fatalf("association was not confirmed: err=%v response=%+v", err, lookup)
	}
}

func TestCardCLIIntakeCreateRetriesCompletedAssociationWithoutCurrentBoard(t *testing.T) {
	mutations := []struct {
		name   string
		mutate func(t *testing.T, board string)
	}{
		{
			name: "columns_reordered_and_renamed",
			mutate: func(t *testing.T, board string) {
				t.Helper()
				text := "---\r\nkanban-plugin: board\r\n---\r\n## Something else\r\n- [ ] Moved\r\n## Renamed\r\n- [ ] Column\r\n"
				if err := os.WriteFile(board, []byte(text), 0o600); err != nil {
					t.Fatal(err)
				}
			},
		},
		{
			name: "board_unavailable",
			mutate: func(t *testing.T, board string) {
				t.Helper()
				if err := os.Remove(board); err != nil {
					t.Fatal(err)
				}
			},
		},
	}
	for _, tc := range mutations {
		t.Run(tc.name, func(t *testing.T) {
			dir := t.TempDir()
			board, _ := intakeBoardFixture(t, dir)
			key := "intake:completed-retry-1"
			prompt := "Fix the intermittent launch failure."
			root := filepath.Join(dir, "sessions")
			view := sessions.SessionView{
				Key: key, Kind: sessions.SessionKindProvisional, BoardPath: board,
				Intake: &sessions.Intake{
					ProvisionalKey: key, InitialPrompt: prompt,
					PromptState: sessions.PromptDelivered,
				},
			}
			fake := startIntakeFakeHost(t, root, view, true)
			journalDir := filepath.Join(dir, "intake-journal")
			env := automationEnv(t, dir, map[string]string{
				"CROW_SESSION_ROOT":   root,
				"CROW_SESSION_KEY":    key,
				"CROW_BOARD_PATH":     board,
				"CROW_INTAKE_JOURNAL": journalDir,
			})
			snapshot, err := safeio.Read(board)
			if err != nil {
				t.Fatal(err)
			}
			args := []string{
				"card", "intake-create", "--operation-key", "op-completed-retry-1",
				"--revision", snapshot.Revision.String(), "--column", "2",
				"--column-title", "Doing", "--title", "Fix launch failure",
				"--intent", "implementation", "--json",
			}

			code, out, errOut := run(t, env, args...)
			if code == 0 {
				t.Fatalf("first attempt unexpectedly succeeded: %s", out)
			}
			partial := decodeJSONOutput(t, out)
			notePath, _ := partial["notePath"].(string)
			if notePath == "" || partial["associated"] != false || partial["error"] == nil {
				t.Fatalf("partial result = %#v (stderr=%q)", partial, errOut)
			}
			record, err := os.ReadFile(filepath.Join(intakeTestJournalDir(root, key), "intake-op-completed-retry-1.json"))
			if err != nil {
				t.Fatal(err)
			}
			if !strings.Contains(string(record), `"phase": "completed"`) {
				t.Fatalf("journal was not completed after card creation:\n%s", record)
			}
			firstNote, err := os.ReadFile(notePath)
			if err != nil {
				t.Fatal(err)
			}

			tc.mutate(t, board)
			afterMutation, mutationErr := os.ReadFile(board)

			code, out, errOut = run(t, env, args...)
			if code != 0 {
				t.Fatalf("completed retry = %d out=%s err=%s", code, out, errOut)
			}
			completed := decodeJSONOutput(t, out)
			if completed["notePath"] != notePath || completed["associated"] != true {
				t.Fatalf("completed retry result = %#v", completed)
			}
			if fake.associateCalls != 2 {
				t.Fatalf("association calls = %d, want 2", fake.associateCalls)
			}
			if mutationErr == nil {
				if got, err := os.ReadFile(board); err != nil || string(got) != string(afterMutation) {
					t.Fatalf("completed retry changed board: err=%v\n%s", err, got)
				}
			} else if _, err := os.ReadFile(board); !os.IsNotExist(err) {
				t.Fatalf("completed retry recreated unavailable board: %v", err)
			}
			if got, err := os.ReadFile(notePath); err != nil || string(got) != string(firstNote) {
				t.Fatalf("completed retry changed note: err=%v\n%s", err, got)
			}
			client, ok := sessions.AttachExisting(root)
			if !ok {
				t.Fatal("fake host unavailable")
			}
			lookup, err := client.Do(sessions.Request{Op: "lookup-session", Key: key})
			if err != nil || lookup.Error != "" || lookup.Session == nil || lookup.Session.Intake == nil ||
				!lookup.Session.Intake.Associated || !sameIntakePath(lookup.Session.NotePath, notePath) {
				t.Fatalf("association was not confirmed: err=%v response=%+v", err, lookup)
			}
		})
	}
}

type intakeBlockingHost struct {
	mu                    sync.Mutex
	session               sessions.SessionView
	lookupCalls           int
	associateCalls        int
	twoLookups            chan struct{}
	twoLookupsOnce        sync.Once
	firstAssociateEntered chan struct{}
	firstAssociateOnce    sync.Once
	releaseFirstAssociate chan struct{}
}

func startIntakeBlockingHost(t *testing.T, root string, view sessions.SessionView) *intakeBlockingHost {
	t.Helper()
	fake := &intakeBlockingHost{
		session:               view,
		twoLookups:            make(chan struct{}),
		firstAssociateEntered: make(chan struct{}),
		releaseFirstAssociate: make(chan struct{}),
	}
	socket := sessions.HostSocketPath(root)
	if err := os.MkdirAll(filepath.Dir(socket), 0o700); err != nil {
		t.Fatal(err)
	}
	_ = os.Remove(socket)
	listener, err := net.Listen("unix", socket)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_ = listener.Close()
		_ = os.Remove(socket)
	})
	go func() {
		for {
			conn, err := listener.Accept()
			if err != nil {
				return
			}
			go fake.serve(conn)
		}
	}()
	return fake
}

func (f *intakeBlockingHost) serve(conn net.Conn) {
	defer conn.Close()
	var req sessions.Request
	if err := json.NewDecoder(bufio.NewReader(conn)).Decode(&req); err != nil {
		return
	}
	_ = json.NewEncoder(conn).Encode(f.handle(req))
}

func (f *intakeBlockingHost) handle(req sessions.Request) sessions.Response {
	switch req.Op {
	case "editor-state":
		return sessions.Response{Editor: &sessions.NoteEditorState{}}
	case "lookup-session":
		f.mu.Lock()
		f.lookupCalls++
		if f.lookupCalls >= 2 {
			f.twoLookupsOnce.Do(func() { close(f.twoLookups) })
		}
		view := f.session
		if view.Intake != nil {
			intake := *view.Intake
			view.Intake = &intake
		}
		f.mu.Unlock()
		if view.Key != req.Key && (view.Intake == nil || view.Intake.ProvisionalKey != req.Key) {
			return sessions.Response{}
		}
		return sessions.Response{Session: &view}
	case "associate-note":
		f.mu.Lock()
		f.associateCalls++
		first := f.associateCalls == 1
		f.mu.Unlock()
		if first {
			f.firstAssociateOnce.Do(func() { close(f.firstAssociateEntered) })
			<-f.releaseFirstAssociate
		}
		f.mu.Lock()
		defer f.mu.Unlock()
		if f.session.Intake == nil {
			return sessions.Response{Error: "provisional intake metadata is missing"}
		}
		note, err := filepath.Abs(req.NotePath)
		if err != nil {
			return sessions.Response{Error: err.Error()}
		}
		targetKey := sessions.NoteKey(note)
		if f.session.Intake.Associated {
			if strings.TrimSpace(f.session.NotePath) == "" || sessions.NoteKey(f.session.NotePath) != targetKey {
				return sessions.Response{Error: "the session is already associated with another note: " + f.session.NotePath}
			}
		}
		intake := *f.session.Intake
		intake.Associated = true
		f.session.Key = targetKey
		f.session.NotePath = note
		f.session.Intake = &intake
		if req.Title != "" {
			f.session.Title = req.Title
		}
		f.session.CardKey = req.CardKey
		f.session.ColumnKey = req.ColumnKey
		f.session.BoardColumn = req.BoardColumn
		view := f.session
		return sessions.Response{Session: &view, Snapshot: sessions.Snapshot{Sessions: []sessions.SessionView{view}}}
	default:
		return sessions.Response{Error: "unexpected operation " + req.Op}
	}
}

func TestCardCLIIntakeCreateSerializesSameSessionDifferentOperationKeys(t *testing.T) {
	dir := t.TempDir()
	board, _ := intakeBoardFixture(t, dir)
	key := "intake:concurrent-1"
	prompt := "Handle the concurrent intake safely."
	root := filepath.Join(dir, "sessions")
	view := sessions.SessionView{
		Key: key, Kind: sessions.SessionKindProvisional, BoardPath: board,
		Intake: &sessions.Intake{
			ProvisionalKey: key, InitialPrompt: prompt,
			PromptState: sessions.PromptDelivered,
		},
	}
	fake := startIntakeBlockingHost(t, root, view)
	journalDir := filepath.Join(dir, "intake-journal")
	env := automationEnv(t, dir, map[string]string{
		"CROW_SESSION_ROOT":   root,
		"CROW_SESSION_KEY":    key,
		"CROW_BOARD_PATH":     board,
		"CROW_INTAKE_JOURNAL": journalDir,
	})
	initial, err := safeio.Read(board)
	if err != nil {
		t.Fatal(err)
	}
	argsA := []string{
		"card", "intake-create", "--operation-key", "op-concurrent-a",
		"--revision", initial.Revision.String(), "--column", "2",
		"--column-title", "Doing", "--title", "First concurrent card",
		"--intent", "implementation", "--json",
	}
	type result struct {
		code   int
		out    string
		errOut string
	}
	resultA := make(chan result, 1)
	go func() {
		code, out, errOut := run(t, env, argsA...)
		resultA <- result{code: code, out: out, errOut: errOut}
	}()
	select {
	case <-fake.firstAssociateEntered:
	case <-time.After(5 * time.Second):
		t.Fatal("first intake did not reach association")
	}
	updated, err := safeio.Read(board)
	if err != nil {
		t.Fatal(err)
	}
	argsB := []string{
		"card", "intake-create", "--operation-key", "op-concurrent-b",
		"--revision", updated.Revision.String(), "--column", "2",
		"--column-title", "Doing", "--title", "Second concurrent card",
		"--intent", "specification", "--json",
	}
	resultB := make(chan result, 1)
	go func() {
		code, out, errOut := run(t, env, argsB...)
		resultB <- result{code: code, out: out, errOut: errOut}
	}()
	select {
	case <-fake.twoLookups:
	case <-time.After(5 * time.Second):
		close(fake.releaseFirstAssociate)
		t.Fatal("second intake did not consult host state")
	}
	close(fake.releaseFirstAssociate)

	var first, second result
	select {
	case first = <-resultA:
	case <-time.After(5 * time.Second):
		t.Fatal("first intake did not finish")
	}
	select {
	case second = <-resultB:
	case <-time.After(5 * time.Second):
		t.Fatal("second intake did not finish")
	}
	boardBytes, err := os.ReadFile(board)
	if err != nil {
		t.Fatal(err)
	}
	if count := strings.Count(string(boardBytes), "[["); count != 1 {
		t.Fatalf("board has %d created task link(s), want 1:\n%s", count, boardBytes)
	}
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	noteFiles := 0
	for _, entry := range entries {
		if !entry.IsDir() && strings.HasSuffix(entry.Name(), ".md") && entry.Name() != "Board.md" {
			noteFiles++
		}
	}
	if noteFiles != 1 {
		t.Fatalf("created note files = %d, want 1; A=%+v B=%+v", noteFiles, first, second)
	}
	successes := 0
	if first.code == 0 {
		successes++
	}
	if second.code == 0 {
		successes++
	}
	if successes != 1 {
		t.Fatalf("successful intake calls = %d, want 1; A=%+v B=%+v", successes, first, second)
	}
	loser := second
	if second.code == 0 {
		loser = first
	}
	if strings.TrimSpace(loser.errOut) == "" {
		t.Fatalf("losing concurrent intake reported no error: %+v", loser)
	}
	client, ok := sessions.AttachExisting(root)
	if !ok {
		t.Fatal("fake host unavailable")
	}
	lookup, err := client.Do(sessions.Request{Op: "lookup-session", Key: key})
	if err != nil || lookup.Error != "" || lookup.Session == nil || lookup.Session.Intake == nil || !lookup.Session.Intake.Associated {
		t.Fatalf("session was not associated: err=%v response=%+v", err, lookup)
	}
}

func TestCardCLIIntakeCreateRejectsNonProvisionalAndMissingInputs(t *testing.T) {
	dir := t.TempDir()
	board, _ := intakeBoardFixture(t, dir)
	snapshot, err := safeio.Read(board)
	if err != nil {
		t.Fatal(err)
	}
	env := automationEnv(t, dir, map[string]string{
		"CROW_SESSION_ROOT":   filepath.Join(dir, "sessions"),
		"CROW_INTAKE_JOURNAL": filepath.Join(dir, "intake-journal"),
	})
	// Missing session key, operation key, revision, column and title are refused
	// without side effects.
	cases := [][]string{
		{"card", "intake-create", "--operation-key", "op", "--revision", snapshot.Revision.String(), "--column", "1", "--column-title", "Doing", "--title", "T"},
		{"card", "intake-create", "--session", "intake:x", "--revision", snapshot.Revision.String(), "--column", "1", "--column-title", "Doing", "--title", "T"},
		{"card", "intake-create", "--session", "intake:x", "--operation-key", "op", "--column", "1", "--column-title", "Doing", "--title", "T"},
		{"card", "intake-create", "--session", "intake:x", "--operation-key", "op", "--revision", snapshot.Revision.String(), "--column-title", "Doing", "--title", "T"},
		{"card", "intake-create", "--session", "intake:x", "--operation-key", "op", "--revision", snapshot.Revision.String(), "--column", "1", "--title", "T"},
		{"card", "intake-create", "--session", "intake:x", "--operation-key", "op", "--revision", snapshot.Revision.String(), "--column", "1", "--column-title", "Doing"},
	}
	for _, args := range cases {
		code, _, errOut := run(t, env, args...)
		if code == 0 || errOut == "" {
			t.Fatalf("missing input %v = %d err=%q", args, code, errOut)
		}
	}
	if got, _ := os.ReadFile(board); string(got) != string([]byte("---\r\nkanban-plugin: board\r\n---\r\n## Doing\r\n- [ ] Existing\r\n## Doing\r\n- [ ] Later\r\n## Spec\r\n- [ ] Draft\r\n")) {
		t.Fatalf("validation failures changed board:\n%s", got)
	}
}

func TestCardCLIIntakeHelpDocumentsCommands(t *testing.T) {
	dir := t.TempDir()
	env := automationEnv(t, dir, nil)
	code, out, _ := run(t, env, "help")
	if code != 0 {
		t.Fatalf("help = %d", code)
	}
	for _, want := range []string{"crow card intake-context", "crow card intake-create", "--operation-key", "--revision", "--column-title"} {
		if !strings.Contains(out, want) {
			t.Errorf("help missing %q", want)
		}
	}
}

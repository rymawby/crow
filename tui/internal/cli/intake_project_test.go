package cli

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"crow/tui/internal/agents"
	"crow/tui/internal/safeio"
	"crow/tui/internal/sessions"
)

func intakeProjectBoardFixture(t *testing.T, dir, project string) (string, string) {
	t.Helper()
	board := filepath.Join(dir, "Board.md")
	front := "---\r\nkanban-plugin: board\r\n"
	if project != "" {
		front += "project: " + project + "\r\n"
	}
	front += "---\r\n"
	text := front + "## Doing\r\n- [ ] Existing\r\n## Doing\r\n- [ ] Later\r\n## Spec\r\n- [ ] Draft\r\n"
	if err := os.WriteFile(board, []byte(text), 0o600); err != nil {
		t.Fatal(err)
	}
	return board, text
}

func openIntakeProvisionalWithProject(t *testing.T, root, key, board, prompt, project string) {
	t.Helper()
	client, ok := sessions.AttachExisting(root)
	if !ok {
		t.Fatal("session host unavailable")
	}
	resp, err := client.Do(sessions.Request{
		Op: "open-provisional-agent", Key: key, InitialPrompt: prompt,
		BoardPath: board, WorkingFolder: filepath.Dir(board),
		Project: project, Provider: agents.ProviderPi,
	})
	if err != nil || resp.Error != "" {
		t.Fatalf("open provisional: err=%v response=%q", err, resp.Error)
	}
}

func listCreatedNotes(t *testing.T, dir string) []string {
	t.Helper()
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	var notes []string
	for _, entry := range entries {
		if !entry.IsDir() && strings.HasSuffix(entry.Name(), ".md") && entry.Name() != "Board.md" {
			notes = append(notes, entry.Name())
		}
	}
	return notes
}

func TestCardCLIIntakeCreatePropagatesBoardProjectThroughHostAndNote(t *testing.T) {
	dir := t.TempDir()
	board, originalBoard := intakeProjectBoardFixture(t, dir, "PopScreen")
	key := "intake:project-create-1"
	prompt := "Implement the mapped project intake propagation."
	root := startIntakeSessionHost(t, dir)
	openIntakeProvisionalWithProject(t, root, key, board, prompt, "PopScreen")
	journalDir := filepath.Join(dir, "caller-journal")
	env := automationEnv(t, dir, map[string]string{
		"CROW_SESSION_ROOT":   root,
		"CROW_SESSION_KEY":    key,
		"CROW_BOARD_PATH":     board,
		"CROW_INTAKE_JOURNAL": journalDir,
	})

	code, out, errOut := run(t, env, "card", "intake-context", "--json")
	if code != 0 {
		t.Fatalf("intake-context = %d out=%s err=%s", code, out, errOut)
	}
	ctx := decodeJSONOutput(t, out)
	if ctx["project"] != "PopScreen" {
		t.Fatalf("intake context project = %#v, want PopScreen", ctx["project"])
	}

	snapshot, err := safeio.Read(board)
	if err != nil {
		t.Fatal(err)
	}
	args := []string{
		"card", "intake-create", "--session", key, "--operation-key", "op-project-1",
		"--revision", snapshot.Revision.String(), "--column", "2",
		"--column-title", "Doing", "--title", "Project propagation card",
		"--intent", "implementation", "--json",
	}
	code, out, errOut = run(t, env, args...)
	if code != 0 {
		t.Fatalf("intake-create = %d out=%s err=%s", code, out, errOut)
	}
	created := decodeJSONOutput(t, out)
	if created["project"] != "PopScreen" {
		t.Fatalf("created project = %#v, want PopScreen", created["project"])
	}
	notePath, _ := created["notePath"].(string)
	if notePath == "" || created["associated"] != true {
		t.Fatalf("created = %#v", created)
	}
	note, err := os.ReadFile(notePath)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(note), "project: PopScreen\n") {
		t.Fatalf("created note missing project front matter:\n%s", note)
	}
	updatedBoard, err := os.ReadFile(board)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(updatedBoard), "project: PopScreen\r\n") {
		t.Fatalf("board project changed or line endings normalized:\n%s", updatedBoard)
	}
	if strings.Count(string(updatedBoard), "[[Project propagation card]]") != 1 {
		t.Fatalf("created board link count != 1:\n%s", updatedBoard)
	}
	record, err := os.ReadFile(filepath.Join(intakeTestJournalDir(root, key), "intake-op-project-1.json"))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(record), `"project": "PopScreen"`) || !strings.Contains(string(record), `"phase": "completed"`) {
		t.Fatalf("journal record did not retain project:\n%s", record)
	}
	client, ok := sessions.AttachExisting(root)
	if !ok {
		t.Fatal("session host unavailable")
	}
	lookup, err := client.Do(sessions.Request{Op: "lookup-session", Key: key})
	if err != nil || lookup.Error != "" || lookup.Session == nil {
		t.Fatalf("lookup after association: err=%v response=%+v", err, lookup)
	}
	if lookup.Session.Project != "PopScreen" || lookup.Session.Intake == nil || !lookup.Session.Intake.Associated {
		t.Fatalf("associated session lost project or association: %+v", lookup.Session)
	}

	// Exact retry reuses the journaled project and creates nothing new.
	code, againOut, errOut := run(t, env, args...)
	if code != 0 {
		t.Fatalf("repeat intake-create = %d out=%s err=%s", code, againOut, errOut)
	}
	again := decodeJSONOutput(t, againOut)
	if again["notePath"] != notePath || again["associated"] != true || again["project"] != "PopScreen" {
		t.Fatalf("repeated result = %#v", again)
	}
	if got, _ := os.ReadFile(board); string(got) != string(updatedBoard) {
		t.Fatalf("repeat changed board:\n%s", got)
	}
	if got, _ := os.ReadFile(notePath); string(got) != string(note) {
		t.Fatalf("repeat changed note:\n%s", got)
	}
	if notes := listCreatedNotes(t, dir); len(notes) != 1 {
		t.Fatalf("created notes = %v, want exactly one", notes)
	}
	if entries, err := os.ReadDir(journalDir); err == nil && len(entries) != 0 {
		t.Fatalf("caller-selected journal received entries: %v", entries)
	} else if err != nil && !os.IsNotExist(err) {
		t.Fatalf("inspect caller journal: %v", err)
	}
	if originalBoard == string(updatedBoard) {
		t.Fatal("fixture did not record a board change")
	}
}

func TestCardCLIIntakeCreateRejectsMismatchedSessionBoardProjectAndInvalidFrontmatter(t *testing.T) {
	cases := []struct {
		name           string
		boardProject   string
		sessionProject string
		boardText      string
	}{
		{name: "session differs", boardProject: "PopScreen", sessionProject: "Other"},
		{name: "session missing", boardProject: "PopScreen", sessionProject: ""},
		{name: "board missing project", boardProject: "", sessionProject: "PopScreen"},
		{
			name:           "malformed frontmatter",
			boardProject:   "",
			sessionProject: "",
			boardText:      "---\r\nkanban-plugin: board\r\nproject: [broken\r\n---\r\n## Doing\r\n- [ ] Existing\r\n",
		},
		{
			name:           "non-string project",
			boardProject:   "",
			sessionProject: "",
			boardText:      "---\r\nkanban-plugin: board\r\nproject: 123\r\n---\r\n## Doing\r\n- [ ] Existing\r\n",
		},
		{
			name:           "empty project",
			boardProject:   "",
			sessionProject: "",
			boardText:      "---\r\nkanban-plugin: board\r\nproject:   \r\n---\r\n## Doing\r\n- [ ] Existing\r\n",
		},
		{
			name:           "invalid frontmatter without project",
			boardProject:   "",
			sessionProject: "",
			boardText:      "---\r\nkanban-plugin: [broken\r\n---\r\n## Doing\r\n- [ ] Existing\r\n",
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			dir := t.TempDir()
			var board, originalBoard string
			if tc.boardText != "" {
				board = filepath.Join(dir, "Board.md")
				originalBoard = tc.boardText
				if err := os.WriteFile(board, []byte(originalBoard), 0o600); err != nil {
					t.Fatal(err)
				}
			} else {
				board, originalBoard = intakeProjectBoardFixture(t, dir, tc.boardProject)
			}
			key := "intake:project-reject"
			prompt := "Do not create against a mismatched project."
			root := filepath.Join(dir, "sessions")
			view := sessions.SessionView{
				Key: key, Kind: sessions.SessionKindProvisional, BoardPath: board,
				Project: tc.sessionProject,
				Intake: &sessions.Intake{
					ProvisionalKey: key, InitialPrompt: prompt,
					PromptState: sessions.PromptDelivered,
				},
			}
			fake := startIntakeFakeHost(t, root, view, false)
			env := automationEnv(t, dir, map[string]string{
				"CROW_SESSION_ROOT": root,
				"CROW_SESSION_KEY":  key,
				"CROW_BOARD_PATH":   board,
			})
			snapshot, err := safeio.Read(board)
			if err != nil {
				t.Fatal(err)
			}
			args := []string{
				"card", "intake-create", "--operation-key", "op-project-reject",
				"--revision", snapshot.Revision.String(), "--column", "2",
				"--column-title", "Doing", "--title", "Rejected project card",
				"--intent", "implementation", "--json",
			}
			code, out, errOut := run(t, env, args...)
			if code == 0 {
				t.Fatalf("mismatched/invalid project request succeeded: out=%s err=%s", out, errOut)
			}
			lowered := strings.ToLower(errOut)
			if !strings.Contains(lowered, "project") && !strings.Contains(lowered, "front matter") && !strings.Contains(lowered, "column") {
				t.Fatalf("error = %q, want project/front matter context", errOut)
			}
			if fake.associateCalls != 0 {
				t.Fatalf("association calls = %d, want 0", fake.associateCalls)
			}
			if got, _ := os.ReadFile(board); string(got) != originalBoard {
				t.Fatalf("rejected request changed board:\n%s", got)
			}
			if notes := listCreatedNotes(t, dir); len(notes) != 0 {
				t.Fatalf("rejected request created notes: %v", notes)
			}
			if _, err := os.Stat(intakeTestClaimPath(root, key)); !os.IsNotExist(err) {
				t.Fatalf("rejected request left ownership claim: %v", err)
			}
		})
	}
}

func TestCardCLIIntakeCreateRejectsStaleRevisionAfterBoardProjectChange(t *testing.T) {
	dir := t.TempDir()
	board, _ := intakeProjectBoardFixture(t, dir, "PopScreen")
	key := "intake:project-stale"
	prompt := "Use the reviewed board revision and current project."
	root := filepath.Join(dir, "sessions")
	view := sessions.SessionView{
		Key: key, Kind: sessions.SessionKindProvisional, BoardPath: board,
		Project: "PopScreen",
		Intake: &sessions.Intake{
			ProvisionalKey: key, InitialPrompt: prompt,
			PromptState: sessions.PromptDelivered,
		},
	}
	fake := startIntakeFakeHost(t, root, view, false)
	env := automationEnv(t, dir, map[string]string{
		"CROW_SESSION_ROOT": root,
		"CROW_SESSION_KEY":  key,
		"CROW_BOARD_PATH":   board,
	})
	initial, err := safeio.Read(board)
	if err != nil {
		t.Fatal(err)
	}
	// The board changes to another project after the session was opened.
	changed := strings.ReplaceAll(initial.Text, "project: PopScreen", "project: Other")
	if err := os.WriteFile(board, []byte(changed), 0o600); err != nil {
		t.Fatal(err)
	}
	code, _, errOut := run(t, env,
		"card", "intake-create", "--operation-key", "op-project-stale",
		"--revision", initial.Revision.String(), "--column", "2",
		"--column-title", "Doing", "--title", "Stale project card",
		"--intent", "implementation", "--json")
	if code == 0 {
		t.Fatal("stale revision after project change was accepted")
	}
	if !strings.Contains(strings.ToLower(errOut), "changed") && !strings.Contains(strings.ToLower(errOut), "project") {
		t.Fatalf("error = %q, want changed/project context", errOut)
	}
	if fake.associateCalls != 0 {
		t.Fatalf("association calls = %d, want 0", fake.associateCalls)
	}
	if got, _ := os.ReadFile(board); string(got) != changed {
		t.Fatalf("stale rejection changed board:\n%s", got)
	}
	if notes := listCreatedNotes(t, dir); len(notes) != 0 {
		t.Fatalf("stale rejection created notes: %v", notes)
	}
}

func TestCardCLIIntakeCreateRetainsProjectAcrossAssociationRetryAndRejectsMismatchedSession(t *testing.T) {
	dir := t.TempDir()
	board, originalBoard := intakeProjectBoardFixture(t, dir, "PopScreen")
	key := "intake:project-retry"
	prompt := "Retain the board project across an association retry."
	root := filepath.Join(dir, "sessions")
	view := sessions.SessionView{
		Key: key, Kind: sessions.SessionKindProvisional, BoardPath: board,
		Project: "PopScreen",
		Intake: &sessions.Intake{
			ProvisionalKey: key, InitialPrompt: prompt,
			PromptState: sessions.PromptDelivered,
		},
	}
	fake := startIntakeFakeHost(t, root, view, true)
	env := automationEnv(t, dir, map[string]string{
		"CROW_SESSION_ROOT": root,
		"CROW_SESSION_KEY":  key,
		"CROW_BOARD_PATH":   board,
	})
	snapshot, err := safeio.Read(board)
	if err != nil {
		t.Fatal(err)
	}
	args := []string{
		"card", "intake-create", "--operation-key", "op-project-retry",
		"--revision", snapshot.Revision.String(), "--column", "2",
		"--column-title", "Doing", "--title", "Retained project card",
		"--intent", "implementation", "--json",
	}
	code, out, errOut := run(t, env, args...)
	if code == 0 {
		t.Fatalf("first attempt unexpectedly succeeded: %s", out)
	}
	if !strings.Contains(strings.ToLower(errOut), "associat") {
		t.Fatalf("first attempt error = %q", errOut)
	}
	partial := decodeJSONOutput(t, out)
	notePath, _ := partial["notePath"].(string)
	if notePath == "" || partial["associated"] != false {
		t.Fatalf("partial result = %#v", partial)
	}
	firstBoard, err := os.ReadFile(board)
	if err != nil {
		t.Fatal(err)
	}
	firstNote, err := os.ReadFile(notePath)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(firstNote), "project: PopScreen\n") {
		t.Fatalf("first note missing project:\n%s", firstNote)
	}
	if originalBoard == string(firstBoard) || strings.Count(string(firstBoard), "[[Retained project card]]") != 1 {
		t.Fatalf("first attempt board state unexpected:\n%s", firstBoard)
	}

	// The session project no longer matches the journaled creation: fail closed
	// before association, without another card or note.
	fake.mu.Lock()
	fake.session.Project = "Other"
	fake.mu.Unlock()
	code, _, errOut = run(t, env, args...)
	if code == 0 {
		t.Fatal("retry with mismatched session project succeeded")
	}
	if !strings.Contains(strings.ToLower(errOut), "project") && !strings.Contains(strings.ToLower(errOut), "bound") && !strings.Contains(strings.ToLower(errOut), "conflict") {
		t.Fatalf("mismatched project retry error = %q", errOut)
	}
	if fake.associateCalls != 1 {
		t.Fatalf("association calls after rejected retry = %d, want 1", fake.associateCalls)
	}
	if got, _ := os.ReadFile(board); string(got) != string(firstBoard) {
		t.Fatalf("rejected retry changed board:\n%s", got)
	}
	if got, _ := os.ReadFile(notePath); string(got) != string(firstNote) {
		t.Fatalf("rejected retry changed note:\n%s", got)
	}
	if notes := listCreatedNotes(t, dir); len(notes) != 1 {
		t.Fatalf("rejected retry created notes: %v", notes)
	}

	fake.mu.Lock()
	fake.session.Project = "PopScreen"
	fake.mu.Unlock()
	code, out, errOut = run(t, env, args...)
	if code != 0 {
		t.Fatalf("matching retry = %d out=%s err=%s", code, out, errOut)
	}
	completed := decodeJSONOutput(t, out)
	if completed["notePath"] != notePath || completed["associated"] != true || completed["project"] != "PopScreen" {
		t.Fatalf("completed retry result = %#v", completed)
	}
	if fake.associateCalls != 2 {
		t.Fatalf("association calls = %d, want 2", fake.associateCalls)
	}
	if got, _ := os.ReadFile(board); string(got) != string(firstBoard) {
		t.Fatalf("completed retry changed board:\n%s", got)
	}
	if got, _ := os.ReadFile(notePath); string(got) != string(firstNote) {
		t.Fatalf("completed retry changed note:\n%s", got)
	}
}

package cli

import (
	"crypto/sha256"
	"encoding/hex"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"crow/tui/internal/safeio"
	"crow/tui/internal/sessions"
)

func intakeTestSessionHash(key string) string {
	sum := sha256.Sum256([]byte(key))
	return hex.EncodeToString(sum[:])
}

func intakeTestClaimPath(hostRoot, sessionKey string) string {
	return filepath.Join(hostRoot, "intake-claims", intakeTestSessionHash(sessionKey)+".json")
}

func intakeTestJournalDir(hostRoot, sessionKey string) string {
	return filepath.Join(hostRoot, "intake-journal", intakeTestSessionHash(sessionKey))
}

func intakeOwnershipFakeFixture(t *testing.T, failFirst bool) (dir, board, key, prompt, root, callerJournal string, env Env, fake *intakeFakeHost, revision string) {
	t.Helper()
	dir = t.TempDir()
	board, _ = intakeBoardFixture(t, dir)
	key = "intake:ownership-1"
	prompt = "Fix the intake ownership regression without duplicating cards."
	root = filepath.Join(dir, "sessions")
	if err := os.MkdirAll(root, 0o700); err != nil {
		t.Fatal(err)
	}
	view := sessions.SessionView{
		Key: key, Kind: sessions.SessionKindProvisional, BoardPath: board,
		Intake: &sessions.Intake{
			ProvisionalKey: key, InitialPrompt: prompt,
			PromptState: sessions.PromptDelivered,
		},
	}
	fake = startIntakeFakeHost(t, root, view, failFirst)
	callerJournal = filepath.Join(dir, "caller-journal")
	env = automationEnv(t, dir, map[string]string{
		"CROW_SESSION_ROOT":   root,
		"CROW_SESSION_KEY":    key,
		"CROW_BOARD_PATH":     board,
		"CROW_INTAKE_JOURNAL": callerJournal,
	})
	snapshot, err := safeio.Read(board)
	if err != nil {
		t.Fatal(err)
	}
	return dir, board, key, prompt, root, callerJournal, env, fake, snapshot.Revision.String()
}

func intakeCreateArgs(key, operationKey, revision, title, intent string, extra ...string) []string {
	args := []string{
		"card", "intake-create", "--session", key, "--operation-key", operationKey,
		"--revision", revision, "--column", "2", "--column-title", "Doing",
		"--title", title, "--intent", intent, "--json",
	}
	return append(args, extra...)
}

func TestIntakeCreateBindsRetryOwnershipAcrossKeysAndJournals(t *testing.T) {
	cases := []struct {
		name        string
		sameKey     bool
		sameJournal bool
	}{
		{name: "same_key_different_journal", sameKey: true, sameJournal: false},
		{name: "new_key_same_journal", sameKey: false, sameJournal: true},
		{name: "new_key_different_journal", sameKey: false, sameJournal: false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			dir, board, key, _, root, _, env, fake, revision := intakeOwnershipFakeFixture(t, true)
			_ = root
			args := intakeCreateArgs(key, "op-first", revision, "Bound intake card", "implementation")

			code, out, errOut := run(t, env, args...)
			if code == 0 {
				t.Fatalf("first attempt unexpectedly succeeded: %s", out)
			}
			if !strings.Contains(strings.ToLower(errOut), "associat") {
				t.Fatalf("first attempt did not fail association: %q", errOut)
			}
			partial := decodeJSONOutput(t, out)
			notePath, _ := partial["notePath"].(string)
			if notePath == "" || partial["associated"] != false {
				t.Fatalf("first partial result = %#v", partial)
			}
			boardAfterFirst, err := os.ReadFile(board)
			if err != nil {
				t.Fatal(err)
			}
			noteAfterFirst, err := os.ReadFile(notePath)
			if err != nil {
				t.Fatal(err)
			}
			if strings.Count(string(boardAfterFirst), "[[Bound intake card]]") != 1 {
				t.Fatalf("first attempt did not create exactly one card:\n%s", boardAfterFirst)
			}

			if tc.sameKey {
				// The exact same operation must still reuse the durable result
				// even when the caller changes the journal path.
				retryArgs := append([]string(nil), args...)
				if !tc.sameJournal {
					retryArgs = append(retryArgs, "--journal", filepath.Join(dir, "other-journal"))
				}
				code, out, errOut = run(t, env, retryArgs...)
				if code != 0 {
					t.Fatalf("same-key retry with another journal = %d out=%s err=%s", code, out, errOut)
				}
				completed := decodeJSONOutput(t, out)
				if completed["notePath"] != notePath || completed["associated"] != true {
					t.Fatalf("same-key retry result = %#v", completed)
				}
				if fake.associateCalls != 2 {
					t.Fatalf("association calls = %d, want 2", fake.associateCalls)
				}
			} else {
				// A new operation key, with the current board revision and
				// either journal path, must fail closed instead of creating a
				// second card/note for the same provisional session.
				snapshot, err := safeio.Read(board)
				if err != nil {
					t.Fatal(err)
				}
				retryArgs := intakeCreateArgs(key, "op-second", snapshot.Revision.String(), "Bound intake card", "implementation")
				if !tc.sameJournal {
					retryArgs = append(retryArgs, "--journal", filepath.Join(dir, "other-journal"))
				}
				code, out, errOut = run(t, env, retryArgs...)
				if code == 0 {
					t.Fatalf("second operation unexpectedly succeeded: %s", out)
				}
				lowered := strings.ToLower(errOut)
				if !strings.Contains(lowered, "bound") && !strings.Contains(lowered, "conflict") && !strings.Contains(lowered, "associated") {
					t.Fatalf("second operation error = %q", errOut)
				}
				if fake.associateCalls != 1 {
					t.Fatalf("association calls after refused retry = %d, want 1", fake.associateCalls)
				}
			}

			boardAfter, err := os.ReadFile(board)
			if err != nil {
				t.Fatal(err)
			}
			if string(boardAfter) != string(boardAfterFirst) {
				t.Fatalf("retry changed board:\n%s\nwant:\n%s", boardAfter, boardAfterFirst)
			}
			if strings.Count(string(boardAfter), "[[") != 1 {
				t.Fatalf("board has more than one created link:\n%s", boardAfter)
			}
			noteAfter, err := os.ReadFile(notePath)
			if err != nil {
				t.Fatal(err)
			}
			if string(noteAfter) != string(noteAfterFirst) {
				t.Fatalf("retry changed note:\n%s", noteAfter)
			}
			entries, err := os.ReadDir(dir)
			if err != nil {
				t.Fatal(err)
			}
			notes := 0
			for _, entry := range entries {
				if !entry.IsDir() && strings.HasSuffix(entry.Name(), ".md") && entry.Name() != "Board.md" {
					notes++
				}
			}
			if notes != 1 {
				t.Fatalf("created note files = %d, want 1", notes)
			}
		})
	}
}

func TestIntakeCreateNamespacesJournalAndClaimsPerSession(t *testing.T) {
	dir := t.TempDir()
	board, _ := intakeBoardFixture(t, dir)
	keyA, keyB := "intake:shared-session-a", "intake:shared-session-b"
	prompt := "Write the shared intake specification."
	root := startIntakeSessionHost(t, dir)
	openIntakeProvisional(t, root, keyA, board, prompt)
	openIntakeProvisional(t, root, keyB, board, prompt)
	callerJournal := filepath.Join(dir, "caller-journal")
	envFor := func(key string) Env {
		return automationEnv(t, dir, map[string]string{
			"CROW_SESSION_ROOT":   root,
			"CROW_SESSION_KEY":    key,
			"CROW_BOARD_PATH":     board,
			"CROW_INTAKE_JOURNAL": callerJournal,
		})
	}
	initial, err := safeio.Read(board)
	if err != nil {
		t.Fatal(err)
	}

	code, out, errOut := run(t, envFor(keyA),
		intakeCreateArgs(keyA, "shared-op", initial.Revision.String(), "Shared operation card", "implementation")...)
	if code != 0 {
		t.Fatalf("session A create = %d out=%s err=%s", code, out, errOut)
	}
	createdA := decodeJSONOutput(t, out)
	noteA, _ := createdA["notePath"].(string)
	if noteA == "" || createdA["cardKey"] == "" || createdA["associated"] != true {
		t.Fatalf("session A result = %#v", createdA)
	}

	updated, err := safeio.Read(board)
	if err != nil {
		t.Fatal(err)
	}
	code, out, errOut = run(t, envFor(keyB),
		intakeCreateArgs(keyB, "shared-op", updated.Revision.String(), "Shared operation card", "implementation")...)
	if code != 0 {
		t.Fatalf("session B create with same operation key = %d out=%s err=%s", code, out, errOut)
	}
	createdB := decodeJSONOutput(t, out)
	noteB, _ := createdB["notePath"].(string)
	if noteB == "" || createdB["cardKey"] == "" || createdB["associated"] != true {
		t.Fatalf("session B result = %#v", createdB)
	}
	if noteA == noteB {
		t.Fatalf("sessions shared a creation: A=%#v B=%#v", createdA, createdB)
	}
	boardBytes, err := os.ReadFile(board)
	if err != nil {
		t.Fatal(err)
	}
	if count := strings.Count(string(boardBytes), "[["); count != 2 {
		t.Fatalf("board created links = %d, want 2:\n%s", count, boardBytes)
	}
	for _, note := range []string{noteA, noteB} {
		if data, readErr := os.ReadFile(note); readErr != nil || len(data) == 0 {
			t.Fatalf("note %s unavailable: err=%v len=%d", note, readErr, len(data))
		}
	}
	for _, key := range []string{keyA, keyB} {
		recordPath := filepath.Join(intakeTestJournalDir(root, key), "intake-shared-op.json")
		record, err := os.ReadFile(recordPath)
		if err != nil {
			t.Fatalf("session journal %s: %v", recordPath, err)
		}
		if !strings.Contains(string(record), `"phase": "completed"`) {
			t.Fatalf("session journal %s = %s", recordPath, record)
		}
		claim, err := os.Stat(intakeTestClaimPath(root, key))
		if err != nil {
			t.Fatalf("session claim %s: %v", intakeTestClaimPath(root, key), err)
		}
		if claim.Mode().Perm() != 0o600 {
			t.Fatalf("claim %s mode = %o, want 600", key, claim.Mode().Perm())
		}
	}
	if entries, err := os.ReadDir(callerJournal); err == nil && len(entries) != 0 {
		t.Fatalf("caller-selected journal received entries: %v", entries)
	} else if err != nil && !os.IsNotExist(err) {
		t.Fatalf("inspect caller journal: %v", err)
	}
}

func TestIntakeCreatePersistsSecureHostRootClaim(t *testing.T) {
	dir, board, key, _, root, callerJournal, env, fake, revision := intakeOwnershipFakeFixture(t, false)
	_ = dir
	args := intakeCreateArgs(key, "op-secure-1", revision, "Secure claim card", "specification")
	code, out, errOut := run(t, env, args...)
	if code != 0 {
		t.Fatalf("intake-create = %d out=%s err=%s", code, out, errOut)
	}
	if fake.associateCalls != 1 {
		t.Fatalf("association calls = %d, want 1", fake.associateCalls)
	}
	claimPath := intakeTestClaimPath(root, key)
	info, err := os.Lstat(claimPath)
	if err != nil {
		t.Fatalf("claim file %s: %v", claimPath, err)
	}
	if !info.Mode().IsRegular() || info.Mode().Perm() != 0o600 {
		t.Fatalf("claim mode = %v, want regular 0600", info.Mode())
	}
	for _, directory := range []string{
		filepath.Join(root, "intake-claims"),
		filepath.Join(root, "intake-journal"),
		intakeTestJournalDir(root, key),
	} {
		dirInfo, err := os.Stat(directory)
		if err != nil {
			t.Fatalf("claim/journal directory %s: %v", directory, err)
		}
		if !dirInfo.IsDir() || dirInfo.Mode().Perm() != 0o700 {
			t.Fatalf("directory %s mode = %v, want dir 0700", directory, dirInfo.Mode())
		}
	}
	claimBytes, err := os.ReadFile(claimPath)
	if err != nil {
		t.Fatal(err)
	}
	claim := string(claimBytes)
	if !strings.Contains(claim, "op-secure-1") || !strings.Contains(claim, intakeTestSessionHash(key)) {
		t.Fatalf("claim does not record operation/session identity: %s", claim)
	}
	// The durable ownership claim stores only digests and identities, not the
	// submitted prompt or raw session key.
	view, err := lookupIntakeSession(env, key, board)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(claim, view.request) || strings.Contains(claim, key) {
		t.Fatalf("claim leaked request or raw session key: %s", claim)
	}
	if _, err := os.Stat(callerJournal); err == nil {
		t.Fatalf("caller-selected journal %s was created", callerJournal)
	} else if !os.IsNotExist(err) {
		t.Fatalf("inspect caller journal: %v", err)
	}
}

func TestIntakeCreateFailsClosedOnCorruptHostRootClaim(t *testing.T) {
	dir, board, key, _, root, _, env, fake, revision := intakeOwnershipFakeFixture(t, false)
	_ = dir
	claimPath := intakeTestClaimPath(root, key)
	if err := os.MkdirAll(filepath.Dir(claimPath), 0o700); err != nil {
		t.Fatal(err)
	}
	corrupt := []byte(`{"version":1,"session_hash":`)
	if err := os.WriteFile(claimPath, corrupt, 0o600); err != nil {
		t.Fatal(err)
	}
	before, err := os.ReadFile(board)
	if err != nil {
		t.Fatal(err)
	}
	code, out, errOut := run(t, env, intakeCreateArgs(key, "op-corrupt-1", revision, "Corrupt claim card", "implementation")...)
	if code == 0 {
		t.Fatalf("corrupt claim unexpectedly allowed creation: %s", out)
	}
	if !strings.Contains(strings.ToLower(errOut), "claim") && !strings.Contains(strings.ToLower(errOut), "ownership") {
		t.Fatalf("corrupt claim error = %q", errOut)
	}
	if fake.associateCalls != 0 {
		t.Fatalf("association calls = %d, want 0", fake.associateCalls)
	}
	after, err := os.ReadFile(board)
	if err != nil {
		t.Fatal(err)
	}
	if string(after) != string(before) {
		t.Fatalf("corrupt claim changed board:\n%s", after)
	}
	if got, err := os.ReadFile(claimPath); err != nil || string(got) != string(corrupt) {
		t.Fatalf("corrupt claim was overwritten: err=%v content=%q", err, got)
	}
	entries, err := os.ReadDir(filepath.Dir(board))
	if err != nil {
		t.Fatal(err)
	}
	for _, entry := range entries {
		if strings.HasSuffix(entry.Name(), ".md") && entry.Name() != "Board.md" {
			t.Fatalf("corrupt claim created note %s", entry.Name())
		}
	}
}

func TestIntakeCreateClaimsBeforeJournalAndReusesMatchingClaim(t *testing.T) {
	dir, board, key, _, root, _, env, fake, revision := intakeOwnershipFakeFixture(t, false)
	_ = dir
	blockedJournal := filepath.Join(root, "intake-journal")
	if err := os.WriteFile(blockedJournal, []byte("not a directory"), 0o600); err != nil {
		t.Fatal(err)
	}
	args := intakeCreateArgs(key, "op-before-journal", revision, "Claim before journal card", "implementation")
	code, out, errOut := run(t, env, args...)
	if code == 0 {
		t.Fatalf("create unexpectedly succeeded while journal path was unavailable: %s", out)
	}
	if fake.associateCalls != 0 {
		t.Fatalf("association calls after journal failure = %d, want 0", fake.associateCalls)
	}
	claimPath := intakeTestClaimPath(root, key)
	claimInfo, err := os.Stat(claimPath)
	if err != nil {
		t.Fatalf("claim was not persisted before journal creation: %v (errOut=%q)", err, errOut)
	}
	if claimInfo.Mode().Perm() != 0o600 {
		t.Fatalf("claim mode = %o, want 600", claimInfo.Mode().Perm())
	}
	claimBytes, err := os.ReadFile(claimPath)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(claimBytes), "op-before-journal") {
		t.Fatalf("claim does not bind the operation: %s", claimBytes)
	}
	boardBefore, err := os.ReadFile(board)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(boardBefore), "[[") {
		t.Fatalf("journal failure changed board:\n%s", boardBefore)
	}

	if err := os.Remove(blockedJournal); err != nil {
		t.Fatal(err)
	}
	code, out, errOut = run(t, env, args...)
	if code != 0 {
		t.Fatalf("matching retry after journal restored = %d out=%s err=%s", code, out, errOut)
	}
	created := decodeJSONOutput(t, out)
	notePath, _ := created["notePath"].(string)
	if notePath == "" || created["associated"] != true || fake.associateCalls != 1 {
		t.Fatalf("matching retry result = %#v calls=%d", created, fake.associateCalls)
	}
	updated, err := safeio.Read(board)
	if err != nil {
		t.Fatal(err)
	}
	boardAfterFirst, err := os.ReadFile(board)
	if err != nil {
		t.Fatal(err)
	}
	code, out, errOut = run(t, env, intakeCreateArgs(key, "op-after-claim", updated.Revision.String(), "Claim before journal card", "implementation", "--journal", filepath.Join(dir, "different-journal"))...)
	if code == 0 {
		t.Fatalf("second operation after persisted claim unexpectedly succeeded: %s", out)
	}
	if !strings.Contains(strings.ToLower(errOut), "bound") && !strings.Contains(strings.ToLower(errOut), "conflict") && !strings.Contains(strings.ToLower(errOut), "associated") {
		t.Fatalf("second operation error = %q", errOut)
	}
	if fake.associateCalls != 1 {
		t.Fatalf("association calls after refused second operation = %d, want 1", fake.associateCalls)
	}
	boardAfter, err := os.ReadFile(board)
	if err != nil {
		t.Fatal(err)
	}
	if string(boardAfter) != string(boardAfterFirst) {
		t.Fatalf("second operation changed board:\n%s", boardAfter)
	}
	if strings.Count(string(boardAfter), "[[") != 1 {
		t.Fatalf("board has more than one created link:\n%s", boardAfter)
	}
}

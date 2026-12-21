package cli

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"crow/tui/internal/agents"
	"crow/tui/internal/host"
	"crow/tui/internal/safeio"
	"crow/tui/internal/sessions"
	"crow/tui/internal/workspace"
)

type bodyJSON struct {
	NotePath string `json:"notePath"`
	Changed  bool   `json:"changed"`
	Revision string `json:"revision"`
}

func runCardBody(t *testing.T, env Env, h *host.Host, args ...string) (int, string, string) {
	t.Helper()
	var out, errOut bytes.Buffer
	env.Stdout = &out
	env.Stderr = &errOut
	code := cardBody(args, env, h)
	return code, out.String(), errOut.String()
}

func TestCardBodyCLIReplacesBodyFromFilePreservingFrontMatterAndCRLF(t *testing.T) {
	dir := t.TempDir()
	note := filepath.Join(dir, "Plan.md")
	front := "---\r\ntitle: Plan\r\nstatus: work\r\ncustom: [one, two]\r\n---\r\n"
	original := front + "# Plan\r\n\r\nOld body.\r\n"
	if err := os.WriteFile(note, []byte(original), 0o600); err != nil {
		t.Fatal(err)
	}
	snapshot, err := safeio.Read(note)
	if err != nil {
		t.Fatal(err)
	}
	input := filepath.Join(dir, "new-body.md")
	requested := "# Plan\n\n## Context\n\nReplacement from file.\n"
	if err := os.WriteFile(input, []byte(requested), 0o600); err != nil {
		t.Fatal(err)
	}
	env := automationEnv(t, dir, map[string]string{"CROW_CARD_NOTE": note})
	h, err := openHost(env)
	if err != nil {
		t.Fatal(err)
	}
	code, out, errOut := runCardBody(t, env, h,
		"--file", input, "--expected", snapshot.Revision.String(), "--json")
	if code != 0 {
		t.Fatalf("card body = %d out=%s err=%s", code, out, errOut)
	}
	var result bodyJSON
	if err := json.Unmarshal([]byte(out), &result); err != nil {
		t.Fatalf("card body JSON = %q: %v", out, err)
	}
	if result.NotePath != note || !result.Changed || result.Revision == "" {
		t.Fatalf("card body result = %+v", result)
	}
	want := front + strings.ReplaceAll(requested, "\n", "\r\n")
	got, err := os.ReadFile(note)
	if err != nil {
		t.Fatal(err)
	}
	if string(got) != want {
		t.Fatalf("updated note = %q, want %q", got, want)
	}
	updated, err := safeio.Read(note)
	if err != nil {
		t.Fatal(err)
	}
	if result.Revision != updated.Revision.String() {
		t.Fatalf("result revision = %q, disk = %q", result.Revision, updated.Revision.String())
	}
	if strings.Contains(strings.ReplaceAll(string(got), "\r\n", ""), "\n") {
		t.Fatalf("line endings changed: %q", got)
	}
}

func TestCardBodyCLIReadsStdinAllowsEmptyBodyAndRejectsInvalidRequests(t *testing.T) {
	dir := t.TempDir()
	note := filepath.Join(dir, "Note.md")
	original := "---\ntitle: Note\n---\n# Note\n\nOld.\n"
	if err := os.WriteFile(note, []byte(original), 0o600); err != nil {
		t.Fatal(err)
	}
	env := automationEnv(t, dir, map[string]string{"CROW_CARD_NOTE": note})
	env.Stdin = strings.NewReader("# Stdin body\n\nText.\n")
	h, err := openHost(env)
	if err != nil {
		t.Fatal(err)
	}
	snapshot, err := safeio.Read(note)
	if err != nil {
		t.Fatal(err)
	}
	code, out, errOut := runCardBody(t, env, h, "--expected", snapshot.Revision.String())
	if code != 0 {
		t.Fatalf("stdin body = %d out=%s err=%s", code, out, errOut)
	}
	want := "---\ntitle: Note\n---\n# Stdin body\n\nText.\n"
	if got, _ := os.ReadFile(note); string(got) != want {
		t.Fatalf("stdin update = %q, want %q", got, want)
	}
	if !strings.Contains(out, "Updated") {
		t.Fatalf("stdout = %q", out)
	}

	// Empty stdin is a valid empty body replacement.
	snapshot, err = safeio.Read(note)
	if err != nil {
		t.Fatal(err)
	}
	env.Stdin = strings.NewReader("")
	code, out, errOut = runCardBody(t, env, h, "--expected", snapshot.Revision.String(), "--json")
	if code != 0 {
		t.Fatalf("empty body = %d out=%s err=%s", code, out, errOut)
	}
	if got, _ := os.ReadFile(note); string(got) != "---\ntitle: Note\n---\n" {
		t.Fatalf("empty body update = %q", got)
	}

	before, _ := os.ReadFile(note)
	snapshot, err = safeio.Read(note)
	if err != nil {
		t.Fatal(err)
	}
	for name, args := range map[string][]string{
		"missing expected": {"--note", note},
		"invalid expected": {"--note", note, "--expected", "not-a-revision"},
		"stale expected":   {"--note", note, "--expected", strings.Repeat("0", 64)},
		"positional":       {"--note", note, "--expected", snapshot.Revision.String(), "extra"},
		"missing file":     {"--note", note, "--expected", snapshot.Revision.String(), "--file", filepath.Join(dir, "missing.md")},
		"unknown flag":     {"--note", note, "--expected", snapshot.Revision.String(), "--bogus"},
	} {
		env.Stdin = strings.NewReader("should not be written\n")
		code, _, errOut := runCardBody(t, env, h, args...)
		if code == 0 {
			t.Fatalf("%s succeeded", name)
		}
		if strings.TrimSpace(errOut) == "" {
			t.Fatalf("%s produced no error", name)
		}
		if got, _ := os.ReadFile(note); !bytes.Equal(got, before) {
			t.Fatalf("%s changed note: %q", name, got)
		}
	}
	noNoteEnv := automationEnv(t, dir, nil)
	code, _, errOut = runCardBody(t, noNoteEnv, h, "--expected", snapshot.Revision.String())
	if code == 0 || !strings.Contains(errOut, "note") {
		t.Fatalf("missing note = %d err=%q", code, errOut)
	}
	code, _, errOut = runCardBody(t, env, nil, "--note", note, "--expected", snapshot.Revision.String())
	if code == 0 || !strings.Contains(strings.ToLower(errOut), "guard") && !strings.Contains(strings.ToLower(errOut), "safety") {
		t.Fatalf("nil host = %d err=%q", code, errOut)
	}
}

func TestCardBodyCLIHonorsLockAndRetainedDraft(t *testing.T) {
	dir := t.TempDir()
	note := filepath.Join(dir, "Note.md")
	original := "---\ntitle: Note\n---\nBody.\n"
	if err := os.WriteFile(note, []byte(original), 0o600); err != nil {
		t.Fatal(err)
	}
	snapshot, err := safeio.Read(note)
	if err != nil {
		t.Fatal(err)
	}
	lockFixture := filepath.Join(dir, "locks.json")
	if err := os.WriteFile(lockFixture, []byte(`[{"path":`+strconvQuote(note)+`,"owner":"note owner","updated":"now"}]`), 0o600); err != nil {
		t.Fatal(err)
	}
	lockedEnv := automationEnv(t, dir, map[string]string{
		"CROW_CARD_NOTE":    note,
		"CROW_LOCK_FIXTURE": lockFixture,
	})
	lockedEnv.Stdin = strings.NewReader("new body\n")
	h, err := openHost(lockedEnv)
	if err != nil {
		t.Fatal(err)
	}
	code, _, errOut := runCardBody(t, lockedEnv, h, "--expected", snapshot.Revision.String())
	if code == 0 || !strings.Contains(errOut, "note owner") {
		t.Fatalf("locked body = %d err=%q", code, errOut)
	}
	if got, _ := os.ReadFile(note); string(got) != original {
		t.Fatalf("locked body changed note: %q", got)
	}

	// A retained workspace draft blocks the body update before any write.
	draftDir := t.TempDir()
	draftNote := filepath.Join(draftDir, "Draft.md")
	if err := os.WriteFile(draftNote, []byte(original), 0o600); err != nil {
		t.Fatal(err)
	}
	draftSnapshot, err := safeio.Read(draftNote)
	if err != nil {
		t.Fatal(err)
	}
	draftWorkspacePath := filepath.Join(draftDir, "workspace.json")
	ws := workspace.New()
	ws.AddDraft(workspace.Draft{
		ID: "draft-1", TargetPath: draftNote, DraftPath: filepath.Join(draftDir, "draft.md"),
		TargetKind: "note", CreatedAt: "now",
	})
	if err := ws.Save(draftWorkspacePath); err != nil {
		t.Fatal(err)
	}
	draftEnv := automationEnv(t, draftDir, map[string]string{
		"CROW_CARD_NOTE":      draftNote,
		"CROW_WORKSPACE_PATH": draftWorkspacePath,
	})
	draftEnv.Stdin = strings.NewReader("new body\n")
	draftHost, err := openHost(draftEnv)
	if err != nil {
		t.Fatal(err)
	}
	code, _, errOut = runCardBody(t, draftEnv, draftHost, "--expected", draftSnapshot.Revision.String())
	if code == 0 || !strings.Contains(strings.ToLower(errOut), "draft") {
		t.Fatalf("retained draft body = %d err=%q", code, errOut)
	}
	if got, _ := os.ReadFile(draftNote); string(got) != original {
		t.Fatalf("retained draft body changed note: %q", got)
	}
}

type bodyFakeProcess struct{ done chan struct{} }

func (p *bodyFakeProcess) Read([]byte) (int, error)       { <-p.done; return 0, os.ErrClosed }
func (p *bodyFakeProcess) Write(data []byte) (int, error) { return len(data), nil }
func (p *bodyFakeProcess) Resize(int, int) error          { return nil }
func (p *bodyFakeProcess) Wait() (int32, error)           { <-p.done; return 0, nil }
func (p *bodyFakeProcess) Close() error {
	select {
	case <-p.done:
	default:
		close(p.done)
	}
	return nil
}

type bodyFakeStarter struct{}

func (bodyFakeStarter) Start(agents.Launch) (agents.Process, error) {
	return &bodyFakeProcess{done: make(chan struct{})}, nil
}

func TestCardBodyCLIBlocksDirtyDetachedNeovimBuffer(t *testing.T) {
	dir := t.TempDir()
	note := filepath.Join(dir, "Note.md")
	original := "---\ntitle: Note\n---\nBody.\n"
	if err := os.WriteFile(note, []byte(original), 0o600); err != nil {
		t.Fatal(err)
	}
	snapshot, err := safeio.Read(note)
	if err != nil {
		t.Fatal(err)
	}
	sessionRoot := filepath.Join(dir, "sessions")
	server := sessions.NewServer(sessions.Options{
		Root: sessionRoot, WorkspacePath: filepath.Join(dir, "workspace.json"),
		Starter: bodyFakeStarter{}, NvimExecutable: "nvim",
		ExecutableExists: func(string) bool { return true },
		NvimRemote:       func(string, string) (string, error) { return "1", nil },
		Now:              time.Now,
	})
	resp := server.Handle(sessions.Request{
		Op: "open-editor", Key: sessions.NoteKey(note), NotePath: note, Title: "Note",
	})
	if resp.Error != "" {
		t.Fatal(resp.Error)
	}
	socket := sessions.HostSocketPath(sessionRoot)
	done := make(chan error, 1)
	go func() { done <- server.Serve(socket) }()
	deadline := time.Now().Add(2 * time.Second)
	for {
		if _, err := os.Stat(socket); err == nil {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("session host socket did not appear")
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Cleanup(func() {
		server.Shutdown()
		select {
		case <-done:
		case <-time.After(time.Second):
		}
	})
	env := automationEnv(t, dir, map[string]string{
		"CROW_CARD_NOTE":    note,
		"CROW_SESSION_ROOT": sessionRoot,
	})
	env.Stdin = strings.NewReader("new body\n")
	h, err := openHost(env)
	if err != nil {
		t.Fatal(err)
	}
	code, _, errOut := runCardBody(t, env, h, "--expected", snapshot.Revision.String())
	if code == 0 || !strings.Contains(strings.ToLower(errOut), "neovim") || !strings.Contains(strings.ToLower(errOut), "unsaved") {
		t.Fatalf("dirty detached neovim body = %d err=%q", code, errOut)
	}
	if got, _ := os.ReadFile(note); string(got) != original {
		t.Fatalf("dirty detached neovim body changed note: %q", got)
	}
}

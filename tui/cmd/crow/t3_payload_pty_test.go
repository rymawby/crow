package main

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/charmbracelet/x/vt"
	"github.com/creack/pty"

	"crow/tui/internal/agents"
	"crow/tui/internal/workspace"
)

// TestCrowT3PayloadPTYHelperProcess runs the real terminal UI inside a PTY for
// TestT3PayloadSelectionInARealPTY.
func TestCrowT3PayloadPTYHelperProcess(t *testing.T) {
	if os.Getenv("CROW_T3_PAYLOAD_PTY_HELPER") != "1" {
		return
	}
	os.Exit(run(nil, os.Stdout, os.Stderr))
}

// TestT3PayloadSelectionInARealPTY drives the explicit payload chooser and
// composition through the real binary with a stub T3 executable. No live T3
// project or provider is contacted.
func TestT3PayloadSelectionInARealPTY(t *testing.T) {
	if os.Getenv("CROW_T3_PAYLOAD_PTY_HELPER") == "1" {
		t.Skip("helper process")
	}
	dir := t.TempDir()
	vault := filepath.Join(dir, "vault")
	if err := os.MkdirAll(filepath.Join(vault, ".obsidian"), 0o700); err != nil {
		t.Fatal(err)
	}
	note := filepath.Join(vault, "Fixture.md")
	noteText := "---\ntitle: Fixture\n---\n# Fixture\n\nBody line.\n"
	if err := os.WriteFile(note, []byte(noteText), 0o600); err != nil {
		t.Fatal(err)
	}
	board := filepath.Join(vault, "Board.md")
	if err := os.WriteFile(board, []byte("---\nkanban-plugin: board\n---\n## To do\n- [ ] [[Fixture]]\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	capture := filepath.Join(dir, "captured-prompt.txt")
	cli := filepath.Join(dir, "t3")
	stub := "#!/bin/sh\n" + `case "$2" in
start)
    cat > "` + capture + `"
    printf '{"threadId":"pty-thread","projectId":"p1","runId":"pty-run"}\n'
    ;;
show)
    printf '{"thread":{"threadId":"pty-thread","status":"waiting","pendingRequestCount":0}}\n'
    ;;
*) exit 1 ;;
esac
`
	if err := os.WriteFile(cli, []byte(stub), 0o700); err != nil {
		t.Fatal(err)
	}
	catalog := filepath.Join(dir, "t3-projects.json")
	if err := os.WriteFile(catalog, []byte(`[{"id":"p1","title":"Crow","path":"`+dir+`","repository":"owner/crow"}]`), 0o600); err != nil {
		t.Fatal(err)
	}
	ws := workspace.New()
	ws.AddFile("card-1", note, "")
	ws.AddVault("vault-1", vault)
	ws.RecordOpenBoard(board, "Board")
	ws.CurrentBoardPath = board
	ws.AgentState.AddJoinPrompt(agents.Target{CardID: "card-1"}, "Spec", "Prompt for {title}.")
	workspacePath := filepath.Join(dir, "workspace.json")
	if err := ws.Save(workspacePath); err != nil {
		t.Fatal(err)
	}
	before := mustReadFile(t, note)

	command := exec.Command(os.Args[0], "-test.run=^TestCrowT3PayloadPTYHelperProcess$")
	command.Env = append(os.Environ(),
		"CROW_T3_PAYLOAD_PTY_HELPER=1",
		"CROW_WORKSPACE_PATH="+workspacePath,
		"CROW_T3_PROJECTS_PATH="+catalog,
		"CROW_T3_CLI_PATH="+cli,
		"CROW_DISABLE_CAPTURE_URL=1",
		"TERM=xterm-256color",
		"NO_COLOR=1",
	)
	terminal, err := pty.Start(command)
	if err != nil {
		t.Fatal(err)
	}
	defer func() {
		_ = terminal.Close()
		_ = command.Process.Kill()
		_, _ = command.Process.Wait()
	}()
	if err := pty.Setsize(terminal, &pty.Winsize{Rows: 30, Cols: 120}); err != nil {
		t.Fatal(err)
	}

	var mu sync.Mutex
	emulator := vt.NewSafeEmulator(120, 30)
	go func() {
		buffer := make([]byte, 1024)
		for {
			if _, err := emulator.Read(buffer); err != nil {
				return
			}
		}
	}()
	go func() {
		buffer := make([]byte, 8192)
		for {
			count, readErr := terminal.Read(buffer)
			if count > 0 {
				mu.Lock()
				_, _ = emulator.Write(buffer[:count])
				mu.Unlock()
			}
			if readErr != nil {
				return
			}
		}
	}()
	screen := func() string {
		mu.Lock()
		defer mu.Unlock()
		return emulator.Render()
	}
	waitFor := func(fragment string, timeout time.Duration) bool {
		deadline := time.Now().Add(timeout)
		for time.Now().Before(deadline) {
			if strings.Contains(screen(), fragment) {
				return true
			}
			time.Sleep(25 * time.Millisecond)
		}
		return false
	}
	waitForAbsent := func(fragment string, timeout time.Duration) bool {
		deadline := time.Now().Add(timeout)
		for time.Now().Before(deadline) {
			if !strings.Contains(screen(), fragment) {
				return true
			}
			time.Sleep(25 * time.Millisecond)
		}
		return false
	}
	send := func(text string) {
		t.Helper()
		if _, err := terminal.Write([]byte(text)); err != nil {
			t.Fatal(err)
		}
	}

	if !waitFor("Crow · Board · Board", 10*time.Second) || !waitFor("Fixture", 5*time.Second) {
		t.Fatalf("the PTY never rendered the board task linked to the fixture note: %q", screen())
	}
	send(" ")
	if !waitFor("Apps", 3*time.Second) {
		t.Fatalf("the leader did not show Apps: %q", screen())
	}
	send("a")
	if !waitFor("T3 Code", 3*time.Second) {
		t.Fatalf("Apps did not show T3 Code: %q", screen())
	}
	send("t")
	if !waitFor("Start and track", 3*time.Second) {
		t.Fatalf("T3 Code did not show the modes: %q", screen())
	}
	send("s")
	if !waitFor("T3 Code payload: Text", 5*time.Second) ||
		!strings.Contains(screen(), "T3 Code payload: Link") ||
		!strings.Contains(screen(), "T3 Code payload: Full rendered text") {
		t.Fatalf("the payload chooser was incomplete: %q", screen())
	}
	if strings.Contains(screen(), "T3 Code payload: File") {
		t.Fatalf("File was offered without an attachment ingress: %q", screen())
	}
	send("\r")
	if !waitFor("T3 project ·", 3*time.Second) {
		t.Fatalf("the project chooser did not open: %q", screen())
	}
	send("\r")
	if !waitFor("T3 Code started", 10*time.Second) {
		t.Fatalf("the stub launch was not reported: %q", screen())
	}
	if !waitFor("T3 in progress", 5*time.Second) {
		t.Fatalf("the card indicator did not appear: %q", screen())
	}

	captured, err := os.ReadFile(capture)
	if err != nil {
		t.Fatalf("the stub launcher did not receive a prompt: %v", err)
	}
	want := "Prompt for Fixture.\n\n" + noteText
	if string(captured) != strings.TrimSpace(want) {
		t.Fatalf("captured prompt = %q, want %q", captured, strings.TrimSpace(want))
	}
	loaded, err := workspace.Load(workspacePath)
	if err != nil {
		t.Fatal(err)
	}
	if joins := loaded.AgentState.Joins(agents.Target{CardID: "card-1"}); len(joins.Items) != 0 {
		t.Fatalf("the accepted start did not consume joins: %+v", joins.Items)
	}
	if restored := loaded.AgentState.RestoreItems(agents.Target{CardID: "card-1"}); len(restored) != 1 {
		t.Fatalf("the accepted start did not record a restore album: %+v", restored)
	}
	if len(loaded.Automation.Runs) != 1 || loaded.Automation.Runs[0].ThreadID != "pty-thread" {
		t.Fatalf("tracked run = %+v", loaded.Automation.Runs)
	}
	if got := mustReadFile(t, note); got != before {
		t.Fatalf("the PTY handoff rewrote the source note: %q", got)
	}

	// Complete tracking explicitly, then choose Full rendered text. This checks
	// the payload key routing and the rendered composition end to end.
	send(" ")
	if !waitFor("Apps", 3*time.Second) {
		t.Fatalf("the leader did not reopen: %q", screen())
	}
	send("a")
	if !waitFor("T3 Code", 3*time.Second) {
		t.Fatalf("Apps did not show T3 Code: %q", screen())
	}
	send("t")
	if !waitFor("Mark T3 Code complete", 3*time.Second) {
		t.Fatalf("the completion row did not appear: %q", screen())
	}
	send("c")
	if !waitFor("Stopped tracking", 5*time.Second) {
		t.Fatalf("manual completion was not reported: %q", screen())
	}
	if !waitForAbsent("T3 in progress", 3*time.Second) {
		t.Fatalf("the completed indicator stayed visible: %q", screen())
	}

	send(" ")
	if !waitFor("Apps", 3*time.Second) {
		t.Fatalf("the leader did not reopen after completion: %q", screen())
	}
	send("a")
	if !waitFor("T3 Code", 3*time.Second) {
		t.Fatalf("Apps did not show T3 Code after completion: %q", screen())
	}
	send("t")
	if !waitFor("Start and track", 3*time.Second) {
		t.Fatalf("T3 Code modes did not open after completion: %q", screen())
	}
	send("s")
	if !waitFor("T3 Code payload: Full rendered text", 5*time.Second) {
		t.Fatalf("the payload chooser did not reopen: %q", screen())
	}
	send("r")
	if !waitFor("T3 project ·", 3*time.Second) {
		t.Fatalf("the project chooser did not open for rendered text: %q", screen())
	}
	send("\r")
	if !waitFor("T3 Code started", 10*time.Second) {
		t.Fatalf("the rendered-text stub launch was not reported: %q", screen())
	}
	captured, err = os.ReadFile(capture)
	if err != nil {
		t.Fatalf("the stub launcher did not receive the rendered prompt: %v", err)
	}
	renderedWant := "Fixture\n\nBody line."
	if string(captured) != renderedWant {
		t.Fatalf("captured rendered prompt = %q, want %q", captured, renderedWant)
	}

	// Complete the rendered run, then choose the explicit Link payload. The
	// first link for a note is its source file URL.
	if !waitFor("T3 in progress", 3*time.Second) {
		t.Fatalf("the rendered-text indicator did not appear: %q", screen())
	}
	send(" ")
	if !waitFor("Apps", 3*time.Second) {
		t.Fatalf("the leader did not reopen for the link run: %q", screen())
	}
	send("a")
	if !waitFor("T3 Code", 3*time.Second) {
		t.Fatalf("Apps did not show T3 Code for the link run: %q", screen())
	}
	send("t")
	if !waitFor("Mark T3 Code complete", 3*time.Second) {
		t.Fatalf("the second completion row did not appear: %q", screen())
	}
	send("c")
	if !waitFor("Stopped tracking", 5*time.Second) {
		t.Fatalf("the second manual completion was not reported: %q", screen())
	}

	send(" ")
	if !waitFor("Apps", 3*time.Second) {
		t.Fatalf("the leader did not reopen for the link payload: %q", screen())
	}
	send("a")
	if !waitFor("T3 Code", 3*time.Second) {
		t.Fatalf("Apps did not show T3 Code for the link payload: %q", screen())
	}
	send("t")
	if !waitFor("Start and track", 3*time.Second) {
		t.Fatalf("T3 Code modes did not open for the link payload: %q", screen())
	}
	send("s")
	if !waitFor("T3 Code payload: Link", 5*time.Second) {
		t.Fatalf("the payload chooser did not offer Link: %q", screen())
	}
	send("l")
	if !waitFor("Link: Source file", 3*time.Second) {
		t.Fatalf("the link chooser did not open: %q", screen())
	}
	send("\r")
	if !waitFor("T3 project ·", 3*time.Second) {
		t.Fatalf("the project chooser did not open after the link: %q", screen())
	}
	send("\r")
	if !waitFor("T3 Code started", 10*time.Second) {
		t.Fatalf("the link stub launch was not reported: %q", screen())
	}
	captured, err = os.ReadFile(capture)
	if err != nil {
		t.Fatalf("the stub launcher did not receive the link prompt: %v", err)
	}
	resolvedNote := note
	if resolved, resolveErr := filepath.EvalSymlinks(note); resolveErr == nil {
		resolvedNote = resolved
	}
	if got, want := string(captured), agents.FileURL(resolvedNote); got != want {
		t.Fatalf("captured link prompt = %q, want %q", got, want)
	}

	_, _ = terminal.Write([]byte{0x03})
	done := make(chan error, 1)
	go func() { done <- command.Wait() }()
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatalf("the terminal did not exit after ctrl+c: %q", screen())
	}
}

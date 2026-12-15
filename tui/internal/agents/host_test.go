package agents

import (
	"bufio"
	"bytes"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/charmbracelet/x/term"
)

// TestAgentPTYHelperProcess is a fixture provider. It is a real child process
// running on a real PTY, not an in-test stub.
func TestAgentPTYHelperProcess(t *testing.T) {
	if os.Getenv("CROW_AGENT_PTY_HELPER") != "1" {
		return
	}
	fmt.Print("\x1b[?2004hCrow fixture ready\r\n")
	scanner := bufio.NewScanner(os.Stdin)
	for scanner.Scan() {
		line := scanner.Text()
		if line == "exit" {
			return
		}
		fmt.Printf("ECHO:%s\r\n", line)
	}
}

func fixtureLaunch(t *testing.T) Launch {
	t.Helper()
	env := append([]string{}, os.Environ()...)
	env = append(env, "CROW_AGENT_PTY_HELPER=1")
	return Launch{
		Executable: os.Args[0],
		Args:       []string{"-test.run=TestAgentPTYHelperProcess"},
		Env:        env,
		Columns:    80,
		Rows:       24,
	}
}

func TestPTYHostRunsARealFixtureProcessAndWaitsForReadiness(t *testing.T) {
	terminal := NewTerminal(TerminalOptions{Starter: PTYStarter{}, Width: 80, Height: 24})
	if err := terminal.Start(fixtureLaunch(t)); err != nil {
		t.Fatalf("start: %v", err)
	}
	defer terminal.Stop()

	eventually(t, 3*time.Second, func() bool {
		terminal.Check(time.Now())
		return terminal.State().Kind == ProcessReady
	}, "fixture never enabled bracketed paste readiness")

	if ok, err := terminal.Paste("hello fixture"); err != nil || !ok {
		t.Fatalf("paste = %v, %v", ok, err)
	}
	time.Sleep(150 * time.Millisecond)
	if text := terminal.Render(); strings.Contains(text, "ECHO:hello fixture") {
		t.Fatalf("paste submitted the fixture prompt: %q", text)
	}
	if ok, err := terminal.Submit(); err != nil || !ok {
		t.Fatalf("submit = %v, %v", ok, err)
	}
	eventually(t, 3*time.Second, func() bool {
		return strings.Contains(terminal.Render(), "ECHO:hello fixture")
	}, "fixture did not echo the submitted line")
}

func TestPTYHostStopEndsTheProcessAndRejectsLateInput(t *testing.T) {
	terminal := NewTerminal(TerminalOptions{Starter: PTYStarter{}, Width: 80, Height: 24})
	if err := terminal.Start(fixtureLaunch(t)); err != nil {
		t.Fatal(err)
	}
	eventually(t, 3*time.Second, func() bool {
		terminal.Check(time.Now())
		return terminal.State().Kind == ProcessReady
	}, "fixture never became ready")
	terminal.Stop()
	if terminal.State().Live() {
		t.Fatalf("stopped terminal still reports live: %+v", terminal.State())
	}
	if ok, _ := terminal.Paste("too late"); ok {
		t.Fatal("a stopped terminal accepted input")
	}
}

func TestCodexConversationFinderSelectsTheNewestMatchingSession(t *testing.T) {
	root := filepath.Join(t.TempDir(), "sessions")
	writeSession := func(path, id, cwd string, mod time.Time) {
		t.Helper()
		if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
			t.Fatal(err)
		}
		line := fmt.Sprintf(`{"type":"session_meta","payload":{"id":%q,"cwd":%q}}`+"\n", id, cwd)
		if err := os.WriteFile(path, []byte(line), 0o600); err != nil {
			t.Fatal(err)
		}
		if err := os.Chtimes(path, mod, mod); err != nil {
			t.Fatal(err)
		}
	}
	now := time.Now()
	writeSession(filepath.Join(root, "old.jsonl"), "old", "/tmp/work", now.Add(-time.Hour))
	writeSession(filepath.Join(root, "new.jsonl"), "new", "/tmp/work", now)
	writeSession(filepath.Join(root, "other.jsonl"), "other", "/tmp/elsewhere", now.Add(time.Minute))
	got, err := NewestCodexConversation(root, now.Add(-time.Minute), "/tmp/work")
	if err != nil {
		t.Fatal(err)
	}
	if got != "new" {
		t.Fatalf("conversation = %q, want the newest matching cwd", got)
	}
	if got, _ := NewestCodexConversation(root, now.Add(-time.Minute), "/tmp/missing"); got != "" {
		t.Fatalf("unexpected conversation for another cwd: %q", got)
	}
}

// TestTerminalReadyImmediatelyHostsAnInteractiveShellWithoutAProviderMarker
// covers the script rule's shell. A plain shell never emits the provider
// bracketed-paste marker, so the terminal must be usable as soon as the PTY
// exists while still stopping normally.
func TestTerminalReadyImmediatelyHostsAnInteractiveShellWithoutAProviderMarker(t *testing.T) {
	terminal := NewTerminal(TerminalOptions{
		Starter: PTYStarter{}, Width: 80, Height: 24, ReadyImmediately: true,
	})
	launch := Launch{
		Executable: "/bin/sh",
		Args:       []string{"-c", "read line; printf 'GOT:%s\\n' \"$line\""},
		Columns:    80,
		Rows:       24,
	}
	if err := terminal.Start(launch); err != nil {
		t.Fatalf("start: %v", err)
	}
	defer terminal.Stop()

	if state := terminal.State(); state.Kind != ProcessReady || !state.Live() {
		t.Fatalf("shell state = %+v, want ready immediately", state)
	}
	if ok, err := terminal.Write([]byte("hello shell\n")); err != nil || !ok {
		t.Fatalf("write = %v, %v", ok, err)
	}
	eventually(t, 3*time.Second, func() bool {
		return strings.Contains(terminal.Render(), "GOT:hello shell")
	}, "the shell never received the typed input")
}

func TestPTYHostDetectsBracketedPasteReadinessFromRawOutput(t *testing.T) {
	if !bytes.Contains([]byte("\x1b[?2004h"), []byte("\x1b[?2004h")) {
		t.Fatal("sanity check")
	}
	if !bytes.Contains(readinessSequence, []byte("2004h")) {
		t.Fatalf("readiness sequence = %q", readinessSequence)
	}
}

func eventually(t *testing.T, timeout time.Duration, condition func() bool, message string) {
	t.Helper()
	deadline := time.Now().Add(timeout)
	for time.Now().Before(deadline) {
		if condition() {
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatal(message)
}

// TestAgentPTYQueryHelperProcess issues a terminal query before enabling
// bracketed paste and blocks until the host relays the emulator's reply. A real
// provider performs this handshake while sizing its UI, and a host that never
// drains the emulator's response pipe freezes here forever.
func TestAgentPTYQueryHelperProcess(t *testing.T) {
	if os.Getenv("CROW_AGENT_PTY_QUERY_HELPER") != "1" {
		return
	}
	state, err := term.MakeRaw(os.Stdin.Fd())
	if err != nil {
		fmt.Printf("MAKE_RAW_ERROR:%v\r\n", err)
		return
	}
	// Ask for operating status and wait for the reply byte-for-byte before
	// enabling bracketed paste. The DSR reply carries no newline, so it can
	// only be read in raw mode.
	fmt.Print("\x1b[5n")
	reply := make([]byte, 0, 8)
	one := make([]byte, 1)
	for len(reply) < len("\x1b[?0n") {
		n, rerr := os.Stdin.Read(one)
		if rerr != nil {
			fmt.Printf("READ_ERROR:%v\r\n", rerr)
			return
		}
		if n > 0 {
			reply = append(reply, one[0])
		}
	}
	_ = term.Restore(os.Stdin.Fd(), state)
	fmt.Printf("GOT_RESPONSE:%q\r\n", string(reply))
	fmt.Print("\x1b[?2004hCrow query fixture ready\r\n")
	scanner := bufio.NewScanner(os.Stdin)
	for scanner.Scan() {
		line := scanner.Text()
		if line == "exit" {
			return
		}
		fmt.Printf("ECHO:%s\r\n", line)
	}
}

func queryFixtureLaunch(t *testing.T) Launch {
	t.Helper()
	env := append([]string{}, os.Environ()...)
	env = append(env, "CROW_AGENT_PTY_QUERY_HELPER=1")
	return Launch{
		Executable: os.Args[0],
		Args:       []string{"-test.run=TestAgentPTYQueryHelperProcess"},
		Env:        env,
		Columns:    80,
		Rows:       24,
	}
}

// TestPTYHostRelaysTerminalQueriesBeforeReadiness reproduces the Linux startup
// freeze: a provider that queries the terminal (DSR) before enabling bracketed
// paste stalls the host unless the emulator's response pipe is drained and
// relayed back to the process.
func TestPTYHostRelaysTerminalQueriesBeforeReadiness(t *testing.T) {
	terminal := NewTerminal(TerminalOptions{Starter: PTYStarter{}, Width: 80, Height: 24})
	if err := terminal.Start(queryFixtureLaunch(t)); err != nil {
		t.Fatalf("start: %v", err)
	}
	defer terminal.Stop()

	eventually(t, 5*time.Second, func() bool {
		terminal.Check(time.Now())
		return terminal.State().Kind == ProcessReady
	}, "fixture never became ready after its terminal query")

	if text := terminal.Render(); !strings.Contains(text, "Crow query fixture ready") {
		t.Fatalf("readiness output was not rendered: %q", text)
	}
	if text := terminal.Render(); !strings.Contains(text, "GOT_RESPONSE") {
		t.Fatalf("the emulator reply was not relayed back to the process: %q", text)
	}

	if ok, err := terminal.Paste("query joined"); err != nil || !ok {
		t.Fatalf("paste = %v, %v", ok, err)
	}
	time.Sleep(150 * time.Millisecond)
	if text := terminal.Render(); strings.Contains(text, "ECHO:query joined") {
		t.Fatalf("paste submitted the joined prompt before Return: %q", text)
	}
	if ok, err := terminal.Submit(); err != nil || !ok {
		t.Fatalf("submit = %v, %v", ok, err)
	}
	eventually(t, 3*time.Second, func() bool {
		return strings.Contains(terminal.Render(), "ECHO:query joined")
	}, "the joined prompt was not echoed after Return")
}

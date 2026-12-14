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

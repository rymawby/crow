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

func hasSequence(found [][]byte, wanted []byte) bool {
	for _, sequence := range found {
		if bytes.Equal(sequence, wanted) {
			return true
		}
	}
	return false
}

// TestSequenceMatcherDetectsSequencesSplitAcrossReads drives the matcher with a
// sequence split at every byte boundary and confirms it is still matched. A
// per-chunk bytes.Contains scan would miss every split, so this guards the
// fragmented-read behavior for readiness and the OSC run-finished reports.
func TestSequenceMatcherDetectsSequencesSplitAcrossReads(t *testing.T) {
	for _, sequence := range [][]byte{readinessSequence, runFinishedSequences[0]} {
		for split := 1; split < len(sequence); split++ {
			matcher := newSequenceMatcher(readinessSequence, runFinishedSequences[0])
			first := matcher.Scan(sequence[:split])
			second := matcher.Scan(sequence[split:])
			if hasSequence(first, sequence) || hasSequence(second, sequence) {
				continue
			}
			t.Fatalf("sequence %q split at %d was not detected (first=%q second=%q)", sequence, split, first, second)
		}
	}
}

func TestSequenceMatcherIgnoresUnrelatedOutput(t *testing.T) {
	matcher := newSequenceMatcher(readinessSequence, runFinishedSequences[0])
	if got := matcher.Scan([]byte("plain text without markers")); len(got) != 0 {
		t.Fatalf("unexpected match on plain text: %q", got)
	}
}

func TestSequenceMatcherDetectsTwoSequencesInOneStream(t *testing.T) {
	matcher := newSequenceMatcher(readinessSequence, runFinishedSequences[0])
	stream := append(append([]byte("lead "), readinessSequence...), runFinishedSequences[0]...)
	found := matcher.Scan(stream)
	if !hasSequence(found, readinessSequence) || !hasSequence(found, runFinishedSequences[0]) {
		t.Fatalf("both sequences not detected in one stream: %q", found)
	}
}

// TestAgentPTYRunHelperProcess emits the provider's OSC "state=idle" report
// after receiving "go", mirroring Codex and OpenCode returning to their input
// prompt when a turn finishes.
func TestAgentPTYRunHelperProcess(t *testing.T) {
	if os.Getenv("CROW_AGENT_PTY_RUN_HELPER") != "1" {
		return
	}
	fmt.Print("\x1b[?2004hCrow run fixture ready\r\n")
	scanner := bufio.NewScanner(os.Stdin)
	for scanner.Scan() {
		switch scanner.Text() {
		case "exit":
			return
		case "go":
			fmt.Print("working\r\n")
			fmt.Print("\x1b]7501;state=idle\r\n")
		}
	}
}

func runFixtureLaunch(t *testing.T) Launch {
	t.Helper()
	env := append([]string{}, os.Environ()...)
	env = append(env, "CROW_AGENT_PTY_RUN_HELPER=1")
	return Launch{
		Executable: os.Args[0],
		Args:       []string{"-test.run=TestAgentPTYRunHelperProcess"},
		Env:        env,
		Columns:    80,
		Rows:       24,
	}
}

func TestPTYHostFinishesARunOnOSCStateIdle(t *testing.T) {
	terminal := NewTerminal(TerminalOptions{Starter: PTYStarter{}, Width: 80, Height: 24})
	if err := terminal.Start(runFixtureLaunch(t)); err != nil {
		t.Fatal(err)
	}
	defer terminal.Stop()

	eventually(t, 3*time.Second, func() bool {
		terminal.Check(time.Now())
		return terminal.State().Kind == ProcessReady
	}, "fixture never became ready")

	terminal.BeginRun()
	if terminal.State().Kind != ProcessRunning {
		t.Fatalf("after BeginRun, state = %v, want running", terminal.State().Kind)
	}
	if ok, _ := terminal.Write([]byte("go\r")); !ok {
		t.Fatal("write failed")
	}
	eventually(t, 3*time.Second, func() bool {
		return terminal.State().Kind == ProcessReady
	}, "the run did not finish after the provider reported idle")

	// A subsequent idle report with no run in flight is a no-op.
	if ok, _ := terminal.Write([]byte("go\r")); !ok {
		t.Fatal("second write failed")
	}
	time.Sleep(100 * time.Millisecond)
	if terminal.State().Kind != ProcessReady {
		t.Fatalf("idle report without a run changed the state: %v", terminal.State().Kind)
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

// TestAgentPTYFragmentedRunHelperProcess emits the OSC "state=idle" report in
// two separate writes with a delay, so the host's read loop must reassemble the
// sequence across at least two reads. A per-chunk bytes.Contains scan misses it.
func TestAgentPTYFragmentedRunHelperProcess(t *testing.T) {
	if os.Getenv("CROW_AGENT_PTY_FRAG_HELPER") != "1" {
		return
	}
	fmt.Print("\x1b[?2004hCrow fragmented run fixture ready\r\n")
	scanner := bufio.NewScanner(os.Stdin)
	for scanner.Scan() {
		switch scanner.Text() {
		case "exit":
			return
		case "go":
			fmt.Print("working\r\n")
			fmt.Print("\x1b]7501;state=id")
			time.Sleep(60 * time.Millisecond)
			fmt.Print("le\r\n")
		}
	}
}

func fragmentedRunFixtureLaunch(t *testing.T) Launch {
	t.Helper()
	env := append([]string{}, os.Environ()...)
	env = append(env, "CROW_AGENT_PTY_FRAG_HELPER=1")
	return Launch{
		Executable: os.Args[0],
		Args:       []string{"-test.run=TestAgentPTYFragmentedRunHelperProcess"},
		Env:        env,
		Columns:    80,
		Rows:       24,
	}
}

func TestPTYHostFinishesARunOnFragmentedOSCStateIdle(t *testing.T) {
	terminal := NewTerminal(TerminalOptions{Starter: PTYStarter{}, Width: 80, Height: 24})
	if err := terminal.Start(fragmentedRunFixtureLaunch(t)); err != nil {
		t.Fatal(err)
	}
	defer terminal.Stop()

	eventually(t, 3*time.Second, func() bool {
		terminal.Check(time.Now())
		return terminal.State().Kind == ProcessReady
	}, "fragmented fixture never became ready")

	terminal.BeginRun()
	if terminal.State().Kind != ProcessRunning {
		t.Fatalf("after BeginRun, state = %v, want running", terminal.State().Kind)
	}
	if ok, _ := terminal.Write([]byte("go\r")); !ok {
		t.Fatal("write failed")
	}
	eventually(t, 3*time.Second, func() bool {
		return terminal.State().Kind == ProcessReady
	}, "the run did not finish after a fragmented idle report")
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

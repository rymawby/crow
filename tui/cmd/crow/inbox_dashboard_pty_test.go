package main

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"crow/tui/internal/sessions"
)

func TestInboxDashboardReattachesBackgroundAgentAndOpensRecentBoardInPTY(t *testing.T) {
	if _, err := exec.LookPath("nvim"); err != nil {
		t.Skip("nvim is not installed")
	}
	binary := buildCrowBinary(t)
	dir := t.TempDir()
	binDir := filepath.Join(dir, "bin")
	if err := os.Mkdir(binDir, 0o700); err != nil {
		t.Fatal(err)
	}
	files := map[string]string{
		"Roadmap.md":    "---\nkanban-plugin: board\n---\n## To do\n- [ ] [[Draft plan]]\n",
		"Draft plan.md": "# Draft plan\n",
		"bin/pi": `#!/bin/sh
echo launched >> "$DASHBOARD_LAUNCHES"
printf '\033[?2004h'
printf '\033]7501;state=waiting\007'
echo DASHBOARD_READY
while IFS= read -r command; do
    case "$command" in
        work)
            printf '\033]7501;state=working\007'
            while [ ! -f "$DASHBOARD_FINISH" ]; do sleep 0.05; done
            printf '\033]7501;state=idle\007'
            echo DASHBOARD_DONE
            ;;
        *) echo "DASHBOARD_REPLY:$command" ;;
    esac
done
`,
	}
	for name, content := range files {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(content), 0o700); err != nil {
			t.Fatal(err)
		}
	}
	launches := filepath.Join(dir, "launches")
	finish := filepath.Join(dir, "finish")
	workspacePath := filepath.Join(dir, "workspace.json")
	sessionRoot := filepath.Join(dir, "sessions")
	env := []string{
		"PATH=" + binDir + ":" + os.Getenv("PATH"),
		"XDG_CONFIG_HOME=" + filepath.Join(dir, "xdg-config"),
		"XDG_DATA_HOME=" + filepath.Join(dir, "xdg-data"),
		"XDG_STATE_HOME=" + filepath.Join(dir, "xdg-state"),
		"DASHBOARD_LAUNCHES=" + launches,
		"DASHBOARD_FINISH=" + finish,
	}
	seed := exec.Command(binary, "capture", "--title", "Seed capture", "--origin", "Terminal", "--body", "Seed body")
	seed.Env = ptyEnvironment(false, workspacePath, sessionRoot, env)
	if output, err := seed.CombinedOutput(); err != nil {
		t.Fatalf("seed capture: %v: %s", err, output)
	}
	h := startCrowPTYColored(t, binary, workspacePath, sessionRoot, env, filepath.Join(dir, "Roadmap.md"))
	defer func() { h.cleanupHost() }()
	h.expect("Crow · Board · Roadmap", 10*time.Second)
	h.send(" ")
	h.expect("Space  ·  Leader", 5*time.Second)
	h.send("A")
	h.expect("DASHBOARD_READY", 10*time.Second)
	h.send("\x02")
	h.expect("Crow · Board · Roadmap", 5*time.Second)
	h.send("\x1b")
	h.expect("▶ Seed capture", 5*time.Second)
	h.expect("◆ waiting for input", 5*time.Second)
	requireAgentCardBackground(t, h, "Seed capture", 0x63, 0xe6, 0xe2)
	requireAgentCardBackground(t, h, "Draft plan", 0xff, 0xb8, 0x6b)
	h.send("j")
	h.expect("▶ Draft plan", 5*time.Second)
	requireAgentCardBackground(t, h, "Draft plan", 0x63, 0xe6, 0xe2)
	h.send("\r")
	h.expect("Crow · Session", 5*time.Second)
	h.expect("ctrl+b Inbox", 5*time.Second)
	h.send("work\r")
	h.expect("working", 5*time.Second)
	h.send("\x02")
	h.expect("▶ Draft plan", 5*time.Second)
	h.expect("● working", 5*time.Second)
	requireAgentCardBackground(t, h, "Draft plan", 0x63, 0xe6, 0xe2)
	h.quitUI()

	h = startCrowPTYColored(t, binary, workspacePath, sessionRoot, env)
	h.expect("▶ Seed capture", 10*time.Second)
	h.expect("Draft plan", 5*time.Second)
	h.expect("● working", 5*time.Second)
	requireAgentCardBackground(t, h, "Seed capture", 0x63, 0xe6, 0xe2)
	requireAgentCardBackground(t, h, "Draft plan", 0xa9, 0xe5, 0xbb)
	h.resize(32, 14)
	h.expect("● working", 5*time.Second)
	h.send("g")
	h.expect("▶ Seed capture", 5*time.Second)
	h.send("j")
	h.expect("▶ Draft plan", 5*time.Second)
	h.expect("● working", 5*time.Second)
	requireAgentCardBackground(t, h, "Draft plan", 0x63, 0xe6, 0xe2)
	if err := os.WriteFile(finish, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	h.expect("Needs attention", 5*time.Second)
	h.expect("▶ Draft plan", 5*time.Second)
	h.expect("✓ completed", 5*time.Second)
	requireAgentCardBackground(t, h, "Draft plan", 0x63, 0xe6, 0xe2)
	h.send("\r")
	h.expect("Crow · Session", 5*time.Second)
	h.resize(120, 30)
	h.send("same\r")
	h.expect("DASHBOARD_REPLY:same", 5*time.Second)
	log, err := os.ReadFile(launches)
	if err != nil || strings.Count(string(log), "launched") != 1 {
		t.Fatalf("expected one agent process across Inbox reopens; launches = %q, error = %v", log, err)
	}
	h.send("\x02")
	h.expect("Recent boards", 5*time.Second)
	h.send("G")
	h.expect("▶ Roadmap", 5*time.Second)
	h.send("\r")
	h.expect("Crow · Board · Roadmap", 5*time.Second)
	h.quitUI()
	note, err := os.ReadFile(filepath.Join(dir, "Draft plan.md"))
	if err != nil {
		t.Fatal(err)
	}
	if string(note) != "# Draft plan\n" {
		t.Fatalf("agent color tour changed source Markdown:\n%s", note)
	}
}

func TestInboxDashboardDiscoversSecondClientAgentAndRecoversAfterHostLossInPTY(t *testing.T) {
	if _, err := exec.LookPath("nvim"); err != nil {
		t.Skip("nvim is not installed")
	}
	binary := buildCrowBinary(t)
	dir := t.TempDir()
	binDir := filepath.Join(dir, "bin")
	if err := os.Mkdir(binDir, 0o700); err != nil {
		t.Fatal(err)
	}
	files := map[string]string{
		"Roadmap.md":       "---\nkanban-plugin: board\n---\n## To do\n- [ ] [[Draft plan]]\n",
		"Draft plan.md":    "# Draft plan\n",
		"Recovery.md":      "---\nkanban-plugin: board\n---\n## To do\n- [ ] [[Recovery plan]]\n",
		"Recovery plan.md": "# Recovery plan\n",
		"bin/pi": `#!/bin/sh
echo launched >> "$DASHBOARD_LAUNCHES"
printf '\033[?2004h'
printf '\033]7501;state=waiting\007'
echo DASHBOARD_READY
while IFS= read -r command; do
    case "$command" in
        work)
            printf '\033]7501;state=working\007'
            while [ ! -f "$DASHBOARD_FINISH" ]; do sleep 0.05; done
            printf '\033]7501;state=idle\007'
            echo DASHBOARD_DONE
            ;;
        *) echo "DASHBOARD_REPLY:$command" ;;
    esac
done
`,
	}
	for name, content := range files {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(content), 0o700); err != nil {
			t.Fatal(err)
		}
	}
	launches := filepath.Join(dir, "launches")
	finish := filepath.Join(dir, "finish")
	workspacePath := filepath.Join(dir, "workspace.json")
	sessionRoot := filepath.Join(dir, "sessions")
	boardPath := filepath.Join(dir, "Roadmap.md")
	recoveryBoard := filepath.Join(dir, "Recovery.md")
	env := []string{
		"PATH=" + binDir + ":" + os.Getenv("PATH"),
		"XDG_CONFIG_HOME=" + filepath.Join(dir, "xdg-config"),
		"XDG_DATA_HOME=" + filepath.Join(dir, "xdg-data"),
		"XDG_STATE_HOME=" + filepath.Join(dir, "xdg-state"),
		"DASHBOARD_LAUNCHES=" + launches,
		"DASHBOARD_FINISH=" + finish,
	}
	first := startCrowPTY(t, binary, workspacePath, sessionRoot, env, boardPath)
	defer first.cleanupHost()
	first.expect("Crow · Board · Roadmap", 10*time.Second)
	first.send("\x1b")
	first.expect("Crow · Inbox · Active", 10*time.Second)
	first.expect("Working · No active agents", 5*time.Second)
	if _, err := os.Stat(sessions.HostSocketPath(sessionRoot)); err == nil {
		t.Fatalf("active Inbox launched a host before any explicit session open\n%s", first.screen())
	}

	second := startCrowPTY(t, binary, workspacePath, sessionRoot, env, boardPath)
	defer second.cleanupHost()
	second.expect("Crow · Board · Roadmap", 10*time.Second)
	second.send(" ")
	second.expect("Space  ·  Leader", 5*time.Second)
	second.send("A")
	second.expect("DASHBOARD_READY", 10*time.Second)
	second.send("work\r")
	second.expect("working", 5*time.Second)
	first.expect("Draft plan", 8*time.Second)
	first.expect("● working", 5*time.Second)
	log, err := os.ReadFile(launches)
	if err != nil || strings.Count(string(log), "launched") != 1 {
		t.Fatalf("expected one agent launch from the second client; launches = %q, error = %v", log, err)
	}

	stop := exec.Command(binary, "host", "stop", "--root", sessionRoot)
	if output, err := stop.CombinedOutput(); err != nil {
		t.Fatalf("host stop: %v: %s", err, output)
	}
	first.expect("No active agents", 8*time.Second)
	first.expect("Session host unavailable:", 5*time.Second)
	if strings.Contains(first.screen(), "Draft plan") || strings.Contains(first.screen(), "● working") {
		t.Fatalf("host loss left a stale working row:\n%s", first.screen())
	}
	_ = second.terminal.Close()
	if second.command.Process != nil {
		_ = second.command.Process.Kill()
		_, _ = second.command.Process.Wait()
	}

	third := startCrowPTY(t, binary, workspacePath, sessionRoot, env, recoveryBoard)
	defer third.cleanupHost()
	third.expect("Crow · Board · Recovery", 10*time.Second)
	third.send(" ")
	third.expect("Space  ·  Leader", 5*time.Second)
	third.send("A")
	third.expect("DASHBOARD_READY", 10*time.Second)
	third.send("work\r")
	third.expect("working", 5*time.Second)
	first.expect("Recovery plan", 8*time.Second)
	first.expect("● working", 5*time.Second)
	if strings.Contains(first.screen(), "Session host unavailable:") {
		t.Fatalf("reattached dashboard retained the previous connection error:\n%s", first.screen())
	}
	log, err = os.ReadFile(launches)
	if err != nil || strings.Count(string(log), "launched") != 2 {
		t.Fatalf("recovery expected a fresh agent launch; launches = %q, error = %v", log, err)
	}
	first.quitUI()
}

func TestInboxDashboardPassivePollingNeverLaunchesHostInPTY(t *testing.T) {
	binary := buildCrowBinary(t)
	dir := t.TempDir()
	binDir := filepath.Join(dir, "bin")
	if err := os.Mkdir(binDir, 0o700); err != nil {
		t.Fatal(err)
	}
	launches := filepath.Join(dir, "launches")
	if err := os.WriteFile(filepath.Join(binDir, "pi"), []byte("#!/bin/sh\necho launched >> \"$DASHBOARD_LAUNCHES\"\n"), 0o700); err != nil {
		t.Fatal(err)
	}
	workspacePath := filepath.Join(dir, "workspace.json")
	sessionRoot := filepath.Join(dir, "sessions")
	if err := os.MkdirAll(sessionRoot, 0o700); err != nil {
		t.Fatal(err)
	}
	env := []string{
		"PATH=" + binDir + ":" + os.Getenv("PATH"),
		"XDG_CONFIG_HOME=" + filepath.Join(dir, "xdg-config"),
		"XDG_DATA_HOME=" + filepath.Join(dir, "xdg-data"),
		"XDG_STATE_HOME=" + filepath.Join(dir, "xdg-state"),
		"DASHBOARD_LAUNCHES=" + launches,
	}
	first := startCrowPTY(t, binary, workspacePath, sessionRoot, env)
	defer first.cleanupHost()
	first.expect("Crow · Inbox · Active", 10*time.Second)
	// Write the state file only after startup so Init's one-time recovery does
	// not see it; later periodic polling must attach without launching a host,
	// provider, or editor.
	if err := os.WriteFile(filepath.Join(sessionRoot, "state.json"), []byte(`{"version":1,"sessions":{}}`), 0o600); err != nil {
		t.Fatal(err)
	}
	time.Sleep(2200 * time.Millisecond)
	if _, err := os.Stat(sessions.HostSocketPath(sessionRoot)); err == nil {
		t.Fatalf("passive Inbox polling launched a session host\n%s", first.screen())
	}
	if log, err := os.ReadFile(launches); err == nil && len(log) > 0 {
		t.Fatalf("passive Inbox polling launched a provider: %q", log)
	}
	first.quitUI()
}

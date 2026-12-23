package main

import (
	"fmt"
	"image/color"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	uv "github.com/charmbracelet/ultraviolet"
	"github.com/charmbracelet/x/vt"
	"github.com/creack/pty"
)

var crowBinaryOnce sync.Once
var crowBinaryPath string
var crowBinaryErr error

func buildCrowBinary(t *testing.T) string {
	t.Helper()
	crowBinaryOnce.Do(func() {
		dir, err := os.MkdirTemp("", "crow-session-pty-bin-")
		if err != nil {
			crowBinaryErr = err
			return
		}
		binary := filepath.Join(dir, "crow")
		command := exec.Command("go", "build", "-o", binary, ".")
		output, err := command.CombinedOutput()
		if err != nil {
			crowBinaryErr = fmt.Errorf("go build: %v: %s", err, output)
			return
		}
		crowBinaryPath = binary
	})
	if crowBinaryErr != nil {
		t.Fatal(crowBinaryErr)
	}
	return crowBinaryPath
}

type ptyHarness struct {
	t           *testing.T
	terminal    *os.File
	command     *exec.Cmd
	mu          sync.Mutex
	emulator    *vt.SafeEmulator
	binary      string
	workspace   string
	sessionRoot string
	env         []string
}

func startCrowPTY(t *testing.T, binary, workspacePath, sessionRoot string, env []string, args ...string) *ptyHarness {
	t.Helper()
	return startCrowPTYMode(t, true, binary, workspacePath, sessionRoot, env, args...)
}

func startCrowPTYColored(t *testing.T, binary, workspacePath, sessionRoot string, env []string, args ...string) *ptyHarness {
	t.Helper()
	return startCrowPTYMode(t, false, binary, workspacePath, sessionRoot, env, args...)
}

func ptyEnvironment(noColor bool, workspacePath, sessionRoot string, extra []string) []string {
	// Keep the terminal under test deterministic regardless of the ambient
	// noninteractive environment (TERM=dumb, NO_COLOR=1, CLICOLOR* inherited
	// from the verifier). Colored fixtures explicitly emulate a truecolor TTY;
	// NO_COLOR fixtures explicitly set NO_COLOR=1.
	controlled := map[string]bool{
		"CROW_WORKSPACE_PATH": true, "CROW_SESSION_ROOT": true, "CROW_DISABLE_CAPTURE_URL": true,
		"TERM": true, "COLORTERM": true, "NO_COLOR": true, "CLICOLOR": true, "CLICOLOR_FORCE": true,
	}
	values := map[string]string{}
	var keys []string
	add := func(entry string) {
		name := entry
		if index := strings.IndexByte(entry, '='); index >= 0 {
			name = entry[:index]
		}
		if controlled[name] {
			return
		}
		if _, exists := values[name]; !exists {
			keys = append(keys, name)
		}
		values[name] = entry
	}
	for _, entry := range os.Environ() {
		add(entry)
	}
	for _, entry := range extra {
		add(entry)
	}
	result := make([]string, 0, len(keys)+6)
	for _, key := range keys {
		result = append(result, values[key])
	}
	result = append(result,
		"CROW_WORKSPACE_PATH="+workspacePath,
		"CROW_SESSION_ROOT="+sessionRoot,
		"CROW_DISABLE_CAPTURE_URL=1",
		"TERM=xterm-256color",
	)
	if noColor {
		result = append(result, "NO_COLOR=1")
	} else {
		result = append(result, "COLORTERM=truecolor")
	}
	return result
}

func startCrowPTYMode(t *testing.T, noColor bool, binary, workspacePath, sessionRoot string, env []string, args ...string) *ptyHarness {
	t.Helper()
	command := exec.Command(binary, args...)
	command.Env = ptyEnvironment(noColor, workspacePath, sessionRoot, env)
	terminal, err := pty.Start(command)
	if err != nil {
		t.Fatal(err)
	}
	if err := pty.Setsize(terminal, &pty.Winsize{Rows: 30, Cols: 120}); err != nil {
		t.Fatal(err)
	}
	h := &ptyHarness{
		t: t, terminal: terminal, command: command, binary: binary,
		workspace: workspacePath, sessionRoot: sessionRoot, env: command.Env,
		emulator: vt.NewSafeEmulator(120, 30),
	}
	go func() {
		buffer := make([]byte, 1024)
		for {
			if _, err := h.emulator.Read(buffer); err != nil {
				return
			}
		}
	}()
	go func() {
		buffer := make([]byte, 8192)
		for {
			count, readErr := terminal.Read(buffer)
			if count > 0 {
				h.mu.Lock()
				_, _ = h.emulator.Write(buffer[:count])
				h.mu.Unlock()
			}
			if readErr != nil {
				return
			}
		}
	}()
	return h
}

func (h *ptyHarness) screen() string {
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.emulator.Render()
}

func (h *ptyHarness) resize(cols, rows int) {
	h.t.Helper()
	if err := pty.Setsize(h.terminal, &pty.Winsize{Rows: uint16(rows), Cols: uint16(cols)}); err != nil {
		h.t.Fatal(err)
	}
	h.mu.Lock()
	h.emulator.Resize(cols, rows)
	h.mu.Unlock()
}

func (h *ptyHarness) cell(x, y int) *uv.Cell {
	h.mu.Lock()
	defer h.mu.Unlock()
	cell := h.emulator.CellAt(x, y)
	if cell == nil {
		return nil
	}
	return cell.Clone()
}

func (h *ptyHarness) cursor() (int, int) {
	h.mu.Lock()
	defer h.mu.Unlock()
	pos := h.emulator.CursorPosition()
	return pos.X, pos.Y
}

func (h *ptyHarness) cursorStyle() (vt.CursorStyle, bool) {
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.emulator.CursorStyle()
}

func (h *ptyHarness) cursorHidden() bool {
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.emulator.CursorHidden()
}

func (h *ptyHarness) findText(fragment string) (int, int, bool) {
	h.mu.Lock()
	defer h.mu.Unlock()
	runes := []rune(fragment)
	for y := 0; y < h.emulator.Height(); y++ {
		for x := 0; x < h.emulator.Width(); x++ {
			match := true
			for index, want := range runes {
				cell := h.emulator.CellAt(x+index, y)
				if cell == nil || cell.Content != string(want) {
					match = false
					break
				}
			}
			if match {
				return x, y, true
			}
		}
	}
	return 0, 0, false
}

func ptyCellRGB(value color.Color) (uint8, uint8, uint8) {
	if value == nil {
		return 0, 0, 0
	}
	r, g, b, _ := value.RGBA()
	return uint8(r >> 8), uint8(g >> 8), uint8(b >> 8)
}

func (h *ptyHarness) expect(fragment string, timeout time.Duration) {
	h.t.Helper()
	deadline := time.Now().Add(timeout)
	for time.Now().Before(deadline) {
		if strings.Contains(h.screen(), fragment) {
			return
		}
		time.Sleep(25 * time.Millisecond)
	}
	h.t.Fatalf("screen never rendered %q:\n%s", fragment, h.screen())
}

func (h *ptyHarness) send(value string) {
	h.t.Helper()
	if _, err := h.terminal.Write([]byte(value)); err != nil {
		h.t.Fatal(err)
	}
}

func (h *ptyHarness) quitUI() {
	h.t.Helper()
	h.send("q")
	done := make(chan error, 1)
	go func() { done <- h.command.Wait() }()
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		_ = h.command.Process.Kill()
		h.t.Fatal("Crow UI did not exit after q")
	}
	_ = h.terminal.Close()
}

func (h *ptyHarness) cleanupHost() {
	_ = h.terminal.Close()
	if h.command.Process != nil {
		_ = h.command.Process.Kill()
	}
	command := exec.Command(h.binary, "host", "stop", "--root", h.sessionRoot)
	command.Env = append(os.Environ(), "CROW_WORKSPACE_PATH="+h.workspace, "CROW_SESSION_ROOT="+h.sessionRoot)
	_ = command.Run()
}

func TestDoubleLeaderRealNeovimEditSaveAndQuitReturnsToBoardInARealPTY(t *testing.T) {
	if _, err := exec.LookPath("nvim"); err != nil {
		t.Skip("nvim is not installed")
	}
	binary := buildCrowBinary(t)
	dir := t.TempDir()
	config := filepath.Join(dir, "xdg-config")
	_ = os.MkdirAll(filepath.Join(config, "nvim"), 0o700)
	_ = os.WriteFile(filepath.Join(config, "nvim", "init.lua"), []byte("vim.opt.mouse = ''\n"), 0o600)
	boardPath := filepath.Join(dir, "Board.md")
	if err := os.WriteFile(boardPath, []byte("---\nkanban-plugin: board\n---\n## To do\n- [x] Plan the launch\n  Launch description.\n- [ ] Other\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	workspacePath := filepath.Join(dir, "workspace.json")
	sessionRoot := filepath.Join(dir, "sessions")
	env := []string{
		"XDG_CONFIG_HOME=" + config,
		"XDG_DATA_HOME=" + filepath.Join(dir, "xdg-data"),
		"XDG_STATE_HOME=" + filepath.Join(dir, "xdg-state"),
	}
	h := startCrowPTY(t, binary, workspacePath, sessionRoot, env, boardPath)
	defer h.cleanupHost()
	h.expect("Crow · Board · Board", 10*time.Second)
	h.expect("Plan the launch", 5*time.Second)
	h.send(" ")
	h.expect("Space  ·  Leader", 5*time.Second)
	h.send(" ")
	h.expect("Crow · Session", 10*time.Second)
	h.expect("NVIM", 5*time.Second)
	notePath := filepath.Join(dir, "Plan the launch.md")
	deadline := time.Now().Add(8 * time.Second)
	for time.Now().Before(deadline) {
		if _, err := os.Stat(notePath); err == nil {
			break
		}
		time.Sleep(30 * time.Millisecond)
	}
	noteBytes, err := os.ReadFile(notePath)
	if err != nil {
		t.Fatalf("converted note missing: %v\nscreen:\n%s", err, h.screen())
	}
	for _, want := range []string{"title: Plan the launch", "Launch description.", "origin: board", "# Plan the launch"} {
		if !strings.Contains(string(noteBytes), want) {
			t.Errorf("converted note missing %q:\n%s", want, noteBytes)
		}
	}
	if got, _ := os.ReadFile(boardPath); !strings.Contains(string(got), "- [x] [[Plan the launch]]\n- [ ] Other") {
		t.Fatalf("board after conversion = %q", got)
	}
	// Edit the real note in real Neovim and save/quit; Crow should return to the board.
	h.send("G")
	h.send("o")
	time.Sleep(100 * time.Millisecond)
	h.send("REAL_PTY_EDIT")
	h.send("\x1b")
	time.Sleep(250 * time.Millisecond)
	h.send(":wq\r")
	deadline = time.Now().Add(10 * time.Second)
	for time.Now().Before(deadline) {
		if data, _ := os.ReadFile(notePath); strings.Contains(string(data), "REAL_PTY_EDIT") {
			break
		}
		time.Sleep(50 * time.Millisecond)
	}
	if data, _ := os.ReadFile(notePath); !strings.Contains(string(data), "REAL_PTY_EDIT") {
		t.Fatalf("real Neovim edit was not saved: %q\nscreen:\n%s", data, h.screen())
	}
	h.expect("Crow · Board · Board", 10*time.Second)
	h.quitUI()
}

func TestPersistentSplitAgentActivityHistoryAndConflictInARealPTY(t *testing.T) {
	if _, err := exec.LookPath("nvim"); err != nil {
		t.Skip("nvim is not installed")
	}
	binary := buildCrowBinary(t)
	dir := t.TempDir()
	config := filepath.Join(dir, "xdg-config")
	_ = os.MkdirAll(filepath.Join(config, "nvim"), 0o700)
	_ = os.WriteFile(filepath.Join(config, "nvim", "init.lua"), []byte("vim.opt.mouse = ''\n"), 0o600)
	vault := filepath.Join(dir, "vault")
	_ = os.MkdirAll(filepath.Join(vault, ".obsidian"), 0o700)
	projectFolder := filepath.Join(dir, "ProjectRoot")
	_ = os.MkdirAll(projectFolder, 0o700)
	notePath := filepath.Join(vault, "Card.md")
	if err := os.WriteFile(notePath, []byte("---\nproject: PopScreen\n---\n# Card\n\noriginal\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	boardPath := filepath.Join(vault, "Board.md")
	if err := os.WriteFile(boardPath, []byte("---\nkanban-plugin: board\n---\n## To do\n- [ ] [[Card]]\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	// Fake provider CLI writes launches, emits reliable OSC activity and echoes input.
	binDir := filepath.Join(dir, "bin")
	_ = os.MkdirAll(binDir, 0o700)
	agentLog := filepath.Join(dir, "agent.log")
	fakeCodex := `#!/bin/sh
echo "FAKE_START pid=$$ dir=$PWD args=$* note=$CROW_CARD_NOTE" >> "$CROW_TEST_AGENT_LOG"
printf '\033[?2004h'
printf '\033]7501;state=waiting\007'
printf 'FAKE_READY\n'
while IFS= read -r line; do
  case "$line" in
    work) printf '\033]7501;state=working\007'; sleep 1; printf '\033]7501;state=idle\007'; echo WORK_DONE ;;
    *) echo "AGENT_GOT:$line" ;;
  esac
done
`
	if err := os.WriteFile(filepath.Join(binDir, "pi"), []byte(fakeCodex), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(binDir, "opencode"), []byte("#!/bin/sh\necho SWITCHED_TO_OPENCODE\nwhile IFS= read -r line; do :; done\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	workspacePath := filepath.Join(dir, "workspace.json")
	sessionRoot := filepath.Join(dir, "sessions")
	projectMap := filepath.Join(dir, "project-folders.json")
	canonicalProject, _ := filepath.EvalSymlinks(projectFolder)
	if err := os.WriteFile(projectMap, []byte(`{"projects":{"PopScreen":"`+canonicalProject+`"}}`), 0o600); err != nil {
		t.Fatal(err)
	}
	keybindings := filepath.Join(dir, "keybindings.json")
	if err := os.WriteFile(keybindings, []byte(`{"paneSwitch":"ctrl+y"}`), 0o600); err != nil {
		t.Fatal(err)
	}
	env := []string{
		"PATH=" + binDir + ":" + os.Getenv("PATH"),
		"XDG_CONFIG_HOME=" + config,
		"XDG_DATA_HOME=" + filepath.Join(dir, "xdg-data"),
		"XDG_STATE_HOME=" + filepath.Join(dir, "xdg-state"),
		"CROW_PROJECT_FOLDERS_PATH=" + projectMap,
		"CROW_KEYBINDINGS_PATH=" + keybindings,
		"CROW_TEST_AGENT_LOG=" + agentLog,
	}
	h := startCrowPTY(t, binary, workspacePath, sessionRoot, env, boardPath)
	defer h.cleanupHost()
	h.expect("Crow · Board · Board", 10*time.Second)
	h.expect("[[Card]]", 5*time.Second)
	h.send(" ")
	h.expect("Space  ·  Leader", 5*time.Second)
	h.send("A")
	h.expect("Crow · Session", 10*time.Second)
	h.expect("FAKE_READY", 10*time.Second)
	h.expect("Focus: AGENT", 5*time.Second)
	h.expect("ctrl+y switch pane", 5*time.Second)
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		if data, err := os.ReadFile(agentLog); err == nil && len(data) > 0 {
			break
		}
		time.Sleep(30 * time.Millisecond)
	}
	canonicalNote, _ := filepath.EvalSymlinks(notePath)
	logData, _ := os.ReadFile(agentLog)
	if !strings.Contains(string(logData), "dir="+canonicalProject) || !strings.Contains(string(logData), canonicalNote) || !strings.Contains(string(logData), "note="+canonicalNote) {
		t.Fatalf("agent launch context = %q", logData)
	}
	h.send("hello\r")
	h.expect("AGENT_GOT:hello", 5*time.Second)
	h.expect("waiting for input", 5*time.Second)
	h.send("work\r")
	h.expect("working", 5*time.Second)
	h.expect("completed", 8*time.Second)
	// Configurable pane switch: ctrl+y moves focus into Neovim.
	h.send("\x19")
	h.expect("Focus: EDITOR", 5*time.Second)
	h.send("i")
	h.expect("INSERT", 5*time.Second)
	h.send("\x1b")
	time.Sleep(250 * time.Millisecond)
	// Return to board without stopping either process.
	h.send("\x02")
	h.expect("Crow · Board · Board", 5*time.Second)
	if !strings.Contains(h.screen(), "Agent · completed") && !strings.Contains(h.screen(), "Agent · waiting") && !strings.Contains(h.screen(), "Agent · active") {
		t.Fatalf("board did not show per-card host agent status:\n%s", h.screen())
	}
	h.quitUI()
	// Relaunch Crow: host and processes survive; reattach restores the editor focus.
	h2 := startCrowPTY(t, binary, workspacePath, sessionRoot, env, boardPath)
	h2.expect("Crow · Board · Board", 10*time.Second)
	h2.send(" ")
	h2.expect("Space  ·  Leader", 5*time.Second)
	h2.send("A")
	h2.expect("Crow · Session", 10*time.Second)
	h2.expect("Focus: EDITOR", 8*time.Second)
	h2.expect("FAKE_READY", 5*time.Second)
	logAfter, _ := os.ReadFile(agentLog)
	if strings.Count(string(logAfter), "FAKE_START") != 1 {
		t.Fatalf("relaunch started a duplicate agent instead of reattaching: %q", logAfter)
	}
	h2.send("\x19") // focus agent
	h2.expect("Focus: AGENT", 5*time.Second)
	h2.send("again\r")
	h2.expect("AGENT_GOT:again", 5*time.Second)
	// Agent reset records previous conversation history and starts a new agent.
	h2.send("\x0e")
	deadline = time.Now().Add(8 * time.Second)
	for time.Now().Before(deadline) {
		if data, _ := os.ReadFile(agentLog); strings.Count(string(data), "FAKE_START") >= 2 {
			break
		}
		time.Sleep(50 * time.Millisecond)
	}
	if data, _ := os.ReadFile(agentLog); strings.Count(string(data), "FAKE_START") < 2 {
		t.Fatalf("agent reset did not start a new process: %q", data)
	}
	h2.send("\x14") // history
	h2.expect("Session history", 5*time.Second)
	h2.expect("transcript only", 5*time.Second)
	h2.expect("transcript:", 5*time.Second)
	h2.send("\x1b")
	time.Sleep(250 * time.Millisecond)
	h2.expect("Crow · Session", 5*time.Second)
	// Editor reset is immediate with no confirmation.
	h2.send("\x12")
	h2.expect("Crow · Session", 5*time.Second)
	// Conflict: unsaved real Neovim edit while disk changes externally.
	h2.send("\x19")
	h2.expect("Focus: EDITOR", 5*time.Second)
	h2.send("i")
	h2.expect("INSERT", 5*time.Second)
	h2.send("UNSAVED_LOCAL")
	h2.expect("UNSAVED_LOCAL", 5*time.Second)
	time.Sleep(100 * time.Millisecond)
	if err := os.WriteFile(notePath, []byte("---\nproject: PopScreen\n---\n# Card\n\nexternal disk\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	h2.expect("CONFLICT", 10*time.Second)
	h2.expect("UNSAVED_LOCAL", 5*time.Second)
	h2.expect("external disk", 5*time.Second)
	h2.send("3")
	deadline = time.Now().Add(8 * time.Second)
	for time.Now().Before(deadline) {
		if !strings.Contains(h2.screen(), "CONFLICT") {
			break
		}
		time.Sleep(50 * time.Millisecond)
	}
	if strings.Contains(h2.screen(), "CONFLICT") {
		t.Fatalf("keep-both did not clear conflict:\n%s", h2.screen())
	}
	if data, _ := os.ReadFile(notePath); !strings.Contains(string(data), "external disk") {
		t.Fatalf("keep-both changed disk note: %q", data)
	}
	entries, _ := os.ReadDir(vault)
	foundConflictCopy := false
	for _, entry := range entries {
		if strings.Contains(entry.Name(), "conflict") {
			foundConflictCopy = true
		}
	}
	if !foundConflictCopy {
		t.Fatalf("keep-both did not preserve local copy: %v", entries)
	}
	h2.send("\x02")
	h2.expect("Crow · Board · Board", 5*time.Second)
	h2.quitUI()

	// Changing the default preserves the detached session until the user
	// explicitly restarts the agent from the card menu.
	settings := exec.Command(binary, "settings", "set", "--agent-provider", "opencode")
	settings.Env = h2.env
	if output, err := settings.CombinedOutput(); err != nil {
		t.Fatalf("set default agent: %v: %s", err, output)
	}
	h3 := startCrowPTY(t, binary, workspacePath, sessionRoot, env, boardPath)
	h3.expect("Crow · Board · Board", 10*time.Second)
	h3.send(" ")
	h3.expect("Space  ·  Leader", 5*time.Second)
	h3.send("A")
	h3.expect("FAKE_READY", 5*time.Second)
	h3.send("\x02")
	h3.expect("Crow · Board · Board", 5*time.Second)
	h3.resize(86, 25)
	h3.send("m")
	selected := "▶ Restart agent with default provider (OpenCode)"
	for range 55 {
		if strings.Contains(h3.screen(), selected) {
			break
		}
		h3.send("\x1b[B")
		time.Sleep(35 * time.Millisecond)
	}
	h3.expect(selected, 2*time.Second)
	h3.send("\r")
	h3.expect("Started a new conversation with OpenCode", 5*time.Second)
	h3.send(" ")
	h3.expect("Space  ·  Leader", 5*time.Second)
	h3.send("A")
	h3.expect("SWITCHED_TO_OPENCODE", 5*time.Second)
	h3.send("\x02")
	h3.expect("Crow · Board · Board", 5*time.Second)
	h3.quitUI()
}

package main

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/charmbracelet/x/ansi"

	"crow/tui/internal/workspace"
)

func fixtureFileBytes(t *testing.T, path string) []byte {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read fixture %s: %v", path, err)
	}
	return data
}

func expectAbsentPTYText(t *testing.T, h *ptyHarness, fragment string, timeout time.Duration) {
	t.Helper()
	deadline := time.Now().Add(timeout)
	for time.Now().Before(deadline) {
		if !strings.Contains(h.screen(), fragment) {
			return
		}
		time.Sleep(25 * time.Millisecond)
	}
	t.Fatalf("screen kept rendering %q:\n%s", fragment, h.screen())
}

func requirePlainNoColorScreen(t *testing.T, h *ptyHarness) {
	t.Helper()
	h.mu.Lock()
	defer h.mu.Unlock()
	for y := 0; y < h.emulator.Height(); y++ {
		for x := 0; x < h.emulator.Width(); x++ {
			cell := h.emulator.CellAt(x, y)
			if cell == nil {
				continue
			}
			style := cell.Style
			if style.Fg != nil || style.Bg != nil || style.UnderlineColor != nil ||
				style.Underline != 0 || style.Attrs != 0 {
				t.Fatalf("NO_COLOR screen cell at %d,%d carries ANSI style %+v:\n%s",
					x, y, style, h.emulator.Render())
			}
		}
	}
}

func requireScreenWidth(t *testing.T, h *ptyHarness, width int) {
	t.Helper()
	for _, line := range strings.Split(h.screen(), "\n") {
		if got := ansi.StringWidth(line); got > width {
			t.Fatalf("screen line width = %d, want <= %d: %q", got, width, line)
		}
	}
}

// setFixtureNoteProject updates only the disposable linked note's front matter.
func setFixtureNoteProject(t *testing.T, path, project string) []byte {
	t.Helper()
	text := strings.ReplaceAll(string(fixtureFileBytes(t, path)), "\r\n", "\n")
	if !strings.HasPrefix(text, "---\n") {
		t.Fatalf("fixture note %s has no front matter:\n%s", path, text)
	}
	rest := text[len("---\n"):]
	end := strings.Index(rest, "\n---\n")
	if end < 0 {
		t.Fatalf("fixture note %s has unclosed front matter:\n%s", path, text)
	}
	front := rest[:end]
	body := rest[end+len("\n---\n"):]
	var lines []string
	for _, line := range strings.Split(front, "\n") {
		if strings.HasPrefix(strings.TrimSpace(line), "project:") {
			continue
		}
		lines = append(lines, line)
	}
	lines = append(lines, "project: "+project)
	updated := []byte("---\n" + strings.Join(lines, "\n") + "\n---\n" + body)
	if err := os.WriteFile(path, updated, 0o600); err != nil {
		t.Fatalf("update fixture note %s: %v", path, err)
	}
	return updated
}

// TestInboxProjectAttributionInRealPTY starts the compiled terminal in an
// isolated workspace/session root with disposable captured notes, then checks
// the real Inbox capture tile and detail, metadata refresh, keyboard
// navigation, 120x30 to 32x14 resize behavior and NO_COLOR output.
func TestInboxProjectAttributionInRealPTY(t *testing.T) {
	binary := buildCrowBinary(t)
	dir := t.TempDir()
	captureFolder := filepath.Join(dir, "inbox")
	if err := os.MkdirAll(captureFolder, 0o700); err != nil {
		t.Fatal(err)
	}
	workspacePath := filepath.Join(dir, "workspace.json")
	sessionRoot := filepath.Join(dir, "sessions")
	env := []string{
		"XDG_CONFIG_HOME=" + filepath.Join(dir, "xdg-config"),
		"XDG_DATA_HOME=" + filepath.Join(dir, "xdg-data"),
		"XDG_STATE_HOME=" + filepath.Join(dir, "xdg-state"),
		"CROW_INBOX_FOLDER=" + captureFolder,
		"CROW_CAPTURE_STAGING=" + filepath.Join(dir, "staging"),
		"CROW_CAPTURE_ATTACHMENTS=" + filepath.Join(dir, "attachments"),
	}
	seedCapture := func(title, body string) {
		t.Helper()
		command := exec.Command(binary, "capture", "--title", title, "--origin", "Fixture", "--body", body)
		command.Env = ptyEnvironment(true, workspacePath, sessionRoot, env)
		if output, err := command.CombinedOutput(); err != nil {
			t.Fatalf("seed capture %q: %v: %s", title, err, output)
		}
	}
	// ActiveInbox is newest-first; seed Plain before Alpha so Alpha is row 0.
	seedCapture("Plain capture", "Plain body")
	time.Sleep(20 * time.Millisecond)
	seedCapture("Alpha capture", "Alpha body")

	ws, err := workspace.Load(workspacePath)
	if err != nil {
		t.Fatal(err)
	}
	items := ws.ActiveInbox()
	if len(items) != 2 {
		t.Fatalf("seeded active captures = %d, want 2", len(items))
	}
	alphaNote := ""
	plainNote := ""
	for _, item := range items {
		switch item.Title {
		case "Alpha capture":
			alphaNote = item.NotePath
		case "Plain capture":
			plainNote = item.NotePath
		}
	}
	if alphaNote == "" || plainNote == "" {
		t.Fatalf("seeded capture notes missing: alpha=%q plain=%q", alphaNote, plainNote)
	}
	setFixtureNoteProject(t, alphaNote, "Alpha Project")
	workspaceBefore := fixtureFileBytes(t, workspacePath)
	plainNoteBefore := fixtureFileBytes(t, plainNote)

	h := startCrowPTY(t, binary, workspacePath, sessionRoot, env)
	defer h.cleanupHost()
	h.expect("Crow · Inbox · Active", 10*time.Second)
	h.expect("▶ Alpha capture", 5*time.Second)
	h.expect("Plain capture", 5*time.Second)
	h.expect("Project: Alpha Project", 5*time.Second)
	h.expect("No project", 5*time.Second)
	requireScreenWidth(t, h, 120)
	// startCrowPTY runs with NO_COLOR=1; verify the rendered cells stay plain.
	requirePlainNoColorScreen(t, h)

	// Wide keyboard navigation moves selection between the capture tiles.
	h.send("l")
	h.expect("▶ Plain capture", 5*time.Second)
	expectAbsentPTYText(t, h, "▶ Alpha capture", 2*time.Second)
	h.expect("No project", 2*time.Second)
	h.send("h")
	h.expect("▶ Alpha capture", 5*time.Second)
	expectAbsentPTYText(t, h, "▶ Plain capture", 2*time.Second)

	// Capture detail shows the same resolved project as the tile.
	h.send("\r")
	h.expect("Crow · Alpha capture", 5*time.Second)
	h.expect("✦ Details", 2*time.Second)
	h.expect("Project: Alpha Project", 2*time.Second)
	h.expect("Alpha body", 2*time.Second)
	if strings.Contains(h.screen(), "Project: Plain") || strings.Contains(h.screen(), "No project") {
		t.Fatalf("Alpha capture detail showed another capture's attribution:\n%s", h.screen())
	}
	h.send("\x1b")
	h.expect("Crow · Inbox · Active", 5*time.Second)
	h.expect("▶ Alpha capture", 2*time.Second)

	// Metadata changes on the linked fixture note appear after Inbox refresh.
	updatedNote := setFixtureNoteProject(t, alphaNote, "Beta Project")
	h.send("r")
	h.expect("Reloaded Inbox from disk.", 5*time.Second)
	h.expect("Project: Beta Project", 5*time.Second)
	expectAbsentPTYText(t, h, "Project: Alpha Project", 2*time.Second)
	if got := fixtureFileBytes(t, alphaNote); string(got) != string(updatedNote) {
		t.Fatalf("refresh mutated the linked fixture note:\n%s", got)
	}
	if got := fixtureFileBytes(t, workspacePath); string(got) != string(workspaceBefore) {
		t.Fatalf("display/refresh mutated the isolated workspace:\n%s", got)
	}
	if _, err := os.Stat(filepath.Join(sessionRoot, "state.json")); err == nil {
		t.Fatalf("passive Inbox capture display launched a session host")
	}

	// Reopen detail after refresh; then shrink while detail is open.
	h.send("\r")
	h.expect("Crow · Alpha capture", 5*time.Second)
	h.expect("Project: Beta Project", 2*time.Second)
	expectAbsentPTYText(t, h, "Project: Alpha Project", 2*time.Second)
	h.resize(32, 14)
	h.expect("Crow · Alpha capture", 5*time.Second)
	h.expect("Project: Beta Project", 5*time.Second)
	requireScreenWidth(t, h, 32)
	requirePlainNoColorScreen(t, h)
	h.send("\x1b")
	h.expect("Crow · Inbox · Active", 5*time.Second)

	// Narrow 32x14: both capture tiles still fit and attribution keeps its
	// visible label without wrapping; vertical keyboard navigation works.
	h.expect("▶ Alpha capture", 5*time.Second)
	h.expect("Project: Beta Project", 5*time.Second)
	h.expect("Plain capture", 5*time.Second)
	h.expect("No project", 5*time.Second)
	requireScreenWidth(t, h, 32)
	requirePlainNoColorScreen(t, h)
	h.send("j")
	h.expect("▶ Plain capture", 5*time.Second)
	expectAbsentPTYText(t, h, "▶ Alpha capture", 2*time.Second)
	h.expect("No project", 2*time.Second)
	h.send("k")
	h.expect("▶ Alpha capture", 5*time.Second)
	h.expect("Project: Beta Project", 5*time.Second)

	// Return to normal size and confirm the refreshed metadata is intact.
	h.resize(120, 30)
	h.expect("Crow · Inbox · Active", 5*time.Second)
	h.expect("Project: Beta Project", 5*time.Second)
	if got := fixtureFileBytes(t, alphaNote); string(got) != string(updatedNote) {
		t.Fatalf("linked fixture note changed after refresh:\n%s", got)
	}
	if got := fixtureFileBytes(t, plainNote); string(got) != string(plainNoteBefore) {
		t.Fatalf("plain linked fixture note changed after display/refresh:\n%s", got)
	}
	if got := fixtureFileBytes(t, workspacePath); string(got) != string(workspaceBefore) {
		t.Fatalf("interactive display/refresh changed the isolated workspace:\n%s", got)
	}
	h.quitUI()
	if got := fixtureFileBytes(t, alphaNote); string(got) != string(updatedNote) {
		t.Fatalf("quitting changed the linked fixture note:\n%s", got)
	}
}

// TestInboxSessionBoardAttributionInRealPTY uses a disposable board/note and
// an isolated fake Pi provider through the real session host. It watches a
// live session move through Needs attention (waiting), Working, and Needs
// attention (completed), checking the real Inbox session card attribution
// from the originating board's explicit project plus refresh and narrow width.
func TestInboxSessionBoardAttributionInRealPTY(t *testing.T) {
	if _, err := exec.LookPath("nvim"); err != nil {
		t.Skip("nvim is not installed")
	}
	binary := buildCrowBinary(t)
	dir := t.TempDir()
	vault := filepath.Join(dir, "vault")
	binDir := filepath.Join(dir, "bin")
	captureFolder := filepath.Join(dir, "inbox")
	for _, path := range []string{vault, binDir, captureFolder} {
		if err := os.MkdirAll(path, 0o700); err != nil {
			t.Fatal(err)
		}
	}
	boardPath := filepath.Join(vault, "Roadmap.md")
	notePath := filepath.Join(vault, "Draft plan.md")
	boardText := "---\nkanban-plugin: board\nproject: Roadmap Project\n---\n## To do\n- [ ] [[Draft plan]]\n"
	noteText := "# Draft plan\n\nFixture note without its own project field.\n"
	if err := os.WriteFile(boardPath, []byte(boardText), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(notePath, []byte(noteText), 0o600); err != nil {
		t.Fatal(err)
	}
	launches := filepath.Join(dir, "launches")
	finish := filepath.Join(dir, "finish")
	fakePi := `#!/bin/sh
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
`
	if err := os.WriteFile(filepath.Join(binDir, "pi"), []byte(fakePi), 0o700); err != nil {
		t.Fatal(err)
	}
	workspacePath := filepath.Join(dir, "workspace.json")
	sessionRoot := filepath.Join(dir, "sessions")
	env := []string{
		"PATH=" + binDir + ":" + os.Getenv("PATH"),
		"XDG_CONFIG_HOME=" + filepath.Join(dir, "xdg-config"),
		"XDG_DATA_HOME=" + filepath.Join(dir, "xdg-data"),
		"XDG_STATE_HOME=" + filepath.Join(dir, "xdg-state"),
		"CROW_INBOX_FOLDER=" + captureFolder,
		"CROW_CAPTURE_STAGING=" + filepath.Join(dir, "staging"),
		"CROW_CAPTURE_ATTACHMENTS=" + filepath.Join(dir, "attachments"),
		"DASHBOARD_LAUNCHES=" + launches,
		"DASHBOARD_FINISH=" + finish,
	}
	seed := exec.Command(binary, "capture", "--title", "Seed capture", "--origin", "Terminal", "--body", "Seed body")
	seed.Env = ptyEnvironment(true, workspacePath, sessionRoot, env)
	if output, err := seed.CombinedOutput(); err != nil {
		t.Fatalf("seed capture: %v: %s", err, output)
	}

	h := startCrowPTY(t, binary, workspacePath, sessionRoot, env, boardPath)
	defer h.cleanupHost()
	h.expect("Crow · Board · Roadmap", 10*time.Second)
	h.expect("▶ [[Draft plan]]", 5*time.Second)
	h.send(" ")
	h.expect("Space  ·  Leader", 5*time.Second)
	h.send("A")
	h.expect("Crow · Session", 10*time.Second)
	h.expect("DASHBOARD_READY", 10*time.Second)
	h.send("\x02")
	h.expect("Crow · Board · Roadmap", 5*time.Second)
	h.send("\x1b")
	h.expect("Crow · Inbox · Active", 5*time.Second)
	h.expect("▶ Seed capture", 5*time.Second)

	// Waiting live session is under Needs attention and attributes the board's
	// explicit project with board provenance, not a note project.
	h.expect("Needs attention", 8*time.Second)
	h.expect("◆ waiting for input", 8*time.Second)
	h.expect("Board project: Roadmap Project", 8*time.Second)
	if screen := h.screen(); strings.Contains(screen, "Project: Roadmap Project") {
		t.Fatalf("board attribution looked like an explicit note project:\n%s", screen)
	}

	// Selecting the session card and opening it reattaches the live host.
	h.send("j")
	h.expect("▶ Draft plan", 5*time.Second)
	h.send("\r")
	h.expect("Crow · Session", 5*time.Second)
	h.expect("ctrl+b Inbox", 5*time.Second)
	h.send("work\r")
	h.expect("Activity: working", 8*time.Second)
	h.send("\x02")
	h.expect("Crow · Inbox · Active", 5*time.Second)

	// Working section shows the same session while its activity is working.
	h.expect("● working", 8*time.Second)
	h.expect("Working", 2*time.Second)
	h.expect("Board project: Roadmap Project", 2*time.Second)
	if screen := h.screen(); strings.Contains(screen, "Project: Roadmap Project") {
		t.Fatalf("Working session attribution looked like a note project:\n%s", screen)
	}

	// Finishing the turn moves the live session back to Needs attention as a
	// recent completion, still with board-project attribution.
	if err := os.WriteFile(finish, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	h.expect("✓ completed", 8*time.Second)
	h.expect("Needs attention", 2*time.Second)
	h.expect("Board project: Roadmap Project", 2*time.Second)

	// Board metadata changes refresh displayed session attribution.
	renamedBoard := strings.Replace(boardText, "project: Roadmap Project", "project: Renamed Project", 1)
	if err := os.WriteFile(boardPath, []byte(renamedBoard), 0o600); err != nil {
		t.Fatal(err)
	}
	h.send("r")
	h.expect("Board project: Renamed Project", 5*time.Second)
	expectAbsentPTYText(t, h, "Board project: Roadmap Project", 2*time.Second)

	// Narrow width keeps the provenance label visible even when the value is
	// clamped, and still shows the selected session card.
	h.resize(32, 14)
	h.expect("Crow · Inbox · Active", 5*time.Second)
	h.expect("Board project:", 5*time.Second)
	h.expect("Draft plan", 5*time.Second)
	requireScreenWidth(t, h, 32)
	requirePlainNoColorScreen(t, h)
	h.resize(120, 30)
	h.expect("Board project: Renamed Project", 5*time.Second)

	// Exactly one fixture provider was launched, and only the board's
	// intentional metadata edit changed source bytes.
	logData := fixtureFileBytes(t, launches)
	if count := strings.Count(string(logData), "launched"); count != 1 {
		t.Fatalf("fixture provider launches = %d, want 1:\n%s", count, logData)
	}
	if got := fixtureFileBytes(t, boardPath); string(got) != renamedBoard {
		t.Fatalf("session display/refresh changed the board:\n%s", got)
	}
	if got := fixtureFileBytes(t, notePath); string(got) != noteText {
		t.Fatalf("session display/refresh changed the linked note:\n%s", got)
	}
	h.quitUI()
}

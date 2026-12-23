package main

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/charmbracelet/x/vt"
)

func TestPTYEnvironmentIsolatesFixturesFromAmbientColorSettings(t *testing.T) {
	t.Setenv("TERM", "dumb")
	t.Setenv("NO_COLOR", "1")
	t.Setenv("CLICOLOR_FORCE", "1")
	t.Setenv("COLORTERM", "0")
	colored := ptyEnvironment(false, "/tmp/workspace.json", "/tmp/sessions", nil)
	values := map[string]string{}
	for _, entry := range colored {
		if index := strings.IndexByte(entry, '='); index >= 0 {
			values[entry[:index]] = entry[index+1:]
		}
	}
	if values["TERM"] != "xterm-256color" || values["COLORTERM"] != "truecolor" {
		t.Fatalf("colored fixture environment = TERM=%q COLORTERM=%q", values["TERM"], values["COLORTERM"])
	}
	for _, key := range []string{"NO_COLOR", "CLICOLOR", "CLICOLOR_FORCE"} {
		if _, present := values[key]; present {
			t.Fatalf("colored fixture environment leaked ambient %s", key)
		}
	}
	noColor := ptyEnvironment(true, "/tmp/workspace.json", "/tmp/sessions", nil)
	values = map[string]string{}
	for _, entry := range noColor {
		if index := strings.IndexByte(entry, '='); index >= 0 {
			values[entry[:index]] = entry[index+1:]
		}
	}
	if values["TERM"] != "xterm-256color" || values["NO_COLOR"] != "1" {
		t.Fatalf("NO_COLOR fixture environment = TERM=%q NO_COLOR=%q", values["TERM"], values["NO_COLOR"])
	}
	if _, present := values["COLORTERM"]; present {
		t.Fatal("NO_COLOR fixture should not force COLORTERM")
	}
}

func writeFidelityNvimConfig(t *testing.T, dir string) string {
	t.Helper()
	config := filepath.Join(dir, "xdg-config")
	if err := os.MkdirAll(filepath.Join(config, "nvim"), 0o700); err != nil {
		t.Fatal(err)
	}
	initLua := `vim.opt.termguicolors = true
vim.opt.number = true
vim.opt.relativenumber = false
vim.opt.signcolumn = 'no'
vim.opt.laststatus = 0
vim.opt.mouse = 'a'
vim.opt.guicursor = 'n-v-c:ver25-blinkon0'
vim.api.nvim_set_hl(0, 'Normal', { fg = '#d0e0f0', bg = '#102030' })
vim.api.nvim_set_hl(0, 'LineNr', { fg = '#ff9900', bg = '#102030' })
if vim.env.CROW_TEST_NVIM_SIZE then
  local function record_size()
    vim.fn.writefile({vim.o.columns .. ':' .. vim.o.lines}, vim.env.CROW_TEST_NVIM_SIZE)
  end
  vim.api.nvim_create_autocmd('VimEnter', { callback = record_size })
  vim.api.nvim_create_autocmd('VimResized', {
    callback = function()
      record_size()
      vim.o.rulerformat = 'RZ' .. vim.o.columns .. 'x' .. vim.o.lines
    end,
  })
end
`
	if err := os.WriteFile(filepath.Join(config, "nvim", "init.lua"), []byte(initLua), 0o600); err != nil {
		t.Fatal(err)
	}
	return config
}

func fidelityEnv(t *testing.T, dir, config string, extra ...string) []string {
	t.Helper()
	return append([]string{
		"XDG_CONFIG_HOME=" + config,
		"XDG_DATA_HOME=" + filepath.Join(dir, "xdg-data"),
		"XDG_STATE_HOME=" + filepath.Join(dir, "xdg-state"),
		"XDG_CACHE_HOME=" + filepath.Join(dir, "xdg-cache"),
	}, extra...)
}

func waitForPTYText(h *ptyHarness, fragment string, timeout time.Duration) (int, int) {
	h.t.Helper()
	deadline := time.Now().Add(timeout)
	for time.Now().Before(deadline) {
		if x, y, ok := h.findText(fragment); ok {
			return x, y
		}
		time.Sleep(25 * time.Millisecond)
	}
	h.t.Fatalf("screen never rendered %q:\n%s", fragment, h.screen())
	return 0, 0
}

func waitForPTYTextAt(h *ptyHarness, fragment string, wantX int, timeout time.Duration) (int, int) {
	h.t.Helper()
	deadline := time.Now().Add(timeout)
	for time.Now().Before(deadline) {
		if x, y, ok := h.findText(fragment); ok && x == wantX {
			return x, y
		}
		time.Sleep(25 * time.Millisecond)
	}
	h.t.Fatalf("screen never rendered %q at x=%d:\n%s", fragment, wantX, h.screen())
	return 0, 0
}

func waitForPTYTextAbsent(h *ptyHarness, fragment string, timeout time.Duration) {
	h.t.Helper()
	deadline := time.Now().Add(timeout)
	for time.Now().Before(deadline) {
		if _, _, ok := h.findText(fragment); !ok {
			return
		}
		time.Sleep(25 * time.Millisecond)
	}
	h.t.Fatalf("screen still rendered %q:\n%s", fragment, h.screen())
}

func waitForPTYFile(t *testing.T, path, want string, timeout time.Duration) {
	t.Helper()
	deadline := time.Now().Add(timeout)
	for time.Now().Before(deadline) {
		if data, err := os.ReadFile(path); err == nil && strings.TrimSpace(string(data)) == want {
			return
		}
		time.Sleep(25 * time.Millisecond)
	}
	data, _ := os.ReadFile(path)
	t.Fatalf("file %s = %q, want %q", path, strings.TrimSpace(string(data)), want)
}

func requirePTYCellColors(t *testing.T, h *ptyHarness, x, y int, fgR, fgG, fgB, bgR, bgG, bgB uint8) {
	t.Helper()
	cell := h.cell(x, y)
	if cell == nil {
		t.Fatalf("cell %d,%d is out of bounds", x, y)
	}
	if r, g, b := ptyCellRGB(cell.Style.Fg); r != fgR || g != fgG || b != fgB {
		t.Errorf("cell %d,%d fg = %d,%d,%d, want %d,%d,%d (content=%q)", x, y, r, g, b, fgR, fgG, fgB, cell.Content)
	}
	if r, g, b := ptyCellRGB(cell.Style.Bg); r != bgR || g != bgG || b != bgB {
		t.Errorf("cell %d,%d bg = %d,%d,%d, want %d,%d,%d (content=%q)", x, y, r, g, b, bgR, bgG, bgB, cell.Content)
	}
}

func requirePTYBackground(t *testing.T, h *ptyHarness, x, y int, bgR, bgG, bgB uint8) {
	t.Helper()
	cell := h.cell(x, y)
	if cell == nil {
		t.Fatalf("cell %d,%d is out of bounds", x, y)
	}
	if r, g, b := ptyCellRGB(cell.Style.Bg); r != bgR || g != bgG || b != bgB {
		t.Errorf("cell %d,%d bg = %d,%d,%d, want %d,%d,%d (content=%q)", x, y, r, g, b, bgR, bgG, bgB, cell.Content)
	}
}

func waitForPTYCursor(t *testing.T, h *ptyHarness, wantX, wantY int, timeout time.Duration) {
	t.Helper()
	deadline := time.Now().Add(timeout)
	var x, y int
	for time.Now().Before(deadline) {
		x, y = h.cursor()
		if x == wantX && y == wantY {
			return
		}
		time.Sleep(25 * time.Millisecond)
	}
	t.Fatalf("cursor = %d,%d, want %d,%d\n%s", x, y, wantX, wantY, h.screen())
}

func waitForPTYCursorStyle(t *testing.T, h *ptyHarness, want vt.CursorStyle, wantBlink bool, timeout time.Duration) {
	t.Helper()
	deadline := time.Now().Add(timeout)
	var style vt.CursorStyle
	var blink bool
	for time.Now().Before(deadline) {
		style, blink = h.cursorStyle()
		if style == want && blink == wantBlink && !h.cursorHidden() {
			return
		}
		time.Sleep(25 * time.Millisecond)
	}
	t.Fatalf("cursor style = %v blink=%v hidden=%v, want %v blink=%v", style, blink, h.cursorHidden(), want, wantBlink)
}

func requirePTYColorPresent(t *testing.T, h *ptyHarness, fgR, fgG, fgB, bgR, bgG, bgB uint8) {
	t.Helper()
	for y := 0; y < 26; y++ {
		for x := 0; x < 120; x++ {
			cell := h.cell(x, y)
			if cell == nil || cell.Style.Fg == nil {
				continue
			}
			fr, fg, fb := ptyCellRGB(cell.Style.Fg)
			br, bg, bb := ptyCellRGB(cell.Style.Bg)
			if fr == fgR && fg == fgG && fb == fgB && br == bgR && bg == bgG && bb == bgB {
				return
			}
		}
	}
	t.Fatalf("screen contains no cell with fg %d,%d,%d bg %d,%d,%d", fgR, fgG, fgB, bgR, bgG, bgB)
}

func TestRealNeovimFullScreenSessionFidelityInARealPTY(t *testing.T) {
	if _, err := exec.LookPath("nvim"); err != nil {
		t.Skip("nvim is not installed")
	}
	binary := buildCrowBinary(t)
	dir := t.TempDir()
	config := writeFidelityNvimConfig(t, dir)
	notePath := filepath.Join(dir, "Card.md")
	if err := os.WriteFile(notePath, []byte("# Card\n\nUNIQUE_BODY_LINE\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	boardPath := filepath.Join(dir, "Board.md")
	if err := os.WriteFile(boardPath, []byte("---\nkanban-plugin: board\n---\n## To do\n- [ ] [[Card]]\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	workspacePath := filepath.Join(dir, "workspace.json")
	sessionRoot := filepath.Join(dir, "sessions")
	sizePath := filepath.Join(dir, "nvim-size.txt")
	env := fidelityEnv(t, dir, config, "CROW_TEST_NVIM_SIZE="+sizePath)
	h := startCrowPTYColored(t, binary, workspacePath, sessionRoot, env, boardPath)
	defer h.cleanupHost()
	h.expect("Crow · Board · Board", 10*time.Second)
	h.expect("[[Card]]", 5*time.Second)
	h.send(" ")
	h.expect("Space  ·  Leader", 5*time.Second)
	h.send(" ")
	h.expect("Crow · Session", 10*time.Second)
	h.expect("NVIM", 5*time.Second)
	x, y := waitForPTYText(h, "UNIQUE_BODY_LINE", 10*time.Second)
	requirePTYCellColors(t, h, x, y, 208, 224, 240, 16, 32, 48)
	requirePTYBackground(t, h, 119, y, 16, 32, 48)
	requirePTYColorPresent(t, h, 255, 153, 0, 16, 32, 48)
	waitForPTYCursorStyle(t, h, vt.CursorBar, false, 5*time.Second)
	if cx, cy := h.cursor(); cx >= 120 || cy >= 30 {
		t.Fatalf("cursor outside screen: %d,%d", cx, cy)
	}

	// Mouse click moves Neovim's cursor and Crow's hardware cursor to the cell.
	clickX, clickY := x+4, y
	h.send(fmt.Sprintf("\x1b[<0;%d;%dM", clickX+1, clickY+1))
	h.send(fmt.Sprintf("\x1b[<0;%d;%dm", clickX+1, clickY+1))
	waitForPTYCursor(t, h, clickX, clickY, 5*time.Second)

	// Resize reaches Neovim's PTY with exact frame pane dimensions and keeps
	// styles/background/cursor intact.
	h.resize(100, 26)
	waitForPTYFile(t, sizePath, "100:17", 10*time.Second)
	waitForPTYText(h, "RZ100x17", 10*time.Second)
	x, y = waitForPTYText(h, "UNIQUE_BODY_LINE", 5*time.Second)
	requirePTYCellColors(t, h, x, y, 208, 224, 240, 16, 32, 48)
	requirePTYBackground(t, h, 99, y, 16, 32, 48)
	waitForPTYCursorStyle(t, h, vt.CursorBar, false, 5*time.Second)

	// Unsaved Neovim content keeps its style after detach/relaunch reconnect.
	h.send("iUNSAVED_RECONNECT")
	waitForPTYText(h, "UNSAVED_RECONNECT", 5*time.Second)
	h.send("\x1b")
	waitForPTYTextAbsent(h, "-- INSERT --", 5*time.Second)
	original, _ := os.ReadFile(notePath)
	if strings.Contains(string(original), "UNSAVED_RECONNECT") {
		t.Fatalf("unsaved typing reached disk: %q", original)
	}
	h.send("\x02")
	h.expect("Crow · Board · Board", 5*time.Second)
	h.quitUI()

	h2 := startCrowPTYColored(t, binary, workspacePath, sessionRoot, env, boardPath)
	defer h2.cleanupHost()
	h2.expect("Crow · Board · Board", 10*time.Second)
	h2.send(" ")
	h2.expect("Space  ·  Leader", 5*time.Second)
	h2.send(" ")
	h2.expect("Crow · Session", 10*time.Second)
	rx, ry := waitForPTYText(h2, "UNSAVED_RECONNECT", 10*time.Second)
	requirePTYCellColors(t, h2, rx, ry, 208, 224, 240, 16, 32, 48)
	waitForPTYCursorStyle(t, h2, vt.CursorBar, false, 5*time.Second)
	h2.send("\x02")
	h2.expect("Crow · Board · Board", 5*time.Second)
	h2.quitUI()
}

// TestRealConfiguredNeovimSessionFidelityInARealPTY is an opt-in verification
// against the host machine's existing Neovim configuration (for example
// LazyVim). It only reads a disposable note in a temporary workspace and
// records the observed palette/cursor/mouse/resize/reconnect evidence.
func TestRealConfiguredNeovimSessionFidelityInARealPTY(t *testing.T) {
	if os.Getenv("CROW_TEST_REAL_NVIM_CONFIG") != "1" {
		t.Skip("set CROW_TEST_REAL_NVIM_CONFIG=1 to exercise the host's configured Neovim")
	}
	if _, err := exec.LookPath("nvim"); err != nil {
		t.Skip("nvim is not installed")
	}
	binary := buildCrowBinary(t)
	dir := t.TempDir()
	notePath := filepath.Join(dir, "Card.md")
	if err := os.WriteFile(notePath, []byte("# LazyVim Fidelity\n\nLAZYVIM_BODY_TOKEN\n\n```go\npackage main\n\nfunc main() { println(\"hi\") }\n```\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	boardPath := filepath.Join(dir, "Board.md")
	if err := os.WriteFile(boardPath, []byte("---\nkanban-plugin: board\n---\n## To do\n- [ ] [[Card]]\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	workspacePath := filepath.Join(dir, "workspace.json")
	sessionRoot := filepath.Join(dir, "sessions")
	env := []string{
		"XDG_STATE_HOME=" + filepath.Join(dir, "xdg-state"),
	}
	h := startCrowPTYColored(t, binary, workspacePath, sessionRoot, env, boardPath)
	defer h.cleanupHost()
	h.expect("Crow · Board · Board", 10*time.Second)
	h.expect("[[Card]]", 5*time.Second)
	h.send(" ")
	h.expect("Space  ·  Leader", 5*time.Second)
	h.send(" ")
	h.expect("Crow · Session", 20*time.Second)
	x, y := waitForPTYText(h, "LAZYVIM_BODY_TOKEN", 30*time.Second)
	var fr, fg, fb, br, bg, bb, rr, rg, rb uint8
	stable := false
	deadline := time.Now().Add(15 * time.Second)
	for time.Now().Before(deadline) {
		cell := h.cell(x, y)
		right := h.cell(119, y)
		if cell != nil && cell.Style.Fg != nil && cell.Style.Bg != nil &&
			right != nil && right.Style.Bg != nil {
			fr, fg, fb = ptyCellRGB(cell.Style.Fg)
			br, bg, bb = ptyCellRGB(cell.Style.Bg)
			rr, rg, rb = ptyCellRGB(right.Style.Bg)
			if br == rr && bg == rg && bb == rb {
				stable = true
				break
			}
		}
		time.Sleep(25 * time.Millisecond)
	}
	if !stable {
		t.Fatalf("configured Neovim did not paint full-row background at %d,%d: token cell=%+v right=%+v\n%s", x, y, h.cell(x, y), h.cell(119, y), h.screen())
	}
	if fr == 0 && fg == 0 && fb == 0 || br == 0 && bg == 0 && bb == 0 {
		t.Fatalf("configured Neovim body colours were dropped: fg=%d,%d,%d bg=%d,%d,%d", fr, fg, fb, br, bg, bb)
	}
	distinct := map[string]struct{}{}
	for row := 0; row < 30; row++ {
		for col := 0; col < 120; col++ {
			c := h.cell(col, row)
			if c == nil || c.Style.Fg == nil {
				continue
			}
			r, g, b := ptyCellRGB(c.Style.Fg)
			distinct[fmt.Sprintf("%d,%d,%d", r, g, b)] = struct{}{}
		}
	}
	if len(distinct) < 3 {
		t.Fatalf("configured Neovim palette lost diversity: only %d foreground colours", len(distinct))
	}
	if h.cursorHidden() {
		t.Fatal("configured Neovim cursor is hidden")
	}
	style, blink := h.cursorStyle()
	t.Logf("configured Neovim: body fg=%d,%d,%d bg=%d,%d,%d right-bg=%d,%d,%d colours=%d cursor-style=%v blink=%v pos=%v",
		fr, fg, fb, br, bg, bb, rr, rg, rb, len(distinct), style, blink, func() string {
			cx, cy := h.cursor()
			return fmt.Sprintf("%d,%d", cx, cy)
		}())

	clickX, clickY := x+4, y
	h.send(fmt.Sprintf("\x1b[<0;%d;%dM", clickX+1, clickY+1))
	h.send(fmt.Sprintf("\x1b[<0;%d;%dm", clickX+1, clickY+1))
	waitForPTYCursor(t, h, clickX, clickY, 5*time.Second)
	x, y = waitForPTYText(h, "LAZYVIM_BODY_TOKEN", 5*time.Second)
	clicked := h.cell(x, y)
	if clicked == nil || clicked.Style.Fg == nil || clicked.Style.Bg == nil {
		t.Fatalf("configured Neovim clicked line cell has no explicit colours: %+v", clicked)
	}
	cfr, cfg, cfb := ptyCellRGB(clicked.Style.Fg)
	cbr, cbg, cbb := ptyCellRGB(clicked.Style.Bg)
	clickedRight := h.cell(119, y)
	if clickedRight == nil || clickedRight.Style.Bg == nil {
		t.Fatalf("configured Neovim clicked line background cell missing: %+v", clickedRight)
	}
	crr, crg, crb := ptyCellRGB(clickedRight.Style.Bg)
	t.Logf("configured Neovim mouse click reached cell %d,%d; clicked line fg=%d,%d,%d bg=%d,%d,%d right-bg=%d,%d,%d",
		clickX, clickY, cfr, cfg, cfb, cbr, cbg, cbb, crr, crg, crb)

	h.resize(100, 26)
	x, y = waitForPTYText(h, "LAZYVIM_BODY_TOKEN", 10*time.Second)
	requirePTYCellColors(t, h, x, y, cfr, cfg, cfb, cbr, cbg, cbb)
	right := h.cell(99, y)
	if right == nil || right.Style.Bg == nil {
		t.Fatalf("resized configured Neovim background cell missing: %+v", right)
	}
	if r2, g2, b2 := ptyCellRGB(right.Style.Bg); r2 != crr || g2 != crg || b2 != crb {
		t.Fatalf("resized configured Neovim right background = %d,%d,%d, want %d,%d,%d", r2, g2, b2, crr, crg, crb)
	}
	if h.cursorHidden() {
		t.Fatal("configured Neovim cursor hidden after resize")
	}
	t.Logf("configured Neovim resize kept styling at 100x26")

	h.send("\x02")
	h.expect("Crow · Board · Board", 5*time.Second)
	h.quitUI()
	h2 := startCrowPTYColored(t, binary, workspacePath, sessionRoot, env, boardPath)
	defer h2.cleanupHost()
	h2.expect("Crow · Board · Board", 10*time.Second)
	h2.send(" ")
	h2.expect("Space  ·  Leader", 5*time.Second)
	h2.send(" ")
	h2.expect("Crow · Session", 10*time.Second)
	x, y = waitForPTYText(h2, "LAZYVIM_BODY_TOKEN", 10*time.Second)
	requirePTYCellColors(t, h2, x, y, cfr, cfg, cfb, cbr, cbg, cbb)
	if h2.cursorHidden() {
		t.Fatal("configured Neovim cursor hidden after reconnect")
	}
	t.Logf("configured Neovim reconnect kept styling and cursor")
	h2.send("\x02")
	h2.expect("Crow · Board · Board", 5*time.Second)
	h2.quitUI()
}

func TestRealNeovimAgentSplitFidelityInARealPTY(t *testing.T) {
	if _, err := exec.LookPath("nvim"); err != nil {
		t.Skip("nvim is not installed")
	}
	binary := buildCrowBinary(t)
	dir := t.TempDir()
	config := writeFidelityNvimConfig(t, dir)
	notePath := filepath.Join(dir, "Card.md")
	if err := os.WriteFile(notePath, []byte("# Card\n\nBODY\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	boardPath := filepath.Join(dir, "Board.md")
	if err := os.WriteFile(boardPath, []byte("---\nkanban-plugin: board\n---\n## To do\n- [ ] [[Card]]\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	binDir := filepath.Join(dir, "bin")
	if err := os.MkdirAll(binDir, 0o700); err != nil {
		t.Fatal(err)
	}
	agentLog := filepath.Join(dir, "agent.log")
	fakeCodex := `#!/bin/sh
echo "SPLIT_START" >> "$CROW_TEST_AGENT_LOG"
printf '\033[?2004h'
printf '\033]7501;state=waiting\007'
printf '\033[38;2;30;200;60;48;2;5;15;25mAGENT_COLOURED                                        \033[0m\n'
while IFS= read -r line; do
  printf 'AGENT_GOT:%s\n' "$line"
done
`
	if err := os.WriteFile(filepath.Join(binDir, "pi"), []byte(fakeCodex), 0o755); err != nil {
		t.Fatal(err)
	}
	workspacePath := filepath.Join(dir, "workspace.json")
	sessionRoot := filepath.Join(dir, "sessions")
	sizePath := filepath.Join(dir, "nvim-size.txt")
	env := fidelityEnv(t, dir, config,
		"PATH="+binDir+":"+os.Getenv("PATH"),
		"CROW_TEST_AGENT_LOG="+agentLog,
		"CROW_TEST_NVIM_SIZE="+sizePath,
	)
	h := startCrowPTYColored(t, binary, workspacePath, sessionRoot, env, boardPath)
	defer h.cleanupHost()
	h.expect("Crow · Board · Board", 10*time.Second)
	h.expect("[[Card]]", 5*time.Second)
	h.send(" ")
	h.expect("Space  ·  Leader", 5*time.Second)
	h.send("A")
	h.expect("Crow · Session", 10*time.Second)
	h.expect("NVIM", 5*time.Second)
	ax, ay := waitForPTYText(h, "AGENT_COLOURED", 10*time.Second)
	if ax != 63 {
		t.Fatalf("agent pane text starts at x=%d, want split origin 63", ax)
	}
	requirePTYCellColors(t, h, ax, ay, 30, 200, 60, 5, 15, 25)
	requirePTYBackground(t, h, ax+30, ay, 5, 15, 25)
	bx, by := waitForPTYText(h, "BODY", 10*time.Second)
	if bx >= 60 {
		t.Fatalf("editor text x=%d outside left split pane", bx)
	}
	requirePTYCellColors(t, h, bx, by, 208, 224, 240, 16, 32, 48)
	if h.cursorHidden() {
		t.Fatal("split cursor is hidden while the focused pane has a visible cursor")
	}
	if cx, _ := h.cursor(); cx < 63 {
		t.Fatalf("initial focused pane cursor x=%d, want agent pane", cx)
	}

	// A click in the editor pane switches focus and forwards pane-local
	// coordinates to Neovim.
	clickX, clickY := bx+1, by
	h.send(fmt.Sprintf("\x1b[<0;%d;%dM", clickX+1, clickY+1))
	h.send(fmt.Sprintf("\x1b[<0;%d;%dm", clickX+1, clickY+1))
	waitForPTYCursor(t, h, clickX, clickY, 5*time.Second)
	waitForPTYCursorStyle(t, h, vt.CursorBar, false, 5*time.Second)

	h.resize(100, 24)
	// The board status message occupies one header row in this launched split.
	waitForPTYFile(t, sizePath, "50:15", 10*time.Second)
	waitForPTYText(h, "RZ50x15", 10*time.Second)
	ax, ay = waitForPTYTextAt(h, "AGENT_COLOURED", 53, 10*time.Second)
	requirePTYCellColors(t, h, ax, ay, 30, 200, 60, 5, 15, 25)
	requirePTYBackground(t, h, ax+30, ay, 5, 15, 25)
	bx, by = waitForPTYText(h, "BODY", 5*time.Second)
	requirePTYCellColors(t, h, bx, by, 208, 224, 240, 16, 32, 48)

	h.send("\x02")
	h.expect("Crow · Board · Board", 5*time.Second)
	h.quitUI()
	h2 := startCrowPTYColored(t, binary, workspacePath, sessionRoot, env, boardPath)
	defer h2.cleanupHost()
	h2.expect("Crow · Board · Board", 10*time.Second)
	h2.send(" ")
	h2.expect("Space  ·  Leader", 5*time.Second)
	h2.send("A")
	h2.expect("Crow · Session", 10*time.Second)
	ax, ay = waitForPTYText(h2, "AGENT_COLOURED", 10*time.Second)
	requirePTYCellColors(t, h2, ax, ay, 30, 200, 60, 5, 15, 25)
	bx, by = waitForPTYText(h2, "BODY", 5*time.Second)
	requirePTYCellColors(t, h2, bx, by, 208, 224, 240, 16, 32, 48)
	if log, _ := os.ReadFile(agentLog); strings.Count(string(log), "SPLIT_START") != 1 {
		t.Fatalf("reconnect restarted the agent: %q", log)
	}
	h2.send("\x02")
	h2.expect("Crow · Board · Board", 5*time.Second)
	h2.quitUI()
}

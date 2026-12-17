package agents

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	uv "github.com/charmbracelet/ultraviolet"
	"github.com/charmbracelet/x/ansi"
	"github.com/charmbracelet/x/vt"
	"github.com/creack/pty"
)

// Launch describes one provider process. It never contains a prompt: prompts
// are delivered as editable, unsent terminal input after readiness.
type Launch struct {
	Executable string
	Args       []string
	Dir        string
	Env        []string
	Columns    int
	Rows       int
}

// Process is one interactive child attached to a terminal. Implementations are
// supplied by PTYStarter in production and by tests for controlled events.
type Process interface {
	Read([]byte) (int, error)
	Write([]byte) (int, error)
	Resize(columns, rows int) error
	Wait() (int32, error)
	Close() error
}

// Starter starts a process. Tests inject fake starters; production uses a PTY.
type Starter interface {
	Start(launch Launch) (Process, error)
}

type PTYStarter struct{}

func (PTYStarter) Start(launch Launch) (Process, error) {
	if strings.TrimSpace(launch.Executable) == "" {
		return nil, errors.New("the provider executable is empty")
	}
	columns, rows := launch.Columns, launch.Rows
	if columns <= 0 {
		columns = 80
	}
	if rows <= 0 {
		rows = 24
	}
	command := exec.Command(launch.Executable, launch.Args...)
	command.Dir = launch.Dir
	command.Env = launch.Env
	file, err := pty.StartWithSize(command, &pty.Winsize{Cols: uint16(columns), Rows: uint16(rows)})
	if err != nil {
		return nil, err
	}
	return &ptyProcess{file: file, command: command}, nil
}

type ptyProcess struct {
	file    *os.File
	command *exec.Cmd
	once    sync.Once
}

func (p *ptyProcess) Read(buffer []byte) (int, error)  { return p.file.Read(buffer) }
func (p *ptyProcess) Write(buffer []byte) (int, error) { return p.file.Write(buffer) }

func (p *ptyProcess) Resize(columns, rows int) error {
	return pty.Setsize(p.file, &pty.Winsize{Cols: uint16(columns), Rows: uint16(rows)})
}

func (p *ptyProcess) Wait() (int32, error) {
	err := p.command.Wait()
	if err == nil {
		return 0, nil
	}
	var exit *exec.ExitError
	if errors.As(err, &exit) {
		return int32(exit.ExitCode()), nil
	}
	return -1, nil
}

func (p *ptyProcess) Close() error {
	p.once.Do(func() {
		if p.command.Process != nil {
			_ = p.command.Process.Kill()
		}
		_ = p.file.Close()
	})
	return nil
}

var readinessSequence = []byte("\x1b[?2004h")

// runFinishedSequences are OSC state reports providers emit when a submitted
// turn finishes and they return to their input prompt. Both Codex and OpenCode
// emit `\x1b]7501;state=idle:app=...` when idle (verified live with a raw PTY
// probe on this machine); OpenCode also emits `state=working` while the turn
// runs and `state=clear:id=...` as it winds down. The configured sequences are
// the stable prefixes of those reports, so a `:app=`/`:id=` suffix still
// matches. `state=blocked` is kept defensively but was not observed in the live
// probe. FinishRun is a no-op when no turn is in flight, so a startup report is
// harmless.
var runFinishedSequences = [][]byte{
	[]byte("\x1b]7501;state=idle"),
	[]byte("\x1b]7501;state=blocked"),
	[]byte("\x1b]7501;state=clear"),
}

// sequenceMatcher detects a fixed set of byte sequences in a stream whose
// Read boundaries may split any sequence across chunks. A provider or editor
// may write an OSC report or the bracketed-paste marker in a single write that
// the PTY then delivers as one or more reads, so matching per-read with
// bytes.Contains misses a sequence that straddles two reads. The matcher keeps
// only the tail needed to complete a partial match, so its memory stays bounded
// by the longest sequence.
type sequenceMatcher struct {
	sequences [][]byte
	maxLen    int
	pending   []byte
}

func newSequenceMatcher(sequences ...[]byte) *sequenceMatcher {
	matcher := &sequenceMatcher{sequences: sequences}
	for _, sequence := range sequences {
		if len(sequence) > matcher.maxLen {
			matcher.maxLen = len(sequence)
		}
	}
	return matcher
}

// Scan reports each sequence found in chunk, including any completed by
// combining chunk with the tail of previous chunks.
func (m *sequenceMatcher) Scan(chunk []byte) [][]byte {
	m.pending = append(m.pending, chunk...)
	found := make([][]byte, 0, len(m.sequences))
	for _, sequence := range m.sequences {
		if len(sequence) == 0 {
			continue
		}
		if bytes.Contains(m.pending, sequence) {
			found = append(found, sequence)
		}
	}
	if keep := m.maxLen - 1; keep > 0 && len(m.pending) > keep {
		m.pending = append(m.pending[:0], m.pending[len(m.pending)-keep:]...)
	}
	return found
}

const defaultReadinessTimeout = 8 * time.Second

// TerminalOptions configures one provider terminal. It does not start anything.
type TerminalOptions struct {
	Starter        Starter
	Width          int
	Height         int
	Now            func() time.Time
	ReadinessLimit time.Duration
	// ReadyImmediately marks the process ready as soon as the PTY exists. An
	// interactive shell has no provider readiness marker; waiting for one would
	// leave the user's input blocked and eventually time the live shell out.
	ReadyImmediately bool
}

// CursorState is the emulator cursor position and requested appearance. Shape
// is "block", "underline" or "bar"; Blink reflects the child's DECSCUSR
// setting.
type CursorState struct {
	Col    int
	Row    int
	Hidden bool
	OK     bool
	Shape  string
	Blink  bool
}

// Terminal owns exactly one PTY process and its terminal state. Closing the UI
// panel detaches; only Stop terminates the process.
type Terminal struct {
	mu         sync.Mutex
	starter    Starter
	process    Process
	lifecycle  Lifecycle
	emulator   *vt.SafeEmulator
	width      int
	height     int
	startedAt  time.Time
	exitedAt   time.Time
	now        func() time.Time
	timeout    time.Duration
	readyNow   bool
	mouseModes atomic.Uint32
}

const (
	mouseBitX10 uint32 = 1 << iota
	mouseBitNormal
	mouseBitHighlight
	mouseBitButton
	mouseBitAny
)

func mouseModeBit(mode ansi.Mode) uint32 {
	if mode == nil {
		return 0
	}
	switch mode.Mode() {
	case ansi.ModeMouseX10.Mode():
		return mouseBitX10
	case ansi.ModeMouseNormal.Mode():
		return mouseBitNormal
	case ansi.ModeMouseHighlight.Mode():
		return mouseBitHighlight
	case ansi.ModeMouseButtonEvent.Mode():
		return mouseBitButton
	case ansi.ModeMouseAnyEvent.Mode():
		return mouseBitAny
	default:
		return 0
	}
}

func NewTerminal(options TerminalOptions) *Terminal {
	starter := options.Starter
	if starter == nil {
		starter = PTYStarter{}
	}
	width, height := options.Width, options.Height
	if width <= 0 {
		width = 80
	}
	if height <= 0 {
		height = 24
	}
	now := options.Now
	if now == nil {
		now = time.Now
	}
	timeout := options.ReadinessLimit
	if timeout <= 0 {
		timeout = defaultReadinessTimeout
	}
	return &Terminal{
		starter: starter, width: width, height: height,
		emulator: vt.NewSafeEmulator(width, height),
		now:      now, timeout: timeout, readyNow: options.ReadyImmediately,
	}
}

func (t *Terminal) Start(launch Launch) error {
	t.mu.Lock()
	if t.lifecycle.State().Live() {
		t.mu.Unlock()
		return errors.New("the provider session is already running")
	}
	t.lifecycle.BeginStart()
	generation := t.lifecycle.Generation()
	t.startedAt = t.now()
	t.exitedAt = time.Time{}
	t.width, t.height = normalizeSize(launch.Columns, launch.Rows, t.width, t.height)
	launch.Columns, launch.Rows = t.width, t.height
	t.mu.Unlock()

	process, err := t.starter.Start(launch)
	if err != nil {
		t.mu.Lock()
		t.lifecycle.Fail(generation, err.Error())
		t.mu.Unlock()
		return err
	}

	t.mu.Lock()
	if t.lifecycle.Generation() != generation || t.lifecycle.State().Kind != ProcessStarting {
		t.mu.Unlock()
		_ = process.Close()
		return errors.New("the provider start was superseded")
	}
	t.process = process
	emulator := vt.NewSafeEmulator(t.width, t.height)
	emulator.SetCallbacks(vt.Callbacks{
		EnableMode: func(mode ansi.Mode) {
			if bit := mouseModeBit(mode); bit != 0 {
				t.mouseModes.Or(bit)
			}
		},
		DisableMode: func(mode ansi.Mode) {
			if bit := mouseModeBit(mode); bit != 0 {
				t.mouseModes.And(^bit)
			}
		},
	})
	t.mouseModes.Store(0)
	t.emulator = emulator
	if t.readyNow {
		t.lifecycle.MarkReady(generation)
	}
	t.mu.Unlock()

	go t.readLoop(generation, process, emulator)
	go relayTerminalResponses(process, emulator)
	go t.waitLoop(generation, process)
	return nil
}

func normalizeSize(columns, rows, fallbackColumns, fallbackRows int) (int, int) {
	if columns <= 0 {
		columns = fallbackColumns
	}
	if rows <= 0 {
		rows = fallbackRows
	}
	if columns <= 0 {
		columns = 80
	}
	if rows <= 0 {
		rows = 24
	}
	return columns, rows
}

// backgroundEraseRewriter rewrites CSI 2 J (erase display) into save-cursor,
// home, CSI 0 J, restore-cursor. The underlying emulator clears ED 2 with
// default empty cells, discarding the active SGR background, while Neovim sets
// the Normal background, sends ED 2 and relies on background-color erase for
// the full screen. CSI 0 J from the home position fills with the current pen
// background and keeps the cursor position. It handles sequences split across
// PTY reads.
type backgroundEraseRewriter struct {
	pending []byte
}

var (
	eraseDisplaySequences   = [][]byte{[]byte("\x1b[2J"), []byte("\x1b[02J")}
	eraseDisplayReplacement = []byte("\x1b7\x1b[1;1H\x1b[0J\x1b8")
)

func (r *backgroundEraseRewriter) Feed(chunk []byte) []byte {
	if len(r.pending) == 0 {
		if !bytes.Contains(chunk, []byte("\x1b[")) {
			return chunk
		}
	}
	data := append(r.pending, chunk...)
	r.pending = nil
	out := make([]byte, 0, len(data))
	for i := 0; i < len(data); {
		if data[i] == 0x1b {
			held := false
			matched := false
			for _, sequence := range eraseDisplaySequences {
				if i+len(sequence) <= len(data) {
					if bytes.Equal(data[i:i+len(sequence)], sequence) {
						out = append(out, eraseDisplayReplacement...)
						i += len(sequence)
						matched = true
						break
					}
				} else if bytes.HasPrefix(sequence, data[i:]) {
					r.pending = append([]byte(nil), data[i:]...)
					held = true
					break
				}
			}
			if matched {
				continue
			}
			if held {
				return out
			}
		}
		out = append(out, data[i])
		i++
	}
	return out
}

// readLoop feeds process output into the emulator for this generation. Closing
// the emulator on exit unblocks responseLoop, which is parked on the emulator's
// input pipe.
func (t *Terminal) readLoop(generation int, process Process, emulator *vt.SafeEmulator) {
	defer emulator.Close()
	buffer := make([]byte, 32*1024)
	matcher := newSequenceMatcher(append([][]byte{readinessSequence}, runFinishedSequences...)...)
	var backgroundErase backgroundEraseRewriter
	for {
		count, err := process.Read(buffer)
		if count > 0 {
			chunk := buffer[:count]
			if transformed := backgroundErase.Feed(chunk); len(transformed) > 0 {
				_, _ = emulator.Write(transformed)
			}
			for _, sequence := range matcher.Scan(chunk) {
				if bytes.Equal(sequence, readinessSequence) {
					t.mu.Lock()
					t.lifecycle.MarkReady(generation)
					t.mu.Unlock()
					continue
				}
				t.mu.Lock()
				t.lifecycle.FinishRun()
				t.mu.Unlock()
			}
		}
		if err != nil {
			return
		}
	}
}

// relayTerminalResponses drains the emulator's input pipe and relays the replies it
// generates for terminal queries (DSR, DA, DECRQM) back to the process. Without
// this drain, emulator.Write blocks on the pipe while holding the emulator lock
// whenever a provider queries the terminal before enabling bracketed paste,
// freezing Render and the event loop.
func relayTerminalResponses(process Process, emulator *vt.SafeEmulator) {
	if _, err := io.Copy(process, emulator); err != nil {
		// The PTY can reject writes while there is still output to render.
		// Drain any further replies until readLoop closes the emulator.
		_, _ = io.Copy(io.Discard, emulator)
	}
}

func (t *Terminal) waitLoop(generation int, process Process) {
	code, _ := process.Wait()
	t.mu.Lock()
	if t.lifecycle.End(generation, &code) {
		t.exitedAt = t.now()
	}
	t.mu.Unlock()
}

// ExitedAt reports when the current process exited, even between polls.
func (t *Terminal) ExitedAt() time.Time {
	t.mu.Lock()
	defer t.mu.Unlock()
	return t.exitedAt
}

// Check advances the readiness timeout and returns the current state.
func (t *Terminal) Check(now time.Time) ProcessState {
	t.mu.Lock()
	defer t.mu.Unlock()
	state := t.lifecycle.State()
	if state.Kind == ProcessStarting && !t.startedAt.IsZero() && now.Sub(t.startedAt) > t.timeout {
		t.lifecycle.Fail(t.lifecycle.Generation(), "The provider did not become ready in time.")
	}
	return t.lifecycle.State()
}

func (t *Terminal) State() ProcessState {
	t.mu.Lock()
	defer t.mu.Unlock()
	return t.lifecycle.State()
}

func (t *Terminal) Generation() int {
	t.mu.Lock()
	defer t.mu.Unlock()
	return t.lifecycle.Generation()
}

func (t *Terminal) Live() bool { return t.State().Live() }

// BeginRun marks a submitted turn as in flight, transitioning the process from
// ready to running. The read loop transitions it back when the provider reports
// it is idle again (or the process exits).
func (t *Terminal) BeginRun() {
	t.mu.Lock()
	t.lifecycle.BeginRun()
	t.mu.Unlock()
}

func (t *Terminal) Render() string {
	t.mu.Lock()
	emulator := t.emulator
	t.mu.Unlock()
	if emulator == nil {
		return ""
	}
	// Draw through a screen buffer instead of rendering the raw cell buffer so
	// an explicit OSC 10/11 terminal default foreground/background (for example
	// Neovim's Normal background) is applied to cells without their own SGR
	// colours, while cells without an explicit emulator default keep the outer
	// terminal's default.
	width, height := emulator.Width(), emulator.Height()
	if width <= 0 || height <= 0 {
		return emulator.Render()
	}
	screen := uv.NewScreenBuffer(width, height)
	emulator.Draw(screen, screen.Bounds())
	return screen.Render()
}

// CursorState reports the live emulator's cursor position, visibility, shape
// and blink setting. OK is false when there is no live process or emulator.
// Full-screen TUIs hide the cursor deliberately; callers must respect Hidden
// and draw no phantom cursor.
func (t *Terminal) CursorState() CursorState {
	t.mu.Lock()
	emulator := t.emulator
	process := t.process
	live := t.lifecycle.State().Live()
	t.mu.Unlock()
	if emulator == nil || process == nil || !live {
		return CursorState{Hidden: true}
	}
	position := emulator.CursorPosition()
	style, blink := emulator.CursorStyle()
	shape := "block"
	switch style {
	case vt.CursorUnderline:
		shape = "underline"
	case vt.CursorBar:
		shape = "bar"
	}
	return CursorState{
		Col: position.X, Row: position.Y,
		Hidden: emulator.CursorHidden(), OK: true,
		Shape: shape, Blink: blink,
	}
}

// Cursor reports the live emulator's cursor position and visibility.
func (t *Terminal) Cursor() (column, row int, hidden, ok bool) {
	state := t.CursorState()
	if !state.OK {
		return 0, 0, true, false
	}
	return state.Col, state.Row, state.Hidden, true
}

// MouseEnabled reports whether the child enabled any mouse-reporting mode.
func (t *Terminal) MouseEnabled() bool {
	return t.mouseModes.Load() != 0
}

// SendMouse encodes a mouse event according to the child's active mouse mode
// and encoding, writing nothing when the child has not enabled mouse reporting.
func (t *Terminal) SendMouse(event uv.MouseEvent) error {
	t.mu.Lock()
	emulator := t.emulator
	live := t.lifecycle.State().Live()
	t.mu.Unlock()
	if emulator == nil || !live {
		return errors.New("the terminal is not running")
	}
	emulator.SendMouse(event)
	return nil
}

// SendPaste forwards text through the emulator's paste path, adding bracketed
// paste markers exactly when the child enabled bracketed paste mode.
func (t *Terminal) SendPaste(text string) error {
	t.mu.Lock()
	emulator := t.emulator
	live := t.lifecycle.State().Live()
	t.mu.Unlock()
	if emulator == nil || !live {
		return errors.New("the terminal is not running")
	}
	emulator.Paste(text)
	return nil
}

// Write forwards raw terminal input. It never decides that a prompt was
// submitted; Submit is separate.
func (t *Terminal) Write(data []byte) (bool, error) {
	t.mu.Lock()
	state := t.lifecycle.State()
	process := t.process
	t.mu.Unlock()
	if !state.Live() || process == nil {
		return false, errors.New(state.UnavailableReason())
	}
	if _, err := process.Write(data); err != nil {
		return false, err
	}
	return true, nil
}

// Paste delivers editable text using bracketed paste. It never appends Return.
func (t *Terminal) Paste(text string) (bool, error) {
	t.mu.Lock()
	state := t.lifecycle.State()
	process := t.process
	t.mu.Unlock()
	if state.Kind != ProcessReady || process == nil {
		reason := state.UnavailableReason()
		if reason == "" {
			reason = "The provider is not ready for joined prompts."
		}
		return false, errors.New(reason)
	}
	if _, err := process.Write([]byte("\x1b[200~" + text + "\x1b[201~")); err != nil {
		return false, err
	}
	return true, nil
}

// Submit writes exactly one Return after the caller observed an explicit user
// submission. A successful return is the only proof the host can record.
func (t *Terminal) Submit() (bool, error) {
	t.mu.Lock()
	state := t.lifecycle.State()
	process := t.process
	t.mu.Unlock()
	if !state.Live() || process == nil {
		return false, errors.New(state.UnavailableReason())
	}
	if _, err := process.Write([]byte("\r")); err != nil {
		return false, err
	}
	return true, nil
}

func (t *Terminal) Resize(columns, rows int) error {
	if columns <= 0 || rows <= 0 {
		return nil
	}
	t.mu.Lock()
	defer t.mu.Unlock()
	if columns == t.width && rows == t.height {
		return nil
	}
	t.width, t.height = columns, rows
	if t.emulator != nil {
		t.emulator.Resize(columns, rows)
	}
	if t.process != nil && t.lifecycle.State().Live() {
		return t.process.Resize(columns, rows)
	}
	return nil
}

// Stop terminates the process and invalidates late callbacks.
func (t *Terminal) Stop() {
	t.mu.Lock()
	t.lifecycle.Stop()
	process := t.process
	t.process = nil
	t.mouseModes.Store(0)
	t.mu.Unlock()
	if process != nil {
		_ = process.Close()
	}
}

// NewestCodexConversation scans Codex rollout files for the newest session
// whose recorded cwd matches. The root is injectable so tests never touch a
// real provider state directory.
func NewestCodexConversation(root string, since time.Time, cwd string) (string, error) {
	if strings.TrimSpace(root) == "" {
		return "", nil
	}
	wanted := resolvedPath(cwd)
	type candidate struct {
		id      string
		modTime time.Time
	}
	var candidates []candidate
	err := filepath.WalkDir(root, func(path string, entry os.DirEntry, err error) error {
		if err != nil {
			return nil
		}
		if entry.IsDir() || !strings.EqualFold(filepath.Ext(path), ".jsonl") {
			return nil
		}
		info, err := entry.Info()
		if err != nil || info.ModTime().Before(since) {
			return nil
		}
		id := codexSessionID(path, wanted)
		if id == "" {
			return nil
		}
		candidates = append(candidates, candidate{id: id, modTime: info.ModTime()})
		return nil
	})
	if err != nil {
		return "", err
	}
	sort.SliceStable(candidates, func(i, j int) bool {
		return candidates[i].modTime.After(candidates[j].modTime)
	})
	if len(candidates) == 0 {
		return "", nil
	}
	return candidates[0].id, nil
}

func codexSessionID(path, wantedCWD string) string {
	file, err := os.Open(path)
	if err != nil {
		return ""
	}
	defer file.Close()
	data := make([]byte, 16*1024)
	count, _ := file.Read(data)
	if count == 0 {
		return ""
	}
	line := bytes.SplitN(data[:count], []byte("\n"), 2)[0]
	var event struct {
		Type    string `json:"type"`
		Payload struct {
			ID        string `json:"id"`
			SessionID string `json:"session_id"`
			CWD       string `json:"cwd"`
		} `json:"payload"`
	}
	if err := json.Unmarshal(line, &event); err != nil || event.Type != "session_meta" {
		return ""
	}
	if resolvedPath(event.Payload.CWD) != wantedCWD {
		return ""
	}
	if event.Payload.ID != "" {
		return event.Payload.ID
	}
	return event.Payload.SessionID
}

func resolvedPath(path string) string {
	path = strings.TrimSpace(path)
	if path == "" {
		return ""
	}
	absolute, err := filepath.Abs(path)
	if err != nil {
		return filepath.Clean(path)
	}
	if resolved, err := filepath.EvalSymlinks(absolute); err == nil {
		return filepath.Clean(resolved)
	}
	return filepath.Clean(absolute)
}

func (t *Terminal) String() string {
	state := t.State()
	return fmt.Sprintf("%s (%d)", state.Kind, t.Generation())
}

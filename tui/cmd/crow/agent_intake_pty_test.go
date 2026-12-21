package main

import (
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// TestBoardLevelAgentIntakeInARealPTY drives the compiled terminal binary
// through the board-level New card with agent flow with a disposable board,
// workspace, session host, fake Pi provider and isolated agent process. The
// fake provider discovers live identity through crow card intake-context,
// creates and associates the card/note with crow card intake-create, reports a
// working lifecycle and keeps the conversation live for board return, reopen
// and normal/narrow resizing.
func TestBoardLevelAgentIntakeInARealPTY(t *testing.T) {
	if _, err := exec.LookPath("nvim"); err != nil {
		t.Skip("nvim is not installed")
	}
	python, err := exec.LookPath("python3")
	if err != nil {
		python, err = exec.LookPath("python")
	}
	if err != nil {
		t.Skip("python is not installed")
	}
	binary := buildCrowBinary(t)
	dir := t.TempDir()
	config := filepath.Join(dir, "xdg-config")
	if err := os.MkdirAll(filepath.Join(config, "nvim"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(config, "nvim", "init.lua"), []byte("vim.opt.mouse = ''\nvim.opt.swapfile = false\n"), 0o600); err != nil {
		t.Fatal(err)
	}

	boardPath := filepath.Join(dir, "Board.md")
	boardText := "---\nkanban-plugin: board\n---\n## Doing\n## Spec\n"
	if err := os.WriteFile(boardPath, []byte(boardText), 0o600); err != nil {
		t.Fatal(err)
	}
	notePath := filepath.Join(dir, "Board intake spec.md")
	journalDir := filepath.Join(dir, "intake-journal")
	binDir := filepath.Join(dir, "bin")
	if err := os.MkdirAll(binDir, 0o700); err != nil {
		t.Fatal(err)
	}
	agentLog := filepath.Join(dir, "agent.log")
	releasePath := filepath.Join(dir, "release-provider")
	fakePi := `#!/bin/sh
set -u
LOG="${CROW_TEST_AGENT_LOG:?missing CROW_TEST_AGENT_LOG}"
PY="${CROW_TEST_PYTHON:-python3}"
log() { printf '%s\n' "$*" >> "$LOG"; }

log "FAKE_START pid=$$ dir=$PWD session=${CROW_SESSION_KEY:-} board=${CROW_BOARD_PATH:-} provisional=${CROW_SESSION_PROVISIONAL:-} note=${CROW_CARD_NOTE:-} skill=${CROW_AGENT_SKILL:-} cli=${CROW_CLI_PATH:-}"
log "FAKE_ARGV=$*"

printf '\033[?2004h'
printf 'FAKE_PI_READY\n'

END_PASTE=$(printf '\033[201~')
request=""
while IFS= read -r line; do
  request="$request$line"
  case "$line" in
    *"$END_PASTE"*) break ;;
  esac
done
log "FAKE_REQUEST_RECEIVED"
log "FAKE_REQUEST=$request"

printf '\033]7501;state=working\007'
printf 'FAKE_INTAKE_WORKING\n'

CTX_OUT=$("$CROW_CLI_PATH" card intake-context --json 2>>"$LOG")
CTX_STATUS=$?
log "INTAKE_CONTEXT_STATUS=$CTX_STATUS"
log "INTAKE_CONTEXT_JSON=$CTX_OUT"
if [ "$CTX_STATUS" -ne 0 ]; then
  printf 'FAKE_CONTEXT_FAILED\n'
  exit 1
fi
CTX_ASSIGN=$(printf '%s' "$CTX_OUT" | "$PY" -c '
import json, os, shlex, sys
d = json.load(sys.stdin)
cols = d.get("columns") or []
titles = [c.get("title") for c in cols]
if titles != ["Doing", "Spec"]:
    raise SystemExit("unexpected fixture columns: %r" % (titles,))
matches = [c for c in cols if c.get("title") == "Spec"]
if len(matches) != 1:
    raise SystemExit("Spec column is not unique: %r" % (cols,))
col = matches[0]
key = str(d.get("sessionKey") or "")
if not key.startswith("intake:"):
    raise SystemExit("unexpected provisional key: %r" % key)
if d.get("associated") is not False:
    raise SystemExit("context unexpectedly associated: %r" % d.get("associated"))
if os.path.basename(str(d.get("boardPath") or "")) != "Board.md":
    raise SystemExit("unexpected board path: %r" % d.get("boardPath"))
request = str(d.get("request") or "")
if "Write a spec for session intake" not in request or "keep the note durable" not in request:
    raise SystemExit("initial request missing from context: %r" % request)
values = {
    "CTX_SESSION_KEY": key,
    "CTX_BOARD_PATH": str(d.get("boardPath") or ""),
    "CTX_BOARD_REVISION": str(d.get("boardRevision") or ""),
    "CTX_REQUEST": request,
    "CTX_COLUMN_ORDINAL": str(col.get("ordinal")),
    "CTX_COLUMN_TITLE": str(col.get("title") or ""),
}
for name, value in values.items():
    print(name + "=" + shlex.quote(value))
' 2>>"$LOG")
if [ -z "$CTX_ASSIGN" ]; then
  log "INTAKE_CONTEXT_PARSE_FAILED"
  printf 'FAKE_CONTEXT_FAILED\n'
  exit 1
fi
eval "$CTX_ASSIGN"
log "INTAKE_CONTEXT_PARSED column=$CTX_COLUMN_ORDINAL:$CTX_COLUMN_TITLE session=$CTX_SESSION_KEY revision=$CTX_BOARD_REVISION"
printf 'FAKE_CONTEXT_OK\n'

CREATE_OUT=$("$CROW_CLI_PATH" card intake-create \
  --session "$CTX_SESSION_KEY" \
  --board "$CTX_BOARD_PATH" \
  --operation-key "fixture-intake-op-1" \
  --revision "$CTX_BOARD_REVISION" \
  --column "$CTX_COLUMN_ORDINAL" \
  --column-title "$CTX_COLUMN_TITLE" \
  --title "Board intake spec" \
  --intent specification \
  --json 2>>"$LOG")
CREATE_STATUS=$?
log "INTAKE_CREATE_STATUS=$CREATE_STATUS"
log "INTAKE_CREATE_JSON=$CREATE_OUT"
if [ "$CREATE_STATUS" -ne 0 ]; then
  printf 'FAKE_CREATE_FAILED\n'
  exit 1
fi
CREATE_ASSIGN=$(printf '%s' "$CREATE_OUT" | "$PY" -c '
import json, shlex, sys
d = json.load(sys.stdin)
if d.get("associated") is not True:
    raise SystemExit("create did not associate: %r" % d)
note = str(d.get("notePath") or "")
if not note.endswith("/Board intake spec.md"):
    raise SystemExit("unexpected note path: %r" % note)
key = str(d.get("sessionKey") or "")
if not key.startswith("note:"):
    raise SystemExit("unexpected associated key: %r" % key)
if d.get("title") != "Board intake spec" or d.get("columnTitle") != "Spec" or d.get("intent") != "specification":
    raise SystemExit("unexpected create fields: %r" % d)
values = {
    "NOTE_PATH": note,
    "CARD_KEY": str(d.get("cardKey") or ""),
    "COLUMN_KEY": str(d.get("columnKey") or ""),
    "SESSION_KEY": key,
    "CREATED_REVISION": str(d.get("boardRevision") or ""),
}
for name, value in values.items():
    print(name + "=" + shlex.quote(value))
' 2>>"$LOG")
if [ -z "$CREATE_ASSIGN" ]; then
  log "INTAKE_CREATE_PARSE_FAILED"
  printf 'FAKE_CREATE_FAILED\n'
  exit 1
fi
eval "$CREATE_ASSIGN"
log "INTAKE_CREATED note=$NOTE_PATH session=$SESSION_KEY card=$CARD_KEY column=$COLUMN_KEY"

RETRY_OUT=$("$CROW_CLI_PATH" card intake-create \
  --session "$CTX_SESSION_KEY" \
  --board "$CTX_BOARD_PATH" \
  --operation-key "fixture-intake-op-1" \
  --revision "$CTX_BOARD_REVISION" \
  --column "$CTX_COLUMN_ORDINAL" \
  --column-title "$CTX_COLUMN_TITLE" \
  --title "Board intake spec" \
  --intent specification \
  --json 2>>"$LOG")
RETRY_STATUS=$?
log "INTAKE_RETRY_STATUS=$RETRY_STATUS"
log "INTAKE_RETRY_JSON=$RETRY_OUT"
if [ "$RETRY_STATUS" -ne 0 ]; then
  printf 'FAKE_RETRY_FAILED\n'
  exit 1
fi
RETRY_ASSIGN=$(printf '%s' "$RETRY_OUT" | "$PY" -c '
import json, shlex, sys
d = json.load(sys.stdin)
values = {
    "RETRY_NOTE_PATH": str(d.get("notePath") or ""),
    "RETRY_SESSION_KEY": str(d.get("sessionKey") or ""),
    "RETRY_ASSOCIATED": "true" if d.get("associated") is True else "false",
}
for name, value in values.items():
    print(name + "=" + shlex.quote(value))
' 2>>"$LOG")
if [ -z "$RETRY_ASSIGN" ]; then
  log "INTAKE_RETRY_PARSE_FAILED"
  printf 'FAKE_RETRY_FAILED\n'
  exit 1
fi
eval "$RETRY_ASSIGN"
if [ "$RETRY_NOTE_PATH" != "$NOTE_PATH" ] || [ "$RETRY_SESSION_KEY" != "$SESSION_KEY" ] || [ "$RETRY_ASSOCIATED" != "true" ]; then
  log "INTAKE_RETRY_MISMATCH note=$RETRY_NOTE_PATH session=$RETRY_SESSION_KEY associated=$RETRY_ASSOCIATED"
  printf 'FAKE_RETRY_MISMATCH\n'
  exit 1
fi
log "INTAKE_RETRY_IDENTICAL=1"

AFTER_OUT=$("$CROW_CLI_PATH" card intake-context --json 2>>"$LOG")
AFTER_STATUS=$?
log "AFTER_CONTEXT_STATUS=$AFTER_STATUS"
log "AFTER_CONTEXT_JSON=$AFTER_OUT"
if [ "$AFTER_STATUS" -ne 0 ]; then
  printf 'FAKE_AFTER_CONTEXT_FAILED\n'
  exit 1
fi
AFTER_ASSIGN=$(printf '%s' "$AFTER_OUT" | "$PY" -c '
import json, shlex, sys
d = json.load(sys.stdin)
values = {
    "AFTER_ASSOCIATED": "true" if d.get("associated") is True else "false",
    "AFTER_NOTE_PATH": str(d.get("notePath") or ""),
    "AFTER_SESSION_KEY": str(d.get("sessionKey") or ""),
    "AFTER_PROVISIONAL_KEY": str(d.get("provisionalKey") or ""),
}
for name, value in values.items():
    print(name + "=" + shlex.quote(value))
' 2>>"$LOG")
if [ -z "$AFTER_ASSIGN" ]; then
  log "AFTER_CONTEXT_PARSE_FAILED"
  printf 'FAKE_AFTER_CONTEXT_FAILED\n'
  exit 1
fi
eval "$AFTER_ASSIGN"
if [ "$AFTER_ASSOCIATED" != "true" ] || [ "$AFTER_NOTE_PATH" != "$NOTE_PATH" ] || [ "$AFTER_SESSION_KEY" != "$SESSION_KEY" ] || [ "$AFTER_PROVISIONAL_KEY" != "$CTX_SESSION_KEY" ]; then
  log "AFTER_CONTEXT_MISMATCH associated=$AFTER_ASSOCIATED note=$AFTER_NOTE_PATH session=$AFTER_SESSION_KEY provisional=$AFTER_PROVISIONAL_KEY"
  printf 'FAKE_AFTER_CONTEXT_MISMATCH\n'
  exit 1
fi
log "AFTER_CONTEXT_ASSOCIATED=1"

STATUS_OUT=$("$CROW_CLI_PATH" card status \
  --note "$NOTE_PATH" \
  --status working \
  --detail "Drafting the specification" \
  --board "$CTX_BOARD_PATH" \
  --card "$CARD_KEY" \
  --column "$COLUMN_KEY" \
  --session "$SESSION_KEY" \
  --json 2>>"$LOG")
STATUS_STATUS=$?
log "CARD_STATUS_WORKING_STATUS=$STATUS_STATUS"
log "CARD_STATUS_WORKING_JSON=$STATUS_OUT"
if [ "$STATUS_STATUS" -ne 0 ]; then
  printf 'FAKE_STATUS_FAILED\n'
  exit 1
fi
printf 'FAKE_CREATED:%s\n' "$NOTE_PATH"
printf 'FAKE_ASSOCIATED:%s\n' "$SESSION_KEY"
printf 'FAKE_WORKING\n'
log "FAKE_WAITING_FOR_RELEASE"
while [ ! -f "$CROW_TEST_RELEASE" ]; do sleep 0.05; done

READY_OUT=$("$CROW_CLI_PATH" card status \
  --note "$NOTE_PATH" \
  --status input_required \
  --detail "Ready for review" \
  --board "$CTX_BOARD_PATH" \
  --card "$CARD_KEY" \
  --column "$COLUMN_KEY" \
  --session "$SESSION_KEY" \
  --json 2>>"$LOG")
READY_STATUS=$?
log "CARD_STATUS_READY_STATUS=$READY_STATUS"
log "CARD_STATUS_READY_JSON=$READY_OUT"
if [ "$READY_STATUS" -ne 0 ]; then
  printf 'FAKE_READY_STATUS_FAILED\n'
  exit 1
fi
printf '\033]7501;state=waiting\007'
printf 'FAKE_WAITING_FOR_INPUT\n'
log "FAKE_WAITING_FOR_INPUT"
while IFS= read -r line; do
  [ -z "$line" ] && continue
  printf 'FAKE_GOT:%s\n' "$line"
done
`
	if err := os.WriteFile(filepath.Join(binDir, "pi"), []byte(fakePi), 0o755); err != nil {
		t.Fatal(err)
	}

	workspacePath := filepath.Join(dir, "workspace.json")
	sessionRoot := filepath.Join(dir, "sessions")
	env := []string{
		"PATH=" + binDir + ":" + os.Getenv("PATH"),
		"XDG_CONFIG_HOME=" + config,
		"XDG_DATA_HOME=" + filepath.Join(dir, "xdg-data"),
		"XDG_STATE_HOME=" + filepath.Join(dir, "xdg-state"),
		"CROW_TEST_AGENT_LOG=" + agentLog,
		"CROW_TEST_RELEASE=" + releasePath,
		"CROW_TEST_PYTHON=" + python,
		"CROW_INTAKE_JOURNAL=" + journalDir,
	}
	h := startCrowPTY(t, binary, workspacePath, sessionRoot, env, boardPath)
	defer h.cleanupHost()
	h.expect("Crow · Board · Board", 10*time.Second)
	h.expect("Doing", 5*time.Second)
	h.expect("Spec", 5*time.Second)
	h.resize(100, 30)

	readLog := func() string {
		data, _ := os.ReadFile(agentLog)
		return string(data)
	}
	waitLog := func(fragment string, timeout time.Duration) string {
		t.Helper()
		deadline := time.Now().Add(timeout)
		for time.Now().Before(deadline) {
			if data := readLog(); strings.Contains(data, fragment) {
				return data
			}
			time.Sleep(30 * time.Millisecond)
		}
		t.Fatalf("agent log never contained %q:\n%s\nscreen:\n%s", fragment, readLog(), h.screen())
		return ""
	}
	waitScreen := func(description string, timeout time.Duration, check func(string) bool) {
		t.Helper()
		deadline := time.Now().Add(timeout)
		for time.Now().Before(deadline) {
			if check(h.screen()) {
				return
			}
			time.Sleep(30 * time.Millisecond)
		}
		t.Fatalf("screen never satisfied %s:\n%s\nagent log:\n%s", description, h.screen(), readLog())
	}
	readFile := func(path string) string {
		t.Helper()
		data, readErr := os.ReadFile(path)
		if readErr != nil {
			t.Fatalf("read %s: %v", path, readErr)
		}
		return string(data)
	}

	// Board-level entry without a selected card: leader New → Card with agent.
	h.send(" ")
	h.expect("Space  ·  Leader", 5*time.Second)
	h.send("n")
	h.expect("Card with agent", 5*time.Second)
	h.send("w")
	h.expect("New card with agent", 5*time.Second)
	h.expect("Board.md", 5*time.Second)

	// Bracketed paste fills the natural-language composer, including line
	// breaks, and survives narrow/normal resize without losing the draft.
	brief := "Write a spec for session intake.\n\nContext:\n- start from the board\n- keep the note durable"
	h.send("\x1b[200~" + brief + "\x1b[201~")
	h.expect("Write a spec for session intake", 5*time.Second)
	h.resize(48, 14)
	h.expect("New card with agent", 5*time.Second)
	h.expect("Board.md", 5*time.Second)
	h.expect("Write a spec for session intake", 5*time.Second)
	h.resize(100, 30)
	h.expect("keep the note durable", 5*time.Second)

	// Submit the natural-language request once. The real session host starts
	// the isolated fake Pi provider and delivers the request through its PTY.
	h.send("\r")
	h.expect("Crow · Session", 10*time.Second)
	h.expect("FAKE_PI_READY", 10*time.Second)
	waitLog("FAKE_WAITING_FOR_RELEASE", 15*time.Second)
	h.expect("Intake: delivered", 8*time.Second)
	h.expect("Mode: agent", 5*time.Second)
	h.expect("Focus: AGENT", 5*time.Second)
	h.expect("FAKE_CREATED:", 5*time.Second)
	h.expect("FAKE_ASSOCIATED:", 5*time.Second)
	h.expect("FAKE_WORKING", 5*time.Second)

	// The fake provider used the authenticated intake commands, parsed their
	// JSON with Python, selected the fixture's Spec column, associated the
	// session, replayed idempotently and confirmed association.
	logData := waitLog("AFTER_CONTEXT_ASSOCIATED=1", 10*time.Second)
	for _, want := range []string{
		"FAKE_START",
		"INTAKE_CONTEXT_STATUS=0",
		"INTAKE_CONTEXT_PARSED column=2:Spec",
		"INTAKE_CREATE_STATUS=0",
		"INTAKE_CREATED note=",
		"INTAKE_RETRY_IDENTICAL=1",
		"AFTER_CONTEXT_ASSOCIATED=1",
		"CARD_STATUS_WORKING_STATUS=0",
	} {
		if !strings.Contains(logData, want) {
			t.Errorf("agent log missing %q:\n%s", want, logData)
		}
	}
	for _, unwanted := range []string{"FAILED", "MISMATCH"} {
		if strings.Contains(logData, unwanted) {
			t.Errorf("agent log contains failure marker %q:\n%s", unwanted, logData)
		}
	}

	// Exactly one linked card/note exists, in the reviewed column, and the
	// idempotent retry did not duplicate it.
	boardAfter := readFile(boardPath)
	if !strings.Contains(boardAfter, "## Spec\n- [ ] [[Board intake spec]]\n") {
		t.Fatalf("board does not contain the linked card in Spec:\n%s", boardAfter)
	}
	if count := strings.Count(boardAfter, "[[Board intake spec]]"); count != 1 {
		t.Fatalf("linked card count = %d, want exactly 1:\n%s", count, boardAfter)
	}
	if !strings.Contains(boardAfter, "## Doing\n## Spec\n") {
		t.Fatalf("existing fixture columns changed:\n%s", boardAfter)
	}
	noteData := readFile(notePath)
	for _, want := range []string{
		"title: Board intake spec",
		"origin: board",
		"agent_status: working",
		"agent_status_detail: Drafting the specification",
		"agent_board: ",
		"agent_card: ",
		"agent_column: ",
		"agent_session: note:",
	} {
		if !strings.Contains(noteData, want) {
			t.Errorf("supporting note missing %q:\n%s", want, noteData)
		}
	}

	// The durable session host has exactly one associated provisional session
	// bound to this note, with the initial prompt delivered once.
	stateData := readFile(filepath.Join(sessionRoot, "state.json"))
	var state struct {
		Sessions map[string]struct {
			Key      string `json:"key"`
			Kind     string `json:"kind"`
			Title    string `json:"title"`
			NotePath string `json:"notePath"`
			Intake   *struct {
				ProvisionalKey string `json:"provisionalKey"`
				InitialPrompt  string `json:"initialPrompt"`
				PromptState    string `json:"promptState"`
				PromptAttempts int    `json:"promptAttempts"`
				Associated     bool   `json:"associated"`
			} `json:"intake"`
		} `json:"sessions"`
	}
	if err := json.Unmarshal([]byte(stateData), &state); err != nil {
		t.Fatalf("session state JSON: %v\n%s", err, stateData)
	}
	if len(state.Sessions) != 1 {
		t.Fatalf("session count = %d, want exactly one:\n%s", len(state.Sessions), stateData)
	}
	for key, session := range state.Sessions {
		if !strings.HasPrefix(key, "note:") {
			t.Errorf("associated session key = %q, want note: namespace", key)
		}
		if session.Key != key || session.Kind != "provisional" || session.Title != "Board intake spec" {
			t.Errorf("session identity = %+v (map key %q)", session, key)
		}
		if !strings.HasSuffix(session.NotePath, "/Board intake spec.md") {
			t.Errorf("session note path = %q, want Board intake spec.md", session.NotePath)
		}
		if session.Intake == nil || !session.Intake.Associated ||
			!strings.HasPrefix(session.Intake.ProvisionalKey, "intake:") ||
			session.Intake.PromptState != "delivered" || session.Intake.PromptAttempts != 1 ||
			!strings.Contains(session.Intake.InitialPrompt, "Write a spec for session intake") ||
			!strings.Contains(session.Intake.InitialPrompt, "keep the note durable") {
			t.Errorf("session intake state = %+v", session.Intake)
		}
	}
	if count := strings.Count(readLog(), "FAKE_START"); count != 1 {
		t.Fatalf("provider starts = %d, want exactly one:\n%s", count, readLog())
	}

	// Return to the board while the associated provider is working: the new
	// card shows the animated spinner and textual working cue at normal and
	// narrow widths.
	h.send("\x02")
	h.expect("Crow · Board · Board", 5*time.Second)
	workingCheck := func(screen string) bool {
		return strings.Contains(screen, "Board intake spec") &&
			strings.Contains(screen, "Agent · working") &&
			intakeSpinnerGlyphPresent(screen)
	}
	waitScreen("working spinner on the new card", 10*time.Second, workingCheck)
	h.resize(48, 16)
	waitScreen("working spinner at narrow width", 8*time.Second, func(screen string) bool {
		return strings.Contains(screen, "Crow · Board · Board") && workingCheck(screen)
	})
	h.resize(100, 30)
	waitScreen("working spinner after normal resize", 8*time.Second, workingCheck)

	// When the provider finishes its turn and waits for input, the card cue
	// stops spinning and becomes the honest waiting cue.
	if err := os.WriteFile(releasePath, []byte("release"), 0o600); err != nil {
		t.Fatal(err)
	}
	waitLog("FAKE_WAITING_FOR_INPUT", 10*time.Second)
	waitScreen("waiting cue without spinner", 10*time.Second, func(screen string) bool {
		return strings.Contains(screen, "○ Agent · waiting") && !strings.Contains(screen, "Agent · working")
	})
	noteReady := readFile(notePath)
	for _, want := range []string{
		"agent_status: input_required",
		"agent_status_detail: Ready for review",
	} {
		if !strings.Contains(noteReady, want) {
			t.Errorf("supporting note after turn missing %q:\n%s", want, noteReady)
		}
	}

	// Select the new card, reopen the same session from the board, and verify
	// the provider process was reattached rather than duplicated.
	h.send("l")
	waitScreen("new card selected in Spec", 5*time.Second, func(screen string) bool {
		return strings.Contains(screen, "▶ [[Board intake spec]]")
	})
	h.send(" ")
	h.expect("Space  ·  Leader", 5*time.Second)
	h.send("A")
	h.expect("Crow · Session", 10*time.Second)
	h.expect("Board intake spec", 10*time.Second)
	h.expect("Mode: split", 10*time.Second)
	h.expect("Focus: AGENT", 8*time.Second)
	h.expect("AGENT · pi", 8*time.Second)
	h.expect("Intake: delivered", 8*time.Second)
	h.send("ping\r")
	waitScreen("reopened provider reply", 8*time.Second, func(screen string) bool {
		return strings.Contains(screen, "FAKE_GOT:ping")
	})
	if count := strings.Count(readLog(), "FAKE_START"); count != 1 {
		t.Fatalf("reopening the session started %d providers, want one:\n%s", count, readLog())
	}

	// Narrow and normal session resize keep the reopened conversation visible
	// and live; input still reaches the same provider process after each resize.
	h.resize(48, 20)
	waitScreen("narrow reopened session", 8*time.Second, func(screen string) bool {
		return strings.Contains(screen, "Crow · Session") &&
			strings.Contains(screen, "Board intake spec") &&
			strings.Contains(screen, "Focus: AGENT") &&
			strings.Contains(screen, "AGENT · pi")
	})
	h.send("pong\r")
	waitScreen("provider reply at narrow width", 8*time.Second, func(screen string) bool {
		return strings.Contains(screen, "FAKE_GOT:pong")
	})
	h.resize(100, 30)
	h.expect("Crow · Session", 8*time.Second)
	h.expect("AGENT · pi", 8*time.Second)
	h.send("again\r")
	waitScreen("provider reply after normal resize", 8*time.Second, func(screen string) bool {
		return strings.Contains(screen, "FAKE_GOT:again")
	})
	h.send("\x02")
	h.expect("Crow · Board · Board", 5*time.Second)
	waitScreen("waiting cue after returning to board", 8*time.Second, func(screen string) bool {
		return strings.Contains(screen, "○ Agent · waiting")
	})
	h.quitUI()
}

func intakeSpinnerGlyphPresent(screen string) bool {
	for _, glyph := range []string{"⠋", "⠙", "⠹", "⠸", "⠼", "⠴", "⠦", "⠧", "⠇", "⠏"} {
		if strings.Contains(screen, glyph) {
			return true
		}
	}
	return false
}

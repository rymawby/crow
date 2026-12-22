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

// TestBoardAgentIntakeUsesBoardProjectInARealPTY drives the compiled terminal
// through the board-level New card with agent flow on a disposable board whose
// front matter names a mapped project. The isolated fake Pi provider logs its
// launch working directory, discovers the live intake context and project with
// crow card intake-context, creates and associates the card/note with crow card
// intake-create, replays the operation idempotently, and keeps the conversation
// live across normal and narrow resizes. Both the provider launch directory and
// the created note/session metadata must use the board's mapped project folder
// and project identity rather than the vault folder containing the board.
func TestBoardAgentIntakeUsesBoardProjectInARealPTY(t *testing.T) {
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

	vaultDir := filepath.Join(dir, "vault")
	if err := os.MkdirAll(vaultDir, 0o700); err != nil {
		t.Fatal(err)
	}
	projectDir := filepath.Join(dir, "Checkout", "PopScreen")
	if err := os.MkdirAll(projectDir, 0o700); err != nil {
		t.Fatal(err)
	}
	canonicalProjectDir, err := filepath.EvalSymlinks(projectDir)
	if err != nil {
		t.Fatal(err)
	}
	projectMap := filepath.Join(dir, "project-folders.json")
	projectMapData, err := json.Marshal(map[string]any{
		"projects": map[string]string{"PopScreen": canonicalProjectDir},
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(projectMap, projectMapData, 0o600); err != nil {
		t.Fatal(err)
	}

	boardPath := filepath.Join(vaultDir, "Board.md")
	boardText := "---\nkanban-plugin: board\nproject: PopScreen\n---\n## Doing\n## Spec\n"
	if err := os.WriteFile(boardPath, []byte(boardText), 0o600); err != nil {
		t.Fatal(err)
	}
	notePath := filepath.Join(vaultDir, "Board project intake spec.md")
	journalDir := filepath.Join(dir, "intake-journal")
	binDir := filepath.Join(dir, "bin")
	if err := os.MkdirAll(binDir, 0o700); err != nil {
		t.Fatal(err)
	}
	agentLog := filepath.Join(dir, "agent.log")
	fakePi := `#!/bin/sh
set -u
LOG="${CROW_TEST_AGENT_LOG:?missing CROW_TEST_AGENT_LOG}"
PY="${CROW_TEST_PYTHON:-python3}"
log() { printf '%s\n' "$*" >> "$LOG"; }

log "FAKE_START pid=$$ dir=$PWD session=${CROW_SESSION_KEY:-} board=${CROW_BOARD_PATH:-} provisional=${CROW_SESSION_PROVISIONAL:-} note=${CROW_CARD_NOTE:-} project_env=${CROW_PROJECT:-} skill=${CROW_AGENT_SKILL:-} cli=${CROW_CLI_PATH:-}"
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
if "Write a spec for board project selection" not in request or "keep the note durable" not in request:
    raise SystemExit("initial request missing from context: %r" % request)
values = {
    "CTX_SESSION_KEY": key,
    "CTX_BOARD_PATH": str(d.get("boardPath") or ""),
    "CTX_BOARD_REVISION": str(d.get("boardRevision") or ""),
    "CTX_REQUEST": request,
    "CTX_PROJECT": str(d.get("project") or ""),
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
log "INTAKE_CONTEXT_PARSED column=$CTX_COLUMN_ORDINAL:$CTX_COLUMN_TITLE session=$CTX_SESSION_KEY revision=$CTX_BOARD_REVISION project=$CTX_PROJECT"
log "INTAKE_CONTEXT_PROJECT=$CTX_PROJECT"
printf 'FAKE_CONTEXT_OK\n'

CREATE_OUT=$("$CROW_CLI_PATH" card intake-create \
  --session "$CTX_SESSION_KEY" \
  --board "$CTX_BOARD_PATH" \
  --operation-key "fixture-project-intake-op-1" \
  --revision "$CTX_BOARD_REVISION" \
  --column "$CTX_COLUMN_ORDINAL" \
  --column-title "$CTX_COLUMN_TITLE" \
  --title "Board project intake spec" \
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
if not note.endswith("/Board project intake spec.md"):
    raise SystemExit("unexpected note path: %r" % note)
key = str(d.get("sessionKey") or "")
if not key.startswith("note:"):
    raise SystemExit("unexpected associated key: %r" % key)
if d.get("title") != "Board project intake spec" or d.get("columnTitle") != "Spec" or d.get("intent") != "specification":
    raise SystemExit("unexpected create fields: %r" % d)
values = {
    "NOTE_PATH": note,
    "CARD_KEY": str(d.get("cardKey") or ""),
    "COLUMN_KEY": str(d.get("columnKey") or ""),
    "SESSION_KEY": key,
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
  --operation-key "fixture-project-intake-op-1" \
  --revision "$CTX_BOARD_REVISION" \
  --column "$CTX_COLUMN_ORDINAL" \
  --column-title "$CTX_COLUMN_TITLE" \
  --title "Board project intake spec" \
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
    "AFTER_PROJECT": str(d.get("project") or ""),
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
log "AFTER_CONTEXT_PROJECT=$AFTER_PROJECT"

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
log "FAKE_LIVE"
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
		"CROW_PROJECT_FOLDERS_PATH=" + projectMap,
		"CROW_TEST_AGENT_LOG=" + agentLog,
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
	canonicalPath := func(path string) string {
		t.Helper()
		resolved, resolveErr := filepath.EvalSymlinks(path)
		if resolveErr != nil {
			t.Fatalf("resolve %s: %v", path, resolveErr)
		}
		return resolved
	}

	// Board-level entry without a selected card: leader New → Card with agent.
	h.send(" ")
	h.expect("Space  ·  Leader", 5*time.Second)
	h.send("n")
	h.expect("Card with agent", 5*time.Second)
	h.send("w")
	h.expect("New card with agent", 5*time.Second)
	h.expect("Board.md", 5*time.Second)

	// Bracketed paste fills the natural-language composer and survives narrow
	// and normal resizes without losing the draft.
	brief := "Write a spec for board project selection.\n\nContext:\n- start from the board\n- keep the note durable"
	h.send("\x1b[200~" + brief + "\x1b[201~")
	h.expect("Write a spec for board project selection", 5*time.Second)
	h.resize(48, 14)
	h.expect("New card with agent", 5*time.Second)
	h.expect("Board.md", 5*time.Second)
	h.expect("Write a spec for board project selection", 5*time.Second)
	h.resize(100, 30)
	h.expect("keep the note durable", 5*time.Second)

	// Submit the natural-language request once. The real session host starts
	// the isolated fake Pi provider in the board's mapped project folder and
	// delivers the request through its PTY.
	h.send("\r")
	h.expect("Crow · Session", 10*time.Second)
	h.expect("FAKE_PI_READY", 10*time.Second)
	waitLog("CARD_STATUS_WORKING_STATUS=0", 15*time.Second)
	h.expect("Intake: delivered", 8*time.Second)
	h.expect("Mode: agent", 5*time.Second)
	h.expect("Focus: AGENT", 5*time.Second)
	h.expect("FAKE_CREATED:", 5*time.Second)
	h.expect("FAKE_ASSOCIATED:", 5*time.Second)
	h.expect("FAKE_INTAKE_WORKING", 5*time.Second)

	// The fake provider used the authenticated intake commands with synthetic
	// fixture data, parsed their JSON with Python, selected the Spec column,
	// replayed idempotently and confirmed association.
	logData := waitLog("AFTER_CONTEXT_ASSOCIATED=1", 10*time.Second)
	startLine := ""
	for _, line := range strings.Split(logData, "\n") {
		if strings.HasPrefix(line, "FAKE_START ") {
			startLine = line
			break
		}
	}
	if startLine == "" {
		t.Fatalf("agent log is missing FAKE_START:\n%s", logData)
	}
	launchDir := ""
	for _, field := range strings.Fields(startLine) {
		if strings.HasPrefix(field, "dir=") {
			launchDir = strings.TrimPrefix(field, "dir=")
			break
		}
	}
	if launchDir == "" || canonicalPath(launchDir) != canonicalProjectDir {
		t.Errorf("provider launched in %q (parsed %q), want mapped project folder %q (board folder is %q)\nFAKE_START line: %s",
			launchDir, launchDir, canonicalProjectDir, canonicalPath(vaultDir), startLine)
	}
	for _, want := range []string{
		"FAKE_START",
		"INTAKE_CONTEXT_STATUS=0",
		"INTAKE_CONTEXT_PARSED column=2:Spec",
		"INTAKE_CONTEXT_PROJECT=PopScreen",
		"INTAKE_CREATE_STATUS=0",
		"INTAKE_CREATED note=",
		"INTAKE_RETRY_IDENTICAL=1",
		"AFTER_CONTEXT_ASSOCIATED=1",
		"AFTER_CONTEXT_PROJECT=PopScreen",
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
	if count := strings.Count(logData, "FAKE_START"); count != 1 {
		t.Fatalf("provider starts = %d, want exactly one:\n%s", count, logData)
	}

	// Exactly one linked card/note exists, in the reviewed column, with the
	// board's project front matter preserved and the idempotent retry did not
	// duplicate it.
	boardAfter := readFile(boardPath)
	for _, want := range []string{
		"kanban-plugin: board\nproject: PopScreen\n---\n",
		"## Doing\n## Spec\n- [ ] [[Board project intake spec]]\n",
	} {
		if !strings.Contains(boardAfter, want) {
			t.Errorf("board after intake missing %q:\n%s", want, boardAfter)
		}
	}
	if count := strings.Count(boardAfter, "[[Board project intake spec]]"); count != 1 {
		t.Fatalf("linked card count = %d, want exactly 1:\n%s", count, boardAfter)
	}

	// The created card note carries the board's project and agent identity.
	noteData := readFile(notePath)
	for _, want := range []string{
		"project: PopScreen",
		"title: Board project intake spec",
		"origin: board",
		"agent_status: working",
		"agent_status_detail: Drafting the specification",
		"agent_board: ",
		"agent_card: ",
		"agent_column: ",
		"agent_session: note:",
		"Write a spec for board project selection",
		"keep the note durable",
	} {
		if !strings.Contains(noteData, want) {
			t.Errorf("supporting note missing %q:\n%s", want, noteData)
		}
	}

	// The durable session host has exactly one associated provisional session
	// bound to this note, with the project and mapped working folder recorded
	// and the initial prompt delivered once.
	stateData := readFile(filepath.Join(sessionRoot, "state.json"))
	var state struct {
		Sessions map[string]struct {
			Key           string `json:"key"`
			Kind          string `json:"kind"`
			Title         string `json:"title"`
			NotePath      string `json:"notePath"`
			WorkingFolder string `json:"workingFolder"`
			Project       string `json:"project"`
			Intake        *struct {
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
		if session.Key != key || session.Kind != "provisional" || session.Title != "Board project intake spec" {
			t.Errorf("session identity = %+v (map key %q)", session, key)
		}
		if !strings.HasSuffix(session.NotePath, "/Board project intake spec.md") {
			t.Errorf("session note path = %q, want Board project intake spec.md", session.NotePath)
		}
		if session.Project != "PopScreen" {
			t.Errorf("session project = %q, want PopScreen", session.Project)
		}
		if session.WorkingFolder == "" || canonicalPath(session.WorkingFolder) != canonicalProjectDir {
			t.Errorf("session working folder = %q, want mapped project folder %q", session.WorkingFolder, canonicalProjectDir)
		}
		if session.Intake == nil || !session.Intake.Associated ||
			!strings.HasPrefix(session.Intake.ProvisionalKey, "intake:") ||
			session.Intake.PromptState != "delivered" || session.Intake.PromptAttempts != 1 ||
			!strings.Contains(session.Intake.InitialPrompt, "Write a spec for board project selection") ||
			!strings.Contains(session.Intake.InitialPrompt, "keep the note durable") {
			t.Errorf("session intake state = %+v", session.Intake)
		}
	}

	// Narrow and normal session resizes keep the live conversation visible.
	h.resize(48, 20)
	waitScreen("narrow live intake session", 8*time.Second, func(screen string) bool {
		return strings.Contains(screen, "Crow · Session") &&
			strings.Contains(screen, "Focus: AGENT") &&
			strings.Contains(screen, "FAKE_INTAKE_WORKING")
	})
	h.resize(100, 30)
	h.expect("Crow · Session", 8*time.Second)
	h.expect("FAKE_INTAKE_WORKING", 8*time.Second)

	// Return to the board and observe the created card, then exit cleanly.
	h.send("\x02")
	h.expect("Crow · Board · Board", 5*time.Second)
	waitScreen("created card on the board", 8*time.Second, func(screen string) bool {
		return strings.Contains(screen, "Board project intake spec")
	})
	h.quitUI()
}

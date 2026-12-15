# Interactive agent sessions and joins in the Go terminal — evidence

Status: implemented for the portable terminal runtime and UI with fixture PTY
processes and a fail-closed OS process boundary. No live Codex, OpenCode or
Claude process was started, and no interactive accessibility pass was
performed. The later [isolation evidence](2026-12-14-terminal-agent-isolation-evidence.md)
records the Seatbelt and Bubblewrap fixture checks.

Date: 2026-12-14

Related: [TUI-only cutover](../specs/2026-12-14-tui-only-cutover.md),
[Leader Key agent sessions](../specs/2026-12-02-leader-key-agent-sessions.md),
[Agent panel sizing and Escape](../specs/2026-12-08-agent-panel-layout.md),
[Agent session reopen](../specs/2026-12-08-agent-session-reopen.md),
[Board joined items](../specs/2026-12-08-board-joined-items.md),
[Joined prompt insertion](../specs/2026-12-08-joined-prompt-insertion.md),
[the agent domain handoff](2026-12-14-terminal-agents-evidence.md), and
[ADR 016](../adr/016-portable-agent-pty-hosting.md).

## What changed

Owned new files:

- [`tui/internal/agents/edit.go`](../../tui/internal/agents/edit.go) ports the
  line-hunk merge, conflict preservation, Review recomputation, write targets
  and UTF-16 length accounting.
- [`tui/internal/agents/host.go`](../../tui/internal/agents/host.go) owns the
  real PTY process, virtual terminal state, bracketed-paste readiness,
  generated-command input, explicit Submit, process termination and Codex
  conversation discovery from synthetic rollout files.
- [`tui/internal/ui/agent.go`](../../tui/internal/ui/agent.go) owns target
  resolution, isolated staging drafts, runtime polling, detach/reopen/resume,
  prompt/file joins, prompt catalog routing, prefill/insertion/submit,
  Direct/Review, Undo and explicit Save.
- [`tui/internal/ui/agent_test.go`](../../tui/internal/ui/agent_test.go) and
  [`tui/internal/ui/agent_pty_test.go`](../../tui/internal/ui/agent_pty_test.go)
  are the behavior and real-PTY smoke tests.
- [`tui/internal/agents/edit_test.go`](../../tui/internal/agents/edit_test.go)
  and [`tui/internal/agents/host_test.go`](../../tui/internal/agents/host_test.go)
  cover the domain and real PTY host.

Narrow edits to existing files:

- `tui/internal/agents/sessions.go`: JSON normalization and session
  status/conversation updates.
- `tui/internal/workspace/workspace.go`: one `agentState` document and
  `agentPromptFolder`; existing documents load with an empty state.
- `tui/internal/ui/model.go`: agent options, runtime registry, modes, tick and
  quit guard.
- `tui/internal/ui/leader.go`: root `A` (distinct from lowercase `a`) and the
  `j` Join group (`p`, `f`, `x`, `c`). Uppercase bindings are matched before the
  lowercase fallback.
- `tui/internal/ui/actions.go`: agent rows, prompt/form routing, quit
  confirmation and help.
- `tui/internal/ui/palette.go`: agent and join commands.
- `tui/internal/ui/render.go`: terminal panel, joined row and activity labels
  on workspace and board cards.
- `tui/internal/ui/board.go` and `removeMembership`: remove the agent state and
  stop a live runtime when the card is actually removed. Linked notes remain
  untouched.

Dependencies added with `go mod tidy`: `github.com/creack/pty` v1.1.24 for the
PTY and `github.com/charmbracelet/x/vt` v0.1.2 for the virtual terminal screen.
`github.com/charmbracelet/x/ansi` is now a direct dependency for rendering the
terminal snapshot without escapes. `x/vt` documents itself as deprecated in
favour of `charm.land/cvt`; it was selected from the available module set and
is isolated behind `agents.Terminal.Render`.

## Behavior implemented

- `Space Shift+A` opens a session for the focused workspace card or board task.
  Lowercase `A`/`a` routing is preserved (`a` remains the existing files action
  in this checkout).
- Workspace cards use the stable membership ID. Plain board tasks use the board
  identity plus the task item ID. A board task that is exactly one resolved wiki
  link targets the linked note. **Update 2026-12-15:** a linked note resolved
  from an authorized vault can open a session and save without being a workspace
  card, using the existing `note:<canonical>` target identity; see
  [the vault-linked agent sessions spec](../specs/2026-12-15-vault-linked-agent-sessions.md).
  Earlier terminal behavior required membership and is superseded.
- Each session gets a staging directory under the workspace's
  `agent-sessions/` folder containing `draft.md`, `AGENTS.md` and read-only
  `references/` copies. The provider is launched in that directory; the
  original note/board is never the working copy.
- The panel renders a terminal pane and a draft pane, with `Tab` moving focus.
  `Escape` goes to the provider while the terminal owns focus and closes the
  panel while the draft owns focus. `ctrl+\` always detaches.
- Closing the panel leaves a live process and its terminal contents in the
  runtime registry. Reopening the same target reuses it. An exited process is
  replaced by exactly one fresh spawn that resumes the recorded provider
  conversation. A failed start/resume shows the reason plus `r` retry and `n`
  new session; `n` retains the failed conversation in history.
- Codex conversation identity is discovered from synthetic rollout
  `session_meta` records by cwd and start time; OpenCode receives a generated
  `ses_` identity. A late exit from a replaced process cannot mark the
  replacement ready or exited.
- Joined prompts and files are snapshots keyed by card/task identity. The card
  renderer shows `Joined: ¶ name · ▤ name` with `+N` overflow, and the status
  line and panel carry the full ordered summary. File joins are copied to
  `references/` with owner-read-only permissions and the delivered prompt uses
  the staged path, not the original.
- On readiness the joined batch is pasted with bracketed-paste controls and is
  never submitted. `ctrl+o` inserts only joins not already delivered in this
  process. Enter in terminal focus is the observed submit: the PTY must accept
  the Return before the delivered IDs are consumed. Closing, failing or
  abandoning insertion leaves joins intact.
- Direct apply merges clear hunks into the unsaved Crow draft and sets Undo;
  overlapping hunks keep the user's text. Review (`ctrl+v`) holds the proposal
  until `ctrl+y` applies or `ctrl+x` rejects. `ctrl+z` undoes the last applied
  edit. `ctrl+s` is the only path that writes the note or the task block, and
  both use the captured revision and existing lock checks.
- Quit with a live run (`q` outside the terminal or `ctrl+c`) opens Stay versus
  Stop runs and quit. Stopping marks live records interrupted, stops every PTY
  and keeps session history. A call inside terminal focus is still provider
  input; the panel has `ctrl+\` and Tab-then-Escape for dismissal.

## Observed red evidence (2026-12-14)

Tests were written before the new contracts. The first run failed to compile
because the edit, host, launch and UI contracts did not exist:

```text
$ cd tui && go test ./internal/agents ./internal/ui -count=1
# crow/tui/internal/agents [crow/tui/internal/agents.test]
internal/agents/host_test.go:31:34: undefined: Launch
internal/agents/edit_test.go:13:12: undefined: Merge
internal/agents/edit_test.go:35:12: undefined: Merge
internal/agents/edit_test.go:65:12: undefined: NewReview
internal/agents/edit_test.go:86:12: undefined: NewWriteTargets
internal/agents/edit_test.go:99:12: undefined: UTF16Length
# crow/tui/internal/ui [crow/tui/internal/ui.test]
internal/ui/agent_test.go:120:19: undefined: agents.Launch
internal/ui/agent_test.go:120:48: undefined: agents.Process
internal/ui/agent_test.go:177:3: unknown field AgentStarter in struct literal of type Options
internal/ui/agent_test.go:178:3: unknown field AgentExecutable in struct literal of type Options
internal/ui/agent_test.go:193:5: m.pollAgents undefined
FAIL    crow/tui/internal/agents [build failed]
FAIL    crow/tui/internal/ui [build failed]
```

A focused merge test also failed before its first correction because the
expectation counted hunks instead of checking the merged document; the
expectation was corrected, not the merge behavior. The self-contained PTY host
test and the UI PTY smoke test were then added and passed against a real child
process.

## Green evidence (2026-12-14)

Domain package (39 test runs, including real-PTY fixture cases):

```text
$ cd tui && go test ./internal/agents -count=1 -v
ok  crow/tui/internal/agents

$ go test -race ./internal/agents -count=1
ok  crow/tui/internal/agents

$ GOOS=linux GOARCH=amd64 go build ./internal/agents ./internal/ui ./cmd/crow
$ GOOS=darwin GOARCH=arm64 go build ./internal/agents ./internal/ui ./cmd/crow
```

Interactive UI tests (29 focused behavior tests):

```text
$ go test ./internal/ui -run 'TestSpaceShiftA|TestLowercase|TestBoardPlain|TestBoardLinked|TestClosingThePanel|TestExitedSession|TestFailedResume|TestLeaderAndPalette|TestJoinedPrompts|TestJoinsCanBeAdded|TestDirectApply|TestReviewWaits|TestSaveIsExplicit|TestEscapeIsFocus|TestQuitWarns|TestPaletteExposes|TestUnavailableProvider|TestAgentDraftUses|TestAgentJoinedRow|TestAgentStatePersists|TestJoinedFileIsStaged|TestAgentPanelShows|TestAgentJoinedLabels|TestRestoreJoinedPrompts|TestTwoLinkedTasks|TestAgentPromptFolderSettingPersists|TestUIAgentPanelRunsARealPTY' -count=1
ok  crow/tui/internal/ui

$ go test -race ./internal/ui -run 'TestSpaceShiftA|TestClosingThePanel|TestExitedSession|TestFailedResume|TestJoinedPrompts|TestDirectApply|TestReviewWaits|TestEscapeIsFocus|TestQuitWarns|TestUIAgentPanelRunsARealPTY' -count=1
ok  crow/tui/internal/ui

$ go test ./internal/ui -skip 'TestCommittedWorkspaceMoveDispatchesSourceThenDestination' -count=1
ok  crow/tui/internal/ui

$ gofmt -l .      # no output
$ go vet ./...    # pass
```

The focused UI tests cover: leader `Shift+A` and lowercase separation; membership
and board-task identity; linked-note targeting; isolated draft paths; live
detach/reuse; exact `resume <id>`; actionable failed resume plus explicit new
session; unsent prefill and insertion; consume-only-after-submit; leader joins
without starting a session; join persistence; staged read-only file delivery;
Direct apply/Undo; Review apply/reject; explicit Save and external-revision
blocking; focus-aware Escape; quit warning/Stop; palette routing; unavailable
providers; joined labels and overflow; UTF-16/astral label integrity;
linked-task identity sharing, prompt-folder persistence and restore ordering;
and the real PTY smoke.

### Real PTY smoke

- `TestPTYHostRunsARealFixtureProcessAndWaitsForReadiness` starts a separate
  test-binary child on `creack/pty`, waits for the bracketed-paste enable
  sequence, pastes text, proves it was not submitted, submits Return, and sees
  the fixture echo.
- `TestPTYHostStopEndsTheProcessAndRejectsLateInput` proves a stopped host no
  longer accepts input.
- `TestUIAgentPanelRunsARealPTYFixtureAndAppliesAnEdit` drives the whole UI
  path: open through `Space Shift+A`, spawn a real PTY fixture, observe
  readiness, type input, submit, have the fixture edit `draft.md`, merge the
  result into the unsaved Crow draft, verify the source note is unchanged, and
  then save explicitly. It passed in 0.06s on macOS ARM64.

A separate temporary PTY driver ran the built `cmd/crow` binary at 120×32 with
an isolated `CROW_WORKSPACE_PATH`, `NO_COLOR=1`, and a fixture `codex` shell
script on `PATH`. It observed the real TUI workspace, sent Space then `A`, saw
the agent panel and fixture readiness, typed `hello-smoke` + Return and saw
`ECHO:hello-smoke`, detached with `ctrl+\` (and separately with Tab then
Escape), then `q`, saw the **Stay**/**Stop runs and quit** warning, confirmed,
and exited normally. The fixture note remained byte-for-byte unchanged. The
first run of that driver also caught a real wiring bug: the leader action
discarded the returned agent tick command, so the UI never polled the PTY.
`runAgentAction` now returns the command and both leader and palette paths
propagate it; the driver passed after the fix and the smoke program was removed.

## Honest limits and remaining work

- No live Codex, OpenCode or Claude run. The real PTY path used a controlled
  test-binary fixture; provider command construction, bracketed-paste behavior
  and conversation resume against actual providers are still unverified.
- The portable host now refuses to start a provider without an enforced OS
  boundary; see the [isolation evidence](2026-12-14-terminal-agent-isolation-evidence.md).
  The boundary uses Seatbelt on macOS and Bubblewrap on Linux. No live provider
  has been run inside it, so provider availability is not claimed as verified.
- No interactive macOS/Linux TUI session was run after this change. Small
  window behavior, Reduce Motion, VoiceOver/announcements, mouse input,
  terminal scrollback and provider alt-screen presentation have not been
  exercised. The panel chooses side-by-side above 92 columns and stacks below
  that; this is automated-render coverage only.
- Provider composer emptiness is not observable. Prefill is attempted when the
  user has not typed into the process since it started; otherwise the panel
  offers insertion. A resumed provider that already contains text cannot be
  detected reliably.
- An unsaved agent draft survives detach and reopen while the app is running,
  and a failed resume reuses the in-memory draft. **Superseded for relaunch
  recovery:** the terminal now persists the draft, Undo, Review and conflicts in
  a Crow-owned sidecar and recovers them without starting a provider; see
  [the draft recovery handoff](2026-12-14-terminal-agent-draft-recovery-evidence.md).
- Codex discovery is tested with synthetic `session_meta` rollout files only.
  Claude remains unavailable until its adapter is verified.
- `x/vt` returns a rendered text screen, not a full terminal UI with mouse,
  scrollback or clipboard integration. The UI strips its ANSI for the frame.
- T3 handoff composition is owned by the handoff/T3 track. `agents.UTF16Length`
  and the existing 8,000-unit draft guard are tested in the domain packages,
  but this slice did not re-exercise the T3 draft UI.
- The shared checkout currently has one unrelated failing automation test,
  `TestCommittedWorkspaceMoveDispatchesSourceThenDestination`, whose script
  output contains both event objects without the newline the test expects.
  Automation files were not edited by this slice.
- `q` inside terminal focus is provider input by design; use `Tab` then Escape
  or `ctrl+\` to detach. This is documented in help.

No commit, push, PR, external registration or production-data change was made.

# Terminal agent draft recovery evidence

Date: 2026-12-14

Scope: durable recovery of an unsaved in-Crow agent draft across terminal app
relaunch, without restoring the provider process or writing the original
Markdown. Implements [SPEC.md](../../SPEC.md) dirty-draft handling for the
[agent session contract](../specs/2026-12-02-leader-key-agent-sessions.md) and
[reopen contract](../specs/2026-12-08-agent-session-reopen.md). The change is
recorded in [ADR 017](../adr/017-durable-agent-draft-recovery.md), which
supersedes the ADR 016 clause that kept the draft body and Undo stack
process-only. The PTY host, staging boundary and process registry decisions in
ADR 016 remain current.

## Behavior

- One `agents.DraftRecord` per card or board task is stored in
  `AgentState`, keyed by the existing stable target identity. Its content lives
  in a Crow-owned `agent-drafts/agent-draft-*.json` sidecar beside the terminal
  workspace JSON, outside provider-writable staging.
- The sidecar contains the target baseline, agent merge base, captured SHA-256
  revision, current draft, Undo text, Direct/Review mode, pending review
  proposal and kept merge conflicts. Unknown sidecar versions are refused.
- A dirty draft is written after Direct apply, kept conflicts, a new Review
  proposal, Review apply/reject, Undo, an external-editor draft change, an edit
  mode change, or an explicit recovery save attempt. A clean draft clears the
  record and sidecar.
- Launch loads the records only. The card shows `Agent · unsaved`, `Ctrl+P`
  shows `Recover agent draft`, and the action menu offers recover and discard.
  No provider is started or resumed, and no original file is written.
- Recovery opens a provider-free panel with Save, Undo, Review apply/reject and
  conflict details. A normal explicit session open or `r` may seed a provider
  from the recovered draft; that is a user action, not relaunch behavior.
- Save uses the existing lock and captured-revision checks. If the disk changed
  since the baseline, both versions remain, the save is blocked and pending
  conflicts stay visible. Successful Save or explicit discard (`ctrl+d` with a
  confirmation) clears the record and sidecar only after the workspace change
  is persisted.
- Workspace loading rejects a draft record whose sidecar is outside
  `agent-drafts/`, whose name is not `agent-draft-*.json`, or whose path is the
  original target or a symlink to it. Removing a card removes its sidecar after
  the workspace save succeeds.

## Red evidence

New tests were added before the implementation:

- `internal/agents/drafts_test.go` failed to compile with undefined
  `DraftRecord`, `DraftContent`, `SetDraft`, `Draft`, `Drafts`, `DraftByKey`
  and `ClearDraft`.
- `internal/ui/agent_recovery_test.go` and the new PTY case failed to compile
  with the same missing contract plus `agentRuntime.recovered`.
- The real PTY test was unable to run until the durable write and palette
  recovery path existed.

The observed failure was the missing durable draft contract, not a pre-existing
failure.

## Green evidence

Commands run from `tui/`:

- `go test ./internal/agents ./internal/ui -run
  'TestDraft|TestUnsavedAgentDraft|TestRecoveredAgent|TestDiscardingARecovered|TestWorkspaceCannotPointAnAgentDraft' -count=1`
  passed.
- `go test ./internal/ui -run
  'TestUIAgentPTYDraftSurvivesRelaunchWithoutProviderStart|TestUIAgentPanelRunsARealPTYFixtureAndAppliesAnEdit' -count=1 -v`
  passed both cases on macOS ARM64 in under 0.1 s each.
- `go test ./... -count=1` and `go vet ./...` passed on macOS ARM64.
- `go test -race ./... -count=1` passed on macOS ARM64.
- `GOOS=linux GOARCH=arm64`, `GOOS=linux GOARCH=amd64` and
  `GOOS=darwin GOARCH=arm64` `go build ./cmd/crow` passed.
- A Linux ARM64 `golang:1.27` container ran
  `go test -race ./... -count=1` and passed. No Linux PTY run was performed in
  this slice.
- A temporary stdlib Python `pty` driver ran the rebuilt macOS ARM64
  `build/crow-terminal` binary at 120×32 with disposable files, an isolated
  `CROW_WORKSPACE_PATH`, `NO_COLOR=1` and a fixture `codex` executable on
  `PATH`. It opened the agent panel, saw fixture readiness, sent `edit`, and
  confirmed the source note was still byte-for-byte unchanged. It quit and
  relaunched the real binary: the fixture-start marker stayed at one, the
  recovery notice and card indicator appeared, `Ctrl+P` + `Recover agent
  draft` opened the provider-free panel with the recovered draft, `Ctrl+S`
  wrote the source, and the sidecar and workspace record were gone. The driver
  passed and was removed; no live provider was used.

Behavior tests cover:

- a Direct apply plus Undo recovered after relaunch with zero provider starts
  and the source byte-for-byte unchanged until Save;
- a pending Review recovered and applied after relaunch without writing disk;
- kept merge conflicts recovered alongside a stale baseline, with an external
  disk change blocking Save and retaining both versions;
- explicit discard removing the record and sidecar while keeping the source and
  closing the recovered panel;
- successful Save removing the record and sidecar;
- rejection of a workspace record that points at the original note;
- the real PTY fixture writing `draft.md`, relaunching with a fresh model and
  zero starts, recovering the edit through the palette, and saving it.

## Real PTY fixture

`TestUIAgentPTYDraftSurvivesRelaunchWithoutProviderStart` reuses the existing
test-binary provider on `creack/pty`. It opens the panel, observes bracketed
paste readiness, types `edit` and Return, sees the fixture rewrite `draft.md`,
and verifies the source note is unchanged. It then stops the process, creates a
new model from the same workspace with a fake starter, asserts zero starts,
opens `agent-draft:<target>` from the palette, verifies the recovered panel has
no host, and saves. The note changes only at that explicit Save.

The binary-level driver additionally exercised the real Bubble Tea loop and
leader/palette routing against a shell fixture `codex`. Relaunch used no path
arguments so the saved terminal workspace was restored. The fixture wrote a
start marker inside its staging directory; the marker count remained one after
relaunch, proving no provider spawn occurred before the explicit recovery
panel was opened. The driver checked the recovery status line, source bytes
before and after Save, sidecar removal and workspace record removal.

## Honest limits

- No live Codex, OpenCode or Claude run; the PTY evidence uses a controlled
  fixture. Provider resume behavior itself is unchanged and remains covered by
  the existing reopen tests.
- No Linux PTY run for the recovery flow. Linux ARM64 race tests and both Linux
  cross-builds passed, but the fixture requires an interactive terminal and the
  configured provider fixture.
- The sidecar preserves the last applied Undo and the pending Review proposal.
  The full session input scrollback and provider readiness remain process-local
  by design.
- A workspace save failure after a successful source save can leave a stale
  recovery record visible until the user discards it; the code does not delete
  the sidecar before the workspace change persists. This is reported in the
  panel rather than silently losing text.
- Only provider edits already observed and merged into Crow's draft are
  durable. A provider response written to staging after the last poll but
  before an abrupt process loss is not applied on relaunch; recovery does not
  auto-apply an unobserved proposal.
- Concurrent writers that ignore Crow's advisory lock retain the existing
  revision-race limit documented in README and SPEC.md.
- No production data, live provider, OS registration, commit, push or PR was
  used.

## Independent verification

A stale Crow instance could replace the committed draft body even when the
workspace rejected its save. The draft writer now creates a fresh sidecar,
publishes its path through the revision-checked workspace save, and removes
the superseded sidecar after commit. A rejected update preserves the old
sidecar and the old metadata.

The regression and the full macOS race suite and vet passed. The real provider
PTY recovery fixture and the stale-writer regression also passed under the
race detector in a privileged Linux ARM64 container with Bubblewrap. This
covers the provider PTY and in-process UI recovery flow on Linux. The full
Linux binary was rebuilt, and the Linux keyboard-driven recovery flow remains
unverified.

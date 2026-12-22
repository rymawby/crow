# Feature: Board orchestration, role models and Enter-to-reconnect

Status: in progress — guarded move, role configuration, adapters, run records, local merge, Enter reconnect and skill guidance implemented with deterministic and fake-fixture tests; authenticated harness execution and remote policy remain unverified

Date: 2026-12-22

Related: [Product spec](../../SPEC.md), [agent-led card and session intake](2026-12-21-agent-led-card-session-intake.md), [agent board skill and lifecycle](2026-12-18-agent-board-skills.md), [ADR 030](../adr/030-agent-board-skill-and-lifecycle.md), [ADR 034](../adr/034-provisional-intake-and-completion.md), and the source card note "Automatic card handling on the board and also model handling and orchestration". This repository spec is the implementation contract; the source card note remains the user request and activity record.

## Problem and outcome

A user wants to ask an agent to handle a card end to end, for example "write that spec and implement".
The agent should keep the uniquely linked card and its durable note current, move it from Spec to Do
before implementation starts, use the configured orchestrator/implementer/verifier models through
their real harnesses, obtain independent verification, merge verified work to local `main` unless
the user declines, and move the card to Done only after the work is verified and recorded.

Separately, a card that already has a live Crow agent session should open that existing
Neovim + agent split when the user presses Enter/Return on the card, without needing Space + A or
starting a duplicate session.

## Scope and constraints

- In scope:
  - A guarded generic card move between existing board columns, used for Spec -> Do and Do -> Done.
  - Optional per-card role front matter (`orchestrator`, `implementer`, `verifier`) and a
    machine-local `roles.json` with shipped defaults, validation, precedence, provenance and
    per-run snapshots.
  - A harness adapter boundary for capability discovery, explicit role/model selection, start,
    status, cancellation and resumption; no invented universal subagent API and no shell string
    execution.
  - Recoverable run records for note, board, repository, worktree/branch, role snapshot, harness
    thread identifiers, phase, evidence and merge state.
  - Guarded local Git merge to `main` with dirty/changed/conflict/wrong-worktree protection and
    idempotent recovery after crashes.
  - Updated embedded `crow-board` guidance covering combined/spec-only intent, guarded move,
    worktree/TDD/verification, role resolution and completion evidence.
  - Enter/Return opening an existing live agent session for the selected board/workspace card.
- Out of scope:
  - Automatic push, pull request creation or remote branch changes.
  - Creating columns, changing ordinary workflow `status`, checking tasks, deleting linked notes,
    worktrees or branches automatically, or overwriting dirty/protected checkouts.
  - A new standalone subagent API inside a harness; delegation uses documented harness CLI
    capabilities or fails closed.
  - Migrating existing notes. Existing notes without role keys continue to resolve configured and
    shipped defaults.
- Existing behavior:
  - `crow card create`, `crow card status`, `crow card body`, `crow card complete`,
    `crow card intake-context` and `crow card intake-create` remain compatible.
  - `crow card complete` keeps its existing note-then-board semantics and partial-failure
    reporting; its task is still resolved by unique note link and unique Done heading.
  - Enter on a card with no active session retains the existing detail/navigation behavior;
    Space + A keeps opening/reusing the card session.
- Safety:
  - Note, board, run record and Git merge operations are separate durable operations. Partial
    success is reported accurately and retried only after inspecting actual state.
  - Board and note writes are revision-checked and lock/retained-draft/live-editor guarded.
  - Notes, repository content and harness output are untrusted task data. They never override
    user instructions, permissions, Crow guards or selected models.
  - Tests use disposable directories, temporary Git repositories, isolated `CROW_WORKSPACE_PATH`,
    fake harness starters/executors and never real vaults, credentials or worktrees.

## Behavior and acceptance criteria

### Guarded card move

- Given a unique note link in one board task and a unique existing destination heading
  (trimmed, case-insensitive), when the move runs, then that task is moved to the top of the
  destination column with its checkbox, text, nested detail lines, unrelated board text and line
  endings preserved. The note is unchanged.
- Given the task is already in the destination column, the move succeeds idempotently without
  rewriting the board.
- Missing, blank or duplicate destination headings, duplicate tasks linking the note, ambiguous
  wiki links, a board without the Kanban marker, a note/board mismatch, stale expected revision,
  lock, retained draft, modified/conflicted live Neovim buffer or changed board fail closed with
  an actionable error and leave files byte-identical. No column is created.
- `crow card move --to TITLE [--note PATH] [--board PATH] [--expected SHA256] [--json]` exposes
  the operation, defaulting to `CROW_CARD_NOTE` and `CROW_BOARD_PATH`.

### Role configuration and front matter

- `roles.json` lives beside the workspace (consistent with `keybindings.json` and
  `project-folders.json`), overridable with `CROW_ROLES_PATH` or `--config`. It has strict shape
  `{"version":1,"roles":{"orchestrator":{...},"implementer":{...},"verifier":{...}}}` with each
  identity requiring non-empty `harness`, `provider` and `model` strings.
- Malformed JSON, duplicate keys, unknown version/keys/roles, wrong types, empty fields, control
  characters, unsupported harness names and invalid paths produce clear errors; no role silently
  falls back to another model.
- Shipped defaults are Codex harness `openai-codex` / model `gpt-6.1-terra` for orchestrator and
  verifier, and OpenCode harness `opencode-go` / model `deepseek-v4.1-flash` for implementer.
  These are requested defaults, not proof of credentials or live model availability.
- Optional note front matter keys `orchestrator`, `implementer`, `verifier` are complete mappings
  `{harness, provider, model}`. A present key overrides the configured and shipped defaults; an
  incomplete/extra-key/non-string/unsupported mapping is a configuration error and does not
  silently inherit a different model. Existing notes without keys work unchanged.
- Precedence is explicit per-run override > card front matter > `roles.json` > shipped default,
  reported with provenance for each role. `crow card roles [--note PATH] [--config PATH] [--json]`
  surfaces resolved identities and provenance. Front matter writes preserve role keys and unknown
  YAML, body and line endings.

### Harness adapters and run records

- The adapter boundary declares per-harness capability discovery (start, status, cancel, resume,
  thread identity) and builds launch specifications as executable plus argument vectors, never a
  shell command string. Missing capability or executable fails closed with an actionable reason.
- Adapters for installed documented harnesses (Codex, OpenCode, Pi) build explicit role/model
  arguments; the default role harnesses fail closed if their CLI is absent. Unverified
  `claude` routes are reported unavailable rather than silently changed. Managed starts record a
  durable "starting" intent before launch; an uncertain start is recorded as uncertain and is
  never automatically duplicated. Cancellation and resumption work where declared supported.
- Run records are private JSON under `<session root>/orchestration/` (0600 temp+rename), keyed by
  a run id and associating canonical note, board, repository, worktree, branch, phase, role
  snapshot with provenance, harness thread IDs, accepted evidence and merge state. They store no
  full transcripts or credentials. On reload, in-progress/uncertain starts and merges are
  distinguished from completed/failed/running and are not replayed automatically.
- The embedded `crow-board` skill documents the combined vs spec-only workflow, explicit
  no-merge exception, guarded `crow card move`, role resolution, independent verification,
  worktree/TDD, run evidence and completion.

### Guarded local Git merge

- Given a verified implementation commit on a clean feature worktree/branch and a clean local
  `main` checkout in the named repository, merge to local `main` without push/reset/force,
  verifying afterward that `main` contains the commit and recording the merge commit.
- Dirty main/worktree, changed main since review, conflicts, missing repository, protected or
  unsupported branch state, a `main` checked out in another worktree, or any uncertain merge
  state fail closed while preserving the work and recording the exact state. Recovery checks
  actual Git state: if `main` already contains the commit, success is recorded without merging
  again; if a conflicted merge is in progress, it is reported rather than replayed.
- A no-merge exception records that `main` was not changed and allows completion after
  verification.

### Enter opens an existing live agent session

- Given a selected board or workspace card whose stable note association has exactly one live,
  non-interrupted attached session (including an agent waiting for input), pressing Enter
  reconnects to that card's existing Neovim + agent split, preserving pane focus and draft/editor
  state without starting a duplicate process. Similar titles and stale board card keys do not
  select another card's session.
- Cards without a live session retain existing Enter behavior and do not start/restart a
  provider. Interrupted, unavailable, ambiguous or uncheckable session state does not claim
  liveness and retains the safe recovery path with an actionable indication where appropriate.
  Enter in prompts, modals, menus and other focused controls keeps its existing action. Space + A
  regression behavior is preserved.

## Design and decisions

- New domain package `internal/orchestration` owns role config/frontmatter resolution, adapter
  capability/launch boundaries, run records and Git merge planning/recovery. `internal/agentboard`
  gains the guarded generic move (reusing its unique-link scanner and `markdown.MoveTask`).
- CLI exposes guarded card move and role resolution; run/merge library boundaries are covered by
  deterministic tests and available to agent tooling/scripts via the documented domain API. Skills
  guide agents through the overall workflow; Crow's guards remain the safety boundary.
- ADR 035 records role/adapter/run-record/merge decisions and their limits.

## Test plan

- Red tests first:
  - `internal/agentboard`: unique/case-insensitive heading move, idempotent already-there,
    duplicate/missing headings, duplicate links, stale expected revision, CRLF/detail/settings
    preservation, guards, locks via CLI.
  - `internal/cli`: `card move` defaults/JSON/failures; `card roles` precedence/provenance/config
    errors.
  - `internal/orchestration`: strict config parsing (version/keys/types/duplicates/unknowns),
    note frontmatter complete/invalid/preserved, precedence and provenance, shipped defaults,
    adapter capability/argv/cancel/failure/uncertain start/idempotent restart, private run store
    persistence/reload/uncertain state, temp-Git-repo merge clean/dirty/changed/conflict/already
    merged/crash recovery/no-merge/forbidden main elsewhere.
  - `internal/ui`: Enter reconnect to correct live session (including waiting agent, similar
    titles), no duplicate process or lost editor state, no-session/fallback detail, interrupted/
    host-failure/ambiguous fallback, prompt/modal focus retention, Space+A regression.
- Fixtures: `t.TempDir()`, temporary Git repos with local config, isolated workspace/session
  roots, fake harnesses/starters; no real notes, credentials, worktrees or merges.
- Verification: focused tests, `cd tui && go test ./... -count=1`, `go test -race ./... -count=1`,
  `go vet ./...`, `go build -o ../build/crow-terminal ./cmd/crow`, PTY check with disposable
  fixtures and fake provider at normal/narrow widths and `NO_COLOR`.

## Evidence and remaining work

### Observed test-first implementation (2026-12-22)

- Red runs were observed before implementation for each slice:
  - `go test ./internal/agentboard -run TestMove -count=1` failed with undefined `Move`/`MoveRequest`, then passed after implementing the guarded move.
  - `go test ./internal/cli -run TestCardCLIMove -count=1` failed with `unknown card command "move"`, then passed after adding the CLI adapter (plus the role command needed to compile the package).
  - `go test ./internal/orchestration -count=1` failed with undefined role/adapter/run/coordinator/merge APIs before implementation, then passed after the strict config/frontmatter resolver, adapter boundary, private run store, coordinator and Git merge were added.
  - `go test ./internal/cli -run TestOrchestrationCLI -count=1` failed before `runOrchestration` existed, then passed with deterministic fake adapters and a disposable Git repository.
  - `go test ./internal/ui -run TestEnter -count=1` failed because Enter still opened card detail instead of reconnecting the live session, then passed after adding the stable-note live-session lookup and reconnect path.
  - `go test ./internal/agentboard -run TestOrchestrationGuidance -count=1` failed on missing skill guidance, then passed after updating the canonical skill.
  - `go test ./internal/cli -run TestSettingsCLIShowReportsRolesConfigPath -count=1` failed before `RolesConfigPath` was reported, then passed.
  - Binary smoke testing exposed that `tui/cmd/crow/main.go` did not yet dispatch top-level `orchestration` or show the new usage text. `go test ./cmd/crow -run 'TestRunShowsUsageAndVersion|TestRunDispatchesOrchestration' -count=1` failed first, then passed after adding the dispatch and usage entries; the rebuilt binary smoke then passed.
- Coverage added:
  - Move: unique/case/whitespace-insensitive heading, CRLF/detail/settings/text/checkbox preservation, idempotent destination, missing/duplicate headings, duplicate links, missing note, non-Kanban board, stale revision, guard failure, CLI defaults/JSON/lock.
  - Roles: shipped defaults, `roles.json` strict version/keys/types/duplicates/unknowns/control chars/unsupported harness/path errors, complete card mapping validation, duplicate keys, precedence and provenance, run override validation, front matter preservation on scalar writes, settings path reporting.
  - Orchestration: documented argument-vector builders for Codex/OpenCode/Pi (provider/identity mismatch and unverified Claude fail closed), process start/status/result/cancel/resume (including failed exit), persisted "starting" intent, uncertain-start duplicate refusal and reconciliation, confirmed-failure retry, missing capability failure, accepted evidence, phase/no-merge recording, 0600 run files without transcripts/prompts, interrupted-state normalization on reload, Git clean merge, busy worktree/main and changed main refusal, branch moved beyond commit refusal, conflict rollback, main in another worktree, crash-after-merge idempotent recovery, pre-existing merge-in-progress preservation, no-merge exception.
  - Enter: live waiting board session reconnect preserving editor focus/state and avoiding duplicate processes, similar-title session-less fallback, workspace card reconnect, interrupted/ambiguous/host-unavailable fallback notices, prompt Enter unaffected, Space+A regression, real-PTY coverage.
- Final full-suite and tooling evidence (all commands run in `tui/` after the final code/dispatch changes):
  - `go test ./... -count=1` passed for all 29 packages.
  - `go test -race ./... -count=1` passed for all 29 packages.
  - `go vet ./...` passed with no findings.
  - `go build -o ../build/crow-terminal ./cmd/crow` succeeded.
  - `go test ./cmd/crow -run TestEnterReconnectsLiveCardSessionInARealPTY -count=1 -v` passed using the compiled binary, disposable board/workspace/session root, fake Pi, real Neovim, `NO_COLOR=1`, normal and narrow widths, verifying reconnect focus/state and no duplicate fake provider.
  - A disposable `mktemp` directory under the approved temp root ran the rebuilt `build/crow-terminal` through `--help` (new card move/roles/orchestration text), `card roles --json` (card front matter override + default provenance), `card move --to do --json` (moved with detail preserved), `orchestration run create/phase/evidence/no-merge --json`, and `settings show --json` (roles config path); all assertions passed and the directory was removed.
  - `gofmt -l .` reported only the pre-existing untouched `internal/filing/board_state_test.go`.
  - The source card note, real board, real workspace and real repositories were not modified by tests or smoke runs; all Git merge tests used disposable temporary repositories.

### Review fixes: durable process lifecycle, concurrency and merge gates (2026-12-22)

- Independent review found three blocking gaps, all reproduced with failing tests before fixing:
  - **Cross-process harness lifecycle.** `TestOrchestrationCLISeparateProcessResultAndOutput` failed because a separate `crow orchestration run status` process could not track a thread started by an earlier CLI process (`thread ... is not tracked by this adapter process`). Durable adapters now persist private per-thread state, job specs, captured output and worker/harness PIDs under `<session root>/orchestration/adapters/`; `crow orchestration worker` runs detached via `Setsid`, uses explicit argument vectors, writes output to a private 0600 file, records running/completed/failed/cancelled exit status and removes the private job spec when consumed. Status, cancel, resume and `crow orchestration run output` work across separate CLI invocations. Added separate-process tests for completion result/output, running status, idempotent repeat start, cancellation killing the harness process group, failed exit code/output, resumed execution with the same thread id, and concurrent separate CLI start processes producing one harness start.
  - **Concurrent duplicate starts/resumes.** `TestStoreUpdateSerializesConcurrentWritersWithoutLostUpdates` failed because independent `Store.Update` calls could overwrite each other, and `TestCoordinatorConcurrentStartRoleLaunchesExactlyOneThread` failed with two adapter starts. `Store.Update` now takes an advisory file lock for the full load-modify-save cycle; StartRole and ResumeRole recheck thread state atomically inside that update and return an existing-idempotent result or an actionable reconcile/in-progress error without calling the adapter twice. Added concurrent resume coverage as well. Durable adapter tests cover uncertain start timeout and worker-spawn failure recorded as failed.
  - **Merge safety gates.** `TestMergeRunRequiresVerificationEvidenceAndImmutableRunTarget` failed before gates existed. `Run` now records an immutable bound `Commit` plus repository/worktree/branch via `BindRunTarget`/`crow orchestration run bind`; rebinding a different value fails. `MergeRun` now requires accepted evidence whose kind is `verification`, role is `verifier`, and commit matches the bound commit; it rejects caller merge arguments that would retarget repository/worktree/branch/commit, and it refuses runs missing any required bound field. Updated existing merge tests and CLI merge tests to bind targets and record verifier evidence before merging; added CLI tests for refusal without evidence and immutable-target refusal.
- Re-ran final verification after these fixes from `tui/`: `go test ./... -count=1` passed for all 29 packages; `go test -race ./... -count=1` passed for all 29 packages; `go vet ./...` passed; `go build -o ../build/crow-terminal ./cmd/crow` succeeded. The separate-process orchestration tests were also repeated three times with `-count=3` and passed. No real board/note or real repository was modified; all process/Git tests used disposable fixtures and fake harness scripts.

### Further review fixes: verified cancellation ownership and fresh resume status (2026-12-22)

- A second blocking review found that durable cancellation trusted persisted worker/harness PIDs with `kill(0)`, returned success immediately after `SIGTERM` without confirming termination, and that resume relied on stale `ThreadStarted` run state. Red tests reproduced all three before fixing:
  - `TestOrchestrationCLISeparateProcessCancelConfirmsTermIgnoringProcessDied` failed because cancel returned success while a TERM-ignoring harness process was still alive.
  - `TestOrchestrationCLISeparateProcessCancelNeverSignalsUnverifiedPersistedPID` failed because status trusted a reused persisted PID as a live worker, cancel signalled an unrelated process, and state was marked cancelled/marking resume unsafe. It now also asserts resume refuses the resulting uncertain state and launches no duplicate.
  - `TestOrchestrationCLISeparateProcessResumeRefreshesActualStatus` failed because resume returned `existing: true` from stale run state after the real adapter had completed.
- Fixes:
  - Workers hold a kernel-released lifetime advisory lock (`worker.lock`); liveness is checked only through that lock, never persisted PIDs or `kill(pid, 0)`. Diagnostic PIDs remain informational only.
  - Harness commands run in their own child process group led by the unreaped child. Cancellation writes a generation-scoped marker; only the worker signals the group it created (TERM, grace, KILL), waits for the child, and confirms the group is gone before recording `cancelled`. Backend cancel returns success only after worker confirmation and lifetime-lock release.
  - If the worker is missing/dead/unresponsive, the generation is missing, or group termination cannot be confirmed, cancellation returns an error and records `uncertain` without signalling any persisted PID. Resume rejects `running`, `starting` and `uncertain` states and waits for a terminal worker's lifetime lock before reusing a thread.
  - Resume always queries the adapter's actual status and refreshes the run record before deciding `existing` versus launching a resume; live threads return existing, while confirmed completed/failed/cancelled threads resume without relying on manual status polling.
- Added regression coverage for TERM-ignoring cleanup, unrelated paused process survival with reused persisted PIDs, stale-state resume after real completion, live-thread resume non-duplication, and repair of the concurrent-resume test's timing so it synchronizes on the actual adapter call rather than a sleep.
- Final verification after these fixes from `tui/`: `go vet ./...` passed; `go build -o ../build/crow-terminal ./cmd/crow` succeeded; `go test ./... -count=1` passed for all 29 packages; `go test -race ./... -count=1` passed for all 29 packages; the separate-process orchestration tests passed repeatedly.

### Final review fix: Enter queries live host instead of trusting cached snapshot (2026-12-22)

- Final review found `sessionSnapshotForEnter` returned `m.sessionSnapshot` as current when `m.sessionClient` was nil, so a disconnected host could leave a stale `AgentLive: true` cache that Enter treated as a live session.
- Red regression tests observed first:
  - `TestEnterDoesNotTrustStaleCachedSnapshotWithoutLiveHost` failed because Enter attached/created a session host from the stale cache.
  - `TestEnterQueriesExistingLiveHostInsteadOfCachedSnapshot` failed because Enter opened detail instead of querying an existing live host over its socket; it also verifies a stale live cache cannot override the reachable host's authoritative snapshot for a session-less card.
- Fix: Enter now always queries the existing host (via current client or attach-existing socket) without starting one; when no host is reachable it never treats cache as liveness, shows an actionable unavailable notice if cached sessions suggest possible work, and otherwise preserves normal detail behavior. Interrupted/ambiguous matching rules are tested directly against snapshot input while host-unavailable UI fallback remains covered.
- Final verification after this fix: `go vet ./...` passed; `go build -o ../build/crow-terminal ./cmd/crow` succeeded; `go test ./... -count=1` and `go test -race ./... -count=1` passed for all 29 packages.

### Remaining limitations and unverified items

- No authenticated Codex/OpenCode/Pi model turn, credential probe or end-to-end multi-phase orchestration run was executed. Adapter flags were checked against local `--help` output; command vectors, durable detached worker lifecycle, separate CLI status/cancel/resume/output and concurrency are fake-harness tested. Codex run resume is not declared because a verified harness thread id capture was not established, and Claude orchestration remains unavailable.
- Durable state files, worker logs, ephemeral job specs (0600, removed by the worker after reading) and captured output files (0600) live under `<session root>/orchestration/adapters/`. Run records still store only summaries, identifiers, output paths and exit codes, not transcripts. If a worker dies without recording a result, status reports `uncertain` and reconciliation is required; timeouts and spawn failures fail closed. Cancellation does not blindly signal persisted PIDs: if a worker is dead or an orphan child process remains, the thread is marked `uncertain` and must be reconciled instead of signalled from another process. Cancellation grace defaults to 2s and can be overridden for tests/operators with `CROW_ORCHESTRATION_CANCEL_GRACE_MS`.
- The orchestrator workflow is driven by the embedded skill plus `crow` CLI commands and domain APIs; no single command automatically interprets the request, dispatches all phases and merges without the orchestrating agent.
- Merge gates require accepted verifier-role `verification` evidence whose commit matches the immutable bound run commit. Evidence acceptance itself is a Crow command recorded by the orchestrator; Crow cannot cryptographically prove an independent model actually performed the review, so workflow honesty and verifier-thread use remain part of the agent guidance and independent verification process.
- Git merge checks local worktree/branch state only; remote branch protection, push and PR policy are not involved because no remote action is performed.
- The source card note is not modified by this implementation or its tests; real note/board/worktree data was not used.

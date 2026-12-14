# Terminal agent provider selection and session switching — evidence

Date: 2026-12-14

Related: [Leader Key agent sessions](../specs/2026-12-02-leader-key-agent-sessions.md),
[agent session reopen](../specs/2026-12-08-agent-session-reopen.md),
[terminal Crow](../specs/2026-12-14-terminal-crow.md),
[terminal parity](../TERMINAL-PARITY.md), [ADR 016](../adr/016-portable-agent-pty-hosting.md),
[ADR 017](../adr/017-durable-agent-draft-recovery.md) and
[ADR 019](../adr/019-provider-selection-and-session-history.md).

## Scope delivered

- `agentDefaultProvider` is a durable terminal workspace setting with a CLI
  (`crow settings set --agent-provider codex|claude|opencode`, shown by
  `settings show`), an action-menu row and a palette command. Choosing a default
  starts no provider.
- A new session uses the configured default only when that adapter is available.
  An unavailable default opens a provider chooser with its specific reason and
  starts nothing until the user explicitly selects an available adapter. The
  silent fallback to the first available provider is removed.
- `p` from the agent draft focus (or an ended session) opens the explicit
  provider chooser. A switch is refused while the turn is running, stops only
  that target's process, carries the unsaved draft, Undo, review and joins, and
  appends a new session record. The previous record keeps its provider and
  conversation identity.
- `h` opens provider-scoped session history for the focused card or task.
  Selecting an earlier record resumes its recorded provider and conversation ID.
  An unavailable historical provider keeps its row, reports the reason and opens
  the explicit chooser instead of substituting another adapter.
- Opening, switching and resuming stop any other runtime for the same target
  after attempting Codex conversation-ID discovery, so the target has one live
  process. Unrelated targets remain independent. Every launch still uses the
  existing Seatbelt/Bubblewrap isolation plan.

## Red evidence (observed before implementation)

The behavior tests were written first. The UI run was an assertion failure, not a
compile error, because the tests drive persisted workspace JSON or public UI
paths:

```text
cd tui
go test ./internal/ui -run \
  'TestWorkspaceDefaultProvider|TestUnavailableDefaultProvider|TestProviderSwitchPreserves|TestSessionHistorySwitch|TestDefaultProviderPalette' -count=1

--- FAIL: TestWorkspaceDefaultProviderSelectsTheNextSession
    provider = "codex", want the persisted default opencode
--- FAIL: TestUnavailableDefaultProviderRequiresExplicitSelection
    an unavailable default silently started 1 provider(s)
--- FAIL: TestProviderSwitchPreservesHistoryDraftAndJoins
    opening the provider chooser started a provider
--- FAIL: TestSessionHistorySwitchResumesRecordedProvider
    session chooser is missing provider-scoped history
--- FAIL: TestDefaultProviderPaletteCommandPersistsWithoutLaunching
    the palette has no default agent provider command

go test ./internal/cli -run TestSettingsCLIPersistsDefaultAgentProvider -count=1
--- FAIL: TestSettingsCLIPersistsDefaultAgentProvider
    set = 1 crow: flag provided but not defined: -agent-provider
```

The first UI write briefly used the missing field directly and produced a
compile error; that test was changed to read the persisted JSON so the red
evidence is the behavioral failure above.

## Green evidence (observed after implementation)

```text
cd tui
gofmt -l .                                  # no output
go vet ./...                                # pass
go test ./... -count=1                      # all packages ok
go test -race ./internal/agents ./internal/ui ./internal/host \
  ./internal/cli ./internal/workspace -count=1   # pass
GOOS=linux  GOARCH=amd64 go build ./cmd/crow
GOOS=linux  GOARCH=arm64 go build ./cmd/crow
GOOS=darwin GOARCH=arm64 go build ./cmd/crow
```

Focused new tests:

```text
--- PASS: TestWorkspaceDefaultProviderSelectsTheNextSession
--- PASS: TestUnavailableDefaultProviderRequiresExplicitSelection
--- PASS: TestProviderSwitchPreservesHistoryDraftAndJoins
--- PASS: TestSessionHistorySwitchResumesRecordedProvider
--- PASS: TestUnavailableHistoricalProviderKeepsItsRowAndIsNotSubstituted
--- PASS: TestProviderSwitchIsRefusedWhileRunning
--- PASS: TestDefaultProviderPaletteCommandPersistsWithoutLaunching
--- PASS: TestUIAgentProviderSwitchUsesOneRealPTYPerTarget
--- PASS: TestSettingsCLIPersistsDefaultAgentProvider
```

The real-PTY test launches the test binary as a fixture provider through the
macOS isolation plan, has the fixture edit the staging draft without
submitting, switches provider through the panel, and checks one live runtime,
the replacement provider environment, unchanged history, the kept unsaved draft
and an unchanged source note. The suite skips only when the host reports no
enforced isolation.

## Disposable-binary PTY check

A stdlib Python `pty` harness drove the rebuilt macOS ARM64 binary with
`TERM=xterm-256color`, `NO_COLOR=1`, an isolated `CROW_WORKSPACE_PATH`, one
disposable note, and stub `codex`/`opencode`/`claude` executables on `PATH`. The
stubs wrote a start marker only inside their Crow staging directory. No live
provider, real note or real workspace was touched.

Observed:

```text
PASS default provider: opencode started without an explicit picker
PASS unavailable default: specific reason shown, nothing started
PASS explicit selection: OpenCode started only after choosing it
PASS provider switch: OpenCode started after explicit selection
PASS session history: both Codex and OpenCode records are listed
PASS narrow 32x16 provider chooser and explicit selection
PASS source note unchanged
PASS files started:
  .../agent-sessions/<codex-session>/draft.md.codex.started
  .../agent-sessions/<opencode-session>/draft.md.opencode.started
```

The unavailable chooser showed `The Claude Code adapter has not been verified on
this machine.` with Claude disabled and Codex/OpenCode selectable. The selected
row repeats its full reason on wrapped lines, so the 32×16 run still showed the
specific Claude reason instead of a truncated status. The source note hash was
unchanged after every scenario. The provider-switch scenario produced exactly
one Codex start and one OpenCode start; the other scenarios reset the workspace
first so an old session could not be mistaken for a new launch.

## Limits

- No live Codex, Claude or OpenCode process was launched. The adapter capability
  rows still carry the portable "not exercised with a live provider on this
  machine" note, and Claude remains unavailable until its adapter is verified.
- Linux PTY and Bubblewrap behavior were compile-checked and covered by existing
  isolation tests, but this slice did not repeat the provider-switch journey in a
  Linux container.
- Provider switching is intentionally refused while a turn is marked running.
  The terminal has no finer provider-idle signal beyond process liveness, so a
  user who has submitted and is waiting must wait for the process to exit before
  switching; starting a new session is also refused in that state.
- No native/Swift UI, accessibility, reduced-motion or screen-reader pass was
  performed for the new choosers. They are keyboard-only terminal frames and
  keep no-color text markers.
- No commit, push, PR, install, live provider launch or production-data change
  was made.

## Independent verification

The real provider-switch PTY fixture passed in a privileged Linux ARM64
container with Bubblewrap. It used fixture executables and exercised isolation
and one live process per target. Review reproduced an unsuccessful settings
save changing the live default provider. The editor now leaves both the
in-memory and persisted preferences intact on a failed save.

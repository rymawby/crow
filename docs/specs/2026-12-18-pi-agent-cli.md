# Feature: Pi agent CLI

Status: implemented with scoped PTY verification

Date: 2026-12-18

Related: [persistent sessions](2026-12-17-neovim-agent-inbox-notes.md), [ADR 019](../adr/019-provider-selection-and-session-history.md)

## Problem and outcome

Opening a card agent should use Pi by default, allowing its own model and provider selection. Users retain the choice of another CLI.

## Scope and constraints

The terminal app's detached agent sessions support Pi; preserve explicit provider settings and existing session identities. Do not change notes or broaden CLI permissions. Pi runs with the user's permissions and must be installed and authenticated separately.

## Behavior and acceptance criteria

- An unset default selects Pi; explicit Codex, OpenCode, Claude or Pi settings persist. A missing executable reports an error without fallback.
- A Pi session starts interactively in the resolved project folder with the card note and Crow board skill context. A unique session ID identifies each Pi conversation; a fresh reset uses a new ID. Crow marks Pi history transcript-only until it can verify Pi persisted the session; Pi can select its own retained sessions.
- Pi controls authentication, model and provider selection. Unknown activity remains neutral unless reliably reported.
- Existing provider history and live sessions retain their identities. No test uses real notes.

## Design and decisions

See ADR 031. The older isolated draft adapter must retain its isolation boundary.

## Test plan

Test defaults, configuration, Pi launch arguments and session history with temporary fixtures; run terminal tests and an interactive disposable PTY scenario if Pi is installed.

## Evidence and remaining work

- Red: the first `go test ./internal/host ./internal/sessions -run TestPi` showed the unset provider resolving to Codex and Pi launching Codex.
- Green: `go test ./... -count=1`, `go build ./...`, and `go vet ./...` passed in `tui`; Pi-specific configuration, launch, reset and transcript-history tests passed.
- `CROW_TEST_PI=<isolated Pi 1.10.0 binary> go test ./cmd/crow -run ^TestRealPiOpensInCrowPTY$ -count=1 -v` opened Pi in Crow from a disposable board with an isolated Pi configuration, saw `/login`, and returned to the board. A standalone isolated Pi PTY also showed login/model guidance.
- Review regression: `TestReopenPreservesLiveProviderWhenDefaultChanges` first failed when a missing Pi blocked a live Codex session; it now passes, retaining Codex identity and history across reattachment and reset.
- No authenticated model turn, Pi session persistence verification, model switching, narrow layout or mouse/accessibility pass was performed. Crow marks Pi history transcript-only. Pi's own session selector may open sessions it retained.
- Existing provider settings and sessions were not migrated. The observed local terminal workspace had no provider preference, so the new fallback selects Pi after Crow and its detached host are updated.

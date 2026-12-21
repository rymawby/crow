# Feature: Obvious turquoise card selection highlight

Status: implemented and verified in macOS ARM64 terminal fixtures

Date: 2026-12-21

Related: [Agent-status card backgrounds](2026-12-21-agent-status-card-backgrounds.md), [Aviary Flight Deck](2026-12-21-terminal-aviary-flight-deck.md)

## Problem and outcome

Bright status backgrounds made working, needs-input, error and completed cards distinct, but selected cards kept those backgrounds. On busy boards the cursor was easy to lose because selection relied only on `▶` and bold text. Make every selected card unmistakable with the turquoise/Cyan surface while keeping status colors visible on every unselected card.

## Scope and constraints

- Presentation only: no changes to navigation, filtering, status inference, polling, provider lifecycle, persistence, keybindings or guarded writes.
- Apply to standalone board cards, legacy workspace cards and Inbox session/capture/recent-board cards. Existing dialog, palette, leader and Linkage selections already use the shared Cyan highlight and remain unchanged.
- Unselected agent-status cards retain their blue/Mint/Orange/Coral/Mango surfaces and textual activity cues.
- Selection uses Night text on Cyan `#63E6E2`, bold rows and the existing `▶` marker. Inbox selection still preserves the trailing canvas row.
- Preserve exact widths, row heights, scrolling, responsive layouts and ANSI-free `NO_COLOR` output.

## Behavior and acceptance criteria

- Whenever any card is selected, all of its content rows use the turquoise/Cyan selection surface with Night ink and bold text, regardless of agent status.
- Moving selection away restores the previous card's status background and gives the newly selected card the turquoise surface.
- Selected and unselected states remain distinguishable in monochrome through `▶` and the existing textual status glyphs.
- The live agent fixture keeps its waiting/working/completed status assertions on the unselected card and verifies the selected card remains turquoise across those transitions.

## Test plan

- Update the agent-status rendering tests first and observe failures against the old status-colored selection.
- Cover board, legacy workspace and Inbox session cards across every status, selected/unselected transitions, narrow widths and `NO_COLOR`.
- Extend the real-provider PTY fixture to assert turquoise selected-card cells and status colors on an unselected card.
- Run `gofmt`, `go vet ./...`, `go test ./... -count=1`, targeted race tests and `go build ./...`.

## Evidence and remaining work

- Baseline on latest `main`: `go test ./... -count=1` passed on 2026-12-21.
- Red evidence: updated status-board, workspace, linked-card, Inbox-session and palette/PTY assertions failed against the old status-colored selection; selected rows retained Mint/Orange/Coral/Mango or neutral Elevated instead of Cyan.
- Green: shared `agentCardSurfaceStyles` now gives every selected card Night-on-Cyan bold rows and leaves unselected status tones intact. Inbox capture cards also make every selected row bold. The agent picker uses the same `▶` marker so its selected row receives the shared Cyan dialog highlight.
- Final `go test ./... -count=1` passed across the module. `go test -race ./internal/ui -run 'AgentStatus|MidnightAviary|FlightDeck' -count=1`, `go vet ./...`, `go build ./...`, `gofmt -l .` and `git diff --check` passed.
- The real-provider PTY fixture verified a selected Inbox capture stays Cyan while an unselected waiting/working session card is Orange/Mint, then selected the session and confirmed it stayed Cyan while working, at 120 and 32 columns. Selection moved to the completed session with Cyan retained; one provider launch and unchanged source Markdown were preserved. Model tests cover selection moving between working and waiting cards, restoring the previous card's status tone.

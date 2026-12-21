# Feature: Agent-status card backgrounds

Status: implemented and verified in macOS ARM64 terminal fixtures

Date: 2026-12-21

Related: [Aviary Flight Deck](2026-12-21-terminal-aviary-flight-deck.md), [persistent sessions](2026-12-17-neovim-agent-inbox-notes.md), [session fidelity](2026-12-17-terminal-session-fidelity.md)

## Problem and outcome

Kanban and Inbox cards show textual agent cues, but their backgrounds do not communicate the agent's current state. Make the card surface reflect live agent status so a user can scan work without opening each session.

## Scope and constraints

- Presentation only: use existing legacy agent records, persistent-host snapshots and Inbox session projections. Do not change polling, provider launches, activity detection, process lifecycle, persistence or guarded writes.
- Apply the status surface to standalone board cards, legacy workspace cards and Inbox session cards. Other cards and board rows keep the current blue treatment.
- Selection takes precedence over status: the [obvious selection amendment](2026-12-21-obvious-card-selection-highlight.md) supersedes the original rule that selected cards keep their status background. Selected cards use the turquoise highlight with `▶` and bold rows; unselected cards retain their status tone. Lane accents remain independent.
- Preserve textual activity labels/glyphs, exact widths, row heights, scrolling, responsive layouts and `NO_COLOR` output.

## Behavior and acceptance criteria

| Agent state | Card background | Text treatment |
| --- | --- | --- |
| No agent, idle, or neutral/unknown activity | Elevated blue `#202A46` | Paper title and Mist metadata |
| Working/running | Mint green `#A9E5BB` | Night text plus existing working glyph |
| Needs input, including waiting, legacy active/awaiting input, dirty draft or edit conflict | Orange `#FFB86B` | Night text plus existing attention/waiting glyph |
| Error, failed, interrupted or stopped run | Coral red `#FF8FA3` | Night text plus `!` |
| Completed/finished | Mango yellow `#FFD166` | Night text plus `✓` |

- Error/interrupted takes precedence over other activity. An editor conflict is needs-input orange rather than a provider error.
- Unknown neutral activity is not presented as working. Completed means the existing completed/finished state; no new timeout or lifecycle inference is added.
- Selected cards use the turquoise selection surface; unselected cards show their status background. Selection remains explicit in monochrome through `▶` and bold text.
- Status changes repaint an already-visible board or Inbox on the next existing snapshot update, without reopening or restarting a session.

## Design and decisions

This amendment originally superseded Cyan-filled selection so status would remain visible. The [obvious selection amendment](2026-12-21-obvious-card-selection-highlight.md) restores Cyan as the selected-card highlight because status-colored cards made the cursor hard to find. Unselected bright status cards always use Night text; only the blue idle surface uses Paper/Mist. Color is redundant with, never a replacement for, the existing textual activity indicator.

## Test plan

- Add failing rendering tests for every mapping, selected and unselected cards, legacy agent states, persistent-host states, conflicts/interruption, Inbox session cards and `NO_COLOR`.
- Extend the existing real-PTY live-agent fixture to assert actual card-cell backgrounds for waiting, working and completed states, including selected cards and narrow widths.
- Run `gofmt`, `go vet ./...`, `go test ./... -count=1`, targeted race tests and `go build ./...` from `tui/`.
- Confirm navigation, reattachment, one provider launch across reopen, and unchanged source Markdown.

## Evidence and remaining work

- Baseline on latest `main`: `go test ./... -count=1` passed on 2026-12-21.
- Integration red evidence: `go test ./cmd/crow -run '^TestInboxDashboardReattachesBackgroundAgentAndOpensRecentBoardInPTY$' -count=1 -v` failed on the selected waiting card using RGB `99,230,226` (Cyan) instead of needs-input RGB `255,184,107` (Orange). The same live fixture continues through working and completed assertions.
- DeepSeek V4.1 Flash reported initial red tests on Cyan selection and missing status backgrounds, followed by green UI/module tests, targeted race tests, vet and build. Its shared `agent_status_surface.go` maps legacy records and persistent-host views through one status-tone helper, and `session.go` shares the existing host lookup between labels and backgrounds.
- Integration selection review added a stronger selected-body bold assertion, fixed a test's SGR bold parser to avoid confusing RGB values with attributes, and passed after selected rows became bold without replacing their status surface.
- Final `go test ./... -count=1` passed across the module, including the live dashboard PTY. `go test -race ./internal/ui -run 'AgentStatus|AgentCard|MidnightAviary|FlightDeck' -count=1`, `go vet ./...`, `go build ./...`, `gofmt -l .` and `git diff --check` passed.
- The real provider fixture verified actual card cells at Orange `255,184,107` while waiting, Mint `169,229,187` while working and Mango `255,209,102` after completion, including selected cards and a 32-column layout. Reattachment preserved one provider launch across reopen, and the source note remained byte-for-byte unchanged. Model tests cover no/idle/neutral blue, dirty/conflict Orange, failed/interrupted/stopped Coral, finished Mango, legacy and host precedence, and ANSI-free `NO_COLOR`.
- Contrast for Night text is 12.71:1 on Mint, 10.71:1 on Orange, 8.44:1 on Coral and 12.66:1 on Mango; Paper/Mist on Elevated blue is 13.06:1/7.99:1.
- Remaining limits: verification used macOS ARM64 PTYs and a fixture provider, not live providers or non-Apple terminal emulators. No activity inference, polling, provider lifecycle, persistence or guarded-write behavior changed.

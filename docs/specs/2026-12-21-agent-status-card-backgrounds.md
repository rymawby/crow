# Feature: Agent-status card backgrounds

Status: in progress

Date: 2026-12-21

Related: [Aviary Flight Deck](2026-12-21-terminal-aviary-flight-deck.md), [persistent sessions](2026-12-17-neovim-agent-inbox-notes.md), [session fidelity](2026-12-17-terminal-session-fidelity.md)

## Problem and outcome

Kanban and Inbox cards show textual agent cues, but their backgrounds do not communicate the agent's current state. Make the card surface reflect live agent status so a user can scan work without opening each session.

## Scope and constraints

- Presentation only: use existing legacy agent records, persistent-host snapshots and Inbox session projections. Do not change polling, provider launches, activity detection, process lifecycle, persistence or guarded writes.
- Apply the status surface to standalone board cards, legacy workspace cards and Inbox session cards. Other cards and board rows keep the current blue treatment.
- Selection must not hide status. A selected card keeps its status background and gains the existing `▶` marker plus bold text; lane accents remain independent.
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
- Selected and unselected cards use the same status background. Selection remains explicit in monochrome through `▶` and bold text.
- Status changes repaint an already-visible board or Inbox on the next existing snapshot update, without reopening or restarting a session.

## Design and decisions

This amendment deliberately supersedes the earlier Cyan-filled selected-card treatment wherever an agent-status surface is rendered. Cyan remains available for lane focus, palette selection and unrelated controls. Bright status cards always use Night text; only the blue idle surface uses Paper/Mist. Color is redundant with, never a replacement for, the existing textual activity indicator.

## Test plan

- Add failing rendering tests for every mapping, selected and unselected cards, legacy agent states, persistent-host states, conflicts/interruption, Inbox session cards and `NO_COLOR`.
- Extend the existing real-PTY live-agent fixture to assert actual card-cell backgrounds for waiting, working and completed states, including selected cards and narrow widths.
- Run `gofmt`, `go vet ./...`, `go test ./... -count=1`, targeted race tests and `go build ./...` from `tui/`.
- Confirm navigation, reattachment, one provider launch across reopen, and unchanged source Markdown.

## Evidence and remaining work

- Baseline on latest `main`: `go test ./... -count=1` passed on 2026-12-21.
- Integration red evidence: `go test ./cmd/crow -run '^TestInboxDashboardReattachesBackgroundAgentAndOpensRecentBoardInPTY$' -count=1 -v` failed on the selected waiting card using RGB `99,230,226` (Cyan) instead of needs-input RGB `255,184,107` (Orange). The same live fixture continues through working and completed assertions.
- Slice red/green and final integrated verification evidence will be recorded before completion.

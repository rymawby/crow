# Feature: Terminal Midnight Aviary visual refresh

Status: implemented and verified in macOS ARM64 terminal fixtures

Date: 2026-12-18

Related: [Product spec](../../SPEC.md), [Crow in the terminal](2026-12-14-terminal-crow.md), [Inbox dashboard](2026-12-17-inbox-dashboard.md), [Inbox dashboard card boards](2026-12-18-inbox-dashboard-card-boards.md)

## Problem and outcome

Crow Terminal is capable but visually restrained. Make the complete terminal interface feel distinctly more fun, warm and welcoming without making it harder to scan, navigate or use in a small or monochrome terminal. This is a terminal-only presentation amendment; the native app's approved Prism appearance is unchanged.

## Scope and constraints

- Restyle the Inbox, standalone and legacy boards, note/task detail, help, palette, prompts, confirmations, leader/actions/link choosers, agent/session surfaces, Linkage, rules, bindings and script editor.
- Continue using `charm.land/lipgloss/v2`. Take inspiration from its rounded borders, style inheritance, color blending and compositing examples without adding a runtime dependency or animation.
- Presentation only: do not change Markdown parsing, workspace persistence, file writes, session behavior, keyboard bindings, focus order or command availability.
- Keep all status and selection information understandable without color. `NO_COLOR` output must contain no ANSI styling and retain explicit markers such as `▶`, `●`, `✓` and `!`.
- Preserve responsive board and Inbox breakpoints, exact cell widths, wide-character handling, scrolling and normal/narrow terminal usability.
- Do not touch the SwiftUI theme or approved native Prism tokens. Do not use real notes or workspaces in tests.

## Behavior and acceptance criteria

- Every interactive surface uses the same deliberate Midnight Aviary palette and visual grammar: deep ink background, elevated blue-violet cards, warm paper text, electric cyan focus, and coral/mango/violet accents for meaning and hierarchy.
- The frame has a recognizable Crow wordmark, an expressive but compact title treatment, a readable status strip and key hints that look like controls rather than an undifferentiated text dump.
- Cards have layered surfaces and a clear selected treatment. Active columns and dashboard sections are distinguishable by text/symbol as well as color. Existing content remains visible and is not replaced by decorative copy.
- Empty states are friendly and actionable while retaining their existing actions and terminology. Errors, locks, drafts and conflicts remain direct and specific; decoration must never obscure recovery guidance.
- Dialogs and menus feel like intentional Lip Gloss panels with consistent headings, selection and keycap footer treatment. The composited leader retains its rounded violet outline; other framed dialogs keep their existing geometry rather than adding borders that would reduce narrow-screen content. Dimensions, overlay behavior and keyboard operation stay intact.
- Agent/editor/terminal panes remain content-first. Their headers and focus treatments join the new system without recoloring or altering child-process output.
- Existing visual and behavioral tests continue to pass except assertions deliberately updated for the new observable presentation. New tests cover palette use, monochrome focus, representative secondary surfaces and narrow layouts.

## Design and decisions

### Compact token system

- **Night** `#101426`: window and negative space.
- **Elevated ink** `#202A46`: cards, lanes and panels.
- **Warm paper** `#F7F4FF`: primary text.
- **Mist** `#B8C2E0`: secondary text.
- **Electric cyan** `#63E6E2`: focus and primary action.
- **Hot coral** `#FF8FA3`: attention and destructive context.
- **Mango** `#FFD166`: warnings and highlights.
- **Soft violet** `#B79CFF`: section identity and secondary emphasis.

Use bold weight and symbol rhythm instead of inventing a typeface in a monospace terminal. Keep copy in sentence case. The memorable element is the compact `✦ Crow` identity plus colorful layered cards; avoid a large ASCII-art hero that consumes working space. Selected cyan surfaces use Night ink, never paper text on cyan. Calculated design-token contrast is 6.22:1 or higher for all text/accent pairings on Night or Elevated ink; Warm paper on Night is 16.82:1 and Mist on Elevated ink is 7.99:1.

### Layout grammar

```text
✦ Crow · Inbox                         3 active · 2 filed
Fresh captures, sessions and boards in one place.

● Captures
╭──────────────────╮  ╭──────────────────╮
│ ▶ Card title     │  │ Another card     │
│ preview          │  │ preview          │
╰──────────────────╯  ╰──────────────────╯

[enter] Open  [n] New  [space] Commands  [?] Help
```

The exact glyphs may adapt to width, but selection must remain explicit in monochrome. Decorative borders must not increase fixed tile heights or break existing scroll calculations.

### Inspiration

The Charmbracelet Lip Gloss README and examples inform rounded borders, copied/inherited styles, adaptive downsampling, exact width measurement and layered composition. The design uses those techniques for hierarchy, not gradients or animation for their own sake.

## Test plan

- Add focused rendering tests before implementation and observe meaningful failures for the old presentation.
- Use model fixtures and temporary directories/workspace paths only. Test color and `NO_COLOR`, wide text, narrow widths and representative board/Inbox/detail/dialog/agent surfaces.
- Run `gofmt`, `go vet ./...`, `go test ./... -count=1`, targeted race tests where practical, and `go build ./...` from `tui/`.
- Drive the real binary in disposable PTYs at 120×30, 80×30 and 32×14 with color and monochrome output. Inspect Inbox, a standalone board, detail, palette/leader and one working surface; exercise navigation and confirm fixture Markdown is unchanged.

## Evidence and remaining work

- Baseline before implementation: `go test ./... -count=1` passed across the Go module on 2026-12-18.
- Integration red evidence: `go test ./cmd/crow -run '^TestMidnightAviary' -count=1 -v` failed both new real-PTY tours because the old frame had no `✦ Crow` identity; a focused rerun of the board tour failed for the same intended reason.
- Slice red/green evidence: the core tests failed on the missing wordmark, Cyan selection and symbols; the Inbox tests failed on missing section symbols; the leader test failed on its old header/border. Each slice passed its focused tests and `go test ./internal/ui -count=1` before integration.
- Integration review added a failing assertion against the temporary legacy-color selection chip, removed that chip and deliberately updated the old Prism assertion to the new Cyan focus surface. A new attention-marker test failed on Mango-on-Coral and passed after changing the icon to Night-on-Mango. Narrow PTY failures also drove a responsive leader header that keeps the full `Choose column` label and legacy path spacing at 32 columns.
- Final `go test ./... -count=1` passed across the module, including the existing real-PTY board/Inbox transfers, Inbox dashboard, leader and Neovim/session tests. `go test -race ./internal/ui -run 'Midnight' -count=1`, `go vet ./...`, `go build ./...`, `gofmt -l .` and `git diff --check` all passed.
- New real-PTY tours passed at 120×30, 80×30 and 32×14 with truecolor enabled. They exercised the colored board and Inbox, detail, palette, leader, resize/focus behavior, wide-character content and Inbox capture detail; the source board remained byte-for-byte unchanged. Model tests cover ANSI-free `NO_COLOR`, exact widths, friendly empty copy, high-contrast attention styling, pane symbols and the narrow leader.
- Design-token contrast was checked independently: text/accent pairings on Night or Elevated ink are at least 6.22:1; selected Night-on-Cyan is 12.13:1. The attention icon uses Night-on-Mango rather than low-contrast Mango-on-Coral.
- Remaining limits: this was verified with macOS ARM64 PTYs and fixture providers, not non-Apple terminal emulators or live providers. The native SwiftUI app and its Prism theme were intentionally untouched. No animation was added.

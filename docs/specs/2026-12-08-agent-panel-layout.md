# Feature: Agent panel sizing and Escape

Status: implemented 8 December 2026; native interactive measurement and Escape verification belong to the parent's integrated QA pass.

Date: 2026-12-08

Related: [Leader Key agent sessions](2026-12-02-leader-key-agent-sessions.md)

## Problem and outcome

The agent panel opens as a narrow column on wide windows. The draft and terminal need room to work, and the panel needs a predictable keyboard dismissal.

## Scope and constraints

Use the existing session, card and join models. Keep Markdown source writes behind explicit Save and the existing revision and lock checks. This contract supersedes the related session spec where behavior differs.

## Behavior and acceptance criteria

- Center the panel in the current Crow window's content area, below native chrome. Its outer bounds are 95% of the available width and 95% of the available height, measured before internal padding. Recompute on live resize. Remove the fixed maximum width.
- Keep the draft, terminal, Close and Save reachable at 1280×800 and 800×600 as well as on wide windows. Use Prism styling and keep reduced-motion behavior. Content overflow stays within the panel.
- With the panel open and focus on its background or a non-editing control, Escape dismisses it via the Close button's action and returns focus to the originating board/card. A nested menu handles its own Escape first.
- With keyboard focus in the terminal or any text input, including the Markdown editor, Escape remains with that input. Clicking the panel background gives the user a way to leave input focus. The Close button works regardless of prior focus.
- Dismissal preserves the draft, joined items and conversation state. A live process keeps running. Board shortcuts must not fire on the same Escape event.

## Design and decisions

The native Prism design handoff was retired with the native app ([ADR 032](../adr/032-retire-native-macos-app.md)); preserve the existing terminal-appropriate Prism styling in the Go implementation for visual changes. Verify existing persisted workspaces with fixture copies.

## Test plan

Measure panel bounds on native resize, then exercise Escape on the background, editor, terminal and menus. Reopen and check draft contents and the same live conversation. Use the existing panel and window event routing as starting points.

Start test-first and record the observed failure before implementing. Use disposable Markdown files and an isolated `CROW_WORKSPACE_PATH` and staging directory for every native scenario.

## Evidence and remaining work

Implementation and evidence are recorded below; native verification remains with the parent's integrated QA.

## Implementation and evidence

### Red

[`Tests/CrowCoreTests/AgentPanelLayoutTests.swift`](../../Tests/CrowCoreTests/AgentPanelLayoutTests.swift)
was written before the implementation. `swift test` failed to compile with
`cannot find 'AgentPanelLayout' in scope`, recording the missing geometry and Escape policy.

### Green

- [`Sources/CrowCore/AgentPanelLayout.swift`](../../Sources/CrowCore/AgentPanelLayout.swift) measures
  the panel at 95% of the supplied content size, reports editor/terminal widths and pane height,
  and defines the Escape policy: background and non-editing controls dismiss; text inputs, the
  terminal and nested menu tracking pass the event through.
- [`Sources/CrowApp/AgentSessionPanel.swift`](../../Sources/CrowApp/AgentSessionPanel.swift) no
  longer has a fixed maximum width or an outer 24-point inset. It fills the 95% frame, keeps its
  16-point internal padding, clips content to the panel, scrolls the joined chips horizontally and
  turns a background click into an explicit way to leave input focus. The Escape keyboard shortcut
  was removed from the Close button; Close still calls the manager's close action.
- [`Sources/CrowApp/CrowApp.swift`](../../Sources/CrowApp/CrowApp.swift) presents the panel inside a
  `GeometryReader`, so the 95% frame is recomputed on every live resize. `BoardKeyboard` now
  classifies the first responder while the panel is open: Escape from a text field or the terminal
  is passed through, Escape from anywhere else posts one close notification and consumes the event,
  so no board shortcut sees the same Escape. Closing through either path restores board/card focus.

### Commands and results

- `swift test --filter AgentPanelLayoutTests` — 7 tests, 0 failures.
- `swift test` — 228 tests, 0 failures.
- `scripts/build-app.sh` — produced `build/Crow.app`.

### Not verified in this worktree

Native interactive measurement at 1280×800, 800×600 and a wide window, live window resizing,
Escape from the background, editor, terminal and nested menus, background-click focus release and
focus return were not exercised here. The parent's integrated native QA owns those checks. The
evidence above is model-level policy plus a passing release build, not proof of interactive
behavior.


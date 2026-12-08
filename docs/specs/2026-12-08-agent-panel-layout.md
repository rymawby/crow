# Feature: Agent panel sizing and Escape

Status: draft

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

Reuse the [Prism handoff](../../exports/crow-macos-design/README.md) for visual changes. Verify existing persisted workspaces with fixture copies.

## Test plan

Measure panel bounds on native resize, then exercise Escape on the background, editor, terminal and menus. Reopen and check draft contents and the same live conversation. Use the existing panel and window event routing as starting points.

Start test-first and record the observed failure before implementing. Use disposable Markdown files and an isolated `CROW_WORKSPACE_PATH` and staging directory for every native scenario.

## Evidence and remaining work

Acceptance criteria are specified. Implementation and verification are pending.

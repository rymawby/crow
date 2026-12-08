# Feature: Insert joined prompts and expand the card title

Status: draft

Date: 2026-12-08

Related: [Leader Key agent sessions](2026-12-02-leader-key-agent-sessions.md)

## Problem and outcome

Insert joined prompts can leave the provider composer unchanged. A reusable spec-writing prompt also needs the selected card title substituted for its {title} placeholder.

## Scope and constraints

Use the existing session, card and join models. Keep Markdown source writes behind explicit Save and the existing revision and lock checks. This contract supersedes the related session spec where behavior differs.

## Behavior and acceptance criteria

- Resolve the exact case-sensitive token `{title}` to the joined card’s displayed title at composition time. Use the same title as Crow’s agent panel for that target, including a plain task title or the resolved linked-note title. Replace every occurrence in one pass. Preserve whitespace, line breaks and all other template text. An unrelated brace expression is literal. The Markdown template file and stored join snapshot stay verbatim.
- Given a card titled **Credit Card Categorisation** and the supplied prompt beginning “You are an expert spec writer. I want to create a spec for a new feature: {title}.”, the composer displays “You are an expert spec writer. I want to create a spec for a new feature: Credit Card Categorisation.” followed by the remaining authored paragraphs or text. Exercise the full supplied shape with a synthetic Markdown fixture.
- For both automatic prefill and **Insert joined prompts**, deliver the same expanded ordered text to the real provider composer as an editable unsent draft. The button works with existing composer text, preserving it and inserting the batch at the composer cursor. Repeated clicks must not repeat the same already inserted join IDs, while explicitly joined duplicates remain distinct.
- Enable insertion when the current provider process can accept composer input and pending prompts are available. During startup, a run or an exited session, communicate why insertion is unavailable. If insertion cannot be delivered, keep the joins and offer a retry after recovery. Report readiness only when the text was delivered to the composer. Never submit the prompt via insertion.
- Sending consumes only the IDs included in the successfully submitted batch. Closing without sending, process failure or abandoned insertion preserves pending joins. Newly joined items stay pending. Keep file references read-only and avoid writes to template or note.
- Apply the same title expansion when composing a T3 draft from joined prompts. Recheck the existing 8,000 UTF-16-unit limit on the expanded payload, and keep existing consumption/restore behavior.

## Design and decisions

Reuse the [Prism handoff](../../exports/crow-macos-design/README.md) for visual changes. Verify existing persisted workspaces with fixture copies.

## Test plan

Start with failing tests for template expansion, title resolution, ordered identities and readiness/failure handling. Test multiline content, repeated tokens, Unicode and braces in title and unrelated expressions. Native Codex verification must show automatic prefill and button insertion (empty and populated composer), editable unsent text, then explicit submission and exact join consumption. Exercise other available supported providers and verify T3 composition with synthetic data.

Start test-first and record the observed failure before implementing. Use disposable Markdown files and an isolated `CROW_WORKSPACE_PATH` and staging directory for every native scenario.

## Evidence and remaining work

Acceptance criteria are specified. Implementation and verification are pending.

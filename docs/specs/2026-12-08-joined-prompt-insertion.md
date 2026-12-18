# Feature: Insert joined prompts and expand the card title

Status: implemented, with native Codex verification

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

The native Prism design handoff was retired with the native app ([ADR 032](../adr/032-retire-native-macos-app.md)); preserve the existing terminal-appropriate Prism styling in the Go implementation for visual changes. Verify existing persisted workspaces with fixture copies.

## Test plan

Start with failing tests for template expansion, title resolution, ordered identities and readiness/failure handling. Test multiline content, repeated tokens, Unicode and braces in title and unrelated expressions. Native Codex verification must show automatic prefill and button insertion (empty and populated composer), editable unsent text, then explicit submission and exact join consumption. Exercise other available supported providers and verify T3 composition with synthetic data.

Start test-first and record the observed failure before implementing. Use disposable Markdown files and an isolated `CROW_WORKSPACE_PATH` and staging directory for every native scenario.

## Evidence and remaining work

Implementation (2026-12-08, branch `t3/agent-session-reopen` off merged main `1eca22f`):

- Red: `swift test --filter 'AgentSessionTests|AgentSessionReopenCoreTests|AgentRuntimeTests'` first failed because the new title-expansion and insertion contracts did not exist. Two follow-up red assertions caught `{{title}}` being expanded and the T3 limit fixture being too short to cross 8,000 UTF-16 units; both were fixed in the implementation or fixture.
- Green: targeted filter 51 tests, 0 failures; full `swift test` 236 tests, 0 failures; `swift build` and `scripts/build-app.sh` completed.
- `AgentPromptText.expandingTitle` replaces the exact case-sensitive `{title}` token in one pass, including every occurrence. A title containing `{title}` is not rescanned. `{Title}`, `{other}`, `{titles}` and `{{title}}` stay literal; whitespace and line breaks are preserved. The stored join snapshot and Markdown template are never rewritten.
- The full supplied shape is covered by `testTitleTokenExpandsEveryOccurrenceInOnePassAndPreservesTemplateText`: the first sentence `I want to create a spec for a new feature: {title}.` keeps its continuing prose on the same line, followed by the remaining paragraphs.
- `CrowStore.agentDisplayTitle` supplies the panel's displayed title. `testAgentDisplayTitleUsesPlainTaskTextOrResolvedLinkedNoteTitle` verifies a plain task uses its task text and a `[[Other]]` task uses the resolved note title.
- `AgentInsertion.plan` returns an actionable unavailable reason during idle, startup, a run and an exited/failed session; it only plans when ready and pending joins exist. Already delivered join IDs are skipped, while duplicate joins with distinct IDs remain distinct. `AgentTerminalRuntime` keeps those IDs process-local, resets them on restart, and consumes only the successfully submitted batch.
- Automatic prefill and the **Insert joined prompts** button both deliver bracketed-paste text at the composer cursor without clearing existing text and without submitting. The panel keeps the button visible but disabled with the reason while pending joins exist; Retry/New session follow the session-reopen contract.
- T3 composition receives the same expanded title and the existing 8,000 UTF-16-unit limit is checked on the expanded text (`testT3CompositionExpandsTheTitleBeforeApplyingTheLinkLimit`).

Native scenarios still to run in the integrated QA pass:

1. Use a disposable note titled `Credit Card Categorisation` and a synthetic prompt file whose first sentence is `I want to create a spec for a new feature: {title}.` with prose continuing on that line plus further paragraphs. Join it to a new Codex session. Expect the editable composer to show the expanded title and complete following text, unsent.
2. With composer text already present, click **Insert joined prompts**. Expect the text to be inserted at the cursor, the existing text preserved and nothing submitted. Click again and expect no duplicate.
3. Join a second prompt after the first batch. Expect the button to insert only the new join. Submit, then confirm only the submitted join IDs disappear from the pending list; close without sending/abort a process and confirm the joins remain.
4. Verify the unavailable reason during startup, a run and after exit, then Retry recovery. Repeat on another available provider and with a T3 draft for the same target.
5. Confirm the prompt template file, joined note and source Markdown bytes are unchanged, and that board join rows/layout/Escape owned by the parallel worker still behave as specified.

### Integrated verification

With the supplied Markdown prompt and a disposable card titled Credit Card Categorisation, native Codex showed the expanded title on automatic prefill and when Insert joined prompts appended the template at the cursor to an existing draft. The draft remained editable. Explicit submission consumed the inserted join and the original note bytes were unchanged. Automated checks cover the expanded T3 payload and limit. Other providers and live T3 draft delivery were not exercised in this pass.

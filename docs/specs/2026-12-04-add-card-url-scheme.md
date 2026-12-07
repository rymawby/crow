# Feature: Add a card through a Crow URL

Status: implemented for URL delivery, Inbox persistence and automation dispatch; visual composer verification is blocked by the current non-interactive WindowServer session

Date: 2026-12-04

Related: [Inbox](2026-12-04-inbox.md), [column automations](2026-12-04-column-automations.md), [Linkage integration](2026-12-04-linkage-integration.md), and [New Card](2026-12-03-add-kanban-card.md).

## Problem and outcome

AI agents and launchers such as Alfred can capture cards in Crow. A complete, valid request saves without a dialog and can trigger matching enabled Inbox rules, including when opened from a webpage. No caller registration or per-card approval is required. An incomplete request opens New Card with the submitted values retained and only the missing information requested.

## Scope and constraints

- Every accepted add-card URL lands in Inbox. This supersedes the initial board and column routing proposal. Reject board and column parameters with a diagnostic.
- Support caller-supplied `origin` for attribution. Treat it as a self-reported label, independent of any permission to write or run an automation.
- File location refers to a Linkage reference to an existing target. Preserve the reference. Opening, reading, or granting access to the target is a separate operation.
- A resolvable Linkage reference can supply the title when omitted. Title-only capture is supported. Callers may explicitly request a new Markdown note. New notes use Crow's configured capture folder. If no folder is configured, ask the user to choose one before committing. Store the supplied Linkage reference as a Markdown link on the card. Keep the newly created note empty.
- Reuse Crow's authorization, revision and lock checks for any Markdown writes. Never overwrite an existing note.

## Behavior and acceptance criteria

- Given a complete, valid request, Crow persists it in Inbox without a composer.
- Given a resolvable Linkage reference without a title or a valid title without a link, Crow can create the Inbox card silently. An explicit request for a new Markdown note uses the same completeness rule plus the note creation prerequisites.
- Given a well-formed but unavailable Linkage reference and a supplied title, save the card with the original link and show its unavailable state. If no title can be derived and none was supplied, prompt for a title while preserving the link.
- Given missing required input, Crow retains all valid supplied values. Cancellation before commit leaves Inbox and files untouched.
- An optional caller-supplied request ID makes capture idempotent. Repeating the same ID and payload after a successful capture resolves to the existing capture and creates neither another card nor another Inbox Added event. Requests without an ID are independent, even when their URLs are identical. Persist the successful request association across relaunch. IDs are case-sensitive opaque strings scoped to the workspace. Reject reuse with a different decoded payload. Retain the association after filing or deletion and report the original capture as filed or removed on a late retry. Reserve an ID during confirmation and commit to prevent concurrent duplicates, and release the reservation on cancellation or a fully rolled-back failure.
- Attribution persists with the accepted Inbox card. An arbitrary origin string never confers authority.
- Dispatch any eligible Inbox automation only after the Inbox commit succeeds, through the [column automation contract](2026-12-04-column-automations.md).

## Design and decisions

```mermaid
flowchart TD
    URL["Agent or Alfred opens Crow URL"] --> Parse["Validate URL and resolve prerequisites"]
    Parse -->|Complete and valid| Save["Persist Inbox card"]
    Parse -->|Missing input| Ask["Ask for missing fields"]
    Ask -->|Create Card| Save
    Ask -->|Cancel| Close["Close without saving"]
    Parse -->|Blocked or malformed| Feedback["Explain issue"]
    Save -->|Succeeded| Rules["Evaluate enabled Inbox rules"]
    Save -->|Failed| Feedback
```

### URL contract

Use `crow://add-card` with optional `title`, `origin`, `link`, `newMarkdown` and `requestId` query parameters. Encode values as UTF-8 percent-encoded query components. Decode once, treat literal plus as plus, and encode the entire nested Linkage URL as the value of `link`. Reject unknown or repeated parameters, fragments, malformed escapes, and values of `newMarkdown` other than `true` and `false`. Omission defaults to false. Trim title and origin and treat whitespace-only values as missing. An explicit title wins over Linkage metadata. Accept Linkage `open` references for supported Linkage target types. Validate the reference without opening its target. Keep invalid-link diagnostics distinct from valid unavailable targets. There is no body parameter.

```text
crow://add-card?title=Follow%20up&origin=Alfred&requestId=alfred-001
crow://add-card?link=linkage%3A%2F%2Fopen%3Fid%3D53BAE4F1-3F1A-446A-85B3-865CB83DA928
```

On silent success, keep the current selection and draft. On cold launch, process after workspace restore. If interactive completion is needed while another editor or sheet has focus, queue it until that interaction ends and never dismiss an existing draft. Expose failures via actionable Crow feedback without logging raw URL content. Use the existing collision and partial-save recovery rules for explicitly created notes.

Use the existing [capture composer](2026-12-03-add-kanban-card.md#capture-interaction). Proposed example for a request missing a title:

```text
New Card · Inbox
Origin   Alfred
Title    [                                ]
                      [Cancel] [Create Card]
```

## Test plan

Observe failing behavior tests before implementation. Exercise URL decoding with nested Linkage URLs, missing and invalid fields, authorization, cancellation, repeat delivery before and after relaunch, persistence failures, and actual macOS URL delivery on cold and warm launch. Use a disposable workspace and fixture files.

## Evidence and remaining work

### Test-first evidence (2026-12-06)

- The capture, Linkage and automation suites were written with this implementation; no initial behavior-red claim is made. Subsequent runs exposed two real defects before green: a first script launch was skipped because the restored script-revision baseline was empty, and `/var` versus `/private/var` paths prevented an external script edit from matching its rule and pausing it. Both were reproduced by failing tests and then fixed with baseline establishment and canonical path comparison.
- Green: `swift test` executed 214 tests with 0 failures. Capture tests cover nested Linkage URL decoding, literal plus handling, unknown/repeated/fragment/routing rejection, whitespace titles, valid-unavailable links, request-id idempotency across workspace round trips, payload mismatch, cancellation, deferred interactive completion behind an active edit, and filed/removed late retries. Store tests cover one persisted capture across retries and relaunch, missing-title composer behavior, one empty note for `newMarkdown`, workspace filing, board filing, and post-commit automation.
- Native delivery used `build/Crow.app` with an isolated `CROW_WORKSPACE_PATH` and disposable capture/board fixtures. `open -a … 'crow://add-card?…'` delivered on a warm launch and after terminating/relaunching the app; repeating `requestId=native-001` left exactly one Inbox item. `Native%20capture` decoded to a space, while a literal `+` remained `+`. The captured item was filed to Backlog through the native menu action, producing one workspace membership, a backing Markdown note, and a `workflow:backlog` automation script event.
- Blocked: this automation session reports zero Crow windows to System Events and screenshots are black, so the Inbox screen, the interactive New Card composer, the Space rerun menu, VoiceOver, and normal/smaller layout could not be visually exercised. URL delivery, persistence, filing and menu-driven automation were exercised through the real app process; the interactive presentation remains a verification gap.

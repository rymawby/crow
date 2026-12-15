# Feature: Alfred capture for Crow

Status: implemented for the workflow source, tracked importable archive, staged text/URL/file capture and durable attachments; live Alfred import and native visual checks remain outstanding

Date: 2026-12-11

Related: [URL capture](2026-12-04-add-card-url-scheme.md), [Inbox](2026-12-04-inbox.md), [Linkage](2026-12-04-linkage-integration.md), [ADR 010](../adr/010-url-capture-inbox-automations.md), [ADR 011](../adr/011-alfred-capture-and-attachments.md).

## Problem and outcome

Capture ideas and selected material quickly from Alfred into Crow Inbox, including selected images, with useful options and clear feedback. The installable workflow and Crow changes form one feature; delivering a workflow that silently drops image content does not satisfy it.

## Scope and constraints

- Support Alfred Powerpack keyword and Universal Actions, including selected text, URLs, images and other files where safely supported. Package an installable workflow with source, build instructions and usage documentation.
- Preserve existing capture URLs and Inbox data. All captures land in Inbox; do not introduce board routing. Retain request ID idempotency, automation ordering, workspace isolation and existing file safety rules.
- Images must remain usable after capture and relaunch. Define and document whether a durable copy or authorized reference is used, with a visible way to access it in Inbox and after filing. Never delete or modify the original. Handle multiple files explicitly, without losing any silently. Avoid arbitrary remote downloads or uploading private material.
- A URL or filesystem path is not itself file authorization. Validate incoming requests and do not permit arbitrary file reading, unintended overwrites, or unsafely bypass security-scoped access. Use an explicit user-mediated grant or another defensible authorized transfer mechanism. Avoid secrets or image bytes in URLs, shell interpolation and logs.
- Diagnose the reported multiple-Crow-instance URL delivery issue, respecting separate debug/test workspaces; do not disturb a running user session. Complete titled captures should be silent, preserve current selection and drafts, and deliver to the intended running app when feasible. Document any platform limitation and provide actionable setup.

## Behavior and acceptance criteria

- A keyword captures an entered title; useful discoverable options expose origin, new Markdown note, request ID, and Linkage reference without forcing the user to memorize encoding. Empty input opens or guides completion. Defaults are documented.
- A Universal Action on text creates a meaningful capture preserving the selected content; on a URL preserves the actual URL; on an image retains an accessible image; on files preserves accessible references or explicitly reports unsupported selections. Design a compatible extension to Crow's capture contract as needed; do not misrepresent a title as preserved content.
- Support multiple selected files in a documented predictable manner, with per-item failure feedback and no unintended duplicates. Name and test options exposed by the finished workflow, including cancellation and invalid/missing input. Avoid speculative controls unsupported by Alfred.
- An image capture survives relaunch and filing, is accessible from Crow, and original files remain unchanged. Missing files, denied access, duplicate names and partial failure produce actionable feedback without a false success. Safe rollback or recovery is documented.
- Complete requests commit once before automation dispatch; idempotent retries do not duplicate cards or attachments. Existing captures and Linkage URLs continue to work. Interactive requests do not dismiss an existing draft.
- Document installation, Alfred Powerpack requirements, invocation examples, supported formats, configuration, privacy and how to verify capture. Do not install into the live Alfred configuration without explicit authorization.

## Design and decisions

Use Alfred's Universal Action and File Action triggers. The workflow source lives in `alfred/CrowCapture`; `scripts/build-alfred-workflow.sh` writes the tracked importable archive `alfred/Crow Capture.alfredworkflow`.

### Capture contract

`crow://add-card` gains `body` (selected text), `url` (HTTP(S) only, distinct from a Linkage `link`) and `staged` (an opaque UUID hand-off). A staged URL cannot be combined with other parameters. The manifest at `Capture Staging/<uuid>/capture.json` holds the title, body, web/Linkage reference and single-component file names. Text and files never appear in the URL, shell arguments or logs.

Crow validates the token, staging root, manifest version, regular/non-symlink files, single-component names, duplicates, missing files, 20-file/50-MB-per-file/200-MB-total limits and 1-MB text. A staged capture unavailable at commit produces an actionable error and no Inbox row.

### Durable attachments

Files are copied into `Capture Attachments/<batch>/<name>` with size and SHA-256 verification. One multi-file selection is one Inbox card with one attachment per file; duplicate display names keep distinct paths. An all-or-nothing batch prevents a partial success. Inbox rows show the text, web origin and each attachment with Open/Reveal; filed history retains them. Filing writes attachment Markdown references into a new or still-empty note and never overwrites later edits. The original selected file remains untouched.

### Idempotency and silence

The canonical payload now includes body, source URL and attachment name/size/digest when present. Requests that do not use the new fields keep the old payload exactly, so existing request IDs still resolve. A repeated request with different content/files is rejected. Crow also stores a staged-token receipt in workspace JSON, so redelivering the same `staged` URL after its manifest is removed resolves the existing, filed or removed capture instead of failing or duplicating it. Complete captures stay silent and preserve the current draft; only errors notify.

### Multiple Crow instances

macOS LaunchServices delivers a custom URL to one registered app instance, not by frontmost window or workspace. A second debug instance with the same bundle identifier/scheme can capture into its isolated workspace. `CROW_DISABLE_CAPTURE_URL=1` makes such an instance ignore `crow://` delivery. The workflow does not install into live Alfred.

## Test plan

- Red tests first: legacy URL compatibility, body/URL preservation, staged parsing, traversal/symlink/missing/oversize rejection, duplicate names, multi-file all-or-nothing, idempotency/mismatch, denied access, durable copy, relaunch, filing, rollback and unrelated-file preservation.
- Use only disposable fixture files and temporary isolated `CROW_WORKSPACE_PATH`; never target real notes or the user's live workspace. Validate workflow plist, packaging and script permissions.
- Exercise real Alfred entry points and Crow native capture/filing with temporary fixtures when available; check warm/cold delivery and no extra window/process, keyboard use and smaller native layout. Record exact blocked interactive checks separately from automated evidence. Do not disrupt live user applications.

## Evidence and remaining work

### Test-first evidence (2026-12-11)

- New behavior tests were added before the implementation in `CaptureStagingTests` and `AlfredCaptureStoreTests`. The first run failed to compile because `CaptureStagingManifest`, staged parsing and the attachment model did not exist. After implementation, two real failures remained and were fixed: `notePath` was not updated on filing, and the canonical payload had an unintended trailing separator when no attachments were present.
- Green: `swift test` executed 283 tests with 0 failures. Coverage includes legacy canonical payloads, body/URL preservation and validation, exclusive staged tokens, manifest hashing, traversal/symlink/missing-file rejection, duplicate display names, multi-file one-card capture, staging cleanup, relaunch persistence, request-id mismatch, all-or-nothing partial failure with no attachment store left behind, original-file preservation, filing image/text captures and attachment Markdown links.
- Workflow checks: `scripts/build-alfred-workflow.sh` runs `plutil -lint`, executes both JXA entry points, and writes the tracked `alfred/Crow Capture.alfredworkflow` archive with `info.plist` at the archive root. `AlfredWorkflowTests` also validates the plist object types, every connection source/destination UID, executable script permissions, and that the checked-in archive exists and matches the current workflow source bytes. Dry-run invocations verified text, HTTP URL, Linkage and multi-file manifest output, including duplicate basenames. The archive has six entries at the root (plist, icon, README, and two scripts plus the scripts directory).
- 2026-12-15 tracked archive: `testTrackedWorkflowArchiveMatchesSource` was added first and failed because `alfred/Crow Capture.alfredworkflow` was missing. After pointing `scripts/build-alfred-workflow.sh` at that tracked path, rebuilding it, and including the workflow's `CROW_CAPTURE_CLI` configuration in `info.plist` and README, `swift test --filter AlfredWorkflowTests` passed 2/2 tests (archive entries and byte equality against the current source).
- Blocked: the workflow was not imported into Alfred in this session, so the keyword/Universal/File triggers were not exercised in Alfred, and `open crow://…` was not sent to a live Crow. Alfred preferences and running Crow instances were left untouched. Native Inbox rows with image thumbnails/Open/Reveal, warm/cold delivery, window activation behavior and smaller native layout remain unverified. Tests exercise the same `receiveIncomingURL`/store path with isolated workspaces instead. Multiple-instance delivery was diagnosed from LaunchServices behavior and documented; no live second-instance experiment was run.

### Safe recovery

A failed staging validation or attachment import leaves the Inbox unchanged and reports the failing item. The staged token directory is kept for retry on import failure and removed after a successful commit; abandoned directories remain until manually removed. A successful workspace write is the single commit point; a failed write restores the previous workspace and removes the new attachment batch.

# 011 — Alfred capture, staged text and durable attachments

Status: accepted; recorded 2026-12-11.

## Context

[The Alfred capture feature spec](../specs/2026-12-11-alfred-capture.md) adds Powerpack keyword and Universal/File Actions for titles, selected text, URLs, images and other files. The existing `crow://add-card` contract had no body, web URL or file parameter, and a filesystem path is not authorization to read a file. Alfred also runs in a separate process, so passing image bytes or security-scoped bookmarks through a URL would expose content, bloat command lines and risk arbitrary reads.

## Decision

- Keep `crow://add-card` as the only capture entry point. Add optional `body` (UTF-8 text) and `url` (valid HTTP(S) only) parameters for direct callers. They remain distinct from the Linkage `link` parameter; a request cannot combine a web URL and a Linkage reference.
- Add `staged=<uuid>` for selected text and files. The URL contains only an opaque UUID. Alfred writes `capture.json` plus single-component file names into Crow's app-owned staging folder (`~/Library/Application Support/Crow/Capture Staging` by default, beside the workspace under `CROW_WORKSPACE_PATH`, or `CROW_CAPTURE_STAGING_PATH`).
- Crow validates the token, resolves the staging root, rejects symlinks, traversal, duplicate or unsafe names, missing files, unsupported manifest versions and files over 50 MB (200 MB total, 20 files). The manifest is never trusted as authorization to read an arbitrary path: every file must be a regular file inside the token directory.
- On capture, Crow copies staged files into a durable attachment store (`.../Capture Attachments/<batch>/<name>`, `CROW_CAPTURE_ATTACHMENTS_PATH` override), verifies size and SHA-256, and stores `InboxAttachment` metadata in workspace JSON. The staged token directory is deleted after commit. A failed copy removes the batch and commits no Inbox row or request association, so partial failure cannot look like success. The original selected file is copied, never modified or deleted.
- One multi-file selection becomes one Inbox card with one attachment per file. Duplicate display names keep distinct durable paths. Filing a workspace capture writes the body, source URL/Linkage link and attachment links into the backing note; only a still-empty `newMarkdown` note is filled at filing time, so later user edits are preserved. Inbox history keeps attachments accessible after filing.
- `requestId` remains a workspace-scoped idempotency key. Its canonical payload now includes body, source URL and attachment name/size/digest when those are present; the old four-field payload is unchanged for requests that do not use the new fields, so existing capture IDs still resolve. Reusing an id with different content or files is rejected. Workspace JSON also keeps a staged-token receipt so a redelivered `staged` URL resolves the existing/filed/removed capture after the manifest is gone.
- Capture URLs stay silent on complete success and preserve the current selection and draft. `CROW_DISABLE_CAPTURE_URL=1` makes a debug/test instance ignore `crow://` delivery so it cannot capture into an isolated workspace by accident.

## Consequences

Image and file content never appears in a URL, shell argument or log. A captured image survives relaunch and filing through the durable copy; the original file remains independent. Staging is a single-use, same-user hand-off, not a security boundary against another process running as the same user. It prevents arbitrary file reads by confinement and validation, not by cryptographic authorization.

macOS LaunchServices delivers a custom URL to one registered Crow instance; it does not choose by frontmost window or workspace. A second debug instance built from the same bundle identifier and `crow` scheme can therefore receive a capture intended for the user's instance. Use `CROW_DISABLE_CAPTURE_URL=1` for test instances, do not run a second instance that registers `crow://` during normal use, and verify the staging/attachment paths in diagnostics. The workflow is not installed into live Alfred by this repository.

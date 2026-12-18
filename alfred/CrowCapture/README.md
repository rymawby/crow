# Crow Capture (Alfred workflow)

`Crow Capture` sends titles, selected text, URLs, images and other files to Crow's Inbox. It is an Alfred 5 workflow source directory; the repository does not install it into live Alfred.

## Build and install

The built importable archive is checked into the repository at `alfred/Crow Capture.alfredworkflow`. Open that file in Alfred to import it. Requires macOS 13+, Alfred 5 with the Powerpack, and the Crow portable CLI configured as below. The repository no longer ships a macOS `crow://` URL handler, so use `CROW_CAPTURE_CLI` rather than relying on URL registration.

After editing the workflow source, rebuild the tracked archive from the repository root:

```sh
scripts/build-alfred-workflow.sh
```

This validates `info.plist`, executes the two JavaScript entry points as syntax/runtime smoke checks, and rewrites `alfred/Crow Capture.alfredworkflow` with `info.plist` at the archive root. Commit the refreshed `.alfredworkflow` with the source changes.

## Entry points

| Entry point | What it does |
| --- | --- |
| Keyword `crow` | Type a title. Choose **Capture “…”** or **Capture as new Markdown note**. Empty input shows guidance. A `http(s)://` query offers **Capture URL** or a literal title; a `linkage://` query offers **Capture Linkage reference**. |
| Universal Action **Capture in Crow** for text/URLs | Stages the selected text, or preserves a selected URL as the card's web origin. |
| File Action **Capture in Crow** for files | Stages one or more files. One selection becomes one Inbox card with one durable attachment per file. |

Defaults: origin `Alfred`, request ID a fresh UUID, no new Markdown note, no board routing. The request ID is shown in keyword row subtitles and is scoped to the Crow workspace.

## Configuration

- **Capture origin** is stored with each card.
- **Staging folder** must match Crow's `CROW_CAPTURE_STAGING`. Leave it empty for `~/Library/Application Support/Crow/Capture Staging`.
- **Crow terminal executable** in **Configure Workflow…** sets the `CROW_CAPTURE_CLI` variable. Set it to Crow's portable binary (for example `/usr/local/bin/crow` or `~/bin/crow`); the workflow then runs `crow capture-url` directly instead of `open crow://…`. This is the supported Go-only path and needs no URL registration. When unset, the legacy `crow://` URL is still produced, but it only works if you explicitly install/configure a third-party URL handler; the bundled macOS handler and menu-bar agent were removed with [ADR 033](../../docs/adr/033-retire-native-macos-app.md).

The workflow never runs remote downloads, uploads, or arbitrary path reads. It copies selected files into the staging folder; Crow validates and copies them again into its durable attachment store. Selected text and files are written to `capture.json`, not embedded in the URL. The original selected file is never modified or deleted.

## Privacy and limits

- Text is limited to 1 MB; files to 20 per capture, 50 MB each, 200 MB total. Folders, missing files, symlinks and unreadable selections fail with a notification and commit nothing.
- Complete captures are silent. Errors are printed for Alfred's Post Notification output.
- The staging directory is app-owned and single-use. Crow removes the token directory after a successful commit. Abandoned token directories remain until manually removed.
- `CROW_CAPTURE_DRY_RUN=1` prints the `crow://` URL instead of opening Crow; used by the build smoke check and manual verification.
- Without `CROW_CAPTURE_CLI`, captures need a user-supplied `crow://` URL handler; Crow no longer installs one.

## Verification

```sh
scripts/build-alfred-workflow.sh
plutil -lint alfred/CrowCapture/info.plist
CROW_CAPTURE_DRY_RUN=1 CROW_CAPTURE_STAGING=/tmp/crow-staging \
  /usr/bin/osascript -l JavaScript alfred/CrowCapture/scripts/run.js "Selected text"
```

The second command should print one `crow://add-card?staged=…` URL and leave `capture.json` under the staged folder. With `CROW_CAPTURE_CLI` pointed at a temporary fixture executable, the workflow should invoke `capture-url` with that staged URL; use only disposable staging/workspace paths. Real Alfred imports and any third-party `crow://` delivery must be checked interactively; see the repository spec for the current verification limits.

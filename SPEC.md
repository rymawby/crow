# Crow — product and workspace specification

Status: implementation specification, 28 November 2026, extended by section 14 on 1 December 2026. Section 14 supersedes conflicting exclusions for explicitly opened Obsidian Kanban boards. Approved visual direction: **Prism + A · Sentinel**. The native macOS Swift/AppKit app, Xcode project, native tests and the remaining Swift/AppKit URL, Linkage menu-bar/hotkey and bookmark helpers were retired on 2026-12-18; the Go terminal app under `tui/` is the maintained front end on macOS and Linux. Sections describing native UI implementation remain product history and are superseded by the [retirement feature spec](docs/specs/2026-12-18-retire-native-macos-app.md), [ADR 033](docs/adr/033-retire-native-macos-app.md) and the terminal feature specs.

## 1. Product and v1 outcome

Crow is a distinctive, keyboard-first Mac app for managing work stored as Markdown files on the user's system. Each card represents one Markdown file. Users add multiple files, see them together in one Kanban board, switch between useful views, and focus a card to read or edit its underlying Markdown.

The interface should feel fast, calm and native while retaining a striking identity. Prism's blue environment, readable glass cards, deliberate source/project cues and Sentinel crow silhouette are the approved starting point.

**Combining files into a board means aggregating their cards in the interface. It does not concatenate files, rewrite their contents or create a merged Markdown document.** Selected files remain independent sources of truth.

### V1 scope

- Terminal front end on macOS and Linux (the original native Swift/AppKit front end was retired on 2026-12-18; see the amendment below).
- Select multiple local `.md` files and maintain a persistent workspace containing them.
- One unified Kanban board: one file, one card, with deterministic title, preview, workflow status, source, project and tags.
- Full, Backlog, Triage and Work views, plus user-created saved filters.
- Horizontal board navigation, independently scrolling columns and keyboard-first card navigation.
- Focused card presentation with blurred board context and Markdown viewing/editing.
- Explicit local saves with dirty-draft handling and external-change conflict protection.
- Loading, empty, partial-error, missing-file, denied-access, locked and conflict states.
- A front-end lock model that can represent ownership by another system, with a development fixture for review.

Local file reading and saving are part of this front end; there is no hosted backend requirement. Editing is included because the product brief explicitly asks to modify the underlying Markdown. All source writes must be explicit user actions.

### Outside v1

- Slack API ingestion, authentication or fetching remote messages.
- AI execution, external-system orchestration, production lock/lease integrations or background agents.
- Physical merging of files, combined documents, or destructive content consolidation.
- Parsing checklist entries or Kanban headings into separate cards.
- Recursive vault discovery, folder watching as an import mechanism, or following every wiki link into another card.
- Cloud synchronization, collaboration, accounts, notifications and a light visual theme.
- Arbitrary workflow-column editing; v1 uses the fixed workflow below. Earlier design menus for adding/removing/reordering columns are future reference, not v1 requirements.

## 2. Existing work and precedence

The original design studies, macOS design export, native Swift package, Xcode project, native tests and the remaining Swift/AppKit URL, Linkage menu-bar/hotkey and bookmark helpers were retired on 2026-12-18. Their product semantics remain in effect as amended and implemented by the Go terminal app under `tui/`; see the [retirement feature spec](docs/specs/2026-12-18-retire-native-macos-app.md), [ADR 033](docs/adr/033-retire-native-macos-app.md) and the terminal feature specs. Historical feature specs and handoffs remain records of earlier work and evidence, not active build instructions.

This spec takes precedence for v1 scope and data semantics. In particular, earlier studies allow inline checklist-entry cards; **v1 instead maps each imported file to exactly one card**. Importing an Obsidian Kanban board file therefore makes one card representing that document. Its headings, duplicate Archive sections, checklist entries, links and embedded references remain document content.

Earlier HTML prototypes were visual studies and never implemented file operations or complete navigation. They are historical references, not proof of current behavior.

## 3. Platform and implementation shape

Target macOS 13 or later using SwiftUI, with AppKit where native text editing, file panels or window behavior require it. This is a proposed v1 platform baseline matching the supplied styling file, not evidence of an existing app architecture.

Use a system title bar, toolbar, traffic lights and menus. Do not recreate browser-style window chrome in the native app. Use security-scoped bookmarks for user-selected files when sandboxed; retain access only for the required lifetime. No analytics or network requests are necessary for v1.

Separate responsibilities:

1. File repository: selection, bookmarks, reading, observation, coordinated saves and revision tracking.
2. Document projection: parse display metadata and generate deterministic previews without modifying source text.
3. Workspace store: file references, stable card IDs, workflow placement, saved filters, ordering and view preferences.
4. UI state: active view, selection, focus, scroll positions, drafts, conflicts and lock presentation.
5. Native views: shell, sidebar, board, navigator, cards, detail, editor, filter builder and recovery dialogs.

Inject fixture repositories for previews and automated UI scenarios. The real app must use selected local files rather than bundled sample data.

## 4. Adding files and forming the board

### First launch

Show an empty workspace with one primary action: **Add Markdown files…** (`⌘O`). Explain that the files stay in their current locations and each becomes one card. Support multi-selection using the native file panel. Offer the same action in the File menu and toolbar after import.

Read UTF-8 Markdown off the main thread. Show a loading state immediately; populate successful cards as the batch completes. Reject directories and unsupported file types with a per-file explanation. A failed file must not prevent the rest of the selection from loading. Re-adding an existing file focuses its existing card rather than creating a duplicate.

Record a workspace-generated UUID for each imported file. Use resolved file identity/bookmark data to recognize repeated selection and retain identity across resolvable renames or moves; paths alone are not identity. Files with the same basename in different folders are distinct. For v1, adding a symlink resolves to the target; do not import its target again as a second card. Do not deduplicate different files merely because their contents match.

Restore the workspace on relaunch and resolve bookmarks. Missing or inaccessible files remain visible with a readable recovery state and Locate / Retry / Remove from board actions. Removing from the board never deletes the source file. Do not retain full source content as a long-term duplicate without a separate product decision.

### Fixed workflow for the aggregate workspace

The five columns below classify imported workspace files in the original aggregate board. The terminal app now starts in its column-free Inbox unless it opens or restores a standalone Kanban board. It keeps legacy workflow data for compatibility. Standalone boards fit as many readable columns as the terminal width allows. See the [terminal board amendment](docs/specs/2026-12-15-terminal-inbox-default-and-board-layout.md). Its Copy and Move actions choose a real column from a current, open or recent standalone Kanban board, as defined in the [Inbox transfer amendment](docs/specs/2026-12-15-inbox-kanban-transfers.md).

| Column | Meaning |
| --- | --- |
| Triage | Newly added work that has not been classified |
| Backlog | Work accepted for later |
| Work | Work currently being acted on |
| Done | Completed work |
| Archive | Work retained for reference |

New files default to Triage unless supported status metadata supplies another column. Read `status` values case-insensitively from `triage`, `backlog`, `work`, `done`, `archive`. An unknown value appears in Triage with a metadata warning; do not silently discard or replace the original value.

V1 stores manual column placement and ordering in workspace state, avoiding incidental rewrites of imported documents. A user placement override wins over imported status until explicitly reset with **Use file status**. Metadata changes still refresh previews, source, project and tags. Moving a card does not change its file's `status`; communicate this in the move action/help. Every move is available through a keyboard-accessible **Move to…** action. Drag-and-drop is optional polish, not the only way to move work.

Store manual order per workflow column, append newly classified cards and preserve relative order when filtering. A card moved between columns appends at the destination. Removing and re-adding a file starts a new workspace membership unless its record is restored via undo.

## 5. File-to-card metadata contract

Markdown is authoritative for content. Workspace state supplies presentation preferences and explicit workflow overrides. Parsing must preserve the original file text for editing; import must never normalize or rewrite it.

Support optional YAML front matter at the beginning of a file using an established safe parser, without executable/custom object tags. Treat unknown keys as opaque content. Supported display fields:

```markdown
---
title: Follow up on display rollout
status: backlog
project: PopScreen
source: slack
source_url: https://example.slack.com/archives/C123/p1234567890
tags: [launch, screens]
summary: Confirm launch dates and player readiness with Maya.
---

# Follow up on display rollout

Maya asked whether the new screens are ready for the next release.

- [ ] Confirm launch dates
- [ ] Check player readiness

#launch #screens
```

This URL is illustrative, not a configured Slack integration. All fields are optional.

| Card field | Resolution |
| --- | --- |
| Title | Non-empty string `title`, otherwise first non-empty level-one heading outside code, otherwise filename without extension |
| Preview | Non-empty string `summary`, otherwise first ordinary prose paragraph outside front matter/code/headings; deterministic plain-text excerpt, never AI-generated |
| Project | Non-empty string `project`; otherwise explicit “No project” in filters/detail |
| Source | Recognized `source` string (`markdown`, `slack`, `email`, `web`); default Markdown |
| Original link | Valid HTTP(S) `source_url`; display safely in detail and open only on user action |
| Tags | String-array `tags` plus standalone body hashtags outside fenced/inline code and link destinations; normalize a leading `#`, deduplicate case-insensitively, preserve first display spelling |
| Workflow | User placement override, otherwise supported `status`, otherwise Triage |
| Location | User-readable filename and parent location; reveal the actual target in detail |

For body hashtags, recognize whitespace/start-of-line followed by `#` and Unicode letters/digits/underscore/hyphen, optionally slash-separated. A heading marker followed by whitespace is not a tag; URL fragments and escaped hashtags are not tags. Do not infer project from arbitrary tags in v1; project tags may be mapped explicitly in a later version.

Do not infer Slack solely because body text mentions it. Unknown source values keep their label with a generic document icon. Invalid field types or malformed front matter produce an unobtrusive metadata warning and best-effort body/filename fallback; the full raw Markdown remains available and editable. V1 front matter reads flat scalar fields and a tags array, not nested integration configuration.

Clamp preview to three lines on board cards; reveal full content on focus. Long titles wrap up to three lines with a visible continuation affordance and full accessible title. An empty file uses its filename and an empty-content state, not invented content. Preserve Markdown links, wiki links, aliased wiki links and embedded-note syntax as authored. V1 may display unsupported Obsidian constructs as literal text; it must not load unselected files or external resources to resolve them. Disable raw HTML execution and automatic remote-image loading.

## 6. Views, filtering and navigation

All views are projections of the same workspace, not separate imports or duplicated cards. Counts always refer to the active projection.

| View | Included cards and presentation |
| --- | --- |
| Full view / All work | Every imported file across all five workflow columns, including Done and Archive |
| Backlog | Only cards currently placed in Backlog |
| Triage | Only Triage cards; wider contextual presentation is allowed, with the same identity grammar |
| Work | Only Work cards, including locked work |
| Saved filter | Matching cards grouped by their existing workflow columns |

Keep empty columns visible on the full board. Single-status views can show one contextual column without a row of meaningless empty columns. A filter cannot change underlying workflow placement.

Provide a filter builder for text, project, source, tags, workflow status, locked/unlocked and file availability. Different filter groups use AND; multiple selected values within a group use OR. Text matches title and preview case-insensitively. Offer explicit Has all / Has any for tags, defaulting to Has any. Save any number of named filter definitions, limited only by practical storage; permit rename and removal. Duplicate names are allowed but each filter has its own UUID. Filters and names persist on relaunch. Clearing a filter returns to its parent view; no-match state offers Clear filters.

Preserve view-specific selection and scroll positions when switching. If a selected card no longer matches, select the nearest remaining card without opening it; announce the change. During a focused dirty edit, switching view must first resolve the draft using the same close guard as Escape.

Provide a horizontally scrollable column navigator with names, counts and a visible active column. The board shows a partial next column when possible, giving a clear overflow cue. Do not compress columns into illegible widths. Each column scrolls independently; headers, toolbar and footer remain fixed. At smaller window sizes preserve useful card width through scrolling; do not treat the native app as a mobile website.

## 7. Card identity and visual system

### Approved Prism styling

| Token | Value |
| --- | --- |
| Deep water / window | `#172D43` |
| Slate glass / card | `#30495F` |
| Paper / primary text | `#EDF5FA` |
| Secondary text | `#BACBD7` |
| Seafoam | `#A9DED3` |
| Violet | `#D2C6ED` |
| Amber / lock state | `#F5D49A` |
| Focus panel | `#DFEAF3` |
| Focus ink / secondary | `#20394A` / `#456074` |

Use system typography: 13pt body, 15pt semibold card title, 25pt view title, 26pt focused title and 11pt metadata. Spacing scale: 4/8/12/16/24/32pt. Sidebar 184pt; columns 264pt; column gap 16pt. Card corner radius 16pt, controls 8pt, focused panel 20pt. Start around a 1280×800 window; window geometry is a reference, not a fixed screen size.

Use blue glass over a softly colored environment with sufficiently opaque text surfaces. Neutral hairlines and highlights follow the entire rounded shape; avoid straight colored side stripes. Native window corners belong to the system. Use the exported Sentinel silhouette for the sidebar and AppIcon assets for application identity.

### Card anatomy

1. Source glyph plus written label, with project aligned at the trailing edge.
2. Strong title.
3. Optional preview, naturally varying in length.
4. Tags in quiet text, only when present.
5. Explicit lock/availability warning when applicable.
6. File location in a quiet final row.

A Slack card uses a recognizable Slack glyph **and** the word Slack; the project remains independently identifiable. Source, project, tags and lock state must not rely on color alone. Avoid converting every field into a badge. The focused light panel uses dark ink for project and tag labels; do not reuse low-contrast pastel board labels there.

## 8. Focused card and Markdown editing

Enter or click expands a card from its board location into a focused panel. Keep the stable board visible and blurred behind it. Detail exposes title, origin, project, tags, full content, source URL where present, and the underlying file path. Include **Edit Markdown**, **Reveal in Finder** and **Open in default editor**. Opening a source link or file is a user action, never an import side effect.

Edit Markdown changes the full raw file in a native text editor with standard selection, undo/redo and keyboard conventions. Show the exact target file and a visible unsaved indicator. `⌘S` explicitly saves; v1 does not autosave source files. Preserve line endings and untouched text. Saving an empty document is valid. Metadata edits refresh the card after a successful save.

Closing, switching cards/views, removing an edited card or quitting with dirty drafts offers **Keep editing / Discard draft / Save changes**. Keep editing is the safe default. Do not claim a save succeeded until disk coordination and writing complete. On failure retain the draft and show the specific error with Retry. Workspace preference saves are separate from source-file saves.

Earlier designs include a **Combine…** action for content consolidation. It is not required for v1 and must not appear as a working action. Aggregation into the unified board already meets v1's combine-files requirement.

## 9. External changes and future handoff locks

Observe imported files and refresh clean cards when their contents change. Debounce bursts of file events, perform parsing away from the main thread, and preserve the last usable projection while reading. Do not confuse an atomic replacement with a permanent deletion without re-resolving the selected file.

Before saving, compare the on-disk revision against the revision used to open the draft within the coordinated write operation. Use content revision/digest rather than modification time alone. If disk content changed, preserve both versions and enter conflict state. Offer **Compare versions**, **Reload disk version** (confirm discarding dirty changes), and **Keep editing draft**. Keeping a draft does not authorize overwriting disk; saving remains blocked until the user has reconciled against the latest revision. Recheck at the next save to catch another race. Use coordinated atomic writes; retain drafts if permission or availability changes.

| State | Meaning | UI behavior |
| --- | --- | --- |
| Editable | No known ownership restriction | Read and edit; save after revision check |
| Dirty | Unsaved local draft | Unsaved indicator and close guard |
| Changed externally | Disk changed since draft baseline | Preserve draft, compare/reconcile; no blind overwrite |
| Locked | Explicit ownership by another system | Readable; owner/target/time visible; edit and consolidation disabled |
| Missing / denied | Cannot currently access the file | Recovery actions; no writes |

Lock state is a separate property from workflow status and external modification. A Work card is not automatically locked, and a changed file is not evidence of an agent lock. A lock identifies owner, target file and last update; it is advisory, not a substitute for revision checks. Never silently clear a lease merely because it appears old. On release, reload/reconcile before enabling editing and announce the change without stealing focus.

V1 must implement this presentation and state handling behind a lock-provider interface with a fixture provider for development. Production files are unlocked unless an explicit supported provider supplies ownership. Do not invent a metadata-based lock protocol or infer an active AI process. Manual T3 Code handoff now starts and tracks a run through the supported CLI (see [the manual handoff spec](docs/specs/2026-12-14-manual-t3-handoff.md)), but it does not create a file lock; production handoff lock providers remain later work. If a lock arrives while a draft is dirty, preserve that draft and block saving until release and revision reconciliation.

## 10. Keyboard, animation and accessibility

| Input | Action outside text editing |
| --- | --- |
| `⌘O` | Add Markdown files |
| Arrow keys | Navigate cards; horizontal movement chooses nearest vertical neighbor |
| `⌘←` / `⌘→` | Select previous/next column |
| Return | Open focused card |
| `E` | Edit focused/selected unlocked file |
| `/` | Open filter controls |
| `⌘⇧P` | Open the [Command Palette](docs/specs/2026-12-02-command-palette.md) |
| `⌘S` | Save the current resolved editable draft |
| Escape | Dismiss the top layer, guarding unsaved edits, and restore origin focus |

Standard text-editing shortcuts keep their usual meanings inside the editor. Every menu action is keyboard-accessible, including Move to and Remove from board. Resolve shortcut conflicts with macOS text navigation by scoping shortcuts to board focus.

View switches should retain spatial continuity: reuse card identity and animate layout changes instead of replacing the window with an unrelated screen. Use approximately 180ms for focus/open and view changes, 140ms for close. Never delay input to finish animation. Cancel or retarget interrupted transitions. Reduce Motion removes zoom/translation, using an immediate switch or an 80ms crossfade.

Provide native focus rings, correct semantic controls, logical VoiceOver reading order, modal focus containment and focus restoration. Announce lock/conflict/availability changes. Reduce Transparency uses opaque surfaces; Increase Contrast strengthens boundaries and text. Verify text contrast against the actual composited surface rather than assuming the palette alone is sufficient. Support keyboard-only operation without hover-dependent discovery.

## 11. Required states and resilience

- Empty workspace: Add Markdown files, with clear local-file explanation.
- Importing: immediate feedback and cancellation of remaining reads without removing already imported files.
- Partial import failure: successful cards remain; per-file reasons and Retry.
- Empty workflow column: a quiet empty state; new files enter Triage, not a fake note-creation flow.
- No filter results: preserve filter controls and offer Clear filters.
- Empty file: filename title, no fabricated preview.
- Malformed metadata: warning, fallback projection and raw editing.
- Missing/permission-denied file: recover access or remove membership without deleting the file.
- Disk save failure: retain dirty draft; explicit Retry and error reason.
- Dirty close, external conflict and agent lock: visibly distinct states as above.
- Offline: local file features continue; source URLs may be unavailable, with no blocked-board dependency.

For v1 responsiveness verification use a fixture set of 500 small Markdown files (up to 50KB each), long filenames, mixed metadata and several long columns. Keep file I/O and parsing off the UI thread and use lazy card rendering. Files above 5MB should show a large-file warning and require confirmation before full loading; cancellation must leave the rest of the workspace usable. This is a proposed protective v1 threshold, not a measured platform limit.

## 12. Acceptance criteria

V1 is complete only when the native app demonstrates these real user paths:

1. Select three files from different folders; see exactly three cards on one board without changing any source bytes. Re-add one file and confirm no duplicate. Repeat with equal filenames in different folders.
2. Load files with valid, absent and malformed metadata, an empty file, a long title, body tags, a Slack-origin example and Obsidian syntax. Verify deterministic projection and preservation of source content.
3. Switch Full, Backlog, Triage and Work; move cards with the keyboard; save and reopen a custom filter. Verify active counts, per-view selection/scroll restoration and persisted workflow overrides after relaunch.
4. Navigate horizontally to offscreen columns and vertically through a long column. Open a card and return to it without losing position. Verify visible focus throughout.
5. Edit a file, encounter the dirty-close guard, keep editing, then save. Confirm only the selected target changed and the card metadata/preview refreshed. Reopen in another editor to verify disk content.
6. Change the same file externally while Crow has a dirty draft. Preserve both versions and prevent overwriting until reconciled; exercise a second external edit during reconciliation.
7. Exercise a lock via the development provider. Confirm owner and target are visible, reading works, writes are blocked, dirty drafts survive, and unlock reloads safely. Do not present this fixture as a live integration.
8. Remove a file from the board and confirm the source still exists. Move/delete a file externally, revoke access, and exercise Locate/Retry without crashing or losing other cards.
9. Use the entire add → navigate → filter → focus → edit → save workflow keyboard-only and with VoiceOver. Repeat visual checks with reduced motion/transparency and increased contrast at full and smaller window sizes.
10. Exercise the 500-file fixture: board input remains responsive during import/refresh, long columns render lazily, and cancellation/failure does not freeze navigation.

Use behavior-focused parser/repository/state tests for file identity, metadata fallbacks, filtering and save-conflict races, plus native UI tests and manual visual checks for the actual window. A green HTML prototype or SwiftUI type check alone is not completion.

## 13. Explicit implementation assumptions

These decisions make v1 buildable without expanding it into integrations work:

- Files are explicitly selected, not discovered recursively.
- The five workflow columns are fixed; placement overrides live in workspace state.
- Focused Markdown editing and safe explicit saves ship in v1; destructive file merging does not.
- Missing project metadata stays unassigned rather than being guessed from folders or tags.
- Saved filters persist locally; lock behavior is fixture-backed until a real provider exists.
- Dark Prism is the sole specified appearance; native accessibility variants remain required.

If the release is intentionally reduced to read-only aggregation, update this spec explicitly before implementation: retain focused reading, remove editing/save promises and their shortcuts, and keep conflict/write work as a later milestone. Do not silently ship nonfunctional edit buttons.

## 14. Obsidian Kanban board mode (extension)

The user may open an imported Obsidian Kanban Markdown document as a root board. In this mode level-two headings represent ordered columns, including duplicate names, and top-level task entries represent cards; indented content belongs to its card. Preserve the original document and ordering. This is separate from the aggregate workspace, where one selected file remains one card. Support wiki links and embeds, including links to cards or sections of other boards, with explicit resolution and clear missing or ambiguous targets. Resolve only user-authorized files and do not fetch remote resources. Board edits must preserve unsupported Markdown and use explicit, conflict-checked saves. Navigation back to the aggregate board must retain workspace state. Exercise parsing, duplicate headings, embeds, missing targets and safe saves with temporary fixtures, and inspect the native board at full and smaller sizes.

Board-mode acceptance: select a root board and its linked board as separate files; open the root board, observe its ordered columns and embedded section or block, open the linked board and return. Duplicate headings remain distinct. Missing and ambiguous targets must be visible without loading unselected files. Edit the root Markdown through the explicit editor, save and verify only that fixture changed; external-change protection remains in force. Render long boards at full and smaller window sizes.

## 15. Board keyboard movement

On workspace and Obsidian boards, Command plus arrow keys or H/J/K/L moves the selected card horizontally between columns or vertically within its current column. Command-K moves up. Command-Shift-P opens the [Command Palette](docs/specs/2026-12-02-command-palette.md). Workspace moves persist presentation state without changing source notes; Obsidian-board moves write the board document with revision and lock checks. Cross-column moves enter at the top; vertical moves exchange order with the next card. Animate selection and displaced cards, follow offscreen targets, and honor Reduce Motion.


### Vault link resolution update

A user-selected Obsidian vault authorizes discovery of Markdown paths within that folder, without adding those files to the aggregate workspace. Detect an enclosing vault from its .obsidian directory when possible; otherwise offer a folder chooser. Resolve links and embeds on demand, report missing or ambiguous targets, and persist the vault selection. Linked boards remain separately stored files and use the same revision-checked writes and lock checks. Skip hidden folders and symbolic links. This update supersedes earlier restrictions on discovering unselected files in this document.

### Multiple vaults and floating focus

A workspace can contain multiple independently authorized Obsidian vault roots and individually selected Markdown files. Persist each vault's stable identifier, display path and security-scoped bookmark in the existing workspace JSON, separately from individual file memberships, workflow overrides and filters. Migrate a previously saved single vault without losing it. Index Markdown paths per vault; do not copy or merge notes. Show vault name and availability, permit adding, removing and refreshing roots, and keep unavailable roots recoverable. Resolve wiki links in the originating vault first, then across other authorized sources; duplicate matches within the same precedence are ambiguous and require a path or explicit choice. Canonical file identity prevents duplicate workspace entries. Removing a vault never deletes files or unrelated individual memberships. All writes target the owning file and retain revision and lock checks.

Keyboard focus floats between cards without scrolling the horizontal viewport while the destination column is fully visible. When it is outside the viewport, scroll only enough to reveal it; maintain visibility vertically, respect reduced motion, and preserve card movement and conflict safety across board modes. Verify with multiple temporary vaults, duplicate names, individually selected files, migration, restarts, removal, navigation and safe writes, including native viewport behavior.

## 16. Terminal agent board skill and lifecycle

Crow Terminal launches agents with an embedded `crow-board` skill and explicit note, session, board, originating-card and column context. The repository also exposes the skill at `.agents/skills/crow-board/SKILL.md`. Agent lifecycle is stored separately from aggregate workflow `status`: `agent_status` is actively set by the agent to `input_required`, `working`, `done` or `error`, with `agent_status_detail` and timestamps. Board position and checkbox state are not inferred from this lifecycle, and OSC process activity does not rewrite it.

A board-level **New agent session** action is available from the leader New group and Command Palette. It creates a collision-free supporting Markdown note beside the board, inserts an unchecked wiki-linked task into the exact chosen column, and only then opens the persistent Neovim/agent split. New notes record launch origin and lifecycle metadata without inventing workflow `status`. Cancellation, invalid titles, locks and stale/failed board writes start no provider; a failed board insertion preserves external edits and rolls back only the new, still-unchanged note.

Agents use `crow card create` for the same guarded linked-card creation and `crow card status` for lifecycle updates. Status writes preserve unrelated metadata, body text and line endings, and fail closed on locks, retained drafts, modified/conflicted live Neovim buffers, malformed front matter or concurrent edits. Board task keys remain launch-origin snapshots because line ids can shift; the note link and stable note-path session key provide durable identity. See the [agent board skill feature spec](docs/specs/2026-12-18-agent-board-skills.md) and [ADR 030](docs/adr/030-agent-board-skill-and-lifecycle.md).

### 2026-12-18 terminal agent default amendment

The terminal's persistent card-agent session defaults to Pi when no provider is configured. An explicit provider preference and existing session history retain their provider. Pi's own configuration controls models and provider authentication. See [the Pi CLI feature spec](docs/specs/2026-12-18-pi-agent-cli.md).

### 2026-12-18 native macOS app retirement amendment

The native macOS Swift/AppKit application, Swift package, Xcode project, native app tests, native build script and app-only design export are retired. The standalone Go terminal app under `tui/` is the sole maintained Crow front end and domain runtime on macOS and Linux. The native UI implementation requirements elsewhere in this document (SwiftUI/AppKit windows, menus, native file panels and text editing, Xcode project, native UI tests and native visual/accessibility verification) are superseded by the terminal feature specs and later amendments. Product and data semantics, safety rules and compatibility contracts remain in force as implemented by the Go runtime.

- Source Markdown and Obsidian boards remain independent and authoritative. Guarded writes still check revisions and advisory locks; removing a workspace membership or board card never deletes a linked note.
- Legacy native workspace JSON and Linkage preferences remain explicit read-only migration sources through `crow migrate-native` and `crow link import`. The terminal workspace schema stays separate and never rewrites a legacy source file.
- No Swift/AppKit helper remains: the macOS URL handler, Linkage menu-bar/global-hotkey agent, launch-at-login item, bundled bookmark resolver and their installers were removed. Crow no longer installs a macOS `crow://`/`linkage://` handler or registers global hotkeys; the portable Go CLI/TUI, explicit `CROW_LINKAGE_CAPTURE_CMD`/`CROW_BOOKMARK_RESOLVER` hooks, Linux desktop entry, Alfred workflow through `CROW_CAPTURE_CLI` and `crow handle-url`/`capture`/`link` commands remain. Already installed third-party or older handlers are left untouched.
- Go fixture and interop coverage for legacy workspace shapes, Linkage imports, capture staging/attachments, duplicate headings, revisions and locks remains; historical docs may cite earlier native builds/tests as past evidence, not active instructions.
- See the [feature spec](docs/specs/2026-12-18-retire-native-macos-app.md) and [ADR 033](docs/adr/033-retire-native-macos-app.md).

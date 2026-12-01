# Crow · Prism refinement

Approved design handoff exported on 27 November 2026. No application has been built.

Layout: fixed native window shell, persistent sidebar, horizontally scrolling fixed-width columns with independent vertical scrolling; focused content overlays its blurred spatial origin.

Primary action: open the selected card. Information order: card title, context/summary, source location. Keep decorative metrics and card edge stripes out.

## Tokens
Deep water #172d43; slate glass #30495f; paper #edf5fa; secondary #bacbd7; seafoam #a9ded3; violet #d2c6ed; amber #f5d49a. System macOS typography, 13px body / 15px card heading / 25px view heading, 1.5 body line height. Spacing 4/8/12/16/24/32px; cards 16px radius, controls 8px, window 14px. Neutral 1px glass borders, diffuse shadow, no decorative side stripes. Text surfaces are deliberately more opaque than the surrounding environment.

## Identity
Recommended: Sentinel, a side-on perched crow. Heavy straight bill, rounded crown, broad chest, closed wings and long wedge tail. Alternatives: Watcher (head profile, strongest small size) and Flight (fanned wing silhouette). All are original vector proposals, embedded in the review; Sentinel standalone assets are included in this approved export.

## Interaction contract
Arrow keys move through cards; horizontal movement preserves nearest vertical position. Command + arrows select a column. Enter opens, Escape returns focus to the originating card. Focus expansion 180ms; dismiss 140ms. Board remains spatially stable under a blurred scrim. Reduced motion replaces movement with an immediate switch or 80ms crossfade. No input waits on animation.

Columns stay 264px wide; overview navigator scrolls to any column, including two Archive occurrences. Header and footer stay fixed; each column scrolls independently. Menus offer rename, reorder, and remove. Removing populated columns requires a destination or keeping entries in Markdown; destructive confirmation is never Enter default. Stable runtime IDs are separate from headings; duplicate headings are resolved by section occurrence and reconciled against external edits.

Cards represent either an inline checklist range in Pandex.md or a linked note; editing must name the target explicitly. Aliased wiki links keep their display title and original destination; embedded sections remain references. Checked entries and duplicate Archive headings are preserved. Prototype content is representative, not a complete vault import.

Focus offers Markdown editing and combine; combine previews both source locations and a result before any write. Unsaved changes permit keep editing, discard, or save. External modifications require comparison and reconciliation; never silently overwrite. Agent locks show owner and target file, remain readable, and disable editing and combining. On release, reload content and announce editable status without stealing focus. Locks apply to the underlying file, so multiple inline entries in that file share the lock.

## Review limits and approved export
HTML is a design study with working state switches, card focus, column navigation, and illustrative menus. It does not read/write the vault, save drafts, merge conflicts, or implement an agent lease. Mock data and text name these limits explicitly. Native material, VoiceOver, sandbox bookmarks and file coordination require native implementation testing.

Proposed approved export: vector masters; macOS app icon PNG sizes and AppIcon.appiconset Contents.json; palette and spacing JSON; SwiftUI token definitions; state reference captures; interaction, Markdown and accessibility specification; asset inventory and implementation README. A compilable macOS app is a separate scope from this design handoff. The user approved Prism + A · Sentinel and the listed export scope.

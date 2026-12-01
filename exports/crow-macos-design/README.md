# Crow · approved macOS design handoff

Approved direction: Prism + A · Sentinel, 27 November 2026.

This bundle contains assets and implementation guidance, not an application, Xcode project or signed binary. Open `Prototype/prism-refined.html` to explore the study; use the state-specific HTML and PNG files in `References` for implementation comparisons.

## Add to a native macOS project

1. Create a macOS SwiftUI app in Xcode (styling supports macOS 13+).
2. Merge `Assets.xcassets` into the app's asset catalog. Avoid replacing an existing catalog wholesale. Select `AppIcon` as the target's app icon source.
3. Add `SwiftUI/CrowTheme.swift` to the app target. Use `CrowMark().frame(width: 24, height: 24)` for the sidebar; the template asset inherits foreground color.
4. Apply `CrowCardSurface()` to card containers. Keep cards as keyboard-accessible buttons with native focus semantics. Implement behavior from `Specifications`, not from the illustrative HTML handlers.
5. Build the board/file model and state machine before integrating disk writes. Verify on a real macOS window with VoiceOver, Reduce Motion, Reduce Transparency and Increase Contrast.

## Included

- `Brand`: approved silhouette as black and light SVG; app icon SVG master and 1024px PNG. Sidebar mark uses no baked background. App icon includes transparent system-style margins and rounded tile geometry.
- `Assets.xcassets`: ten macOS icon slots (16, 32, 128, 256, 512pt at 1×/2×); 24pt template sidebar mark at 1×/2×.
- `Tokens/prism.json`: palette, typography, material, spacing, geometry and motion values. SwiftUI values correspond to this source.
- `SwiftUI`: compiler-checked styling primitives, not app screens or navigation logic.
- `References`: seven complete HTML states and seven 1440px PNG captures. Sample content is representative, not a full vault import.
- `Specifications`: interaction, data safety, accessibility, identity and original brief.
- `MANIFEST.sha256`: file inventory and integrity hashes.

## Intent versus prototype

The HTML supports selecting views, opening cards, navigating columns, arrow movement and illustrative menus. It never reads or changes the vault. Rename, reorder, remove, save, comparison and combine dialogs describe intent; they are not implemented file operations. Keyboard shortcut labels also describe intended native behavior; not every labeled shortcut has a prototype handler. Reference screenshots are static visual states, not proof of native behavior.

The approved review retains alternative logo proposals for context. Only Sentinel has standalone production assets. The Slack symbol in example cards identifies Slack-origin content; it is not Crow branding or a new licensed asset set.

## Verification

See `Specifications/Validation.md`. Xcode's asset compiler is unavailable on this machine; native integration and compilation of the asset catalog remain to be performed in Xcode. The standalone SwiftUI file passes `swiftc -typecheck` for macOS 13 on Apple Silicon.

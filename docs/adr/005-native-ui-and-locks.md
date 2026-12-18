# 005 — Native UI and fixture lock provider

Status: accepted for the development fixture lock provider; the native SwiftUI/AppKit UI decision is superseded by [ADR 032](032-retire-native-macos-app.md), recorded 2026-12-18. Recorded 2026-12-01.

## Context

Crow needs a native keyboard-first interface and a way to demonstrate locked states without a production integration.

## Decision

Use SwiftUI with AppKit where native events, panels or windows require it, and reuse the approved Prism tokens and Sentinel assets. Use a development fixture lock provider; default to unlocked when no fixture is configured. Provider errors block editing and saves while retaining known locks.

## Consequences

Native behavior, animation and accessibility need real-surface checks beyond unit tests. Fixture locks do not represent live AI or Slack integration. Respect reduced motion and preserve the ability to read locked content.

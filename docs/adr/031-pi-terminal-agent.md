# 031 — Pi as the terminal agent default

Status: accepted; 2026-12-18. Amends [ADR 019](019-provider-selection-and-session-history.md) for persistent terminal sessions.

## Context

Crow users need an interactive CLI that can select models across providers without losing the existing provider preference or session identity.

## Decision

An unset terminal workspace preference selects Pi; explicit settings and recorded providers remain unchanged. The detached host launches Pi in the resolved project directory, supplies the shared note and Crow board skill context, and uses a unique Crow session ID with Pi's `--session-id` and `--session` flags. Pi controls provider credentials and model selection; Crow adds no permission restrictions or bypass flags. Its process has the invoking user's permissions. Unknown activity remains neutral. The legacy isolated-draft adapter does not claim Pi support until independently verified.

## Consequences

Pi must be installed separately. Missing executables produce a visible error with no fallback. Existing detached hosts must be restarted to pick up a newly installed Crow binary. Crow does not claim Pi history is resumable without verifying persistence; users can use Pi session selection for retained sessions. Model selection and authentication remain Pi's responsibility.

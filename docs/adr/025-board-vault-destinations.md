# ADR 025: Select a connected vault for terminal board creation

Status: accepted

The old free-form path prompt resolved relative names against Crow's working directory. Terminal board creation now selects a connected vault and an existing folder before accepting a filename. Hidden and symlink directories are not offered. The zero-column template and explicit replacement confirmation remain in place. Existing board files are not moved. With no connected vault, Crow asks the user to connect one.

This amends the terminal interpretation of [ADR 007](007-command-palette-and-board-views.md); the native Save dialog remains unchanged. See the [feature spec](../specs/2026-12-16-board-vault-destination.md) for verification.

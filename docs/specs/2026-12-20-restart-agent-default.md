# Feature: Restart a card agent with the default provider

Status: implemented

Related: [persistent sessions](2026-12-17-neovim-agent-inbox-notes.md) and [Pi default](2026-12-18-pi-agent-cli.md).

## Problem and outcome

From an existing card's action menu, the user can restart the agent using the current Crow default without restarting the detached host.

## Scope and behavior

- The explicit action names the selected provider and says that it stops the current agent. The prior conversation is archived with its original provider and the note editor stays live.
- Reattaching and the existing conversation reset retain their current provider. If the default executable is unavailable, report the error before stopping the current agent.
- Reuse the detached session, working directory, note and existing conversation history. No workspace or note migration is required.

## Test plan

Use disposable sessions to check provider selection, history, editor identity and rejection of unavailable executables. Verify the action from the terminal.

## Evidence

The host regression test first failed on the unknown restart operation. The implemented operation passed the host and card action tests. The real terminal fixture used Neovim and disposable Pi and OpenCode stand-ins. It opened the card actions at 86 columns by 25 rows, restarted the agent with OpenCode and reattached to the new process.

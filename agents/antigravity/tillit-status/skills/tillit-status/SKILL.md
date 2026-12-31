---
name: tillit-status
description: Show an interactive Tillit status card inline in chat or open the live Tillit Status side panel in Antigravity.
---

# Tillit Status UI

Use the Tillit Status MCP App tools to visualize commit stack validation, verification, live output, and pull request readiness without starting the Tillit daemon.

## Choose the right surface

- **Inline chat card**: Call `show_status` when the user wants to see current Tillit status right inside the conversation.
- **Side panel**: Call `open_status_panel` when the user wants a persistent live panel to watch validation progress or inspect commits across refreshes.
  Users can also open **Tillit Status** directly from the side pane `+` menu.

## Pass the target worktree

Pass `repo` as an absolute path whenever you know the worktree the user is asking about.
Omit `repo` only when the current workspace root is the intended checkout.

## Boundaries

- `show_status` and `open_status_panel` are read-only and never start the Tillit daemon.
- Interactive actions (Retry, Retry Failed, Skip, Merge PR, Squash Fixups, Start Daemon, and Stop Daemon) are triggered by the user from inside the UI.
- For detailed repair workflows when fixing failing commit stacks, follow the `tillit-feedback` skill.

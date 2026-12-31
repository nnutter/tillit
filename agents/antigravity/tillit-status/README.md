# Tillit Status for Antigravity

This plugin exposes the Tillit status MCP App inside Antigravity as both an inline chat card (`show_status`) and a side panel (`open_status_panel`, listed as **Tillit Status** in the side pane `+` menu).

## Features

- Inline chat card and auto-refreshing side panel backed by `tillit mcp`
- Host-aware light and dark theming via Antigravity style variables
- Worktree selector with MCP root discovery, sibling Git worktrees, and custom path entry
- Clickable pull request badge and merge readiness status
- Commit detail drawer with per-tier failures, isolated reproductions, and live output for running checks
- Interactive Retry, Retry Failed, Skip, Start Daemon, and inline-confirmed Merge PR, Squash Fixups, and Stop Daemon actions
- Capability-gated **Ask Agent to Fix** (`sendMessage`) and **Attach Failure** (`updateModelContext`) buttons

## Install locally

From the Tillit repository root:

```sh
mise run install-antigravity-plugin
```

This copies the plugin bundle into `~/.gemini/config/plugins/tillit-status/` and compiles this checkout's `tillit` binary into `~/.gemini/config/plugins/tillit-status/bin/tillit` so your global `tillit` installation is left unchanged.

## Live UI iteration

Set `TILLIT_MCP_APP_HTML` to the built `internal/mcpapp/dist/app.html` path (or pass `--app-html` to `tillit mcp`) to reload UI edits when reopening the view without rebuilding the Go binary.

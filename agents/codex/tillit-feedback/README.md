# Tillit feedback for Codex

At the start of a user turn, Codex checks the session's local Git worktree for recorded Tillit validation failures.
The hook reads `tillit feedback --json` at a clean checkpoint on a named branch with no Git operation in progress.
The report must match the current branch and `HEAD`.
The hook skips Plan mode, pending checks, and validator errors.

Codex receives the failed commit stack IDs as developer context without adding a separate chat message.
The agent rechecks the checkpoint before acting and respects read-only requests.
Failures that arrive during a turn are picked up on the next user turn.

## Install from GitHub

Use a local Codex installation with plugin and hook support.
Python 3.9 or later, Git, and Tillit must be on the Codex process's `PATH`, and Tillit must already be validating the branch.
Once the marketplace is on the default branch of `nnutter/tillit`, run these commands.

```sh
codex plugin marketplace add nnutter/tillit
codex plugin add tillit-feedback@tillit
```

Start Codex in the worktree you want to check.
Open `/hooks`, review and trust the plugin's `UserPromptSubmit` hook, and submit a prompt.
In the desktop app, review the hook in Settings under Hooks.

The [Tillit feedback skill](../../../skills/tillit-feedback/SKILL.md) provides the detailed repair workflow.

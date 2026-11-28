# Tillit feedback for Hermes

At the start of a user turn, Hermes checks the session's local Git worktree for recorded Tillit validation failures.
It reads `tillit feedback --json` at a clean checkpoint on a named branch with no Git operation in progress.
The report must match the current branch and `HEAD`.
Pending validation, validator errors, delegated sessions, and detached forks are skipped.

Hermes adds the failed commit stack IDs to the model-facing context of the current user turn.
No separate chat message is created, and Hermes may retain the context for replay.
The system prompt tells the agent to recheck the branch and tip before acting and to respect read-only requests.
Failures that arrive during a turn are picked up on the next user turn.

## Installation

Use Hermes v0.23.5 or later with the local terminal backend.
Git and Tillit must be on the Hermes process's `PATH`, and Tillit must already be validating the branch.

Install and enable the plugin from GitHub.

```sh
hermes plugins install nnutter/tillit/agents/hermes/tillit-feedback --enable
```

Or install and enable it from a Tillit checkout.

```sh
plugin_dir="${HERMES_HOME:-$HOME/.hermes}/plugins/tillit-feedback"
install -d "$plugin_dir"
install -m 644 agents/hermes/tillit-feedback/plugin.yaml agents/hermes/tillit-feedback/__init__.py "$plugin_dir"
hermes plugins enable tillit-feedback
```

For a named profile, run the Hermes commands with that profile and use its directory if installing from a checkout.
Start a new session in the worktree to load the system prompt guidance.
The [Tillit feedback skill](../../../skills/tillit-feedback/SKILL.md) provides the detailed repair workflow.

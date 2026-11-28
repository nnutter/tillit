# Tillit Feedback

The goal of this extension is to provide feedback to the agent about validation failures.
There are a number of ways to provide the feedback to the agent but I am also trying to avoid producing "user" messages which I think are confusing because they end up obfuscating the actual user messages and the agent's responses.

## Terminology

- Commit Stack: An original commit plus any sequential fixup commits.

## Implementation

Before each model request, the extension checks whether the Git worktree is clean and on a named branch.
It reads `tillit feedback --json` on the first request, when the branch or tip changes, or when the cached report is at least three seconds old.
Only recorded commit stack failures for the current branch and tip are actionable.
Pending checks and validator errors do not block development.
It skips directory specialist sessions and does not ask the agent to make repairs on a read-only request.

At a clean checkpoint with no Git operation in progress, the extension puts the failed commit stack IDs and a priority instruction in the outgoing system prompt.
The agent reads the details through its normal tools, fixes applicable failures before starting another change, then resumes the original task.
The extension does not store a chat message, start Tillit, modify Git history, or wake an idle agent.
Feedback that arrives after Pi goes idle is picked up on the next prompt.

## Installation

Run this command to install the extension in Pi,

```sh
pi install github.com/nnutter/tillit
```

Or, from a Tillit checkout, run this command,

```sh
pi install ./agents/pi/tillit-feedback
```

Run `/reload` in an existing session to load it.
Tillit must already be available on `PATH` and validating the branch.

## Development

Run the tests with `node --test agents/pi/tillit-feedback/tests/*.test.mjs` from the Tillit checkout.

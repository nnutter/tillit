# Tillit

Tillit validates and verifies the commits on a Git feature branch without modifying the branch, index, or working files.

## Quick start

From a feature branch with commits ahead of its base:

```sh
go install ./cmd/tillit
tillit config set validate.tier1.command '["go","test","./..."]'
tillit
tillit feedback --json
```

Run `tillit` to start the daemon in-process and open the TUI.
Quitting `tillit` stops its in-process daemon.
Run `tillit --daemon` to start a detached daemon in the background so `tillit` and `tillit mcp` attach in viewer mode.
When attached to a detached daemon, `q` exits the viewer and leaves the daemon running, while `Q` quits and stops the daemon.

## How checks run

The daemon selects commits using the branch's upstream or the default branch's fork point.
Validation runs each configured tier command in a separate detached Git worktree.
Configure ordered validation tiers with `validate.tierN.command`, where `N` is a positive integer.
Tillit runs tier 1 across all commits before starting tier 2, and so on.
Tier 0 is reserved for pre-commit hooks and is not run by Tillit.
`validate.command` remains an alias for tier 1.
By default, a failing commit leaves later commits pending, though Tillit may still run higher tiers for commits up to the failing change.
Pass `--eager` to `tillit` to keep validating pending commits after a failure.
Retrying a change restores priority to its earlier tiers.
Tillit reuses the latest pass or failure independently for each tier when the stack identities selected by `validate.triggers` match.
The default checks the Change-Id, patch, and commit message.
Set `validate.triggers` to a nonempty list of `change`, `code`, and `commits` to choose which identities to check.
Set `validate.env` to a JSON object of variables that every validation command receives, such as `{"ANALYSIS_CONTEXT":"ci"}`.
The variables override inherited values, and a later config file replaces the whole object.
Tillit runs at most two validation commands at a time across all worktrees for the current user.
Set `limits.max_validations` in the global configuration to change the limit, for example `tillit config set --global limits.max_validations 4`.
The slot lock files live under `~/.cache/tillit/slots` on Linux and `~/Library/Caches/tillit/slots` on macOS, and the slot stays held through the validation's isolated reproductions.
The daemon retries infrastructure errors.
`feedback` reports cached failures and command output without rerunning checks.
Run `tillit retry <hash-or-change-id>` to schedule validation again for a commit stack without changing commits.
An argument that starts with `I` is a Change-Id; any other argument is a commit hash.
Unique prefixes are accepted for both.
Direct `go test` commands report individual test, subtest, and build failures using Go's JSON events.
Other commands report their failures at the command level.
For supported Go test arguments, the daemon reruns failing tests with an anchored `-run` pattern in one package and records the command, output, and outcome.
If the isolated run passes, Tillit may rerun the original test selection in just that package.
Reruns are bounded and never change the original validation result.

The status table shows one symbol per configured validation tier, hides the Change, Code, and Commits columns disabled by `validate.triggers`, and uses symbols for statuses.
Press `?` in the TUI to show the legend for symbols and abbreviated column headings.

## Pull requests

Tillit reports the GitHub pull request that proposes the branch.
It reads the pull request with the `gh` CLI, and only while the branch tip matches what Git last saw on the remote.
An unpushed branch costs no GitHub call, and the last reply is reused for ten seconds because checks and reviews change without a local Git change.
A missing or failing `gh` shows `PR unavailable` and does not fail `tillit`.

The status view names the pull request, links to it, and reports its checks and merge readiness.
When GitHub reports the pull request open, mergeable, and clean to merge, the view offers a Merge button and the `m` key.
Tillit merges with a merge commit so the validated commits stay intact.
Once it observes the merge, Tillit fetches and runs `git rebase --autostash` once for that pull request, so the branch follows the upstream it merged into.
A failed fetch or rebase appears in the footer.

## Gortex

Tillit can keep a [Gortex](https://github.com/zzet/gortex) code index warm for the worktree it runs in.
Set `gortex.enabled` to `true` or `false` to enable or disable Gortex integration; it defaults to `true` when `gortex` is found on `PATH`.
Set `gortex.track` to a JSON array of relative sub-paths within the worktree to index instead of the worktree root; an empty array resets to `["."]`.
When the Tillit daemon starts (in-process or supervised), it asynchronously ensures the Gortex daemon is running and tracks each configured path with `gortex track --as-worktree`.
When the daemon stops, it untracks the paths it tracked so quitting Tillit does not leave stale tracking entries behind.
Read-only commands (`--no-start`, `--simple`, `--json`, and `feedback`) never start or mutate Gortex.
When `gortex.enabled` is `true`, the status summary displays a `Gortex` line before Validation and Verification reporting whether indexing is done (`indexed`, `indexing`, `starting`, `not tracked`, `stopped`, or `unavailable`), and omits it when disabled.

Without a scope flag, `tillit config` writes to `.tillit/config.json` at the worktree root.
Use `--worktree` for the current worktree's Git directory, `--repository` for the Git repository (shared across all worktrees), or `--global` for your user configuration.
A committed `.tillit/config.json` takes precedence for the commit being checked.
Run `tillit config --help` for configuration commands.
The JSON status report from `tillit --json --no-start` includes the effective configuration under `config`, using the same shape as `tillit config show`.

Verification runs independently of validation.
It currently verifies certain local variable renames in single-file, import-free Go changes under the assumptions in [CONTEXT.md](CONTEXT.md).
A passing validation does not imply verification.

# Tillit

Tillit checks the existing Git commits on a feature branch.

## Language

**Commit**:
A Git commit on the feature branch, identified by its commit hash.
*Avoid*: Revision

**Commit stack**:
An original commit on the feature branch together with the fixup!, reword!, and amend! commits attached to it, identified by its tip commit hash.
Tillit validates and verifies each commit stack as a unit, at its tip.
*Avoid*: Per-fixup results

**Validation**:
Tillit's recorded result of running a configured operational check on a commit.
Passing tests can provide empirical confidence that a refactor preserves behavior, but a passing check is not semantic verification.

**Validation tier**:
An ordered group of validation commands identified by a positive integer, configured through `validate.tierN.command`.
Tillit runs tiers in ascending order across every commit stack before moving to the next tier.
Tier 0 is reserved for pre-commit hooks and is not run by Tillit.
*Avoid*: Phase, stage

**Verification**:
Conditional formal confidence that a refactor preserves behavior because checked language-semantic conditions imply behavior preservation under stated assumptions.
The current verifier only establishes this for a one-parent commit modifying one existing singleton, import-free Go file: an explicit local variable and its references are renamed while other tokens and bindings remain unchanged.
It assumes local names have no runtime significance and excludes debug metadata and source position observation.
Bypassed and rejected changes are not verified, and validation remains separate.
*Avoid*: Review

**Pull request**:
The GitHub pull request that proposes a branch to the branch it merges into.
Tillit reads it through the GitHub CLI only while the branch tip matches what Git last saw on the remote, and it reports merge readiness from GitHub's merge state.
A merge button merges the pull request with a merge commit, and Tillit then fetches and rebases so the branch follows the upstream it was merged into.
*Avoid*: PR, merge request

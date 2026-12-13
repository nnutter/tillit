# Validator

- The Validator runs validation in a separate Git worktree.
- The Validator runs validation commands with the variables from `validate.env`, which override inherited values.
- The Validator reuses validation results for the same command when the configured stack identities match.

## Skills

Load the skills named in ancestor `AGENTS.md` files before working here.

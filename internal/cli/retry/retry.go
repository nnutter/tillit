// Package retry schedules validation retries for commit stacks.
package retry

import (
	"context"
	"fmt"
	"slices"
	"strings"

	"github.com/nnutter/commitstack"
	"github.com/spf13/cobra"

	"github.com/nnutter/tillit/internal/repository"
	"github.com/nnutter/tillit/internal/validator"
	"github.com/nnutter/tillit/internal/verifier"
)

// New builds the retry command.
func New() *cobra.Command {
	opts := new(options)
	return &cobra.Command{
		Use:   "retry HASH_OR_CHANGE_ID",
		Short: "Retry validation for a commit stack",
		Long: `Retry validation for the commit stack selected by a commit hash or Change-Id.

An argument that starts with "I" is treated as a Change-Id.
Any other argument is treated as a commit hash.
Unique prefixes are accepted for both.`,
		Args: cobra.ExactArgs(1),
		RunE: opts.RunE,
	}
}

type options struct {
	selector string
}

func (o *options) RunE(cmd *cobra.Command, args []string) error {
	o.selector = args[0]
	snapshot, err := repository.SnapshotStacks(cmd.Context(), ".")
	if err != nil {
		return fmt.Errorf("select commit stack: %w", err)
	}
	stack, err := selectStack(snapshot.Stacks, o.selector)
	if err != nil {
		return err
	}
	message, err := scheduleRetry(cmd.Context(), stack)
	if err != nil {
		return err
	}
	_, err = fmt.Fprintln(cmd.OutOrStdout(), message)
	return err
}

func scheduleRetry(ctx context.Context, stack commitstack.Stack) (string, error) {
	reset, err := validator.ResetStackValidation(ctx, ".", stack)
	if err != nil {
		return "", fmt.Errorf("retry validation: %w", err)
	}
	if !reset {
		return fmt.Sprintf("Validation is already pending or running for %s", stack.Tip), nil
	}
	if _, err := verifier.ResetStackVerification(ctx, ".", stack); err != nil {
		return "", fmt.Errorf("retry verification: %w", err)
	}
	return fmt.Sprintf("Retry scheduled for %s", stack.Tip), nil
}

func selectStack(stacks []commitstack.Stack, selector string) (commitstack.Stack, error) {
	if selector == "" {
		return commitstack.Stack{}, fmt.Errorf("commit selector is empty")
	}
	if strings.HasPrefix(selector, "I") {
		return selectChangeID(stacks, selector)
	}
	return selectHash(stacks, selector)
}

func selectChangeID(stacks []commitstack.Stack, selector string) (commitstack.Stack, error) {
	prefix := strings.ToLower(selector)
	var matches []commitstack.Stack
	for _, stack := range stacks {
		if stack.ChangeID != "" && strings.HasPrefix(strings.ToLower(stack.ChangeID), prefix) {
			matches = append(matches, stack)
		}
	}
	return uniqueMatch(matches, selector, "Change-Id")
}

func selectHash(stacks []commitstack.Stack, selector string) (commitstack.Stack, error) {
	prefix := strings.ToLower(selector)
	var matches []commitstack.Stack
	for _, stack := range stacks {
		if slices.ContainsFunc(stack.Commits, func(commit string) bool {
			return strings.HasPrefix(commit, prefix)
		}) {
			matches = append(matches, stack)
		}
	}
	return uniqueMatch(matches, selector, "commit hash")
}

func uniqueMatch(matches []commitstack.Stack, selector, kind string) (commitstack.Stack, error) {
	switch len(matches) {
	case 0:
		return commitstack.Stack{}, fmt.Errorf("no commit stack matches %s %q", kind, selector)
	case 1:
		return matches[0], nil
	default:
		return commitstack.Stack{}, fmt.Errorf("%s %q is ambiguous: it matches %d commit stacks", kind, selector, len(matches))
	}
}

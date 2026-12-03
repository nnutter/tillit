// Package scope provides shared flag, completion, and output helpers for config subcommands.
package scope

import (
	"cmp"
	"errors"
	"fmt"
	"strings"

	"github.com/spf13/cobra"

	tillitconfig "github.com/nnutter/tillit/internal/config"
	"github.com/nnutter/tillit/internal/repository"
)

// Prepare resolves the current worktree's Git directory and selected config scope.
func Prepare(cmd *cobra.Command, fallback tillitconfig.Scope) (string, tillitconfig.Scope, error) {
	gitDir, err := currentGitDir()
	if err != nil {
		return "", "", err
	}
	selected, err := of(cmd, fallback)
	if err != nil {
		return "", "", err
	}
	return gitDir, selected, nil
}

// CompleteKey suggests known configuration keys for the first positional argument.
func CompleteKey(_ *cobra.Command, args []string, toComplete string) ([]string, cobra.ShellCompDirective) {
	if len(args) > 0 {
		return nil, cobra.ShellCompDirectiveDefault
	}
	return matchingKeys(toComplete), cobra.ShellCompDirectiveNoFileComp
}

// WriteOut writes text to cmd's standard output stream.
func WriteOut(cmd *cobra.Command, text string) error {
	_, err := fmt.Fprint(cmd.OutOrStdout(), text)
	return err
}

func currentGitDir() (string, error) {
	repo, gitDir, err := repository.Open(".")
	if err != nil {
		return "", err
	}
	_ = repo.Close()
	return gitDir, nil
}

func of(cmd *cobra.Command, fallback tillitconfig.Scope) (tillitconfig.Scope, error) {
	flags := []struct {
		name  string
		scope tillitconfig.Scope
	}{
		{name: "global", scope: tillitconfig.ScopeGlobal},
		{name: "repository", scope: tillitconfig.ScopeRepository},
		{name: "worktree", scope: tillitconfig.ScopeWorktree},
	}
	var selected tillitconfig.Scope
	for _, flag := range flags {
		set, err := cmd.Flags().GetBool(flag.name)
		if err != nil {
			return "", err
		}
		if !set {
			continue
		}
		if selected != "" {
			return "", errors.New("config scope flags --global, --repository, and --worktree are mutually exclusive")
		}
		selected = flag.scope
	}
	return cmp.Or(selected, fallback), nil
}

func matchingKeys(prefix string) []string {
	var matches []string
	for _, key := range tillitconfig.Keys() {
		if strings.HasPrefix(key, prefix) {
			matches = append(matches, key)
		}
	}
	return matches
}

package config

import (
	"cmp"
	"errors"
	"fmt"
	"strings"

	"github.com/spf13/cobra"

	tillitconfig "github.com/nnutter/tillit/internal/config"
	"github.com/nnutter/tillit/internal/repository"
)

// New builds the config command.
func New() *cobra.Command {
	command := &cobra.Command{
		Use:   "config",
		Short: "Read and write tillit configuration",
		Args:  cobra.NoArgs,
	}
	command.PersistentFlags().Bool("global", false, "use the user configuration file")
	command.PersistentFlags().Bool("repository", false, "use the Git repository configuration file (shared across all worktrees)")
	command.PersistentFlags().Bool("worktree", false, "use the worktree Git directory configuration file")
	command.AddCommand(newShow(), newGet(), newSet(), newAppend(), newRemove())
	return command
}

func newShow() *cobra.Command {
	return &cobra.Command{
		Use:   "show",
		Short: "Show the configuration",
		Args:  cobra.NoArgs,
		RunE:  runShow,
	}
}

func newGet() *cobra.Command {
	return &cobra.Command{
		Use:               "get KEY",
		Short:             "Print one configuration value",
		Args:              cobra.ExactArgs(1),
		RunE:              runGet,
		ValidArgsFunction: completeConfigKey,
	}
}

func newSet() *cobra.Command {
	command := &cobra.Command{
		Use:               "set KEY JSON",
		Short:             "Set a configuration value from JSON",
		Args:              cobra.ExactArgs(2),
		RunE:              runSet,
		ValidArgsFunction: completeConfigKey,
	}
	// The JSON text is one argument, so a leading '-' stays in the value.
	command.Flags().SetInterspersed(false)
	return command
}

func newAppend() *cobra.Command {
	command := &cobra.Command{
		Use:               "append KEY VALUE",
		Short:             "Append one element to a list value",
		Args:              cobra.ExactArgs(2),
		RunE:              runAppend,
		ValidArgsFunction: completeConfigKey,
	}
	command.Flags().SetInterspersed(false)
	return command
}

func newRemove() *cobra.Command {
	command := &cobra.Command{
		Use:               "remove KEY [VALUE]",
		Short:             "Remove a key or one list element",
		Aliases:           []string{"rm"},
		Args:              cobra.RangeArgs(1, 2),
		RunE:              runRemove,
		ValidArgsFunction: completeConfigKey,
	}
	command.Flags().SetInterspersed(false)
	return command
}

func runShow(cmd *cobra.Command, _ []string) error {
	gitDir, scope, err := prepare(cmd, tillitconfig.ScopeEffective)
	if err != nil {
		return err
	}
	text, err := tillitconfig.Show(gitDir, scope)
	if err != nil {
		return err
	}
	return writeOut(cmd, text)
}

func runGet(cmd *cobra.Command, args []string) error {
	gitDir, scope, err := prepare(cmd, tillitconfig.ScopeEffective)
	if err != nil {
		return err
	}
	text, err := tillitconfig.Get(gitDir, scope, args[0])
	if err != nil {
		return err
	}
	return writeOut(cmd, text)
}

func runSet(cmd *cobra.Command, args []string) error {
	gitDir, scope, err := prepare(cmd, tillitconfig.ScopeWorktreeRoot)
	if err != nil {
		return err
	}
	values, err := tillitconfig.ParseSetValue(args[0], args[1])
	if err != nil {
		return err
	}
	return tillitconfig.Set(gitDir, scope, args[0], values)
}

func runAppend(cmd *cobra.Command, args []string) error {
	gitDir, scope, err := prepare(cmd, tillitconfig.ScopeWorktreeRoot)
	if err != nil {
		return err
	}
	return tillitconfig.Append(gitDir, scope, args[0], args[1])
}

func runRemove(cmd *cobra.Command, args []string) error {
	gitDir, scope, err := prepare(cmd, tillitconfig.ScopeWorktreeRoot)
	if err != nil {
		return err
	}
	value, hasValue := optionalValue(args)
	return tillitconfig.Remove(gitDir, scope, args[0], value, hasValue)
}

func prepare(cmd *cobra.Command, fallback tillitconfig.Scope) (string, tillitconfig.Scope, error) {
	gitDir, err := currentGitDir()
	if err != nil {
		return "", "", err
	}
	scope, err := scopeOf(cmd, fallback)
	if err != nil {
		return "", "", err
	}
	return gitDir, scope, nil
}

func currentGitDir() (string, error) {
	repo, gitDir, err := repository.Open(".")
	if err != nil {
		return "", err
	}
	_ = repo.Close()
	return gitDir, nil
}

func scopeOf(cmd *cobra.Command, fallback tillitconfig.Scope) (tillitconfig.Scope, error) {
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

func completeConfigKey(_ *cobra.Command, args []string, toComplete string) ([]string, cobra.ShellCompDirective) {
	if len(args) > 0 {
		return nil, cobra.ShellCompDirectiveDefault
	}
	return matchingKeys(toComplete), cobra.ShellCompDirectiveNoFileComp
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

func optionalValue(args []string) (string, bool) {
	if len(args) < 2 {
		return "", false
	}
	return args[1], true
}

func writeOut(cmd *cobra.Command, text string) error {
	_, err := fmt.Fprint(cmd.OutOrStdout(), text)
	return err
}

package remove

import (
	"github.com/spf13/cobra"

	"github.com/nnutter/tillit/internal/cli/config/scope"
	tillitconfig "github.com/nnutter/tillit/internal/config"
)

// New builds the config remove command.
func New() *cobra.Command {
	command := &cobra.Command{
		Use:               "remove KEY [VALUE]",
		Short:             "Remove a key or one list element",
		Aliases:           []string{"rm"},
		Args:              cobra.RangeArgs(1, 2),
		RunE:              run,
		ValidArgsFunction: scope.CompleteKey,
	}
	command.Flags().SetInterspersed(false)
	return command
}

func run(cmd *cobra.Command, args []string) error {
	gitDir, selected, err := scope.Prepare(cmd, tillitconfig.ScopeWorktreeRoot)
	if err != nil {
		return err
	}
	value, hasValue := optionalValue(args)
	return tillitconfig.Remove(gitDir, selected, args[0], value, hasValue)
}

func optionalValue(args []string) (string, bool) {
	if len(args) < 2 {
		return "", false
	}
	return args[1], true
}

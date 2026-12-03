package set

import (
	"github.com/spf13/cobra"

	"github.com/nnutter/tillit/internal/cli/config/scope"
	tillitconfig "github.com/nnutter/tillit/internal/config"
)

// New builds the config set command.
func New() *cobra.Command {
	command := &cobra.Command{
		Use:               "set KEY JSON",
		Short:             "Set a configuration value from JSON",
		Args:              cobra.ExactArgs(2),
		RunE:              run,
		ValidArgsFunction: scope.CompleteKey,
	}
	// The JSON text is one argument, so a leading '-' stays in the value.
	command.Flags().SetInterspersed(false)
	return command
}

func run(cmd *cobra.Command, args []string) error {
	gitDir, selected, err := scope.Prepare(cmd, tillitconfig.ScopeWorktreeRoot)
	if err != nil {
		return err
	}
	values, err := tillitconfig.ParseSetValue(args[0], args[1])
	if err != nil {
		return err
	}
	return tillitconfig.Set(gitDir, selected, args[0], values)
}

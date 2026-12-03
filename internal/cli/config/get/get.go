package get

import (
	"github.com/spf13/cobra"

	"github.com/nnutter/tillit/internal/cli/config/scope"
	tillitconfig "github.com/nnutter/tillit/internal/config"
)

// New builds the config get command.
func New() *cobra.Command {
	return &cobra.Command{
		Use:               "get KEY",
		Short:             "Print one configuration value",
		Args:              cobra.ExactArgs(1),
		RunE:              run,
		ValidArgsFunction: scope.CompleteKey,
	}
}

func run(cmd *cobra.Command, args []string) error {
	gitDir, selected, err := scope.Prepare(cmd, tillitconfig.ScopeEffective)
	if err != nil {
		return err
	}
	text, err := tillitconfig.Get(gitDir, selected, args[0])
	if err != nil {
		return err
	}
	return scope.WriteOut(cmd, text)
}

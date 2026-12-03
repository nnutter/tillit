package appendcmd

import (
	"github.com/spf13/cobra"

	"github.com/nnutter/tillit/internal/cli/config/scope"
	tillitconfig "github.com/nnutter/tillit/internal/config"
)

// New builds the config append command.
func New() *cobra.Command {
	command := &cobra.Command{
		Use:               "append KEY VALUE",
		Short:             "Append one element to a list value",
		Args:              cobra.ExactArgs(2),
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
	return tillitconfig.Append(gitDir, selected, args[0], args[1])
}

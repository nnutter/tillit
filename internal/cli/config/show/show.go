package show

import (
	"github.com/spf13/cobra"

	"github.com/nnutter/tillit/internal/cli/config/scope"
	tillitconfig "github.com/nnutter/tillit/internal/config"
)

// New builds the config show command.
func New() *cobra.Command {
	return &cobra.Command{
		Use:   "show",
		Short: "Show the configuration",
		Args:  cobra.NoArgs,
		RunE:  run,
	}
}

func run(cmd *cobra.Command, _ []string) error {
	gitDir, selected, err := scope.Prepare(cmd, tillitconfig.ScopeEffective)
	if err != nil {
		return err
	}
	text, err := tillitconfig.Show(gitDir, selected)
	if err != nil {
		return err
	}
	return scope.WriteOut(cmd, text)
}

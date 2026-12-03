package show

import (
	"github.com/spf13/cobra"

	"github.com/nnutter/tillit/internal/cli/config/scope"
	tillitconfig "github.com/nnutter/tillit/internal/config"
)

// New builds the config show command.
func New() *cobra.Command {
	opts := new(options)
	return &cobra.Command{
		Use:   "show",
		Short: "Show the configuration",
		Args:  cobra.NoArgs,
		RunE:  opts.RunE,
	}
}

type options struct {
	gitDir string
	scope  tillitconfig.Scope
}

func (o *options) RunE(cmd *cobra.Command, _ []string) error {
	gitDir, selected, err := scope.Prepare(cmd, tillitconfig.ScopeEffective)
	if err != nil {
		return err
	}
	o.gitDir = gitDir
	o.scope = selected
	text, err := tillitconfig.Show(o.gitDir, o.scope)
	if err != nil {
		return err
	}
	return scope.WriteOut(cmd, text)
}

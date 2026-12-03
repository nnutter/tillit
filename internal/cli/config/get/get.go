package get

import (
	"github.com/spf13/cobra"

	"github.com/nnutter/tillit/internal/cli/config/scope"
	tillitconfig "github.com/nnutter/tillit/internal/config"
)

// New builds the config get command.
func New() *cobra.Command {
	opts := new(options)
	return &cobra.Command{
		Use:               "get KEY",
		Short:             "Print one configuration value",
		Args:              cobra.ExactArgs(1),
		RunE:              opts.RunE,
		ValidArgsFunction: scope.CompleteKey,
	}
}

type options struct {
	gitDir string
	scope  tillitconfig.Scope
	key    string
}

func (o *options) RunE(cmd *cobra.Command, args []string) error {
	gitDir, selected, err := scope.Prepare(cmd, tillitconfig.ScopeEffective)
	if err != nil {
		return err
	}
	o.gitDir = gitDir
	o.scope = selected
	o.key = args[0]
	text, err := tillitconfig.Get(o.gitDir, o.scope, o.key)
	if err != nil {
		return err
	}
	return scope.WriteOut(cmd, text)
}

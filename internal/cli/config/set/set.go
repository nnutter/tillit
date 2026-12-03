package set

import (
	"github.com/spf13/cobra"

	"github.com/nnutter/tillit/internal/cli/config/scope"
	tillitconfig "github.com/nnutter/tillit/internal/config"
)

// New builds the config set command.
func New() *cobra.Command {
	opts := new(options)
	command := &cobra.Command{
		Use:               "set KEY JSON",
		Short:             "Set a configuration value from JSON",
		Args:              cobra.ExactArgs(2),
		RunE:              opts.RunE,
		ValidArgsFunction: scope.CompleteKey,
	}
	// The JSON text is one argument, so a leading '-' stays in the value.
	command.Flags().SetInterspersed(false)
	return command
}

type options struct {
	gitDir  string
	scope   tillitconfig.Scope
	key     string
	rawJSON string
}

func (o *options) RunE(cmd *cobra.Command, args []string) error {
	gitDir, selected, err := scope.Prepare(cmd, tillitconfig.ScopeWorktreeRoot)
	if err != nil {
		return err
	}
	o.gitDir = gitDir
	o.scope = selected
	o.key = args[0]
	o.rawJSON = args[1]
	values, err := tillitconfig.ParseSetValue(o.key, o.rawJSON)
	if err != nil {
		return err
	}
	return tillitconfig.Set(o.gitDir, o.scope, o.key, values)
}

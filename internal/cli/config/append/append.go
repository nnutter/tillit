package appendcmd

import (
	"github.com/spf13/cobra"

	"github.com/nnutter/tillit/internal/cli/config/scope"
	tillitconfig "github.com/nnutter/tillit/internal/config"
)

// New builds the config append command.
func New() *cobra.Command {
	opts := new(options)
	command := &cobra.Command{
		Use:               "append KEY VALUE",
		Short:             "Append one element to a list value",
		Args:              cobra.ExactArgs(2),
		RunE:              opts.RunE,
		ValidArgsFunction: scope.CompleteKey,
	}
	command.Flags().SetInterspersed(false)
	return command
}

type options struct {
	gitDir string
	scope  tillitconfig.Scope
	key    string
	value  string
}

func (o *options) RunE(cmd *cobra.Command, args []string) error {
	gitDir, selected, err := scope.Prepare(cmd, tillitconfig.ScopeWorktreeRoot)
	if err != nil {
		return err
	}
	o.gitDir = gitDir
	o.scope = selected
	o.key = args[0]
	o.value = args[1]
	return tillitconfig.Append(o.gitDir, o.scope, o.key, o.value)
}

package remove

import (
	"github.com/spf13/cobra"

	"github.com/nnutter/tillit/internal/cli/config/scope"
	tillitconfig "github.com/nnutter/tillit/internal/config"
)

// New builds the config remove command.
func New() *cobra.Command {
	opts := new(options)
	command := &cobra.Command{
		Use:               "remove KEY [VALUE]",
		Short:             "Remove a key or one list element",
		Aliases:           []string{"rm"},
		Args:              cobra.RangeArgs(1, 2),
		RunE:              opts.RunE,
		ValidArgsFunction: scope.CompleteKey,
	}
	command.Flags().SetInterspersed(false)
	return command
}

type options struct {
	gitDir   string
	scope    tillitconfig.Scope
	key      string
	value    string
	hasValue bool
}

func (o *options) RunE(cmd *cobra.Command, args []string) error {
	gitDir, selected, err := scope.Prepare(cmd, tillitconfig.ScopeWorktreeRoot)
	if err != nil {
		return err
	}
	o.gitDir = gitDir
	o.scope = selected
	o.key = args[0]
	o.value, o.hasValue = optionalValue(args)
	return tillitconfig.Remove(o.gitDir, o.scope, o.key, o.value, o.hasValue)
}

func optionalValue(args []string) (string, bool) {
	if len(args) < 2 {
		return "", false
	}
	return args[1], true
}

package supervisor

import (
	"os"

	"github.com/spf13/cobra"

	"github.com/nnutter/tillit/internal/daemon"
)

// New builds the hidden internal daemon supervisor command.
func New() *cobra.Command {
	opts := new(options)
	cmd := &cobra.Command{
		Use:    "__tillit_supervisor ROOT",
		Short:  "Run the internal daemon supervisor",
		Hidden: true,
		Args:   cobra.ExactArgs(1),
		RunE:   opts.RunE,
	}
	cmd.Flags().Bool("eager", false, "Keep running validation on pending commits after a failure")
	return cmd
}

type options struct {
	root  string
	eager bool
}

func (o *options) RunE(cmd *cobra.Command, args []string) error {
	eager, err := cmd.Flags().GetBool("eager")
	if err != nil {
		return err
	}
	o.root = args[0]
	o.eager = eager
	return daemon.Supervise(cmd.Context(), o.root, os.NewFile(3, "startup"), daemon.Options{Eager: o.eager})
}

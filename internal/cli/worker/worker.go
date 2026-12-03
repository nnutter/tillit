package worker

import (
	"os"

	"github.com/spf13/cobra"

	"github.com/nnutter/tillit/internal/daemon"
)

// New builds the hidden internal daemon worker command.
func New() *cobra.Command {
	opts := new(options)
	return &cobra.Command{
		Use:    "__tillit_worker ROOT",
		Short:  "Run the internal daemon worker",
		Hidden: true,
		Args:   cobra.ExactArgs(1),
		RunE:   opts.RunE,
	}
}

type options struct {
	root string
}

func (o *options) RunE(cmd *cobra.Command, args []string) error {
	o.root = args[0]
	return daemon.Worker(cmd.Context(), o.root, os.NewFile(3, "ready"), os.NewFile(5, "supervisor"))
}

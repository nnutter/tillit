package stop

import (
	"github.com/spf13/cobra"

	"github.com/nnutter/tillit/internal/daemon"
)

// New builds the supervised stop command.
func New() *cobra.Command {
	opts := new(options)
	cmd := &cobra.Command{
		Use:   "stop",
		Short: "Stop the daemon",
		Args:  cobra.NoArgs,
		RunE:  opts.RunE,
	}
	cmd.Flags().Bool("kill", false, "Force stop an unresponsive daemon")
	return cmd
}

type options struct {
	kill bool
}

func (o *options) RunE(cmd *cobra.Command, _ []string) error {
	kill, err := cmd.Flags().GetBool("kill")
	if err != nil {
		return err
	}
	o.kill = kill
	return daemon.Stop(cmd.Context(), ".", o.kill)
}

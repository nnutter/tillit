package stop

import (
	"github.com/spf13/cobra"

	"github.com/nnutter/tillit/internal/daemon"
)

// New builds the supervised stop command.
func New() *cobra.Command {
	cmd := &cobra.Command{
		Use:   "stop",
		Short: "Stop the daemon",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			kill, err := cmd.Flags().GetBool("kill")
			if err != nil {
				return err
			}
			return daemon.Stop(cmd.Context(), ".", kill)
		},
	}
	cmd.Flags().Bool("kill", false, "Force stop an unresponsive daemon")
	return cmd
}

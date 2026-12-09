package start

import (
	"fmt"

	"github.com/spf13/cobra"

	"github.com/nnutter/tillit/internal/daemon"
)

// New builds the daemon start command.
func New() *cobra.Command {
	opts := new(options)
	cmd := &cobra.Command{
		Use:   "start",
		Short: "Start the daemon",
		Args:  cobra.NoArgs,
		RunE:  opts.RunE,
	}
	cmd.Flags().Bool("foreground", false, "Run in the foreground and stream daemon output to stderr")
	cmd.Flags().Bool("eager", false, "Keep running validation on pending commits after a failure")
	return cmd
}

type options struct {
	foreground bool
	eager      bool
}

func (o *options) RunE(cmd *cobra.Command, _ []string) error {
	foreground, err := cmd.Flags().GetBool("foreground")
	if err != nil {
		return err
	}
	eager, err := cmd.Flags().GetBool("eager")
	if err != nil {
		return err
	}
	o.foreground = foreground
	o.eager = eager
	opts := daemon.Options{Eager: o.eager}
	if o.foreground {
		return daemon.Foreground(cmd.Context(), ".", cmd.ErrOrStderr(), opts)
	}
	path, err := daemon.Start(cmd.Context(), ".", opts)
	if err != nil {
		return err
	}
	_, err = fmt.Fprintln(cmd.OutOrStdout(), path)
	return err
}

package config

import (
	"github.com/spf13/cobra"

	appendcmd "github.com/nnutter/tillit/internal/cli/config/append"
	"github.com/nnutter/tillit/internal/cli/config/get"
	"github.com/nnutter/tillit/internal/cli/config/remove"
	"github.com/nnutter/tillit/internal/cli/config/set"
	"github.com/nnutter/tillit/internal/cli/config/show"
)

// New builds the config command.
func New() *cobra.Command {
	command := &cobra.Command{
		Use:   "config",
		Short: "Read and write tillit configuration",
		Args:  cobra.NoArgs,
	}
	command.PersistentFlags().Bool("global", false, "use the user configuration file")
	command.PersistentFlags().Bool("repository", false, "use the Git repository configuration file (shared across all worktrees)")
	command.PersistentFlags().Bool("worktree", false, "use the worktree Git directory configuration file")
	command.AddCommand(show.New(), get.New(), set.New(), appendcmd.New(), remove.New())
	return command
}

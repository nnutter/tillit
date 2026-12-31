package cli

import (
	"log/slog"
	"os"

	charmlog "charm.land/log/v2"
	"github.com/spf13/cobra"

	"github.com/nnutter/tillit/internal/cli/config"
	"github.com/nnutter/tillit/internal/cli/feedback"
	mcpcmd "github.com/nnutter/tillit/internal/cli/mcp"
	"github.com/nnutter/tillit/internal/cli/retry"
	"github.com/nnutter/tillit/internal/cli/status"
	"github.com/nnutter/tillit/internal/cli/supervisor"
	"github.com/nnutter/tillit/internal/cli/worker"
)

// New builds the tillit command tree.
func New(version string) *cobra.Command {
	logger := charmlog.New(os.Stderr)
	charmlog.SetDefault(logger)
	slog.SetDefault(slog.New(logger))
	root := &cobra.Command{
		Use:     "tillit",
		Short:   "Validate and verify feature-branch commits",
		Version: version,
		Args:    cobra.NoArgs,
	}
	status.Configure(root)
	root.AddCommand(config.New(), feedback.New(), mcpcmd.New(), retry.New(), supervisor.New(), worker.New())
	return root
}

package cli

import (
	"log/slog"
	"os"

	"github.com/spf13/cobra"

	"github.com/nnutter/tillit/internal/cli/config"
	"github.com/nnutter/tillit/internal/cli/feedback"
	"github.com/nnutter/tillit/internal/cli/start"
	"github.com/nnutter/tillit/internal/cli/status"
	"github.com/nnutter/tillit/internal/cli/stop"
	"github.com/nnutter/tillit/internal/cli/supervisor"
	"github.com/nnutter/tillit/internal/cli/worker"
)

// New builds the tillit command tree.
func New(version string) *cobra.Command {
	slog.SetDefault(slog.New(slog.NewTextHandler(os.Stderr, nil)))
	root := &cobra.Command{
		Use:     "tillit",
		Short:   "Validate and verify feature-branch commits",
		Version: version,
		Args:    cobra.NoArgs,
	}
	root.AddCommand(status.New(), config.New(), feedback.New(), start.New(), stop.New(), supervisor.New(), worker.New())
	return root
}

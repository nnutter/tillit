// Package mcp serves the Tillit status MCP App over standard input/output.
package mcp

import (
	"cmp"
	"os"

	"github.com/spf13/cobra"

	"github.com/nnutter/tillit/internal/mcpapp"
)

// New builds the mcp subcommand.
func New() *cobra.Command {
	opts := new(options)
	cmd := &cobra.Command{
		Use:   "mcp",
		Short: "Serve the Tillit status MCP App over stdio",
		Args:  cobra.NoArgs,
		RunE:  opts.RunE,
	}
	cmd.Flags().StringVar(&opts.repo, "repo", "", "Default Git worktree path when no repo argument or MCP root is provided")
	cmd.Flags().StringVar(&opts.appHTML, "app-html", "", "Load the MCP App HTML from this file instead of the embedded bundle")
	return cmd
}

type options struct {
	repo    string
	appHTML string
}

func (o *options) RunE(cmd *cobra.Command, _ []string) error {
	return mcpapp.RunStdio(cmd.Context(), mcpapp.Options{
		Version:     cmd.Root().Version,
		DefaultRepo: cmp.Or(o.repo, os.Getenv("TILLIT_MCP_REPO")),
		AppHTMLPath: cmp.Or(o.appHTML, os.Getenv("TILLIT_MCP_APP_HTML")),
	})
}

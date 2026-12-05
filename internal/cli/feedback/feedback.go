// Package feedback reports recorded validation evidence without running checks.
package feedback

import (
	"context"
	"fmt"

	"github.com/spf13/cobra"

	"github.com/nnutter/tillit/internal/daemon"
	feedbackreport "github.com/nnutter/tillit/internal/feedback"
	"github.com/nnutter/tillit/internal/validator"
)

// New builds the feedback command.
func New() *cobra.Command {
	opts := new(options)
	cmd := &cobra.Command{
		Use:   "feedback",
		Short: "Report recorded validation failures and their output",
		Args:  cobra.NoArgs,
		RunE:  opts.RunE,
	}
	cmd.Flags().Bool("json", false, "Print the report as JSON")
	cmd.Flags().Bool("wait", false, "Wait for all stacks to pass or be skipped, or for a failure or error")
	return cmd
}

type options struct {
	asJSON bool
}

func (o *options) RunE(cmd *cobra.Command, _ []string) error {
	asJSON, err := cmd.Flags().GetBool("json")
	if err != nil {
		return err
	}
	o.asJSON = asJSON
	wait, err := cmd.Flags().GetBool("wait")
	if err != nil {
		return err
	}
	result, err := reportEvidence(cmd.Context(), wait)
	if err != nil {
		return fmt.Errorf("report validation: %w", err)
	}
	report := feedbackreport.Build(result)
	if o.asJSON {
		return feedbackreport.WriteJSON(cmd.OutOrStdout(), report)
	}
	return feedbackreport.WriteText(cmd.OutOrStdout(), report)
}

func reportEvidence(ctx context.Context, wait bool) (validator.BranchResult, error) {
	if wait {
		return validator.WaitEvidence(ctx, ".", daemon.Running)
	}
	return validator.ReportEvidence(ctx, ".")
}

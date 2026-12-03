// Package feedback reports recorded validation evidence without running checks.
package feedback

import (
	"fmt"

	"github.com/spf13/cobra"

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
	result, err := validator.ReportEvidence(cmd.Context(), ".")
	if err != nil {
		return fmt.Errorf("report validation: %w", err)
	}
	report := feedbackreport.Build(result)
	if o.asJSON {
		return feedbackreport.WriteJSON(cmd.OutOrStdout(), report)
	}
	return feedbackreport.WriteText(cmd.OutOrStdout(), report)
}

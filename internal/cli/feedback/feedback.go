// Package feedback reports recorded validation evidence without running checks.
package feedback

import (
	json "encoding/json/v2"
	"fmt"
	"io"
	"strings"

	"github.com/spf13/cobra"

	"github.com/nnutter/tillit/internal/validator"
)

// New builds the feedback command.
func New() *cobra.Command {
	cmd := &cobra.Command{
		Use:   "feedback",
		Short: "Report recorded validation failures and their output",
		Args:  cobra.NoArgs,
		RunE:  run,
	}
	cmd.Flags().Bool("json", false, "Print the report as JSON")
	return cmd
}

// BaseFailureNote explains how to address a failure on the upstream base commit.
const BaseFailureNote = "Upstream base commit failed and cannot be amended; create a fix commit first in Git history instead."

type report struct {
	Version  int            `json:"version"`
	Branch   string         `json:"branch"`
	Tip      string         `json:"tip"`
	Boundary string         `json:"boundary"`
	Summary  map[string]int `json:"summary"`
	Commits  []commitReport `json:"commits"`
}

type commitReport struct {
	validator.BranchOutcome
	Note string `json:"note,omitempty"`
}

func run(cmd *cobra.Command, _ []string) error {
	asJSON, err := cmd.Flags().GetBool("json")
	if err != nil {
		return err
	}
	result, err := validator.ReportEvidence(cmd.Context(), ".")
	if err != nil {
		return fmt.Errorf("report validation: %w", err)
	}
	report := makeReport(result)
	if asJSON {
		return json.MarshalWrite(cmd.OutOrStdout(), report)
	}
	return printReport(cmd.OutOrStdout(), report)
}

func makeReport(result validator.BranchResult) report {
	summary := map[string]int{"passed": 0, "failed": 0, "pending": 0, "running": 0, "error": 0}
	commits := make([]commitReport, 0, len(result.Outcomes))
	for _, commit := range result.Outcomes {
		summary[commit.State.String()]++
		commits = append(commits, commitReport{
			BranchOutcome: commit,
			Note:          baseOutcomeNote(commit),
		})
	}
	return report{
		Version: 1, Branch: result.Snapshot.Branch, Tip: result.Snapshot.Head,
		Boundary: result.Snapshot.Base, Summary: summary, Commits: commits,
	}
}

func baseOutcomeNote(outcome validator.BranchOutcome) string {
	if !outcome.Base {
		return ""
	}
	if _, ok := outcome.State.(validator.StateFailed); !ok {
		return ""
	}
	return BaseFailureNote
}

func printReport(w io.Writer, report report) error {
	var text strings.Builder
	_, _ = fmt.Fprintf(&text, "%s: %d passed, %d failed, %d pending, %d running, %d errors\n",
		report.Branch, report.Summary["passed"], report.Summary["failed"], report.Summary["pending"], report.Summary["running"], report.Summary["error"])
	for _, commit := range report.Commits {
		if commit.Error == "" {
			continue
		}
		printCommitHeader(&text, commit)
		if commit.Reused() {
			_, _ = fmt.Fprintf(&text, "  Tested tip %s\n", commit.TestedTip)
		}
		if commit.Evidence != nil {
			FormatEvidence(&text, commit.Evidence)
		}
	}
	_, err := io.WriteString(w, text.String())
	return err
}

func printCommitHeader(text *strings.Builder, commit commitReport) {
	if commit.Base {
		_, _ = fmt.Fprintf(text, "\n%s %s (base): %s\n", commit.Hash, commit.Subject, commit.Error)
	} else {
		_, _ = fmt.Fprintf(text, "\n%s %s: %s\n", commit.Hash, commit.Subject, commit.Error)
	}
	if commit.Note != "" {
		_, _ = fmt.Fprintf(text, "  %s\n", commit.Note)
	}
}

// FormatEvidence appends a plain-text representation of validation evidence
// to w, including per-failure output and isolated reproduction reruns.
func FormatEvidence(w *strings.Builder, evidence *validator.Evidence) {
	_, _ = fmt.Fprintf(w, "  Command: %q\n", evidence.Command)
	if len(evidence.Failures) == 0 {
		_, _ = fmt.Fprintln(w, strings.TrimRight(evidence.Output, "\n"))
	}
	for _, failure := range evidence.Failures {
		if hasFailureTitle(failure) {
			_, _ = fmt.Fprintf(w, " %s %s %s\n", failure.Kind, failure.Package, failure.Test)
		}
		if failure.Output != "" {
			_, _ = fmt.Fprintln(w, strings.TrimRight(failure.Output, "\n"))
		}
		if failure.OutputTruncated {
			_, _ = fmt.Fprintln(w, "    Failure output truncated")
		}
		printReproductions(w, failure.Reproductions)
	}
	if evidence.OutputTruncated {
		_, _ = fmt.Fprintln(w, "  Command transcript truncated")
	}
}

func isNonEmpty(s string) bool { return s != "" }

func hasFailureTitle(f validator.Failure) bool {
	return isNonEmpty(f.Kind) || isNonEmpty(f.Package) || isNonEmpty(f.Test)
}

func printReproductions(w *strings.Builder, runs []validator.Reproduction) {
	for _, run := range runs {
		_, _ = fmt.Fprintf(w, "    Rerun (%s): %q\n", run.State, run.Command)
	}
}

// Package feedback builds and formats recorded validation evidence reports.
package feedback

import (
	json "encoding/json/v2"
	"fmt"
	"io"
	"strings"

	"github.com/nnutter/tillit/internal/validator"
)

// BaseFailureNote explains how to address a failure on the upstream base commit.
const BaseFailureNote = "Upstream base commit failed and cannot be amended; create a fix commit first in Git history instead."

// Report is the rendered summary of validation evidence for a branch.
type Report struct {
	Version  int            `json:"version"`
	Branch   string         `json:"branch"`
	Tip      string         `json:"tip"`
	Boundary string         `json:"boundary"`
	Summary  map[string]int `json:"summary"`
	Commits  []CommitReport `json:"commits"`
}

// CommitReport pairs a branch outcome with an optional remediation note.
type CommitReport struct {
	validator.BranchOutcome
	Note string `json:"note,omitempty"`
}

// Build constructs a Report from validation outcomes.
func Build(result validator.BranchResult) Report {
	summary := map[string]int{"passed": 0, "skipped": 0, "failed": 0, "pending": 0, "running": 0, "error": 0}
	commits := make([]CommitReport, 0, len(result.Outcomes))
	for _, commit := range result.Outcomes {
		summary[commit.State.String()]++
		commits = append(commits, CommitReport{
			BranchOutcome: commit,
			Note:          baseOutcomeNote(commit),
		})
	}
	return Report{
		Version:  1,
		Branch:   result.Snapshot.Branch,
		Tip:      result.Snapshot.Head,
		Boundary: result.Snapshot.Base,
		Summary:  summary,
		Commits:  commits,
	}
}

// WriteJSON encodes report as JSON to w.
func WriteJSON(w io.Writer, report Report) error {
	return json.MarshalWrite(w, report)
}

// WriteText writes a human-readable summary of report to w.
func WriteText(w io.Writer, report Report) error {
	var text strings.Builder
	_, _ = fmt.Fprintf(&text, "%s: %d passed, %d skipped, %d failed, %d pending, %d running, %d errors\n",
		report.Branch, report.Summary["passed"], report.Summary["skipped"], report.Summary["failed"], report.Summary["pending"], report.Summary["running"], report.Summary["error"])
	for _, commit := range report.Commits {
		if commit.Error == "" {
			continue
		}
		printCommitHeader(&text, commit)
		if commit.Reused() {
			_, _ = fmt.Fprintf(&text, "  Tested tip %s\n", commit.TestedTip)
		}
		printCommitEvidence(&text, commit)
	}
	_, err := io.WriteString(w, text.String())
	return err
}

func printCommitEvidence(w *strings.Builder, commit CommitReport) {
	if len(commit.Tiers) > 1 {
		printTierEvidence(w, commit.Tiers)
		return
	}
	if commit.Evidence != nil {
		FormatEvidence(w, commit.Evidence)
	}
}

func printTierEvidence(w *strings.Builder, tiers []validator.TierOutcome) {
	for _, tier := range tiers {
		if tier.Error == "" {
			if tier.Evidence == nil {
				continue
			}
		}
		_, _ = fmt.Fprintf(w, "  Tier %d (%s)\n", tier.Tier, tier.State)
		if tier.Error != "" {
			_, _ = fmt.Fprintf(w, "  %s\n", tier.Error)
		}
		if tier.Evidence != nil {
			FormatEvidence(w, tier.Evidence)
		}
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

func baseOutcomeNote(outcome validator.BranchOutcome) string {
	if !outcome.Base {
		return ""
	}
	if _, ok := outcome.State.(validator.StateFailed); !ok {
		return ""
	}
	return BaseFailureNote
}

func printCommitHeader(text *strings.Builder, commit CommitReport) {
	if commit.Base {
		_, _ = fmt.Fprintf(text, "\n%s %s (base): %s\n", commit.Hash, commit.Subject, commit.Error)
	} else {
		_, _ = fmt.Fprintf(text, "\n%s %s: %s\n", commit.Hash, commit.Subject, commit.Error)
	}
	if commit.Note != "" {
		_, _ = fmt.Fprintf(text, "  %s\n", commit.Note)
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

package status

import (
	"fmt"
	"strings"

	"charm.land/lipgloss/v2"

	"github.com/nnutter/tillit/internal/gortex"
	"github.com/nnutter/tillit/internal/ui"
	"github.com/nnutter/tillit/internal/validator"
	"github.com/nnutter/tillit/internal/verifier"
)

type validationCounts struct {
	passed, failed, pending, running, errors, skipped int
}

type verificationCounts struct {
	verified, rejected, bypassed, pending, errors, skipped int
}

func countValidation(outcomes []validator.BranchOutcome) (counts validationCounts) {
	for _, o := range outcomes {
		switch o.State.(type) {
		case validator.StatePassed:
			counts.passed++
		case validator.StateSkipped:
			counts.skipped++
		case validator.StateFailed:
			counts.failed++
		case validator.StateError:
			counts.errors++
		case validator.StateRunning:
			counts.running++
		case validator.StatePending, validator.StateRetry, nil:
			counts.pending++
		}
	}
	return
}

func countVerification(outcomes []verifier.BranchOutcome) (counts verificationCounts) {
	for _, o := range outcomes {
		if o.Error != "" {
			counts.errors++
			continue
		}
		if o.Result == nil {
			counts.pending++
			continue
		}
		switch o.Result.Status {
		case verifier.Verified:
			counts.verified++
		case verifier.Rejected:
			counts.rejected++
		case verifier.Bypassed:
			counts.bypassed++
		case verifier.Skipped:
			counts.skipped++
		default:
			counts.pending++
		}
	}
	return
}

func buildSummary(gortexStatus gortex.Status, branch validator.BranchResult, verification verifier.BranchResult, theme ui.Theme) string {
	validation := countValidation(branch.Outcomes)
	verified := countVerification(verification.Outcomes)

	if !theme.ColorEnabled {
		var prefix string
		if gortexStatus.Reportable() {
			prefix = "Gortex:       " + formatGortexSummary(gortexStatus) + "\n"
		}
		return fmt.Sprintf("%sValidation:   %s\nVerification: %s", prefix, plainValidationCounts(validation), plainVerificationCounts(verified))
	}
	return buildColoredSummary(gortexStatus, validation, verified, theme)
}

func buildColoredSummary(gortexStatus gortex.Status, validation validationCounts, verification verificationCounts, theme ui.Theme) string {
	label := theme.SummaryLabel

	var gortexLine string
	if gortexStatus.Reportable() {
		gortexLine = lipgloss.JoinHorizontal(lipgloss.Left,
			label.Render("Gortex:       "),
			gortexSummaryStyle(gortexStatus, theme).Render(formatGortexSummary(gortexStatus)),
		) + "\n"
	}

	validParts := lipgloss.JoinHorizontal(lipgloss.Left,
		label.Render("Validation:   "),
		theme.ValidationPassed.Render(fmt.Sprintf("%d passed", validation.passed)), ", ",
		theme.ValidationFailed.Render(fmt.Sprintf("%d failed", validation.failed)), ", ",
		label.Render(fmt.Sprintf("%d pending", validation.pending)),
		", ", theme.ValidationRunning.Render(fmt.Sprintf("%d running", validation.running)),
		", ", theme.ValidationStyle("skipped").Render(fmt.Sprintf("%d skipped", validation.skipped)),
	)
	if isPositive(validation.errors) {
		validParts = lipgloss.JoinHorizontal(lipgloss.Left,
			validParts, ", ", theme.ValidationError.Render(fmt.Sprintf("%d error", validation.errors)),
		)
	}
	verifParts := lipgloss.JoinHorizontal(lipgloss.Left,
		label.Render("Verification: "),
		theme.VerificationVerified.Render(fmt.Sprintf("%d verified", verification.verified)), ", ",
		theme.VerificationRejected.Render(fmt.Sprintf("%d rejected", verification.rejected)), ", ",
		theme.VerificationBypassed.Render(fmt.Sprintf("%d bypassed", verification.bypassed)), ", ",
		theme.VerificationStyle("skipped").Render(fmt.Sprintf("%d skipped", verification.skipped)),
	)
	verifParts = appendPendingVerif(verifParts, verification.pending, verification.errors, theme, label)
	return gortexLine + validParts + "\n" + verifParts
}

func gortexSummaryStyle(s gortex.Status, theme ui.Theme) lipgloss.Style {
	if s.Degraded {
		return theme.GortexPending
	}
	return theme.GortexStyle(string(s.State))
}

func formatGortexSummary(s gortex.Status) string {
	switch s.State {
	case gortex.StateIndexed:
		return formatGortexIndexed(s)
	case gortex.StateIndexing:
		return formatGortexIndexing(s)
	case gortex.StateStarting:
		return "starting"
	case gortex.StateUntracked:
		return formatGortexUntracked(s)
	case gortex.StateStopped:
		return "stopped"
	case gortex.StateUnavailable:
		if detail := singleLine(s.Detail); detail != "" {
			return "unavailable: " + detail
		}
		return "unavailable"
	default:
		return string(s.State)
	}
}

func singleLine(text string) string {
	return strings.Join(strings.Fields(text), " ")
}

func formatGortexIndexed(s gortex.Status) string {
	label := "indexed"
	if s.Total > 1 {
		label = fmt.Sprintf("indexed (%d/%d)", s.Ready, s.Total)
	}
	if s.Degraded {
		return label + " (degraded)"
	}
	return label
}

func formatGortexIndexing(s gortex.Status) string {
	if s.Total > 1 {
		return fmt.Sprintf("indexing (%d/%d indexed)", s.Ready, s.Total)
	}
	if s.Progress > 0 {
		return fmt.Sprintf("indexing (%d%%)", s.Progress)
	}
	return "indexing"
}

func formatGortexUntracked(s gortex.Status) string {
	if s.Total > 1 {
		if s.Ready > 0 {
			return fmt.Sprintf("not tracked (%d/%d indexed)", s.Ready, s.Total)
		}
	}
	return "not tracked"
}

func plainValidationCounts(counts validationCounts) string {
	return fmt.Sprintf("%d passed, %d failed, %d pending, %d running, %d error, %d skipped",
		counts.passed, counts.failed, counts.pending, counts.running, counts.errors, counts.skipped)
}

func plainVerificationCounts(counts verificationCounts) string {
	return fmt.Sprintf("%d verified, %d rejected, %d bypassed, %d pending, %d error, %d skipped",
		counts.verified, counts.rejected, counts.bypassed, counts.pending, counts.errors, counts.skipped)
}

func appendPendingVerif(parts string, vpending, verr int, theme ui.Theme, label lipgloss.Style) string {
	if isPositive(vpending) || isPositive(verr) {
		parts = lipgloss.JoinHorizontal(lipgloss.Left,
			parts, ", ", label.Render(fmt.Sprintf("%d pending", vpending)),
		)
		if isPositive(verr) {
			parts = lipgloss.JoinHorizontal(lipgloss.Left,
				parts, ", ", theme.VerificationError.Render(fmt.Sprintf("%d error", verr)),
			)
		}
	}
	return parts
}

func isPositive(n int) bool { return n > 0 }

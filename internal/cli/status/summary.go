package status

import (
	"fmt"

	"charm.land/lipgloss/v2"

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

func buildSummary(branch validator.BranchResult, verification verifier.BranchResult, theme ui.Theme) string {
	validation := countValidation(branch.Outcomes)
	verified := countVerification(verification.Outcomes)

	if !theme.ColorEnabled {
		return fmt.Sprintf("Validation:   %s\nVerification: %s", plainValidationCounts(validation), plainVerificationCounts(verified))
	}
	return buildColoredSummary(validation, verified, theme)
}

func buildColoredSummary(validation validationCounts, verification verificationCounts, theme ui.Theme) string {
	label := theme.SummaryLabel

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
	return validParts + "\n" + verifParts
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

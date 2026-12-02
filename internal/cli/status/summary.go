package status

import (
	"fmt"

	"charm.land/lipgloss/v2"

	"github.com/nnutter/tillit/internal/ui"
	"github.com/nnutter/tillit/internal/validator"
	"github.com/nnutter/tillit/internal/verifier"
)

func countValidation(outcomes []validator.BranchOutcome) (passed, failed, pending, running, errCount int) {
	for _, o := range outcomes {
		switch o.State.(type) {
		case validator.StatePassed:
			passed++
		case validator.StateFailed:
			failed++
		case validator.StateError:
			errCount++
		case validator.StateRunning:
			running++
		case validator.StatePending, validator.StateRetry, nil:
			pending++
		}
	}
	return
}

func countVerification(outcomes []verifier.BranchOutcome) (verified, rejected, bypassed, vpending, verr int) {
	for _, o := range outcomes {
		if o.Error != "" {
			verr++
			continue
		}
		if o.Result == nil {
			vpending++
			continue
		}
		switch o.Result.Status {
		case verifier.Verified:
			verified++
		case verifier.Rejected:
			rejected++
		case verifier.Bypassed:
			bypassed++
		default:
			vpending++
		}
	}
	return
}

func buildSummary(branch validator.BranchResult, verification verifier.BranchResult, theme ui.Theme) string {
	passed, failed, pending, running, errCount := countValidation(branch.Outcomes)
	verified, rejected, bypassed, vpending, verr := countVerification(verification.Outcomes)

	if !theme.ColorEnabled {
		return fmt.Sprintf("Validation:   %d passed, %d failed, %d pending, %d running, %d error\nVerification: %d verified, %d rejected, %d bypassed, %d pending, %d error",
			passed, failed, pending, running, errCount,
			verified, rejected, bypassed, vpending, verr)
	}
	return buildColoredSummary(passed, failed, pending, running, errCount, verified, rejected, bypassed, vpending, verr, theme)
}

func buildColoredSummary(passed, failed, pending, running, errCount, verified, rejected, bypassed, vpending, verr int, theme ui.Theme) string {
	label := theme.SummaryLabel

	validParts := lipgloss.JoinHorizontal(lipgloss.Left,
		label.Render("Validation:   "),
		theme.ValidationPassed.Render(fmt.Sprintf("%d passed", passed)), ", ",
		theme.ValidationFailed.Render(fmt.Sprintf("%d failed", failed)), ", ",
		label.Render(fmt.Sprintf("%d pending", pending)),
		", ", theme.ValidationRunning.Render(fmt.Sprintf("%d running", running)),
	)
	if isPositive(errCount) {
		validParts = lipgloss.JoinHorizontal(lipgloss.Left,
			validParts, ", ", theme.ValidationError.Render(fmt.Sprintf("%d error", errCount)),
		)
	}
	verifParts := lipgloss.JoinHorizontal(lipgloss.Left,
		label.Render("Verification: "),
		theme.VerificationVerified.Render(fmt.Sprintf("%d verified", verified)), ", ",
		theme.VerificationRejected.Render(fmt.Sprintf("%d rejected", rejected)), ", ",
		theme.VerificationBypassed.Render(fmt.Sprintf("%d bypassed", bypassed)),
	)
	verifParts = appendPendingVerif(verifParts, vpending, verr, theme, label)
	return validParts + "\n" + verifParts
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

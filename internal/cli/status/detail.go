package status

import (
	"fmt"
	"strings"

	"charm.land/bubbles/v2/key"
	"charm.land/bubbles/v2/viewport"
	"charm.land/lipgloss/v2"

	"github.com/nnutter/tillit/internal/cli/feedback"
	"github.com/nnutter/tillit/internal/ui"
	"github.com/nnutter/tillit/internal/validator"
)

func detailViewportKeyMap() viewport.KeyMap {
	km := viewport.DefaultKeyMap()
	km.PageUp = key.NewBinding(
		key.WithKeys("ctrl+b", "b", "pgup"),
		key.WithHelp("^b/b/pgup", "page up"),
	)
	km.PageDown = key.NewBinding(
		key.WithKeys("ctrl+f", "f", "pgdown"),
		key.WithHelp("^f/f/pgdn", "page down"),
	)
	return km
}

func formatFeedback(outcome validator.BranchOutcome, theme ui.Theme) string {
	var b strings.Builder
	b.WriteString(formatFeedbackHeader(outcome, theme))
	if outcome.Evidence == nil {
		b.WriteString("\n")
		b.WriteString("No feedback recorded for this commit.\n")
		b.WriteString("It is either pending/running (daemon still validating)\nor has passed without evidence (check `tillit feedback --json`).\n")
		return b.String()
	}
	b.WriteString("\n")
	feedback.FormatEvidence(&b, outcome.Evidence)
	return b.String()
}

func formatFeedbackHeader(outcome validator.BranchOutcome, theme ui.Theme) string {
	var b strings.Builder
	header := fmt.Sprintf("Commit %s  %s", ui.ShortHash(outcome.Hash), outcome.Subject)
	if outcome.Base {
		header += " (base)"
	}
	b.WriteString(theme.DetailTitle.Render(header))
	if outcome.Reused() {
		fmt.Fprintf(&b, "\nTested tip %s", outcome.TestedTip)
	}
	b.WriteString("\n")
	b.WriteString(theme.Subtitle.Render(fmt.Sprintf("hash %s  validation: %s", outcome.Hash, outcome.State)))
	b.WriteString("\n")
	if outcome.Error != "" {
		b.WriteString(outcome.Error)
		b.WriteString("\n")
	}
	if isFailedBaseOutcome(outcome) {
		b.WriteString(feedback.BaseFailureNote)
		b.WriteString("\n")
	}
	return b.String()
}

func isFailedBaseOutcome(outcome validator.BranchOutcome) bool {
	if !outcome.Base {
		return false
	}
	_, ok := outcome.State.(validator.StateFailed)
	return ok
}

func overlayWith(_, overlay string, width, height int) string {
	if !shouldOverlay(width, height) {
		return overlay
	}
	return lipgloss.Place(width, height, lipgloss.Center, lipgloss.Center, overlay,
		lipgloss.WithWhitespaceChars(" "),
		lipgloss.WithWhitespaceStyle(lipgloss.NewStyle()),
	)
}

func shouldOverlay(width, height int) bool {
	return isPositive(width) && isPositive(height)
}

func detailFooter(colorEnabled bool) string {
	sep := "  "
	footer := "gg/G top/bottom  ^b/^f page  up/down scroll  esc to close"
	if colorEnabled {
		sep = "  •  "
		footer = "gg/G top/bottom  •  ^b/^f page  •  ↑/↓ scroll  •  esc to close"
	}
	return "r retry" + sep + footer
}

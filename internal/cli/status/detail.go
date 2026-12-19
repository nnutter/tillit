package status

import (
	"fmt"
	"strings"

	"charm.land/bubbles/v2/key"
	"charm.land/bubbles/v2/viewport"
	"charm.land/lipgloss/v2"

	"github.com/nnutter/tillit/internal/feedback"
	"github.com/nnutter/tillit/internal/ui"
	"github.com/nnutter/tillit/internal/validator"
	"github.com/nnutter/tillit/internal/xdesignet"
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
	b.WriteString("\n")
	if len(outcome.Tiers) > 1 {
		writeTierFeedback(&b, outcome.Tiers)
		return b.String()
	}
	if outcome.Evidence == nil {
		b.WriteString("No feedback recorded for this commit.\n")
		return b.String()
	}
	feedback.FormatEvidence(&b, outcome.Evidence)
	return b.String()
}

func writeTierFeedback(b *strings.Builder, tiers []validator.TierOutcome) {
	wrote := false
	for _, tier := range tiers {
		fmt.Fprintf(b, "Tier %d: %s\n", tier.Tier, tier.State)
		if tier.Error != "" {
			b.WriteString(tier.Error)
			b.WriteByte('\n')
		}
		if tier.Evidence != nil {
			feedback.FormatEvidence(b, tier.Evidence)
			wrote = true
		}
		if tier.Error != "" {
			wrote = true
		}
	}
	if !wrote {
		b.WriteString("No feedback recorded for this commit.\n")
	}
}

func formatLiveLog(outcome validator.BranchOutcome, live validator.LiveLog, theme ui.Theme) string {
	var b strings.Builder
	b.WriteString(formatFeedbackHeader(outcome, theme))
	b.WriteString("\n")
	if live.Output == "" {
		b.WriteString("Waiting for validation output…\n")
		return b.String()
	}
	b.WriteString(live.Output)
	if !strings.HasSuffix(live.Output, "\n") {
		b.WriteString("\n")
	}
	if live.Truncated {
		b.WriteString("\n(output truncated)\n")
	}
	return b.String()
}

func isRunningOutcome(outcome validator.BranchOutcome) bool {
	_, ok := outcome.State.(validator.StateRunning)
	return ok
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

func detailButtonItems() []xdesignet.ButtonItem {
	return []xdesignet.ButtonItem{
		xdesignet.Button(btnRetry, "Retry"),
		xdesignet.Button(btnSkip, "Skip"),
		xdesignet.ButtonSeparator(),
		xdesignet.Button(btnClose, "Close"),
	}
}

type overlayHelpKeyMap struct {
	columns [][]key.Binding
}

func (k overlayHelpKeyMap) FullHelp() [][]key.Binding {
	return k.columns
}

func (k overlayHelpKeyMap) ShortHelp() []key.Binding {
	return nil
}

func detailHelpKeyMap() overlayHelpKeyMap {
	return overlayHelpKeyMap{
		columns: [][]key.Binding{
			{
				key.NewBinding(key.WithKeys("up", "k"), key.WithHelp("↑/k", "scroll up")),
				key.NewBinding(key.WithKeys("down", "j"), key.WithHelp("↓/j", "scroll down")),
				key.NewBinding(key.WithKeys("ctrl+b", "b", "pgup"), key.WithHelp("^b/b/pgup", "page up")),
				key.NewBinding(key.WithKeys("ctrl+f", "f", "pgdown"), key.WithHelp("^f/f/pgdn", "page down")),
				key.NewBinding(key.WithKeys("g"), key.WithHelp("gg", "top")),
				key.NewBinding(key.WithKeys("G", "end"), key.WithHelp("G/end", "bottom")),
				key.NewBinding(key.WithKeys("tab", "shift+tab"), key.WithHelp("tab/shift+tab", "buttons")),
			},
			{
				key.NewBinding(key.WithKeys("r"), key.WithHelp("r", "retry")),
				key.NewBinding(key.WithKeys("s"), key.WithHelp("s", "skip")),
				key.NewBinding(key.WithKeys("?"), key.WithHelp("?", "toggle help")),
				key.NewBinding(key.WithKeys("esc", "q"), key.WithHelp("esc/q", "close")),
			},
		},
	}
}

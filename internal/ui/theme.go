package ui

import (
	"fmt"
	"os"
	"strings"

	"charm.land/lipgloss/v2"

	"github.com/nnutter/tillit/internal/xdesignet"
)

// Theme encodes the Tillit design language.
//
// It is intentionally semantic: callers describe meaning
// (validation passed, verification bypassed, daemon running)
// and the theme renders a consistent visual.
//
// All colors are chosen as Light/Dark pairs and selected with
// lipgloss.LightDark so the same code adapts to light and dark
// terminals. When ColorEnabled is false every style is a no-op
// and Render returns plain text - useful for piping and tests.
type Theme struct {
	ColorEnabled bool
	HasDark      bool

	// Title is the main title style.
	Title lipgloss.Style
	// Subtitle is muted secondary text.
	Subtitle lipgloss.Style
	// BranchInfo renders branch, tip and boundary metadata.
	BranchInfo lipgloss.Style
	// DaemonRunning renders the running daemon badge.
	DaemonRunning lipgloss.Style
	// DaemonPaused renders the paused daemon badge.
	DaemonPaused lipgloss.Style
	// DaemonPID renders the running daemon process ID suffix.
	DaemonPID lipgloss.Style
	// DaemonNeedsRestart renders the out-of-sync daemon suffix.
	DaemonNeedsRestart lipgloss.Style
	// BaseMarker renders the base suffix for the upstream base commit.
	BaseMarker lipgloss.Style
	// FixupMarker renders the +N suffix for stacks with fixup commits.
	FixupMarker lipgloss.Style
	// DaemonStopped renders the stopped daemon badge.
	DaemonStopped lipgloss.Style
	// SummaryLabel is the small label for summary items.
	SummaryLabel lipgloss.Style
	// SummaryValue is the numeric/value part of a summary.
	SummaryValue lipgloss.Style
	// Document is the outer padding for the whole view.
	Document lipgloss.Style
	// Section is inner section padding.
	Section lipgloss.Style
	// Help is the footer help text.
	Help lipgloss.Style
	// Alert is a transient message that needs the user's attention.
	Alert lipgloss.Style

	// Validation styles.
	ValidationPassed  lipgloss.Style
	ValidationFailed  lipgloss.Style
	ValidationPending lipgloss.Style
	ValidationRunning lipgloss.Style
	ValidationError   lipgloss.Style

	// Verification styles.
	VerificationVerified lipgloss.Style
	VerificationRejected lipgloss.Style
	VerificationBypassed lipgloss.Style
	VerificationPending  lipgloss.Style
	VerificationError    lipgloss.Style

	// Gortex styles.
	GortexIndexed  lipgloss.Style
	GortexIndexing lipgloss.Style
	GortexPending  lipgloss.Style
	GortexStopped  lipgloss.Style
	GortexError    lipgloss.Style

	// Pull request styles.
	PullRequestOpen   lipgloss.Style
	PullRequestMerged lipgloss.Style
	PullRequestClosed lipgloss.Style

	// Table styles.
	TableHeader   lipgloss.Style
	TableCell     lipgloss.Style
	TableSelected lipgloss.Style
	TableCursor   lipgloss.Style

	// Pop-over / detail styles for feedback view.
	DetailBorder  lipgloss.Style
	DetailTitle   lipgloss.Style
	DetailContent lipgloss.Style
	DetailFooter  lipgloss.Style

	// Interactive button styles.
	Buttons xdesignet.ButtonStyles

	// Semantic symbols.
	SymPassed            string
	SymFailed            string
	SymPending           string
	SymRunningValidation string
	SymError             string
	SymVerified          string
	SymRejected          string
	SymBypassed          string
	SymRunning           string
	SymStopped           string
	SymSelected          string
}

// New creates a theme.
//
// colorEnabled controls whether any color or decoration is emitted.
// hasDark selects the light/dark palette. When colorEnabled is false
// hasDark is ignored.
func New(colorEnabled, hasDark bool) Theme {
	t := Theme{
		ColorEnabled: colorEnabled,
		HasDark:      hasDark,

		SymPassed:            "✓",
		SymFailed:            "✗",
		SymPending:           "○",
		SymRunningValidation: "▶",
		SymError:             "▲",
		SymVerified:          "✓",
		SymRejected:          "✗",
		SymBypassed:          "↷",
		SymRunning:           "▶",
		SymStopped:           "○",
		SymSelected:          "▸",
	}

	if !colorEnabled {
		// All styles remain no-op. Keep them as empty lipgloss styles
		// so Render is plain text.
		t.Title = lipgloss.NewStyle()
		t.Subtitle = lipgloss.NewStyle()
		t.BranchInfo = lipgloss.NewStyle()
		t.DaemonRunning = lipgloss.NewStyle()
		t.DaemonPaused = lipgloss.NewStyle()
		t.DaemonPID = lipgloss.NewStyle()
		t.DaemonNeedsRestart = lipgloss.NewStyle()
		t.BaseMarker = lipgloss.NewStyle()
		t.FixupMarker = lipgloss.NewStyle()
		t.DaemonStopped = lipgloss.NewStyle()
		t.SummaryLabel = lipgloss.NewStyle()
		t.SummaryValue = lipgloss.NewStyle()
		t.Document = lipgloss.NewStyle()
		t.Section = lipgloss.NewStyle()
		t.Help = lipgloss.NewStyle().Faint(true)
		t.Alert = lipgloss.NewStyle().Bold(true)
		t.ValidationPassed = lipgloss.NewStyle()
		t.ValidationFailed = lipgloss.NewStyle()
		t.ValidationPending = lipgloss.NewStyle()
		t.ValidationRunning = lipgloss.NewStyle()
		t.ValidationError = lipgloss.NewStyle()
		t.VerificationVerified = lipgloss.NewStyle()
		t.VerificationRejected = lipgloss.NewStyle()
		t.VerificationBypassed = lipgloss.NewStyle()
		t.VerificationPending = lipgloss.NewStyle()
		t.VerificationError = lipgloss.NewStyle()
		t.GortexIndexed = lipgloss.NewStyle()
		t.GortexIndexing = lipgloss.NewStyle()
		t.GortexPending = lipgloss.NewStyle()
		t.GortexStopped = lipgloss.NewStyle()
		t.GortexError = lipgloss.NewStyle()
		t.PullRequestOpen = lipgloss.NewStyle()
		t.PullRequestMerged = lipgloss.NewStyle()
		t.PullRequestClosed = lipgloss.NewStyle()
		t.TableHeader = lipgloss.NewStyle()
		t.TableCell = lipgloss.NewStyle()
		t.TableSelected = lipgloss.NewStyle()
		t.TableCursor = lipgloss.NewStyle()
		t.DetailBorder = lipgloss.NewStyle()
		t.DetailTitle = lipgloss.NewStyle()
		t.DetailContent = lipgloss.NewStyle()
		t.DetailFooter = lipgloss.NewStyle()
		return t
	}

	ld := lipgloss.LightDark(hasDark)

	// Palette - semantic, not literal hex names.
	// Each pair is (light, dark) to keep contrast on both backgrounds.
	cSuccess := ld(lipgloss.Color("#15803D"), lipgloss.Color("#4ADE80"))
	cDanger := ld(lipgloss.Color("#B91C1C"), lipgloss.Color("#F87171"))
	cWarning := ld(lipgloss.Color("#92400E"), lipgloss.Color("#FBBF24"))
	cMuted := ld(lipgloss.Color("#6B7280"), lipgloss.Color("#9CA3AF"))
	cPrimary := ld(lipgloss.Color("#6D28D9"), lipgloss.Color("#A78BFA"))
	cInfo := ld(lipgloss.Color("#0369A1"), lipgloss.Color("#38BDF8"))

	t.Title = lipgloss.NewStyle().
		Bold(true).
		Foreground(cPrimary)

	t.Subtitle = lipgloss.NewStyle().
		Foreground(cMuted).
		Italic(true)

	t.BranchInfo = lipgloss.NewStyle().
		Foreground(cMuted)

	t.DaemonRunning = lipgloss.NewStyle().
		Bold(true).
		Foreground(cInfo)

	t.DaemonPaused = lipgloss.NewStyle().
		Bold(true).
		Foreground(cWarning)

	t.DaemonPID = lipgloss.NewStyle().
		Foreground(cMuted)

	t.DaemonNeedsRestart = lipgloss.NewStyle().
		Foreground(cWarning)

	t.BaseMarker = lipgloss.NewStyle().
		Foreground(cMuted)

	t.FixupMarker = lipgloss.NewStyle().
		Foreground(cWarning)

	t.DaemonStopped = lipgloss.NewStyle().
		Foreground(cMuted)

	t.SummaryLabel = lipgloss.NewStyle().
		Foreground(cMuted)

	t.SummaryValue = lipgloss.NewStyle().Bold(true)

	t.Document = lipgloss.NewStyle().Padding(1, 2)
	t.Section = lipgloss.NewStyle().Padding(0, 0)
	// Faint help.
	t.Help = lipgloss.NewStyle().
		Foreground(cMuted).
		Italic(true)

	// Alerts stand out from the mutable help text.
	t.Alert = lipgloss.NewStyle().
		Bold(true).
		Foreground(cWarning)

	// Validation - semantic state colors.
	t.ValidationPassed = lipgloss.NewStyle().
		Bold(true).
		Foreground(cSuccess)
	t.ValidationFailed = lipgloss.NewStyle().
		Bold(true).
		Foreground(cDanger)
	t.ValidationPending = lipgloss.NewStyle().
		Foreground(cWarning)
	t.ValidationRunning = lipgloss.NewStyle().
		Bold(true).
		Foreground(cInfo)
	t.ValidationError = lipgloss.NewStyle().
		Bold(true).
		Foreground(cDanger)

	// Verification - distinct hues so validation vs verification are scannable.
	t.VerificationVerified = lipgloss.NewStyle().
		Bold(true).
		Foreground(cSuccess)
	t.VerificationRejected = lipgloss.NewStyle().
		Bold(true).
		Foreground(cDanger)
	t.VerificationBypassed = lipgloss.NewStyle().
		Foreground(cMuted)
	t.VerificationPending = lipgloss.NewStyle().
		Foreground(cMuted)
	t.VerificationError = lipgloss.NewStyle().
		Bold(true).
		Foreground(cDanger)

	// Gortex indexing states reuse the semantic palette.
	t.GortexIndexed = lipgloss.NewStyle().
		Bold(true).
		Foreground(cSuccess)
	t.GortexIndexing = lipgloss.NewStyle().
		Bold(true).
		Foreground(cInfo)
	t.GortexPending = lipgloss.NewStyle().
		Foreground(cWarning)
	t.GortexStopped = lipgloss.NewStyle().
		Foreground(cMuted)
	t.GortexError = lipgloss.NewStyle().
		Bold(true).
		Foreground(cDanger)

	// Pull requests reuse the semantic state colors without badges.
	t.PullRequestOpen = lipgloss.NewStyle().
		Foreground(cInfo)
	t.PullRequestMerged = lipgloss.NewStyle().
		Bold(true).
		Foreground(cSuccess)
	t.PullRequestClosed = lipgloss.NewStyle().
		Foreground(cDanger)

	// Table - keep readable, not noisy.
	t.TableHeader = lipgloss.NewStyle().
		Bold(true).
		Foreground(cPrimary).
		Padding(0, 1)
	t.TableCell = lipgloss.NewStyle().
		Padding(0, 1)
	t.TableSelected = lipgloss.NewStyle().
		Bold(true).
		Foreground(cInfo)
	t.TableCursor = lipgloss.NewStyle().
		Foreground(cInfo)

	// Pop-over detail - centered feedback window.
	t.DetailBorder = lipgloss.NewStyle().
		Border(lipgloss.RoundedBorder()).
		BorderForeground(cPrimary).
		Background(ld(lipgloss.Color("#FFFFFF"), lipgloss.Color("#0F0F0F"))).
		Padding(1, 2)
	t.DetailTitle = lipgloss.NewStyle().
		Bold(true).
		Foreground(cPrimary)
	t.DetailContent = lipgloss.NewStyle().
		Foreground(ld(lipgloss.Color("#1a1a1a"), lipgloss.Color("#dddddd")))
	t.DetailFooter = lipgloss.NewStyle().
		Foreground(cMuted).
		Italic(true)

	t.Buttons = xdesignet.ButtonStyles{
		ColorEnabled: true,
		Focused: lipgloss.NewStyle().
			Bold(true).
			Foreground(ld(lipgloss.Color("#FFFFFF"), lipgloss.Color("#0F0F0F"))).
			Background(cPrimary),
		Blurred: lipgloss.NewStyle().
			Foreground(ld(lipgloss.Color("#1F2937"), lipgloss.Color("#E4E4E7"))).
			Background(ld(lipgloss.Color("#E5E7EB"), lipgloss.Color("#27272A"))),
		Hovered: lipgloss.NewStyle().
			Foreground(ld(lipgloss.Color("#111827"), lipgloss.Color("#FAFAFA"))).
			Background(ld(lipgloss.Color("#D1D5DB"), lipgloss.Color("#3F3F46"))),
		Inactive: lipgloss.NewStyle().
			Foreground(ld(lipgloss.Color("#4B5563"), lipgloss.Color("#A1A1AA"))).
			Background(ld(lipgloss.Color("#F3F4F6"), lipgloss.Color("#18181B"))),
		Separator: lipgloss.NewStyle().
			Foreground(cMuted),
	}

	return t
}

// Default returns a theme auto-detecting color and background.
// It is the same as calling New with detection from the environment.
func Default() Theme {
	colorEnabled := true // lipgloss will downsample when piping via colorprofile
	hasDark := lipgloss.HasDarkBackground(os.Stdin, os.Stdout)
	return New(colorEnabled, hasDark)
}

// BaseBadge renders the base marker for the upstream base commit.
func (t Theme) BaseBadge() string {
	const label = "base"
	if !t.ColorEnabled {
		return label
	}
	return t.BaseMarker.Render(label)
}

// DaemonBadge renders daemon state.
func (t Theme) DaemonBadge(running bool, pid int, needsRestart bool) string {
	if !running {
		if !t.ColorEnabled {
			return "stopped"
		}
		return t.DaemonStopped.Render(t.SymStopped + " stopped")
	}
	badge := "running"
	if t.ColorEnabled {
		badge = t.DaemonRunning.Render(t.SymRunning + " running")
	}
	if pidBadge := t.DaemonPIDBadge(pid); pidBadge != "" {
		badge += " " + pidBadge
	}
	if needsRestart {
		badge += " " + t.DaemonNeedsRestart.Render("(needs restart)")
	}
	return badge
}

// DaemonPIDBadge renders the daemon process ID suffix.
func (t Theme) DaemonPIDBadge(pid int) string {
	if pid <= 0 {
		return ""
	}
	label := fmt.Sprintf("(pid %d)", pid)
	if !t.ColorEnabled {
		return label
	}
	return t.DaemonPID.Render(label)
}

// DaemonPausedBadge renders a paused daemon state.
func (t Theme) DaemonPausedBadge(label string) string {
	if !t.ColorEnabled {
		return label
	}
	return t.DaemonPaused.Render("‖ " + label)
}

// FixupBadge renders the +N marker for a stack with fixup commits to squash.
func (t Theme) FixupBadge(count int) string {
	label := fmt.Sprintf("+%d", count)
	if !t.ColorEnabled {
		return label
	}
	return t.FixupMarker.Render(label)
}

// GortexIcon returns the symbol for a Gortex indexing state.
func (t Theme) GortexIcon(state string) string {
	switch state {
	case "indexed":
		return t.SymPassed
	case "indexing", "starting":
		return t.SymRunning
	case "untracked":
		return t.SymPending
	case "stopped":
		return t.SymStopped
	case "unavailable":
		return t.SymError
	default:
		return t.SymPending
	}
}

// GortexStyle returns the style for a Gortex indexing state.
func (t Theme) GortexStyle(state string) lipgloss.Style {
	switch state {
	case "indexed":
		return t.GortexIndexed
	case "indexing", "starting":
		return t.GortexIndexing
	case "untracked", "degraded":
		return t.GortexPending
	case "stopped":
		return t.GortexStopped
	case "unavailable":
		return t.GortexError
	default:
		return t.GortexStopped
	}
}

// PullRequestLink renders a pull request URL, clickable where the terminal
// supports hyperlinks.
func (t Theme) PullRequestLink(url string) string {
	if !t.ColorEnabled {
		return url
	}
	return t.PullRequestOpen.Underline(true).Hyperlink(url).Render(url)
}

// PullRequestStyle returns the style for a pull request state.
func (t Theme) PullRequestStyle(state string) lipgloss.Style {
	switch state {
	case "merged":
		return t.PullRequestMerged
	case "closed":
		return t.PullRequestClosed
	default:
		return t.PullRequestOpen
	}
}

// SectionTitle renders a section heading.
func (t Theme) SectionTitle(title string) string {
	if !t.ColorEnabled {
		return title
	}
	return lipgloss.NewStyle().
		Bold(true).
		Foreground(lipgloss.Color("#6D28D9")).
		Render(title)
}

// ValidationBadge returns "✓ passed" style badge.
func (t Theme) ValidationBadge(state string) string {
	label := state
	if label == "" {
		label = "pending"
	}
	icon := t.ValidationIcon(state)
	style := t.ValidationStyle(state)
	if !t.ColorEnabled {
		// Plain mode: keep triple "hash subject state" possible
		// callers that need plain triple should use raw state.
		// Here we return icon-less plain for minimal surprise.
		// But for interactive we want icon.
		// Since colorEnabled false, we just return plain label.
		return label
	}
	return style.Render(fmt.Sprintf("%s %s", icon, label))
}

// ValidationIcon returns the symbol for a validation state.
func (t Theme) ValidationIcon(state string) string {
	switch state {
	case "passed":
		return t.SymPassed
	case "failed":
		return t.SymFailed
	case "error":
		return t.SymError
	case "running":
		return t.SymRunningValidation
	case "skipped":
		return t.SymBypassed
	case "pending":
		fallthrough
	default:
		return t.SymPending
	}
}

// ValidationStyle returns the style for a validation state.
func (t Theme) ValidationStyle(state string) lipgloss.Style {
	switch state {
	case "passed":
		return t.ValidationPassed
	case "failed":
		return t.ValidationFailed
	case "error":
		return t.ValidationError
	case "running":
		return t.ValidationRunning
	case "skipped":
		return t.VerificationBypassed
	case "pending":
		fallthrough
	default:
		return t.ValidationPending
	}
}

// VerificationBadge returns a "✓ verified" style badge for a verification status.
func (t Theme) VerificationBadge(status string) string {
	label := status
	if label == "" {
		label = "pending"
	}
	icon := t.VerificationIcon(label)
	style := t.VerificationStyle(label)
	if !t.ColorEnabled {
		return label
	}
	return style.Render(fmt.Sprintf("%s %s", icon, label))
}

// VerificationIcon returns the symbol for a verification status.
func (t Theme) VerificationIcon(status string) string {
	switch status {
	case "verified":
		return t.SymVerified
	case "rejected":
		return t.SymRejected
	case "bypassed":
		return t.SymBypassed
	case "skipped":
		return t.SymBypassed
	case "error":
		return t.SymError
	case "pending":
		fallthrough
	default:
		return t.SymPending
	}
}

// VerificationStyle returns the style for a verification status.
func (t Theme) VerificationStyle(status string) lipgloss.Style {
	switch status {
	case "verified":
		return t.VerificationVerified
	case "rejected":
		return t.VerificationRejected
	case "bypassed", "skipped":
		return t.VerificationBypassed
	case "error":
		return t.VerificationError
	case "pending":
		fallthrough
	default:
		return t.VerificationPending
	}
}

// ShortHash trims a hash to 7 chars for compact display.
func ShortHash(hash string) string {
	if len(hash) <= 7 {
		return hash
	}
	return hash[:7]
}

// JoinHorizontal joins strings with a separator, handling styled strings not specially.
func JoinHorizontal(sep string, parts ...string) string {
	return strings.Join(parts, sep)
}

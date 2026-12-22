package status

import (
	"slices"
	"strings"

	"charm.land/bubbles/v2/help"
	"charm.land/bubbles/v2/key"
	"charm.land/lipgloss/v2"

	"github.com/nnutter/tillit/internal/ui"
)

const columnLegend = "Columns: ID change id  Tn validation tier n  Gx gortex  Va validation  Ve verification  Chg change  Code code  Cmt commits"

func renderExpandedHelp(m model) string {
	if m.compact {
		view := m.help.FullHelpView([][]key.Binding{slices.Concat(m.keys.FullHelp()...)})
		return view + "\n" + renderHelpLegend(m.help.Width(), m.theme)
	}
	columns := expandedHelpColumns(m)
	joined := joinHelpColumns(columns, m.help.FullSeparator, m.help.Styles.FullSeparator)
	if m.help.Width() <= 0 {
		return joined
	}
	if lipgloss.Width(joined) <= m.help.Width() {
		return joined
	}
	return m.help.FullHelpView(m.keys.FullHelp()) + "\n" + renderHelpLegend(m.help.Width(), m.theme)
}

func expandedHelpColumns(m model) []string {
	groups := m.keys.FullHelp()
	columns := make([]string, 0, 4)
	for _, group := range groups {
		columns = append(columns, renderKeyHelpColumn(group, m.help.Styles))
	}
	columns = append(columns,
		renderAbbreviationColumn(m.help.Styles),
		renderSymbolColumn(m.help.Styles, m.theme),
	)
	return columns
}

func renderKeyHelpColumn(bindings []key.Binding, styles help.Styles) string {
	var keys, descriptions []string
	for _, binding := range bindings {
		if !binding.Enabled() {
			continue
		}
		keys = append(keys, binding.Help().Key)
		descriptions = append(descriptions, binding.Help().Desc)
	}
	if len(keys) == 0 {
		return ""
	}
	return pairColumn(styles.FullKey.Render(strings.Join(keys, "\n")), strings.Join(descriptions, "\n"), styles)
}

func renderAbbreviationColumn(styles help.Styles) string {
	keys := strings.Join([]string{"ID", "Tn", "Gx", "Va", "Ve", "Chg", "Code", "Cmt"}, "\n")
	descriptions := strings.Join([]string{
		"change id", "validation tier n", "gortex", "validation", "verification",
		"change", "code", "commits",
	}, "\n")
	return pairColumn(styles.FullKey.Render(keys), descriptions, styles)
}

func renderSymbolColumn(styles help.Styles, theme ui.Theme) string {
	keys := strings.Join(symbolLegendKeys(theme), "\n")
	descriptions := strings.Join(symbolLegendLabels(), "\n")
	return pairColumn(keys, descriptions, styles)
}

func pairColumn(keys, descriptions string, styles help.Styles) string {
	return lipgloss.JoinHorizontal(
		lipgloss.Top,
		keys,
		" ",
		styles.FullDesc.Render(descriptions),
	)
}

func joinHelpColumns(columns []string, separator string, style lipgloss.Style) string {
	var parts []string
	for _, column := range columns {
		if column == "" {
			continue
		}
		if len(parts) > 0 {
			parts = append(parts, style.Render(separator))
		}
		parts = append(parts, column)
	}
	return lipgloss.JoinHorizontal(lipgloss.Top, parts...)
}

func renderHelpLegend(width int, theme ui.Theme) string {
	if width <= 0 {
		width = defaultTableWidth
	}
	symbols := wrapStyledLegend(theme.Help.Render("Symbols:"), symbolLegendEntries(theme), width)
	columns := theme.Help.Render(wrapLegend(columnLegend, width))
	return symbols + "\n" + columns
}

func symbolLegendEntries(theme ui.Theme) []string {
	keys := symbolLegendKeys(theme)
	labels := symbolLegendLabels()
	entries := make([]string, 0, len(keys))
	for i, icon := range keys {
		entries = append(entries, legendEntry(icon, labels[i], theme))
	}
	return entries
}

func symbolLegendKeys(theme ui.Theme) []string {
	return []string{
		validationIcon("passed", theme),
		validationIcon("failed", theme),
		validationIcon("pending", theme),
		validationIcon("running", theme),
		validationIcon("error", theme),
		validationIcon("skipped", theme),
		identityIcon("new", theme),
		identityIcon("stale", theme),
		identityIcon("", theme),
		theme.BaseMarker.Render("═"),
	}
}

func symbolLegendLabels() []string {
	return []string{
		"passed/verified",
		"failed/rejected",
		"pending",
		"running",
		"error",
		"skipped/bypassed",
		"new",
		"stale",
		"not applicable",
		"base",
	}
}

func legendEntry(icon, label string, theme ui.Theme) string {
	return icon + " " + theme.Help.Render(label)
}

func wrapStyledLegend(prefix string, entries []string, width int) string {
	var lines []string
	current := prefix
	hasEntry := false
	for _, entry := range entries {
		separator := "  "
		if !hasEntry {
			separator = " "
		}
		candidate := current + separator + entry
		if lipgloss.Width(candidate) <= width {
			current = candidate
			hasEntry = true
			continue
		}
		if hasEntry {
			lines = append(lines, current)
			current = prefix + " " + entry
			hasEntry = true
			continue
		}
		lines = append(lines, candidate)
		current = prefix
		hasEntry = false
	}
	return strings.Join(append(lines, current), "\n")
}

func wrapLegend(text string, width int) string {
	var lines []string
	var line string
	for word := range strings.FieldsSeq(text) {
		if line == "" {
			line = word
			continue
		}
		candidate := line + " " + word
		if lipgloss.Width(candidate) <= width {
			line = candidate
			continue
		}
		lines = append(lines, line)
		line = word
	}
	if line != "" {
		lines = append(lines, line)
	}
	return strings.Join(lines, "\n")
}

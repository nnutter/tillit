package status

import (
	"maps"
	"slices"
	"strings"

	"charm.land/bubbles/v2/table"

	"github.com/nnutter/tillit/internal/config"
	"github.com/nnutter/tillit/internal/ui"
	"github.com/nnutter/tillit/internal/validator"
)

func canonicalTriggers() []config.Trigger {
	return []config.Trigger{config.TriggerChange, config.TriggerCode, config.TriggerCommits}
}

func visibleTriggers(list []config.Trigger, text string) []config.Trigger {
	if list != nil {
		return selectedTriggers(list)
	}
	parsed := parseTriggerText(text)
	if len(parsed) == 0 {
		return canonicalTriggers()
	}
	return selectedTriggers(parsed)
}

func selectedTriggers(enabled []config.Trigger) []config.Trigger {
	selected := make([]config.Trigger, 0, len(enabled))
	for _, trigger := range canonicalTriggers() {
		if slices.Contains(enabled, trigger) {
			selected = append(selected, trigger)
		}
	}
	return selected
}

func parseTriggerText(text string) []config.Trigger {
	var triggers []config.Trigger
	for part := range strings.SplitSeq(text, ",") {
		trigger := config.Trigger(strings.TrimSpace(part))
		switch trigger {
		case config.TriggerChange, config.TriggerCode, config.TriggerCommits:
			triggers = append(triggers, trigger)
		}
	}
	return triggers
}

func visibleTiers(branch validator.BranchResult) []config.Tier {
	set := make(map[config.Tier]bool)
	for _, outcome := range branch.Outcomes {
		for _, tier := range outcome.Tiers {
			set[tier.Tier] = true
		}
	}
	return slices.Sorted(maps.Keys(set))
}

func tierOutcomeFor(outcome validator.BranchOutcome, tier config.Tier) (validator.TierOutcome, bool) {
	for _, candidate := range outcome.Tiers {
		if candidate.Tier == tier {
			return candidate, true
		}
	}
	return validator.TierOutcome{}, false
}

func validationColumns(tiers []config.Tier) []table.Column {
	if len(tiers) == 0 {
		return []table.Column{{Title: "Va", Width: 2}}
	}
	cols := make([]table.Column, 0, len(tiers))
	for _, tier := range tiers {
		title := "T" + tier.String()
		cols = append(cols, table.Column{Title: title, Width: max(2, len(title))})
	}
	return cols
}

func identityColumns(triggers []config.Trigger) []table.Column {
	cols := make([]table.Column, 0, len(triggers))
	for _, trigger := range triggers {
		cols = append(cols, identityColumn(trigger))
	}
	return cols
}

func identityColumn(trigger config.Trigger) table.Column {
	switch trigger {
	case config.TriggerChange:
		return table.Column{Title: "Chg", Width: 3}
	case config.TriggerCode:
		return table.Column{Title: "Code", Width: 4}
	case config.TriggerCommits:
		return table.Column{Title: "Cmt", Width: 3}
	default:
		return table.Column{}
	}
}

func subjectColumnWidth(tableWidth int, cols []table.Column, padding, minWidth int) int {
	used := padding * (len(cols) + 1)
	for _, col := range cols {
		used += col.Width
	}
	return max(minWidth, tableWidth-used)
}

func validationIcon(state string, theme ui.Theme) string {
	return theme.ValidationStyle(state).Render(theme.ValidationIcon(state))
}

func verificationIcon(state string, theme ui.Theme) string {
	return theme.VerificationStyle(state).Render(theme.VerificationIcon(state))
}

func identityIcon(state string, theme ui.Theme) string {
	switch state {
	case "ok":
		return theme.ValidationPassed.Render(theme.SymPassed)
	case "new":
		return theme.ValidationRunning.Render("+")
	case "stale":
		return theme.ValidationPending.Render("~")
	default:
		return theme.BaseMarker.Render("—")
	}
}

func identityState(status validator.IdentityStatus, trigger config.Trigger) string {
	switch trigger {
	case config.TriggerChange:
		return status.Change
	case config.TriggerCode:
		return status.Code
	case config.TriggerCommits:
		return status.Commits
	default:
		return ""
	}
}

func validationCells(item validator.BranchOutcome, tiers []config.Tier, theme ui.Theme) []string {
	if len(tiers) == 0 {
		return []string{validationIcon(stateName(item.State), theme)}
	}
	cells := make([]string, 0, len(tiers))
	for _, tier := range tiers {
		outcome, ok := tierOutcomeFor(item, tier)
		if !ok {
			cells = append(cells, theme.BaseMarker.Render("—"))
			continue
		}
		cells = append(cells, validationIcon(stateName(outcome.State), theme))
	}
	return cells
}

func identityCells(item validator.BranchOutcome, triggers []config.Trigger, theme ui.Theme) []string {
	cells := make([]string, 0, len(triggers))
	for _, trigger := range triggers {
		if item.Base {
			cells = append(cells, theme.BaseMarker.Render("═"))
			continue
		}
		cells = append(cells, identityIcon(identityState(item.Identities, trigger), theme))
	}
	return cells
}

func stateName(state validator.State) string {
	if state == nil {
		return "pending"
	}
	return state.String()
}

func emptyRow(cols []table.Column, label string) table.Row {
	row := make(table.Row, len(cols))
	for i := range row {
		row[i] = ""
	}
	row[len(row)-1] = label
	return row
}

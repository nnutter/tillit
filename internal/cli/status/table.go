package status

import (
	"strings"

	"charm.land/bubbles/v2/table"

	"github.com/nnutter/tillit/internal/config"
	statusdata "github.com/nnutter/tillit/internal/status"
	"github.com/nnutter/tillit/internal/ui"
	"github.com/nnutter/tillit/internal/validator"
	"github.com/nnutter/tillit/internal/verifier"
)

const (
	defaultTableWidth = 80
	fullViewPadding   = 4
	shortHashWidth    = 7
)

func tableStyles(theme ui.Theme, compact bool) table.Styles {
	styles := table.DefaultStyles()
	if theme.ColorEnabled {
		styles = table.Styles{
			Header:   theme.TableHeader,
			Cell:     theme.TableCell,
			Selected: theme.TableSelected,
		}
	}
	if compact {
		styles.Cell = styles.Cell.Padding(0, 1, 0, 0)
		styles.Header = styles.Header.Padding(0, 1, 0, 0)
	}
	return styles
}

func buildTableData(branch validator.BranchResult, verification verifier.BranchResult, theme ui.Theme, triggers []config.Trigger, cursor, tableWidth int, showHashes bool) ([]table.Column, []table.Row) {
	ids := statusdata.StackIDs(branch.Snapshot.Stacks)
	fixups := statusdata.StackFixups(branch.Snapshot.Stacks)
	idWidth := shortHashWidth
	for tip, id := range ids {
		idWidth = max(idWidth, tableIDWidth(id, fixups[tip]))
	}
	tiers := statusdata.VisibleTiers(branch)
	cols := fullColumns(triggers, showHashes, idWidth, tableWidth, tiers)

	if showHashes {
		ids = nil // The row builder falls back to commit hashes.
	}
	subjectWidth := cols[len(cols)-1].Width
	return cols, buildTableRows(branch, verification, theme, cursor, cols, tiers, triggers, subjectWidth, ids, fixups)
}

func fullColumns(triggers []config.Trigger, showHashes bool, idWidth, tableWidth int, tiers []config.Tier) []table.Column {
	cols := []table.Column{
		{Title: "", Width: 1},
		{Title: tableIDTitle(showHashes), Width: idWidth},
	}
	cols = append(cols, validationColumns(tiers)...)
	cols = append(cols, table.Column{Title: "Ve", Width: 2})
	cols = append(cols, identityColumns(triggers)...)
	subjectWidth := subjectColumnWidth(tableWidth, cols, 2, 1)
	return append(cols, table.Column{Title: "Subject", Width: subjectWidth})
}

func tableIDTitle(showHashes bool) string {
	if showHashes {
		return "Hash"
	}
	return "ID"
}

func buildTableRows(branch validator.BranchResult, verification verifier.BranchResult, theme ui.Theme, cursor int, cols []table.Column, tiers []config.Tier, triggers []config.Trigger, subjectWidth int, ids map[string]string, fixups map[string]int) []table.Row {
	byHash := verificationByHash(verification)

	var rows []table.Row
	for i, item := range branch.Outcomes {
		row := table.Row{
			selectionIndicator(i, cursor, theme),
			appendFixupBadge(statusdata.IDForTip(ids, item.Hash), fixups[item.Hash], theme),
		}
		row = append(row, validationCells(item, tiers, theme)...)
		row = append(row, verificationIcon(verificationState(byHash[item.Hash]), theme))
		row = append(row, identityCells(item, triggers, theme)...)
		row = append(row, truncateSubject(abbreviateSubject(item.Subject), subjectWidth))
		rows = append(rows, row)
	}
	if len(rows) == 0 {
		rows = append(rows, emptyRow(cols, "No commits selected for this branch"))
	}
	return rows
}

func abbreviateSubject(subject string) string {
	if rest, ok := strings.CutPrefix(subject, "Refactor: "); ok {
		return "RF: " + rest
	}
	return subject
}

func selectionIndicator(row, cursor int, theme ui.Theme) string {
	if row == cursor {
		return theme.SymSelected
	}
	return " "
}

func verificationByHash(verification verifier.BranchResult) map[string]verifier.BranchOutcome {
	byHash := make(map[string]verifier.BranchOutcome, len(verification.Outcomes))
	for _, out := range verification.Outcomes {
		byHash[out.Hash] = out
	}
	return byHash
}

func verificationState(out verifier.BranchOutcome) string {
	if out.Error != "" {
		return "error"
	}
	if out.Result == nil {
		return "pending"
	}
	return string(out.Result.Status)
}

func truncateSubject(s string, maxLen int) string {
	if len(s) <= maxLen {
		return s
	}
	if maxLen <= 3 {
		return s[:maxLen]
	}
	return s[:maxLen-3] + "..."
}

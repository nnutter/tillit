package status

import (
	"charm.land/bubbles/v2/table"

	"github.com/nnutter/tillit/internal/ui"
	"github.com/nnutter/tillit/internal/validator"
	"github.com/nnutter/tillit/internal/verifier"
)

const (
	defaultTableWidth = 80
	minSubjectWidth   = 14
	fixedColumnsWidth = 57 // Include two padding cells per column, including Subject.
)

func tableStyles(theme ui.Theme) table.Styles {
	if !theme.ColorEnabled {
		return table.DefaultStyles()
	}
	return table.Styles{
		Header:   theme.TableHeader,
		Cell:     theme.TableCell,
		Selected: theme.TableSelected,
	}
}

func buildTableData(branch validator.BranchResult, verification verifier.BranchResult, theme ui.Theme, cursor, tableWidth int) ([]table.Column, []table.Row) {
	ids := stackIDs(branch.Snapshot.Stacks)
	fixups := stackFixups(branch.Snapshot.Stacks)
	idWidth := 7
	for tip, id := range ids {
		idWidth = max(idWidth, tableIDWidth(id, fixups[tip]))
	}
	subjectWidth := max(minSubjectWidth, tableWidth-fixedColumnsWidth-idWidth)
	cols := []table.Column{
		{Title: "", Width: 1},
		{Title: "ID", Width: idWidth},
		{Title: "Validation", Width: 10},
		{Title: "Verification", Width: 12},
		{Title: "Change", Width: 6},
		{Title: "Code", Width: 5},
		{Title: "Commits", Width: 7},
		{Title: "Subject", Width: subjectWidth},
	}

	return cols, buildTableRows(branch, verification, theme, cursor, subjectWidth, ids, fixups)
}

func buildTableRows(branch validator.BranchResult, verification verifier.BranchResult, theme ui.Theme, cursor, subjectWidth int, ids map[string]string, fixups map[string]int) []table.Row {
	byHash := make(map[string]verifier.BranchOutcome, len(verification.Outcomes))
	for _, out := range verification.Outcomes {
		byHash[out.Hash] = out
	}

	var rows []table.Row
	for i, item := range branch.Outcomes {
		indicator := " "
		if i == cursor {
			indicator = theme.SymSelected
		}
		id := formatTableID(idForTip(ids, item.Hash), fixups[item.Hash], theme)
		val := theme.ValidationBadge(item.State.String())
		vOut := byHash[item.Hash]
		verif := verificationBadge(vOut, theme)
		change, code, commits := item.Identities.Change, item.Identities.Code, item.Identities.Commits
		if item.Base {
			badge := theme.BaseBadge()
			change, code, commits = badge, badge, badge
		}
		subject := truncateSubject(item.Subject, subjectWidth)

		rows = append(rows, table.Row{indicator, id, val, verif, change, code, commits, subject})
	}
	if len(rows) == 0 {
		rows = []table.Row{{" ", "", "", "", "", "", "", "No commits selected for this branch"}}
	}
	return rows
}

func verificationBadge(out verifier.BranchOutcome, theme ui.Theme) string {
	if out.Error != "" {
		return theme.VerificationBadge("error")
	}
	if out.Result == nil {
		return theme.VerificationBadge("pending")
	}
	return theme.VerificationBadge(string(out.Result.Status))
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

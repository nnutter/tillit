package status

import (
	"strings"

	"charm.land/bubbles/v2/table"

	"github.com/nnutter/tillit/internal/ui"
	"github.com/nnutter/tillit/internal/validator"
	"github.com/nnutter/tillit/internal/verifier"
)

const (
	defaultTableWidth = 80
	fullViewPadding   = 4
	minSubjectWidth   = 14
	shortHashWidth    = 7
	validationWidth   = 10
	verificationWidth = 12
	fixedColumnsWidth = 57 // Include two padding cells per column, including Subject.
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

func buildTableData(branch validator.BranchResult, verification verifier.BranchResult, theme ui.Theme, cursor, tableWidth int, showHashes bool) ([]table.Column, []table.Row) {
	ids := stackIDs(branch.Snapshot.Stacks)
	fixups := stackFixups(branch.Snapshot.Stacks)
	idWidth := shortHashWidth
	for tip, id := range ids {
		idWidth = max(idWidth, tableIDWidth(id, fixups[tip]))
	}
	subjectWidth := max(minSubjectWidth, tableWidth-fixedColumnsWidth-idWidth)
	cols := []table.Column{
		{Title: "", Width: 1},
		{Title: tableIDTitle(showHashes), Width: idWidth},
		{Title: "Validation", Width: validationWidth},
		{Title: "Verification", Width: verificationWidth},
		{Title: "Change", Width: 6},
		{Title: "Code", Width: 5},
		{Title: "Commits", Width: 7},
		{Title: "Subject", Width: subjectWidth},
	}

	if showHashes {
		ids = nil // The row builder falls back to commit hashes.
	}
	return cols, buildTableRows(branch, verification, theme, cursor, subjectWidth, ids, fixups)
}

func tableIDTitle(showHashes bool) string {
	if showHashes {
		return "Hash"
	}
	return "ID"
}

func buildTableRows(branch validator.BranchResult, verification verifier.BranchResult, theme ui.Theme, cursor, subjectWidth int, ids map[string]string, fixups map[string]int) []table.Row {
	byHash := verificationByHash(verification)

	var rows []table.Row
	for i, item := range branch.Outcomes {
		indicator := selectionIndicator(i, cursor, theme)
		val := theme.ValidationBadge(item.State.String())
		verif := theme.VerificationBadge(verificationState(byHash[item.Hash]))
		id := appendFixupBadge(idForTip(ids, item.Hash), fixups[item.Hash], theme)
		change, code, commits := item.Identities.Change, item.Identities.Code, item.Identities.Commits
		if item.Base {
			badge := theme.BaseBadge()
			change, code, commits = badge, badge, badge
		}
		subject := truncateSubject(abbreviateSubject(item.Subject), subjectWidth)

		rows = append(rows, table.Row{indicator, id, val, verif, change, code, commits, subject})
	}
	if len(rows) == 0 {
		rows = []table.Row{{" ", "", "", "", "", "", "", "No commits selected for this branch"}}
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

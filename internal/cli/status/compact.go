package status

import (
	"fmt"
	"strings"

	"charm.land/bubbles/v2/table"

	"github.com/nnutter/tillit/internal/ui"
	"github.com/nnutter/tillit/internal/validator"
	"github.com/nnutter/tillit/internal/verifier"
)

const compactMaxWidth = 56

func compactTableData(branch validator.BranchResult, verification verifier.BranchResult, theme ui.Theme, cursor, width int) ([]table.Column, []table.Row) {
	const checkWidth = 2
	const identityWidth = 5
	const fixedWidth = 1 + 2*checkWidth + identityWidth + 6 // Selection, checks, identities, and padding.
	ids, idWidth := compactCommitIDs(branch.Outcomes)
	cols := []table.Column{
		{Width: 1},
		{Title: "ID", Width: idWidth},
		{Title: "Va", Width: checkWidth},
		{Title: "Ve", Width: checkWidth},
		{Title: " CCC", Width: identityWidth},
		{Title: "Subject", Width: max(1, width-fixedWidth-idWidth)},
	}

	byHash := verificationByHash(verification)
	fixups := stackFixups(branch.Snapshot.Stacks)
	rows := make([]table.Row, 0, len(branch.Outcomes))
	for i, item := range branch.Outcomes {
		rows = append(rows, table.Row{
			selectionIndicator(i, cursor, theme),
			ids[i],
			" " + compactValidationIcon(item.State.String(), theme),
			" " + compactVerificationIcon(verificationState(byHash[item.Hash]), theme),
			compactIdentities(item, theme),
			appendFixupBadge(abbreviateSubject(item.Subject), fixups[item.Hash], theme),
		})
	}
	if len(rows) == 0 {
		rows = append(rows, table.Row{" ", "", "", "", "", "No commits"})
	}
	return cols, rows
}

func compactCommitIDs(outcomes []validator.BranchOutcome) ([]string, int) {
	prefixCounts := make(map[string]int)
	for _, outcome := range outcomes {
		for i := range len(outcome.Hash) {
			prefixCounts[outcome.Hash[:i+1]]++
		}
	}
	ids := make([]string, len(outcomes))
	width := len("ID")
	for i, outcome := range outcomes {
		id := shortestCommitPrefix(outcome.Hash, prefixCounts)
		ids[i] = id
		width = max(width, len(id))
	}
	return ids, width
}

func shortestCommitPrefix(hash string, prefixCounts map[string]int) string {
	for i := range len(hash) {
		prefix := hash[:i+1]
		if prefixCounts[prefix] == 1 {
			return prefix
		}
	}
	return hash
}

func compactIdentities(item validator.BranchOutcome, theme ui.Theme) string {
	if item.Base {
		return theme.BaseMarker.Render("═ ═ ═")
	}
	return strings.Join([]string{
		compactIdentityIcon(item.Identities.Change, theme),
		compactIdentityIcon(item.Identities.Code, theme),
		compactIdentityIcon(item.Identities.Commits, theme),
	}, " ")
}

func compactIdentityIcon(state string, theme ui.Theme) string {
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

func compactValidationIcon(state string, theme ui.Theme) string {
	return theme.ValidationStyle(state).Render(theme.ValidationIcon(state))
}

func compactVerificationIcon(state string, theme ui.Theme) string {
	icon := theme.VerificationIcon(state)
	if state == "bypassed" {
		icon = "–"
	}
	return theme.VerificationStyle(state).Render(icon)
}

type compactCount struct {
	icon  string
	count int
}

func compactCounts(label string, counts ...compactCount) string {
	parts := []string{label}
	for _, count := range counts {
		if count.count > 0 {
			parts = append(parts, fmt.Sprintf("%s %d", count.icon, count.count))
		}
	}
	if len(parts) == 1 {
		return label + " 0"
	}
	return strings.Join(parts, " ")
}

func compactSummary(branch validator.BranchResult, verification verifier.BranchResult, theme ui.Theme) string {
	va := countValidation(branch.Outcomes)
	ve := countVerification(verification.Outcomes)
	return compactCounts("Va",
		compactCount{compactValidationIcon("passed", theme), va.passed},
		compactCount{compactValidationIcon("failed", theme), va.failed},
		compactCount{compactValidationIcon("pending", theme), va.pending},
		compactCount{compactValidationIcon("running", theme), va.running},
		compactCount{compactValidationIcon("error", theme), va.errors},
		compactCount{compactValidationIcon("skipped", theme), va.skipped},
	) + "\n" + compactCounts("Ve",
		compactCount{compactVerificationIcon("verified", theme), ve.verified},
		compactCount{compactVerificationIcon("rejected", theme), ve.rejected},
		compactCount{compactVerificationIcon("pending", theme), ve.pending},
		compactCount{compactVerificationIcon("bypassed", theme), ve.bypassed},
		compactCount{compactVerificationIcon("error", theme), ve.errors},
		compactCount{compactVerificationIcon("skipped", theme), ve.skipped},
	)
}

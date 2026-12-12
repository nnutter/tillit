package status

import (
	"cmp"
	"fmt"
	"strings"

	"charm.land/bubbles/v2/table"

	"github.com/nnutter/tillit/internal/ui"
	"github.com/nnutter/tillit/internal/validator"
	"github.com/nnutter/tillit/internal/verifier"
)

// compactFallbackWidth is the compact table width used until the terminal
// reports its size.
const compactFallbackWidth = 56

func compactTableData(branch validator.BranchResult, verification verifier.BranchResult, theme ui.Theme, cursor, width int, showHashes bool) ([]table.Column, []table.Row) {
	const checkWidth = 2
	const identityWidth = 5
	const fixedWidth = 1 + 2*checkWidth + identityWidth + 6 // Selection, checks, identities, and padding.
	ids, idWidth := compactIdentifiers(branch, showHashes)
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

func compactIdentifiers(branch validator.BranchResult, showHashes bool) ([]string, int) {
	identifiers := make([]string, len(branch.Outcomes))
	for i, outcome := range branch.Outcomes {
		identifiers[i] = outcome.Hash
	}
	useCompactChangeIDs(branch, identifiers)

	prefixCounts := make(map[string]int)
	for _, id := range identifiers {
		for i := range len(id) {
			prefixCounts[id[:i+1]]++
		}
	}
	width := len("ID")
	for i, id := range identifiers {
		identifiers[i] = compactIdentifierPrefix(id, prefixCounts)
		width = max(width, len(identifiers[i]))
	}
	if showHashes {
		for i, outcome := range branch.Outcomes {
			identifiers[i] = outcome.Hash[:min(width, len(outcome.Hash))]
		}
	}
	return identifiers, width
}

func useCompactChangeIDs(branch validator.BranchResult, identifiers []string) {
	changeIDs := make(map[string]string, len(branch.Snapshot.Stacks))
	for _, stack := range branch.Snapshot.Stacks {
		changeIDs[stack.Tip] = stack.ChangeID
	}
	counts := make(map[string]int)
	for _, outcome := range branch.Outcomes {
		counts[changeIDs[outcome.Hash]]++
	}
	for i, outcome := range branch.Outcomes {
		id := changeIDs[outcome.Hash]
		if counts[id] == 1 {
			identifiers[i] = cmp.Or(id, outcome.Hash)
		}
	}
}

func compactIdentifierPrefix(id string, prefixCounts map[string]int) string {
	start := 1
	if strings.HasPrefix(id, "I") {
		start = 2 // Keep at least one digit after the Change-Id prefix.
	}
	for length := start; length <= len(id); length++ {
		prefix := id[:length]
		if prefixCounts[prefix] == 1 {
			return prefix
		}
	}
	return id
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

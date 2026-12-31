package status

import (
	"cmp"
	"fmt"
	"strings"

	"charm.land/bubbles/v2/table"

	"github.com/nnutter/tillit/internal/config"
	"github.com/nnutter/tillit/internal/gortex"
	statusdata "github.com/nnutter/tillit/internal/status"
	"github.com/nnutter/tillit/internal/ui"
	"github.com/nnutter/tillit/internal/validator"
	"github.com/nnutter/tillit/internal/verifier"
)

// compactFallbackWidth is the compact table width used until the terminal
// reports its size.
const compactFallbackWidth = 56

func compactTableData(branch validator.BranchResult, verification verifier.BranchResult, theme ui.Theme, triggers []config.Trigger, cursor, width int, showHashes bool) ([]table.Column, []table.Row) {
	ids, idWidth := compactIdentifiers(branch, showHashes)
	tiers := statusdata.VisibleTiers(branch)
	cols := compactColumns(triggers, width, idWidth, tiers)
	subjectWidth := cols[len(cols)-1].Width

	byHash := verificationByHash(verification)
	fixups := statusdata.StackFixups(branch.Snapshot.Stacks)
	rows := make([]table.Row, 0, len(branch.Outcomes))
	for i, item := range branch.Outcomes {
		row := table.Row{selectionIndicator(i, cursor, theme), ids[i]}
		row = append(row, validationCells(item, tiers, theme)...)
		row = append(row, verificationIcon(verificationState(byHash[item.Hash]), theme))
		row = append(row, identityCells(item, triggers, theme)...)
		row = append(row, truncateSubject(appendFixupBadge(abbreviateSubject(item.Subject), fixups[item.Hash], theme), subjectWidth))
		rows = append(rows, row)
	}
	if len(rows) == 0 {
		rows = append(rows, emptyRow(cols, "No commits"))
	}
	return cols, rows
}

func compactColumns(triggers []config.Trigger, width, idWidth int, tiers []config.Tier) []table.Column {
	cols := []table.Column{
		{Width: 1},
		{Title: "ID", Width: idWidth},
	}
	cols = append(cols, validationColumns(tiers)...)
	cols = append(cols, table.Column{Title: "Ve", Width: 2})
	cols = append(cols, identityColumns(triggers)...)
	subjectWidth := subjectColumnWidth(width, cols, 1, 1)
	return append(cols, table.Column{Title: "Subject", Width: subjectWidth})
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

func compactGortexLine(s gortex.Status, theme ui.Theme) string {
	if !s.Reportable() {
		return ""
	}
	icon := theme.GortexIcon(string(s.State))
	style := gortexSummaryStyle(s, theme)
	return "Gx " + style.Render(icon+" "+formatGortexSummary(s)) + "\n"
}

func compactSummary(gortexStatus gortex.Status, branch validator.BranchResult, verification verifier.BranchResult, theme ui.Theme) string {
	va := statusdata.CountValidation(branch.Outcomes)
	ve := statusdata.CountVerification(verification.Outcomes)
	return compactGortexLine(gortexStatus, theme) + compactCounts("Va",
		compactCount{validationIcon("passed", theme), va.Passed},
		compactCount{validationIcon("failed", theme), va.Failed},
		compactCount{validationIcon("pending", theme), va.Pending},
		compactCount{validationIcon("running", theme), va.Running},
		compactCount{validationIcon("error", theme), va.Errors},
		compactCount{validationIcon("skipped", theme), va.Skipped},
	) + "\n" + compactCounts("Ve",
		compactCount{verificationIcon("verified", theme), ve.Verified},
		compactCount{verificationIcon("rejected", theme), ve.Rejected},
		compactCount{verificationIcon("pending", theme), ve.Pending},
		compactCount{verificationIcon("bypassed", theme), ve.Bypassed},
		compactCount{verificationIcon("error", theme), ve.Errors},
		compactCount{verificationIcon("skipped", theme), ve.Skipped},
	)
}

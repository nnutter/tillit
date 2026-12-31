package status

import (
	"fmt"

	tea "charm.land/bubbletea/v2"

	statusdata "github.com/nnutter/tillit/internal/status"
	"github.com/nnutter/tillit/internal/validator"
)

func statusProgramStatus(outcomes []validator.BranchOutcome, rebasing, quitting bool) *tea.ProgramStatus {
	if rebasing {
		if quitting {
			return &tea.ProgramStatus{State: tea.ProgramStateIdle, App: "tillit"}
		}
		return &tea.ProgramStatus{
			State:   tea.ProgramStateBlocked,
			App:     "tillit",
			Message: rebaseReason,
		}
	}
	return validationProgramStatus(outcomes, quitting)
}

func validationProgramStatus(outcomes []validator.BranchOutcome, quitting bool) *tea.ProgramStatus {
	total := len(outcomes)
	if total == 0 {
		return &tea.ProgramStatus{
			State:   tea.ProgramStateIdle,
			App:     "tillit",
			Message: "No commits to validate",
		}
	}

	counts := statusdata.CountValidation(outcomes)
	failedTotal := counts.Failed + counts.Errors

	var ps *tea.ProgramStatus
	switch {
	case counts.Running > 0:
		completed := counts.Passed + counts.Skipped + failedTotal
		ps = &tea.ProgramStatus{
			State:       tea.ProgramStateWorking,
			App:         "tillit",
			Progress:    (completed * 100) / total,
			HasProgress: true,
			Message:     fmt.Sprintf("Validating (%d/%d)", completed, total),
		}
	case failedTotal > 0:
		ps = &tea.ProgramStatus{
			State:   tea.ProgramStateError,
			App:     "tillit",
			Message: fmt.Sprintf("%d/%d failed", failedTotal, total),
		}
	case counts.Pending > 0:
		ps = &tea.ProgramStatus{
			State:   tea.ProgramStateBlocked,
			App:     "tillit",
			Message: fmt.Sprintf("%d/%d pending", counts.Pending, total),
		}
	default:
		ps = &tea.ProgramStatus{
			State:   tea.ProgramStateDone,
			App:     "tillit",
			Message: fmt.Sprintf("%d/%d passed", counts.Passed, total),
		}
		if counts.Skipped > 0 {
			ps.Message = fmt.Sprintf("%d passed, %d skipped", counts.Passed, counts.Skipped)
		}
	}

	if quitting && isTransientProgramState(ps.State) {
		return &tea.ProgramStatus{
			State: tea.ProgramStateIdle,
			App:   "tillit",
		}
	}
	return ps
}

func isTransientProgramState(state tea.ProgramState) bool {
	switch state {
	case tea.ProgramStateWorking, tea.ProgramStateBlocked:
		return true
	default:
		return false
	}
}

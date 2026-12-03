package validator

import (
	"context"

	"github.com/nnutter/tillit/internal/repository"
	"github.com/nnutter/tillit/internal/statedb"
)

// ReportBranch reports cached validation for every commit in a branch snapshot.
// It neither runs validation nor changes the checkout or validation records.
func ReportBranch(ctx context.Context, repoPath string) (BranchResult, error) {
	return reportBranch(ctx, repoPath, false)
}

// ReportEvidence includes the recorded commands and output in the branch report.
func ReportEvidence(ctx context.Context, repoPath string) (BranchResult, error) {
	return reportBranch(ctx, repoPath, true)
}

func reportBranch(ctx context.Context, repoPath string, includeEvidence bool) (BranchResult, error) {
	snapshot, err := repository.SnapshotStacks(ctx, repoPath)
	if err != nil {
		return BranchResult{}, err
	}
	repo, gitDir, err := repository.Open(repoPath)
	if err != nil {
		return BranchResult{}, err
	}
	defer func() { _ = repo.Close() }()
	db, _, err := statedb.OpenReadOnly(ctx, gitDir, "branch_validation")
	if err != nil {
		return BranchResult{}, err
	}
	if db != nil {
		defer func() { _ = db.Close() }()
	}
	store, err := readValidationStore(ctx, db, includeEvidence)
	if err != nil {
		return BranchResult{}, err
	}
	result := BranchResult{Snapshot: snapshot}
	for _, stack := range snapshot.Stacks {
		if err := ctx.Err(); err != nil {
			return result, err
		}
		validation, err := lookupStackValidation(ctx, store, repo, gitDir, stack, stack.Tip == snapshot.Base)
		if err != nil {
			return result, err
		}
		result.Outcomes = append(result.Outcomes, validation.outcome)
	}
	return result, nil
}

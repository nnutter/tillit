package validator

import (
	"context"
	"database/sql"

	"github.com/nnutter/commitstack"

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
	return reportSnapshot(ctx, snapshot, includeEvidence, false)
}

func reportSnapshot(ctx context.Context, snapshot commitstack.Snapshot, includeEvidence, wait bool) (BranchResult, error) {
	repo, gitDir, err := repository.Open(snapshot.Repo)
	if err != nil {
		return BranchResult{}, err
	}
	defer func() { _ = repo.Close() }()
	db, _, err := statedb.OpenReadOnly(ctx, gitDir, "branch_validation")
	if err != nil {
		return BranchResult{}, err
	}
	if db == nil {
		return readSnapshot(ctx, snapshot, repo, gitDir, validationStore{})
	}
	defer func() { _ = db.Close() }()
	tx, err := db.BeginTx(ctx, new(sql.TxOptions{ReadOnly: true}))
	if err != nil {
		return BranchResult{}, err
	}
	defer func() { _ = tx.Rollback() }()
	if wait {
		result, err := readSnapshotFrom(ctx, snapshot, repo, gitDir, tx, false)
		if err != nil {
			return result, err
		}
		if !validationComplete(result) {
			return result, nil
		}
	}
	return readSnapshotFrom(ctx, snapshot, repo, gitDir, tx, includeEvidence)
}

func readSnapshotFrom(ctx context.Context, snapshot commitstack.Snapshot, repo repoType, gitDir string, tx *sql.Tx, includeEvidence bool) (BranchResult, error) {
	store, err := readValidationStore(ctx, tx, includeEvidence)
	if err != nil {
		return BranchResult{}, err
	}
	return readSnapshot(ctx, snapshot, repo, gitDir, store)
}

func readSnapshot(ctx context.Context, snapshot commitstack.Snapshot, repo repoType, gitDir string, store validationStore) (BranchResult, error) {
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

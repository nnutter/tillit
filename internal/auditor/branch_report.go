package auditor

import (
	"context"
	"database/sql"
	"errors"
	"net/url"
	"os"
	"path/filepath"

	"github.com/nnutter/tillit/internal/repository"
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
	db, err := openBranchReport(ctx, gitDir)
	if err != nil {
		return BranchResult{}, err
	}
	if db != nil {
		defer func() { _ = db.Close() }()
	}
	hasEvidence, err := reportEvidenceColumn(ctx, db, includeEvidence)
	if err != nil {
		return BranchResult{}, err
	}
	result := BranchResult{Snapshot: snapshot}
	for _, stack := range snapshot.Stacks {
		if err := ctx.Err(); err != nil {
			return result, err
		}
		validation, err := lookupStackValidation(ctx, db, hasEvidence, repo, gitDir, stack)
		if err != nil {
			return result, err
		}
		result.Outcomes = append(result.Outcomes, validation.outcome)
	}
	return result, nil
}

func reportEvidenceColumn(ctx context.Context, db *sql.DB, includeEvidence bool) (bool, error) {
	if !includeEvidence {
		return false, nil
	}
	if db == nil {
		return false, nil
	}
	return branchValidationColumn(ctx, db, "evidence")
}

func openBranchReport(ctx context.Context, gitDir string) (*sql.DB, error) {
	path := filepath.Join(gitDir, "tillit", "state.db")
	if _, err := os.Stat(path); errors.Is(err, os.ErrNotExist) {
		return nil, nil
	} else if err != nil {
		return nil, err
	}
	u := url.URL{Scheme: "file", Path: path, RawQuery: "mode=ro&_pragma=busy_timeout(5000)"}
	db, err := sql.Open("sqlite", u.String())
	if err != nil {
		return nil, err
	}
	var exists int
	err = db.QueryRowContext(ctx, `SELECT count(*) FROM sqlite_master WHERE type='table' AND name='branch_validation'`).Scan(&exists)
	if err != nil {
		_ = db.Close()
		return nil, err
	}
	if exists == 0 {
		_ = db.Close()
		return nil, nil
	}
	return db, nil
}

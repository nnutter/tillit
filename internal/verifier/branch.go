package verifier

import (
	"context"
	"database/sql"
	json "encoding/json/v2"
	"errors"
	"fmt"
	"runtime"
	"strings"

	"github.com/nnutter/commitstack"

	"github.com/nnutter/tillit/internal/repository"
	"github.com/nnutter/tillit/internal/statedb"
	"github.com/nnutter/tillit/internal/validator"
)

// BranchOutcome is one independent static verification result. A nil Result
// means no result is recorded; Error describes an analysis failure, not a proof.
type BranchOutcome struct {
	Hash   string
	Result *Result
	Error  string
}

// BranchResult associates one static outcome with each selected commit stack.
type BranchResult struct {
	Snapshot commitstack.Snapshot
	Outcomes []BranchOutcome
}

// Settled reports whether every commit stack has a completed verification
// result with no analysis error to retry.
func (r BranchResult) Settled() bool {
	for _, outcome := range r.Outcomes {
		if outcome.Error != "" {
			return false
		}
		if outcome.Result == nil {
			return false
		}
	}
	return true
}

// VerifyBranch analyzes uncached inputs. Recorded transient errors are retried
// on the next run.
func VerifyBranch(ctx context.Context, repoPath string) (BranchResult, error) {
	return branch(ctx, repoPath, true)
}

// ReportBranch checks eligibility and reports cached results without running
// analysis or changing verification state.
func ReportBranch(ctx context.Context, repoPath string) (BranchResult, error) {
	return branch(ctx, repoPath, false)
}

// ReportSnapshot checks eligibility and reports cached results for an
// already-captured validation report, which also supplies skip decisions.
func ReportSnapshot(ctx context.Context, repoPath, gitDir string, validation validator.BranchResult) (BranchResult, error) {
	return branchSnapshot(ctx, repoPath, gitDir, validation, false)
}

// ResetVerification clears the cached verification result for the selected
// stack tip so the next verification pass re-runs analysis.
func ResetVerification(ctx context.Context, repoPath, hash string) (bool, error) {
	snapshot, err := repository.SnapshotStacks(ctx, repoPath)
	if err != nil {
		return false, err
	}
	for _, stack := range snapshot.Stacks {
		if stack.Tip == hash {
			return ResetStackVerification(ctx, repoPath, stack)
		}
	}
	return false, nil
}

// ResetStackVerification clears the cached verification result for a stack
// already resolved by the caller.
func ResetStackVerification(ctx context.Context, repoPath string, stack commitstack.Stack) (bool, error) {
	return resetStackVerification(ctx, repoPath, stack)
}

func resetStackVerification(ctx context.Context, repoPath string, stack commitstack.Stack) (bool, error) {
	if stack.PatchHash == "" {
		return false, nil
	}
	gitDir, err := repository.GitDir(repoPath)
	if err != nil {
		return false, err
	}
	db, ok, err := statedb.OpenExisting(ctx, gitDir, "semantic_verification_by_patch")
	if err != nil {
		return false, err
	}
	if !ok {
		return false, nil
	}
	defer func() { _ = db.Close() }()
	res, err := db.ExecContext(ctx, `
		DELETE FROM semantic_verification_by_patch
		WHERE patch_hash = ? AND analyzer = ? AND language = ? AND runtime = ?
	`, stack.PatchHash, AnalyzerVersion, languageVersion, runtime.Version())
	if err != nil {
		return false, fmt.Errorf("reset verification for %s: %w", stack.Tip, err)
	}
	n, err := res.RowsAffected()
	return n > 0, err
}

func branch(ctx context.Context, repoPath string, verify bool) (BranchResult, error) {
	validation, err := validator.ReportBranch(ctx, repoPath)
	if err != nil {
		return BranchResult{}, err
	}
	gitDir, err := repository.GitDir(repoPath)
	if err != nil {
		return BranchResult{}, err
	}
	return branchSnapshot(ctx, repoPath, gitDir, validation, verify)
}

func branchSnapshot(ctx context.Context, repoPath, gitDir string, validation validator.BranchResult, verify bool) (BranchResult, error) {
	db, err := openVerificationState(ctx, gitDir, verify)
	if err != nil {
		return BranchResult{}, err
	}
	if db != nil {
		defer func() { _ = db.Close() }()
	}
	result := BranchResult{Snapshot: validation.Snapshot}
	for i, stack := range validation.Snapshot.Stacks {
		if err := ctx.Err(); err != nil {
			return result, err
		}
		if _, skipped := validation.Outcomes[i].State.(validator.StateSkipped); skipped {
			result.Outcomes = append(result.Outcomes, BranchOutcome{Hash: stack.Tip, Result: new(Result{Status: Skipped})})
			continue
		}
		outcome, err := branchStack(ctx, db, repoPath, stack, verify)
		if err != nil {
			return result, err
		}
		result.Outcomes = append(result.Outcomes, outcome)
	}
	return result, nil
}

func openVerificationState(ctx context.Context, gitDir string, write bool) (*sql.DB, error) {
	if !write {
		db, _, err := statedb.OpenReadOnly(ctx, gitDir, "semantic_verification_by_patch")
		return db, err
	}
	db, err := statedb.Open(ctx, gitDir)
	if err != nil {
		return nil, err
	}
	// The former tip-only table contains no proof inputs. Leave it intact and
	// populate the new cache as stacks are verified.
	_, err = db.ExecContext(ctx, `CREATE TABLE IF NOT EXISTS semantic_verification_by_patch (
		patch_hash TEXT NOT NULL, analyzer TEXT NOT NULL, language TEXT NOT NULL, runtime TEXT NOT NULL,
		path TEXT NOT NULL, before_blob TEXT NOT NULL, after_blob TEXT NOT NULL,
		commit_hash TEXT NOT NULL, result TEXT NOT NULL,
		PRIMARY KEY (patch_hash, analyzer, language, runtime, path, before_blob, after_blob)
	)`)
	if err != nil {
		_ = db.Close()
		return nil, fmt.Errorf("create verification state: %w", err)
	}
	return db, nil
}

func branchStack(ctx context.Context, db *sql.DB, repo string, stack commitstack.Stack, verify bool) (BranchOutcome, error) {
	outcome := BranchOutcome{Hash: stack.Tip}
	if stack.Base == "" {
		outcome.Result = new(bypassedCommit("commit must have exactly one parent"))
		return outcome, nil
	}
	if stack.PatchHash == "" {
		outcome.Result = new(bypassedCommit(singleFileChangeRequired))
		return outcome, nil
	}
	input, reason, err := discoverVerificationInput(ctx, repo, stack.Base, stack.Tip)
	if err != nil {
		return stackAnalysisError(ctx, outcome, err)
	}
	if reason != "" {
		outcome.Result = new(bypassedCommit(reason))
		return outcome, nil
	}
	if db == nil {
		return outcome, nil
	}
	return resolveVerification(ctx, db, repo, stack, input, verify)
}

func resolveVerification(ctx context.Context, db *sql.DB, repo string, stack commitstack.Stack, input verificationInput, verify bool) (BranchOutcome, error) {
	outcome, err := readVerification(ctx, db, stack, input)
	if err != nil {
		return outcome, err
	}
	if !verify {
		return outcome, nil
	}
	if outcome.Result != nil {
		return outcome, nil
	}
	checked, err := analyzeVerificationInput(ctx, repo, input)
	if err != nil {
		outcome, err = stackAnalysisError(ctx, outcome, err)
		if err != nil {
			return outcome, err
		}
		return outcome, recordVerificationValue(ctx, db, stack, input, "error:"+outcome.Error)
	}
	raw, err := json.Marshal(checked)
	if err != nil {
		return outcome, fmt.Errorf("encode verification for %s: %w", stack.Tip, err)
	}
	if err := recordVerificationValue(ctx, db, stack, input, string(raw)); err != nil {
		return outcome, err
	}
	outcome.Result, outcome.Error = &checked, ""
	return outcome, nil
}

func stackAnalysisError(ctx context.Context, outcome BranchOutcome, err error) (BranchOutcome, error) {
	if ctx.Err() != nil {
		return outcome, ctx.Err()
	}
	outcome.Error = err.Error()
	return outcome, nil
}

func readVerification(ctx context.Context, db *sql.DB, stack commitstack.Stack, input verificationInput) (BranchOutcome, error) {
	outcome := BranchOutcome{Hash: stack.Tip}
	var raw, testedTip string
	err := db.QueryRowContext(ctx, `
		SELECT result, commit_hash FROM semantic_verification_by_patch
		WHERE patch_hash=? AND analyzer=? AND language=? AND runtime=? AND path=? AND before_blob=? AND after_blob=?
	`, stack.PatchHash, AnalyzerVersion, languageVersion, runtime.Version(), input.path, input.beforeBlob, input.afterBlob).
		Scan(&raw, &testedTip)
	if errors.Is(err, sql.ErrNoRows) {
		return outcome, nil
	}
	if err != nil {
		return outcome, fmt.Errorf("read verification for %s: %w", stack.Tip, err)
	}
	if lastError, ok := strings.CutPrefix(raw, "error:"); ok {
		if testedTip == stack.Tip {
			outcome.Error = lastError
		}
		return outcome, nil
	}
	var cached Result
	if err := json.Unmarshal([]byte(raw), &cached); err != nil {
		return outcome, nil
	}
	if cached.Status.valid() {
		outcome.Result = &cached
	}
	return outcome, nil
}

func recordVerificationValue(ctx context.Context, db *sql.DB, stack commitstack.Stack, input verificationInput, value string) error {
	_, err := db.ExecContext(ctx, `
		INSERT OR REPLACE INTO semantic_verification_by_patch
			(patch_hash, analyzer, language, runtime, path, before_blob, after_blob, commit_hash, result)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?)
	`, stack.PatchHash, AnalyzerVersion, languageVersion, runtime.Version(), input.path, input.beforeBlob, input.afterBlob, stack.Tip, value)
	if err != nil {
		return fmt.Errorf("record verification for %s: %w", stack.Tip, err)
	}
	return nil
}

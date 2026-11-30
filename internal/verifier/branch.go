package verifier

import (
	"context"
	"database/sql"
	json "encoding/json/v2"
	"errors"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"runtime"
	"strings"

	_ "modernc.org/sqlite"

	"github.com/nnutter/commitstack"

	"github.com/nnutter/tillit/internal/repository"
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
	repo, gitDir, err := repository.Open(repoPath)
	if err != nil {
		return false, err
	}
	defer func() { _ = repo.Close() }()
	path := filepath.Join(gitDir, "tillit", "state.db")
	if _, err := os.Stat(path); errors.Is(err, os.ErrNotExist) {
		return false, nil
	} else if err != nil {
		return false, fmt.Errorf("stat verification state: %w", err)
	}
	db, err := openVerificationState(ctx, path, true)
	if err != nil {
		return false, err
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
	snapshot, err := repository.SnapshotStacks(ctx, repoPath)
	if err != nil {
		return BranchResult{}, err
	}
	repo, gitDir, err := repository.Open(repoPath)
	if err != nil {
		return BranchResult{}, err
	}
	defer func() { _ = repo.Close() }()
	db, err := openVerificationState(ctx, filepath.Join(gitDir, "tillit", "state.db"), verify)
	if err != nil {
		return BranchResult{}, err
	}
	if db != nil {
		defer func() { _ = db.Close() }()
	}
	result := BranchResult{Snapshot: snapshot}
	for _, stack := range snapshot.Stacks {
		if err := ctx.Err(); err != nil {
			return result, err
		}
		outcome, err := branchStack(ctx, db, repoPath, stack, verify)
		if err != nil {
			return result, err
		}
		result.Outcomes = append(result.Outcomes, outcome)
	}
	return result, nil
}

func openVerificationState(ctx context.Context, path string, write bool) (*sql.DB, error) {
	if !write {
		return openVerificationReport(ctx, path)
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return nil, fmt.Errorf("create state directory: %w", err)
	}
	db, err := sql.Open("sqlite", (&url.URL{Scheme: "file", Path: path, RawQuery: "_pragma=busy_timeout(5000)"}).String())
	if err != nil {
		return nil, fmt.Errorf("open verification state: %w", err)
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

func openVerificationReport(ctx context.Context, path string) (*sql.DB, error) {
	_, err := os.Stat(path)
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("stat verification state: %w", err)
	}
	u := &url.URL{Scheme: "file", Path: path, RawQuery: "mode=ro&_pragma=busy_timeout(5000)"}
	db, err := sql.Open("sqlite", u.String())
	if err != nil {
		return nil, fmt.Errorf("open verification state: %w", err)
	}
	var exists int
	err = db.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM sqlite_master WHERE type='table' AND name='semantic_verification_by_patch')`).Scan(&exists)
	if err != nil {
		_ = db.Close()
		return nil, fmt.Errorf("read verification schema: %w", err)
	}
	if exists == 0 {
		_ = db.Close()
		return nil, nil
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

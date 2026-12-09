package verifier_test

import (
	"database/sql"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
	_ "modernc.org/sqlite"

	"github.com/nnutter/tillit/internal/repository"
	"github.com/nnutter/tillit/internal/validator"
	"github.com/nnutter/tillit/internal/verifier"
)

func TestBranchVerificationRetriesReportedError(t *testing.T) {
	repo := verificationBranch(t, "")
	// Warm the stack patch cache so only verification needs the hidden blob.
	_, err := verifier.ReportBranch(t.Context(), repo)
	require.NoError(t, err)
	blob := gitTest(t, repo, "rev-parse", "HEAD:a.go")
	object := filepath.Join(repo, ".git", "objects", blob[:2], blob[2:])
	hidden := filepath.Join(t.TempDir(), "blob")
	require.NoError(t, os.Rename(object, hidden))

	first, err := verifier.VerifyBranch(t.Context(), repo)
	require.NoError(t, err)
	require.Len(t, first.Outcomes, 2)
	require.Equal(t, verifier.Bypassed, first.Outcomes[0].Result.Status)
	require.Nil(t, first.Outcomes[1].Result)
	require.Contains(t, first.Outcomes[1].Error, "git command failed")
	report, err := verifier.ReportBranch(t.Context(), repo)
	require.NoError(t, err)
	require.Equal(t, first, report)

	require.NoError(t, os.Rename(hidden, object))
	retried, err := verifier.VerifyBranch(t.Context(), repo)
	require.NoError(t, err)
	require.Empty(t, retried.Outcomes[1].Error)
	require.Equal(t, verifier.Verified, retried.Outcomes[1].Result.Status)
	report, err = verifier.ReportBranch(t.Context(), repo)
	require.NoError(t, err)
	require.Equal(t, retried, report)
}

func TestBranchVerificationPersistence(t *testing.T) {
	repo := verificationBranch(t, "")
	writeTestFile(t, repo, "note", "change")
	gitTest(t, repo, "add", ".")
	gitTest(t, repo, "commit", "-qm", "bypassed")
	tip := gitTest(t, repo, "rev-parse", "HEAD^")
	path := filepath.Join(repo, ".git", "tillit", "state.db")
	before, err := verifier.ReportBranch(t.Context(), repo)
	require.NoError(t, err)
	require.Len(t, before.Outcomes, 3)
	require.Equal(t, verifier.Bypassed, before.Outcomes[0].Result.Status)
	require.Nil(t, before.Outcomes[1].Result)
	_, err = os.Stat(path)
	require.ErrorIs(t, err, os.ErrNotExist)
	// An old validation table used this name; semantic results must not touch it.
	require.NoError(t, os.MkdirAll(filepath.Dir(path), 0o755))
	legacy, err := sql.Open("sqlite", path)
	require.NoError(t, err)
	_, err = legacy.ExecContext(t.Context(), `CREATE TABLE verification (commit_hash TEXT NOT NULL, patch_id TEXT NOT NULL, change_id TEXT NOT NULL, passed INTEGER NOT NULL, created TEXT NOT NULL); INSERT INTO verification VALUES ('legacy', '', '', 1, 'then')`)
	require.NoError(t, err)
	_, err = legacy.ExecContext(t.Context(), `CREATE TABLE semantic_verification (
		commit_hash TEXT NOT NULL, analyzer TEXT NOT NULL, language TEXT NOT NULL, runtime TEXT NOT NULL,
		result TEXT NOT NULL, PRIMARY KEY (commit_hash, analyzer, language, runtime)
	)`)
	require.NoError(t, err)
	_, err = legacy.ExecContext(t.Context(), `INSERT INTO semantic_verification VALUES (?, ?, ?, ?, '{"Status":"rejected","Reason":"tip-only result"}')`,
		tip, verifier.AnalyzerVersion, "go1.27", runtime.Version())
	require.NoError(t, err)
	require.NoError(t, legacy.Close())
	before, err = verifier.ReportBranch(t.Context(), repo)
	require.NoError(t, err)
	require.Nil(t, before.Outcomes[1].Result)
	first, err := verifier.VerifyBranch(t.Context(), repo)
	require.NoError(t, err)
	require.Len(t, first.Outcomes, 3)
	require.Equal(t, verifier.Bypassed, first.Outcomes[0].Result.Status)
	require.Equal(t, verifier.Verified, first.Outcomes[1].Result.Status)
	require.Equal(t, verifier.Bypassed, first.Outcomes[2].Result.Status)
	report, err := verifier.ReportBranch(t.Context(), repo)
	require.NoError(t, err)
	require.Equal(t, first, report)
	db, err := sql.Open("sqlite", path)
	require.NoError(t, err)
	defer func() { _ = db.Close() }()
	var legacyCount int
	require.NoError(t, db.QueryRowContext(t.Context(), `SELECT COUNT(*) FROM verification WHERE passed=1`).Scan(&legacyCount))
	require.Equal(t, 1, legacyCount)
	_, err = db.ExecContext(t.Context(), `UPDATE semantic_verification_by_patch SET analyzer='old' WHERE commit_hash=?`, first.Outcomes[1].Hash)
	require.NoError(t, err)
	report, err = verifier.ReportBranch(t.Context(), repo)
	require.NoError(t, err)
	require.Nil(t, report.Outcomes[1].Result)
	require.Equal(t, verifier.Bypassed, report.Outcomes[2].Result.Status)
	again, err := verifier.VerifyBranch(t.Context(), repo)
	require.NoError(t, err)
	require.Equal(t, first, again)

	// Out-of-spec cached state (e.g. legacy "unsupported" status) self-heals.
	_, err = db.ExecContext(t.Context(), `UPDATE semantic_verification_by_patch SET result='{"Status":"unsupported","Reason":"old"}' WHERE commit_hash=?`, first.Outcomes[1].Hash)
	require.NoError(t, err)
	report, err = verifier.ReportBranch(t.Context(), repo)
	require.NoError(t, err)
	require.Nil(t, report.Outcomes[1].Result)
	healed, err := verifier.VerifyBranch(t.Context(), repo)
	require.NoError(t, err)
	require.Equal(t, verifier.Verified, healed.Outcomes[1].Result.Status)
	report, err = verifier.ReportBranch(t.Context(), repo)
	require.NoError(t, err)
	require.Equal(t, healed, report)
}

const (
	beforeRename = "package p\nfunc f() int { var x = 1; return x }\n"
	afterRename  = "package p\nfunc f() int { var value = 1; return value }\n"
)

func verificationBranch(t *testing.T, extra string) string {
	t.Helper()
	repo := t.TempDir()
	gitTest(t, repo, "init", "-q", "-b", "feature")
	writeTestFile(t, repo, "a.go", beforeRename+extra)
	gitTest(t, repo, "add", ".")
	gitTest(t, repo, "commit", "-qm", "base")
	gitTest(t, repo, "branch", "base")
	gitTest(t, repo, "config", "push.default", "current")
	gitTest(t, repo, "config", "branch.feature.remote", ".")
	gitTest(t, repo, "config", "branch.feature.merge", "refs/heads/base")
	writeTestFile(t, repo, "a.go", afterRename+extra)
	gitTest(t, repo, "add", ".")
	gitTest(t, repo, "commit", "-qm", "rename")
	return repo
}

func TestBranchVerificationReusesProofOnlyForMatchingInputs(t *testing.T) {
	const trailing = "\n\n\n\nfunc unrelated() int { return 1 }\n"
	repo := verificationBranch(t, trailing)
	first, err := verifier.VerifyBranch(t.Context(), repo)
	require.NoError(t, err)
	require.Equal(t, verifier.Verified, first.Outcomes[1].Result.Status)
	original := first.Snapshot.Stacks[1]

	// The read-only report can show the original proof immediately after a rewrite.
	gitTest(t, repo, "commit", "--amend", "-qm", "rewrite")
	rewritten, err := verifier.ReportBranch(t.Context(), repo)
	require.NoError(t, err)
	require.NotEqual(t, original.Tip, rewritten.Outcomes[1].Hash)
	require.Equal(t, original.PatchHash, rewritten.Snapshot.Stacks[1].PatchHash)
	require.Equal(t, first.Outcomes[1].Result, rewritten.Outcomes[1].Result)

	// This declaration sits beyond the diff context and changes both blobs.
	gitTest(t, repo, "switch", "-q", "base")
	writeTestFile(t, repo, "a.go", beforeRename+"\n\n\n\ntype unrelated int\n")
	gitTest(t, repo, "add", ".")
	gitTest(t, repo, "commit", "-qm", "upstream declaration")
	gitTest(t, repo, "switch", "-q", "feature")
	gitTest(t, repo, "rebase", "base")
	rebased, err := verifier.ReportBranch(t.Context(), repo)
	require.NoError(t, err)
	require.Equal(t, original.PatchHash, rebased.Snapshot.Stacks[1].PatchHash)
	require.Nil(t, rebased.Outcomes[1].Result)
	rechecked, err := verifier.VerifyBranch(t.Context(), repo)
	require.NoError(t, err)
	require.Equal(t, verifier.Bypassed, rechecked.Outcomes[1].Result.Status)
	require.Contains(t, rechecked.Outcomes[1].Result.Reason, "before:")

	// Even matching blobs cannot prove a change when the file gains a sibling.
	gitTest(t, repo, "switch", "-q", "base")
	gitTest(t, repo, "reset", "--hard", original.Base)
	writeTestFile(t, repo, "sibling.go", "package p\n")
	gitTest(t, repo, "add", ".")
	gitTest(t, repo, "commit", "-qm", "upstream sibling")
	gitTest(t, repo, "switch", "-q", "feature")
	gitTest(t, repo, "rebase", "--onto", "base", rebased.Snapshot.Base)
	ineligible, err := verifier.ReportBranch(t.Context(), repo)
	require.NoError(t, err)
	require.Equal(t, original.PatchHash, ineligible.Snapshot.Stacks[1].PatchHash)
	require.Equal(t, verifier.Bypassed, ineligible.Outcomes[1].Result.Status)
	require.Equal(t, "Go file has a sibling Go file", ineligible.Outcomes[1].Result.Reason)
}

func TestResetVerificationClearsCachedResult(t *testing.T) {
	repo := verificationBranch(t, "")

	verified, err := verifier.VerifyBranch(t.Context(), repo)
	require.NoError(t, err)
	require.Len(t, verified.Outcomes, 2)
	require.Equal(t, verifier.Bypassed, verified.Outcomes[0].Result.Status)
	require.NotNil(t, verified.Outcomes[1].Result)
	require.Equal(t, verifier.Verified, verified.Outcomes[1].Result.Status)

	tip := verified.Outcomes[1].Hash
	reset, err := verifier.ResetVerification(t.Context(), repo, tip)
	require.NoError(t, err)
	require.True(t, reset)

	pending, err := verifier.ReportBranch(t.Context(), repo)
	require.NoError(t, err)
	require.Nil(t, pending.Outcomes[1].Result)

	rerun, err := verifier.VerifyBranch(t.Context(), repo)
	require.NoError(t, err)
	require.NotNil(t, rerun.Outcomes[1].Result)
	require.Equal(t, verifier.Verified, rerun.Outcomes[1].Result.Status)
}

func TestBranchVerificationIncludesBaseCommit(t *testing.T) {
	// Single-parent base commit with a verifiable rename is verified.
	repo := t.TempDir()
	gitTest(t, repo, "init", "-q", "-b", "base")
	writeTestFile(t, repo, "a.go", beforeRename)
	gitTest(t, repo, "add", ".")
	gitTest(t, repo, "commit", "-qm", "root")
	writeTestFile(t, repo, "a.go", afterRename)
	gitTest(t, repo, "add", ".")
	gitTest(t, repo, "commit", "-qm", "upstream rename")
	gitTest(t, repo, "switch", "-q", "-c", "feature")
	gitTest(t, repo, "config", "branch.feature.remote", ".")
	gitTest(t, repo, "config", "branch.feature.merge", "refs/heads/base")

	verified, err := verifier.VerifyBranch(t.Context(), repo)
	require.NoError(t, err)
	require.Len(t, verified.Outcomes, 1)
	require.NotNil(t, verified.Outcomes[0].Result)
	require.Equal(t, verifier.Verified, verified.Outcomes[0].Result.Status)

	// Merge base commit is bypassed with single-parent reason.
	gitTest(t, repo, "switch", "-q", "base")
	gitTest(t, repo, "switch", "-q", "-c", "side", "HEAD^")
	writeTestFile(t, repo, "side.txt", "side\n")
	gitTest(t, repo, "add", ".")
	gitTest(t, repo, "commit", "-qm", "side")
	gitTest(t, repo, "switch", "-q", "base")
	gitTest(t, repo, "merge", "--no-ff", "-qm", "merge side", "side")
	gitTest(t, repo, "switch", "-q", "feature")
	gitTest(t, repo, "reset", "--hard", "base")

	merged, err := verifier.VerifyBranch(t.Context(), repo)
	require.NoError(t, err)
	require.Len(t, merged.Outcomes, 1)
	require.NotNil(t, merged.Outcomes[0].Result)
	require.Equal(t, verifier.Bypassed, merged.Outcomes[0].Result.Status)
	require.Equal(t, "commit must have exactly one parent", merged.Outcomes[0].Result.Reason)
}

func TestReportSnapshotCachesDiscoveryWithoutRecursiveTreeWalk(t *testing.T) {
	repo := verificationBranch(t, "")
	writeTestFile(t, repo, "note.txt", "bypassed\n")
	gitTest(t, repo, "add", ".")
	gitTest(t, repo, "commit", "-qm", "bypassed")
	validation, err := validator.ReportBranch(t.Context(), repo)
	require.NoError(t, err)
	gitDir, err := repository.GitDir(repo)
	require.NoError(t, err)

	logPath := installGitLogWrapper(t)
	first, err := verifier.ReportSnapshot(t.Context(), repo, gitDir, validation)
	require.NoError(t, err)
	require.Len(t, first.Outcomes, 3)

	firstCalls, err := os.ReadFile(logPath)
	require.NoError(t, err)
	require.NotContains(t, string(firstCalls), "ls-tree -r")

	require.NoError(t, os.WriteFile(logPath, nil, 0o600))
	second, err := verifier.ReportSnapshot(t.Context(), repo, gitDir, validation)
	require.NoError(t, err)
	require.Equal(t, first, second)

	secondCalls, err := os.ReadFile(logPath)
	require.NoError(t, err)
	require.Empty(t, strings.TrimSpace(string(secondCalls)))
}

func installGitLogWrapper(t *testing.T) string {
	t.Helper()
	realGit, err := exec.LookPath("git")
	require.NoError(t, err)
	binDir := t.TempDir()
	logPath := filepath.Join(t.TempDir(), "git.log")
	wrapper := fmt.Sprintf("#!/bin/sh\nprintf '%%s\\n' \"$*\" >> %q\nexec %q \"$@\"\n", logPath, realGit)
	wrapperPath := filepath.Join(binDir, "git")
	require.NoError(t, os.WriteFile(wrapperPath, []byte(wrapper), 0o700))
	t.Setenv("PATH", binDir+string(os.PathListSeparator)+os.Getenv("PATH"))
	return logPath
}

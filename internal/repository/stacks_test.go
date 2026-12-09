package repository_test

import (
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/nnutter/tillit/internal/repository"
)

func TestSnapshotStacksIncludesBaseAndFeatureStacks(t *testing.T) {
	dir := initTestRepo(t)
	require.NoError(t, os.WriteFile(filepath.Join(dir, "a.txt"), []byte("one\n"), 0o644))
	runGit(t, dir, "add", "a.txt")
	runGit(t, dir, "commit", "-m", "base commit\n\nChange-Id: I1111111111111111111111111111111111111111")
	base := runGit(t, dir, "rev-parse", "HEAD")

	runGit(t, dir, "update-ref", "refs/remotes/origin/main", base)
	runGit(t, dir, "symbolic-ref", "refs/remotes/origin/HEAD", "refs/remotes/origin/main")
	runGit(t, dir, "checkout", "-b", "feature")
	runGit(t, dir, "config", "branch.feature.remote", ".")
	runGit(t, dir, "config", "branch.feature.merge", "refs/remotes/origin/main")

	require.NoError(t, os.WriteFile(filepath.Join(dir, "b.txt"), []byte("two\n"), 0o644))
	runGit(t, dir, "add", "b.txt")
	runGit(t, dir, "commit", "-m", "feature commit")
	tip := runGit(t, dir, "rev-parse", "HEAD")

	snapshot, err := repository.SnapshotStacks(t.Context(), dir)
	require.NoError(t, err)
	assert.Equal(t, "feature", snapshot.Branch)
	assert.Equal(t, base, snapshot.Base)
	assert.Equal(t, tip, snapshot.Head)
	require.Len(t, snapshot.Stacks, 2)

	assert.Equal(t, base, snapshot.Stacks[0].Tip)
	assert.Equal(t, "base commit", snapshot.Stacks[0].Subject)
	assert.Equal(t, "I1111111111111111111111111111111111111111", snapshot.Stacks[0].ChangeID)
	assert.NotEmpty(t, snapshot.Stacks[0].Base)
	assert.NotEmpty(t, snapshot.Stacks[0].PatchHash)

	assert.Equal(t, tip, snapshot.Stacks[1].Tip)
	assert.Equal(t, "feature commit", snapshot.Stacks[1].Subject)
}

func TestSnapshotStacksHandlesMergeBaseCommit(t *testing.T) {
	dir := initTestRepo(t)
	runGit(t, dir, "checkout", "-b", "side")
	require.NoError(t, os.WriteFile(filepath.Join(dir, "side.txt"), []byte("side\n"), 0o644))
	runGit(t, dir, "add", "side.txt")
	runGit(t, dir, "commit", "-m", "side change")

	runGit(t, dir, "checkout", "main")
	require.NoError(t, os.WriteFile(filepath.Join(dir, "main.txt"), []byte("main\n"), 0o644))
	runGit(t, dir, "add", "main.txt")
	runGit(t, dir, "commit", "-m", "main change")
	runGit(t, dir, "merge", "--no-ff", "side", "-m", "merge side")
	mergeBase := runGit(t, dir, "rev-parse", "HEAD")

	runGit(t, dir, "update-ref", "refs/remotes/origin/main", mergeBase)
	runGit(t, dir, "symbolic-ref", "refs/remotes/origin/HEAD", "refs/remotes/origin/main")
	runGit(t, dir, "checkout", "-b", "feature")
	runGit(t, dir, "config", "branch.feature.remote", ".")
	runGit(t, dir, "config", "branch.feature.merge", "refs/remotes/origin/main")
	runGit(t, dir, "commit", "--allow-empty", "-m", "on merge base")

	snapshot, err := repository.SnapshotStacks(t.Context(), dir)
	require.NoError(t, err)
	require.Len(t, snapshot.Stacks, 2)
	assert.Equal(t, mergeBase, snapshot.Stacks[0].Tip)
	assert.Empty(t, snapshot.Stacks[0].Base)
	assert.Empty(t, snapshot.Stacks[0].PatchHash)
}

func TestSnapshotStacksCachesUnchangedBranchAndInvalidates(t *testing.T) {
	dir := initTestRepo(t)
	base := runGit(t, dir, "rev-parse", "HEAD")
	runGit(t, dir, "update-ref", "refs/remotes/origin/main", base)
	runGit(t, dir, "checkout", "-b", "feature")
	runGit(t, dir, "config", "branch.feature.remote", ".")
	runGit(t, dir, "config", "branch.feature.merge", "refs/remotes/origin/main")
	require.NoError(t, os.WriteFile(filepath.Join(dir, "a.txt"), []byte("one\n"), 0o644))
	runGit(t, dir, "add", "a.txt")
	runGit(t, dir, "commit", "-m", "first")

	first, err := repository.SnapshotStacks(t.Context(), dir)
	require.NoError(t, err)
	require.Len(t, first.Stacks, 2)

	logPath := installGitLogWrapper(t)
	second, err := repository.SnapshotStacks(t.Context(), dir)
	require.NoError(t, err)
	assert.Equal(t, first, second)
	require.NoError(t, repository.CheckSnapshot(t.Context(), first))
	assert.Empty(t, readGitLog(t, logPath))

	// Mutating the returned snapshot must not corrupt the cached entry.
	second.Stacks[0].Subject = "mutated"
	third, err := repository.SnapshotStacks(t.Context(), dir)
	require.NoError(t, err)
	assert.Equal(t, first, third)
	assert.Empty(t, readGitLog(t, logPath))

	// New commit invalidates both SnapshotStacks and CheckSnapshot.
	require.NoError(t, os.WriteFile(filepath.Join(dir, "b.txt"), []byte("two\n"), 0o644))
	runGit(t, dir, "add", "b.txt")
	runGit(t, dir, "commit", "-m", "second")
	newTip := runGit(t, dir, "rev-parse", "HEAD")
	require.ErrorContains(t, repository.CheckSnapshot(t.Context(), first), "branch tip changed")

	updated, err := repository.SnapshotStacks(t.Context(), dir)
	require.NoError(t, err)
	assert.Equal(t, newTip, updated.Head)
	require.Len(t, updated.Stacks, 3)

	// Packing refs still hits cache when unchanged and invalidates when updated.
	runGit(t, dir, "pack-refs", "--all")
	packed, err := repository.SnapshotStacks(t.Context(), dir)
	require.NoError(t, err)
	assert.Equal(t, updated, packed)
	clearGitLog(t, logPath)
	packedAgain, err := repository.SnapshotStacks(t.Context(), dir)
	require.NoError(t, err)
	assert.Equal(t, packed, packedAgain)
	assert.Empty(t, readGitLog(t, logPath))

	// Moving the upstream ref invalidates the cache.
	runGit(t, dir, "update-ref", "refs/remotes/origin/main", first.Head)
	movedUpstream, err := repository.SnapshotStacks(t.Context(), dir)
	require.NoError(t, err)
	assert.Equal(t, first.Head, movedUpstream.Base)
	require.Len(t, movedUpstream.Stacks, 2)

	// Changing upstream config invalidates the cache.
	runGit(t, dir, "update-ref", "refs/remotes/origin/other", base)
	runGit(t, dir, "config", "branch.feature.merge", "refs/remotes/origin/other")
	changedUpstream, err := repository.SnapshotStacks(t.Context(), dir)
	require.NoError(t, err)
	assert.Equal(t, "refs/remotes/origin/other", changedUpstream.Target)
	assert.Equal(t, base, changedUpstream.Base)
	require.Len(t, changedUpstream.Stacks, 3)
}

func installGitLogWrapper(t *testing.T) string {
	t.Helper()
	realGit, err := exec.LookPath("git")
	require.NoError(t, err)
	binDir := t.TempDir()
	logPath := filepath.Join(t.TempDir(), "git.log")
	wrapper := fmt.Sprintf("#!/bin/sh\nprintf '%%s\\n' \"$*\" >> %q\nexec %q \"$@\"\n", logPath, realGit)
	require.NoError(t, os.WriteFile(filepath.Join(binDir, "git"), []byte(wrapper), 0o700))
	t.Setenv("PATH", binDir+string(os.PathListSeparator)+os.Getenv("PATH"))
	return logPath
}

func clearGitLog(t *testing.T, logPath string) {
	t.Helper()
	require.NoError(t, os.WriteFile(logPath, nil, 0o600))
}

func readGitLog(t *testing.T, logPath string) string {
	t.Helper()
	data, err := os.ReadFile(logPath)
	if errors.Is(err, os.ErrNotExist) {
		return ""
	}
	require.NoError(t, err)
	return strings.TrimSpace(string(data))
}

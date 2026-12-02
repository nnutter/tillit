package repository_test

import (
	"os"
	"path/filepath"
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

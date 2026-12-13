package pullrequest

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestMergeRebaseIsRecordedPerPullRequest(t *testing.T) {
	dir, _ := initRepo(t)

	assert.False(t, MergeRebased(dir, 41))
	require.NoError(t, RecordMergeRebase(dir, 41))

	assert.True(t, MergeRebased(dir, 41))
	assert.False(t, MergeRebased(dir, 42), "a new pull request is rebased on its own merge")
}

func TestRebaseAfterFetchKeepsLocalChanges(t *testing.T) {
	work, other := cloneWithPushedFeature(t)
	runGit(t, other, "commit", "--allow-empty", "-m", "remote work")
	runGit(t, other, "push", "origin", "feature")
	tracked := filepath.Join(work, "tracked.txt")
	require.NoError(t, os.WriteFile(tracked, []byte("local edit\n"), 0o600))

	require.NoError(t, FetchCmd(work).Run())
	require.NoError(t, RebaseCmd(work).Run())

	log := runGit(t, work, "log", "--format=%s", "--all")
	assert.Contains(t, log, "remote work")
	assert.Contains(t, log, "feature work")
	content, err := os.ReadFile(tracked)
	require.NoError(t, err)
	assert.Equal(t, "local edit\n", string(content), "autostash restores uncommitted changes")
}

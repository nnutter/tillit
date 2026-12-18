package pullrequest

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestMergeAsksForAMergeCommit(t *testing.T) {
	dir, _ := initRepo(t)
	record := installGH(t, "")

	require.NoError(t, Merge(t.Context(), dir, 41))

	calls := ghCalls(t, record)
	require.Len(t, calls, 1)
	assert.Contains(t, calls[0], "pr merge 41")
	assert.Contains(t, calls[0], "--merge", "a merge commit keeps the validated commits")
}

func TestMergeRejectsAMissingPullRequest(t *testing.T) {
	require.ErrorIs(t, Merge(t.Context(), t.TempDir(), 0), ErrNoPullRequest)
}

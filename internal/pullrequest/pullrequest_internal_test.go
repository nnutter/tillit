package pullrequest

import (
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestLookupReportsTheBranchPullRequest(t *testing.T) {
	dir, head := initRepo(t)
	record := installGH(t, openPullRequest)

	got := Lookup(t.Context(), Query{Repo: dir, Branch: "feature", Head: head})

	assert.Equal(t, 41, got.Number)
	assert.Equal(t, "https://github.com/owner/repo/pull/41", got.URL)
	assert.Equal(t, StateOpen, got.State)
	assert.Equal(t, "CLEAN", got.MergeState)
	assert.Equal(t, "APPROVED", got.Review)
	assert.Equal(t, ChecksPassing, got.Checks)
	assert.Equal(t, "main", got.Base)
	assert.True(t, got.InSync)
	assert.True(t, got.Ready())
	assert.Empty(t, got.Unavailable)
	calls := ghCalls(t, record)
	require.Len(t, calls, 1)
	assert.Contains(t, calls[0], "--head feature", "the lookup asks for the branch's pull request")
}

func TestLookupSkipsGitHubForAnUnpushedBranch(t *testing.T) {
	dir, _ := initRepo(t)
	record := installGH(t, openPullRequest)
	runGit(t, dir, "commit", "--allow-empty", "-m", "local work")
	head := runGit(t, dir, "rev-parse", "HEAD")

	got := Lookup(t.Context(), Query{Repo: dir, Branch: "feature", Head: head})

	assert.False(t, got.InSync)
	assert.Equal(t, StateNone, got.State)
	assert.Equal(t, 0, got.Number)
	assert.Empty(t, ghCalls(t, record), "an unpushed branch costs no GitHub call")
}

func TestLookupKeepsTheLastReportForAnUnpushedBranch(t *testing.T) {
	dir, head := initRepo(t)
	record := installGH(t, openPullRequest)
	query := Query{Repo: dir, Branch: "feature", Head: head}
	require.Equal(t, 41, Lookup(t.Context(), query).Number)

	runGit(t, dir, "commit", "--allow-empty", "-m", "local work")
	query.Head = runGit(t, dir, "rev-parse", "HEAD")
	got := Lookup(t.Context(), query)

	assert.Equal(t, 41, got.Number, "the last report stays visible")
	assert.False(t, got.InSync)
	assert.False(t, got.Ready())
	assert.Len(t, ghCalls(t, record), 1, "an unpushed branch costs no GitHub call")
}

func TestLookupRefreshesChecksAfterTheMergeRebase(t *testing.T) {
	dir, head := initRepo(t)
	record := installGH(t, mergedPullRequestWithPendingChecks)
	query := Query{Repo: dir, Branch: "feature", Head: head}

	merged := Lookup(t.Context(), query)
	require.Equal(t, StateMerged, merged.State)
	require.Equal(t, ChecksPending, merged.Checks)
	require.Len(t, ghCalls(t, record), 1)

	// The merge rebase moves the branch tip away from the remote tip, and the
	// fetch can delete the remote-tracking branch.
	runGit(t, dir, "commit", "--allow-empty", "-m", "rebase onto upstream")
	query.Head = runGit(t, dir, "rev-parse", "HEAD")
	require.NoError(t, os.WriteFile(filepath.Join(filepath.Dir(record), "response.json"),
		[]byte(mergedPullRequestWithPassingChecks), 0o600))

	frozen := Lookup(t.Context(), query)
	assert.Equal(t, StateMerged, frozen.State)
	assert.Equal(t, ChecksPending, frozen.Checks, "a fresh observation is reused")
	assert.False(t, frozen.InSync)
	assert.Len(t, ghCalls(t, record), 1, "a fresh observation costs no GitHub call")

	ageCache(t, dir, maxAge+time.Second)
	settled := Lookup(t.Context(), query)
	assert.Equal(t, StateMerged, settled.State)
	assert.Equal(t, ChecksPassing, settled.Checks, "checks settle after the merge")
	assert.False(t, settled.InSync)
	calls := ghCalls(t, record)
	require.Len(t, calls, 2, "an aged pending observation is refreshed")
	assert.Contains(t, calls[1], "pr view 41", "the refresh asks for the pull request by number")

	ageCache(t, dir, maxAge+time.Second)
	assert.Equal(t, ChecksPassing, Lookup(t.Context(), query).Checks)
	assert.Len(t, ghCalls(t, record), 2, "settled checks cost no further GitHub call")
}

func TestLookupRefreshesOpenPendingPullRequestAfterMergeRebase(t *testing.T) {
	dir, head := initRepo(t)
	record := installGH(t, openPullRequestWithPendingChecks)
	query := Query{Repo: dir, Branch: "feature", Head: head}

	open := Lookup(t.Context(), query)
	require.Equal(t, StateOpen, open.State)
	require.Equal(t, ChecksPending, open.Checks)
	require.Len(t, ghCalls(t, record), 1)

	runGit(t, dir, "update-ref", "-d", "refs/remotes/origin/feature")
	runGit(t, dir, "commit", "--allow-empty", "-m", "rebase onto upstream")
	query.Head = runGit(t, dir, "rev-parse", "HEAD")
	require.NoError(t, os.WriteFile(filepath.Join(filepath.Dir(record), "response.json"),
		[]byte(mergedPullRequestWithPassingChecks), 0o600))

	fresh := Lookup(t.Context(), query)
	assert.Equal(t, StateOpen, fresh.State)
	assert.Equal(t, ChecksPending, fresh.Checks, "a fresh observation is reused")
	assert.False(t, fresh.InSync)
	assert.Len(t, ghCalls(t, record), 1, "a fresh observation costs no GitHub call")

	ageCache(t, dir, maxAge+time.Second)
	settled := Lookup(t.Context(), query)
	assert.Equal(t, StateMerged, settled.State, "merge state settles after rebase")
	assert.Equal(t, ChecksPassing, settled.Checks, "checks settle after merge")
	assert.False(t, settled.InSync)
	calls := ghCalls(t, record)
	require.Len(t, calls, 2, "an aged pending observation is refreshed")
	assert.Contains(t, calls[1], "pr view 41", "the refresh asks for the pull request by number")

	ageCache(t, dir, maxAge+time.Second)
	assert.Equal(t, StateMerged, Lookup(t.Context(), query).State)
	assert.Len(t, ghCalls(t, record), 2, "settled pull request costs no further GitHub call")
}

func TestLookupRefreshesOpenPullRequestOnlyWhenMergedOrPruned(t *testing.T) {
	t.Run("remote branch pruned", func(t *testing.T) {
		dir, head := initRepo(t)
		record := installGH(t, openPullRequest)
		query := Query{Repo: dir, Branch: "feature", Head: head}
		require.Equal(t, StateOpen, Lookup(t.Context(), query).State)

		runGit(t, dir, "update-ref", "-d", "refs/remotes/origin/feature")
		require.NoError(t, os.WriteFile(filepath.Join(filepath.Dir(record), "response.json"),
			[]byte(mergedPullRequestWithPassingChecks), 0o600))

		ageCache(t, dir, maxAge+time.Second)
		got := Lookup(t.Context(), query)
		assert.Equal(t, StateMerged, got.State)
		assert.Equal(t, ChecksPassing, got.Checks)
		assert.False(t, got.InSync)
		require.Len(t, ghCalls(t, record), 2)

		ageCache(t, dir, maxAge+time.Second)
		assert.Equal(t, StateMerged, Lookup(t.Context(), query).State)
		assert.Len(t, ghCalls(t, record), 2)
	})

	t.Run("merge rebase recorded", func(t *testing.T) {
		dir, head := initRepo(t)
		record := installGH(t, openPullRequest)
		query := Query{Repo: dir, Branch: "feature", Head: head}
		require.Equal(t, StateOpen, Lookup(t.Context(), query).State)

		runGit(t, dir, "commit", "--allow-empty", "-m", "rebase onto upstream")
		query.Head = runGit(t, dir, "rev-parse", "HEAD")
		require.NoError(t, RecordMergeRebase(dir, 41))
		require.NoError(t, os.WriteFile(filepath.Join(filepath.Dir(record), "response.json"),
			[]byte(mergedPullRequestWithPassingChecks), 0o600))

		ageCache(t, dir, maxAge+time.Second)
		got := Lookup(t.Context(), query)
		assert.Equal(t, StateMerged, got.State)
		assert.Equal(t, ChecksPassing, got.Checks)
		assert.False(t, got.InSync)
		require.Len(t, ghCalls(t, record), 2)

		ageCache(t, dir, maxAge+time.Second)
		assert.Equal(t, StateMerged, Lookup(t.Context(), query).State)
		assert.Len(t, ghCalls(t, record), 2)
	})

	t.Run("unpushed local commits stay cached", func(t *testing.T) {
		dir, head := initRepo(t)
		record := installGH(t, openPullRequest)
		query := Query{Repo: dir, Branch: "feature", Head: head}
		require.Equal(t, StateOpen, Lookup(t.Context(), query).State)

		runGit(t, dir, "commit", "--allow-empty", "-m", "local work")
		query.Head = runGit(t, dir, "rev-parse", "HEAD")

		ageCache(t, dir, maxAge+time.Second)
		got := Lookup(t.Context(), query)
		assert.Equal(t, StateOpen, got.State)
		assert.False(t, got.InSync)
		assert.Len(t, ghCalls(t, record), 1, "unpushed local commits cost no extra GitHub call")
	})
}

func TestLookupReportsNoPullRequest(t *testing.T) {
	dir, head := initRepo(t)
	installGH(t, "[]")

	got := Lookup(t.Context(), Query{Repo: dir, Branch: "feature", Head: head})

	assert.Equal(t, 0, got.Number)
	assert.True(t, got.InSync)
	assert.Empty(t, got.Unavailable)
	assert.False(t, got.Ready())
}

func TestLookupReportsAnUnavailableGitHub(t *testing.T) {
	dir, head := initRepo(t)
	record := installGH(t, "[]")
	require.NoError(t, os.WriteFile(filepath.Join(filepath.Dir(record), "gh"),
		[]byte("#!/bin/sh\nprintf 'gh: not logged in\\n' >&2\nexit 1\n"), 0o755))

	got := Lookup(t.Context(), Query{Repo: dir, Branch: "feature", Head: head})

	assert.Equal(t, 0, got.Number)
	assert.Contains(t, got.Unavailable, "not logged in")
	assert.False(t, got.Ready())
}

func TestLookupReportsAMissingGitHubCLI(t *testing.T) {
	dir, head := initRepo(t)
	t.Setenv("PATH", t.TempDir())

	got := Lookup(t.Context(), Query{Repo: dir, Branch: "feature", Head: head})

	assert.Contains(t, got.Unavailable, "gh")
}

func TestLookupReusesTheObservedStatusUntilItAges(t *testing.T) {
	dir, head := initRepo(t)
	record := installGH(t, openPullRequest)
	query := Query{Repo: dir, Branch: "feature", Head: head}

	require.Equal(t, 41, Lookup(t.Context(), query).Number)
	require.Equal(t, 41, Lookup(t.Context(), query).Number)
	assert.Len(t, ghCalls(t, record), 1, "a fresh observation is reused")

	ageCache(t, dir, maxAge+time.Second)
	require.Equal(t, 41, Lookup(t.Context(), query).Number)
	assert.Len(t, ghCalls(t, record), 2, "an aged observation is refreshed")
}

// ageCache rewinds the observation time of dir's cached status.
func ageCache(t *testing.T, dir string, age time.Duration) {
	t.Helper()
	key := cacheKey(dir)
	cacheMu.Lock()
	defer cacheMu.Unlock()
	entry, ok := cache[key]
	require.True(t, ok, "the lookup must have cached a status")
	entry.fetchedAt = time.Now().Add(-age)
	cache[key] = entry
}

func TestStatusReady(t *testing.T) {
	clean := Status{Number: 41, State: StateOpen, Mergeable: "MERGEABLE", MergeState: "CLEAN", InSync: true}
	cases := []struct {
		name   string
		status Status
	}{
		{"draft", mutate(clean, func(s *Status) { s.Draft = true })},
		{"conflicting", mutate(clean, func(s *Status) { s.Mergeable = "CONFLICTING"; s.MergeState = "DIRTY" })},
		{"unknown mergeable", mutate(clean, func(s *Status) { s.Mergeable = "UNKNOWN" })},
		{"behind the base", mutate(clean, func(s *Status) { s.MergeState = "BEHIND" })},
		{"blocked", mutate(clean, func(s *Status) { s.MergeState = "BLOCKED" })},
		{"failing checks", mutate(clean, func(s *Status) { s.Checks = ChecksFailing })},
		{"merged", mutate(clean, func(s *Status) { s.State = StateMerged })},
		{"closed", mutate(clean, func(s *Status) { s.State = StateClosed })},
		{"unpushed", mutate(clean, func(s *Status) { s.InSync = false })},
	}
	require.True(t, clean.Ready(), "an open, clean pull request on a pushed branch is ready")
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			assert.False(t, tc.status.Ready())
		})
	}
}

func mutate(status Status, change func(*Status)) Status {
	change(&status)
	return status
}

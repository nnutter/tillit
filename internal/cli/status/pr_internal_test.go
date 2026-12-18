package status

import (
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
	"github.com/nnutter/gittest"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/nnutter/tillit/internal/pullrequest"
	"github.com/nnutter/tillit/internal/ui"
)

func TestMergeButtonAppearsForAReadyPullRequest(t *testing.T) {
	notReady := []struct {
		name string
		pr   pullrequest.Status
	}{
		{name: "draft", pr: mutatePullRequest(readyPullRequest(), func(pr *pullrequest.Status) { pr.Draft = true })},
		{name: "unpushed", pr: mutatePullRequest(readyPullRequest(), func(pr *pullrequest.Status) { pr.InSync = false })},
		{name: "merged", pr: mutatePullRequest(readyPullRequest(), func(pr *pullrequest.Status) { pr.State = pullrequest.StateMerged })},
		{name: "no pull request", pr: pullrequest.Status{}},
	}

	m := pullRequestModel(t, "/tmp/repo", readyPullRequest(), ui.New(false, false))
	assert.Contains(t, stripANSI(m.View().Content), "[Merge]")

	for _, tc := range notReady {
		t.Run(tc.name, func(t *testing.T) {
			m := pullRequestModel(t, "/tmp/repo", tc.pr, ui.New(false, false))
			view := stripANSI(m.View().Content)
			assert.NotContains(t, view, "[Merge]")
			_, cmd := m.Update(tea.KeyPressMsg{Code: 'm', Text: "m"})
			assert.Nil(t, cmd)
		})
	}
}

func TestMergeKeyMergesTheReadyPullRequest(t *testing.T) {
	dir := t.TempDir()
	record := installFakeGH(t, "exit 0\n")
	m := pullRequestModel(t, dir, readyPullRequest(), ui.New(false, false))

	next, cmd := m.Update(tea.KeyPressMsg{Code: 'm', Text: "m"})
	require.NotNil(t, cmd)
	next, _ = next.(model).Update(cmd())
	m = next.(model)

	calls := fakeGHCalls(t, record)
	require.Len(t, calls, 1)
	assert.Contains(t, calls[0], "pr merge 41")
	assert.Contains(t, calls[0], "--merge")
	require.NoError(t, m.mergeErr)
	assert.Contains(t, stripANSI(m.View().Content), "PR #41 merge requested")
}

func TestMergeFailureReachesTheView(t *testing.T) {
	dir := t.TempDir()
	installFakeGH(t, "printf 'gh: not ready to merge\\n' >&2\nexit 1\n")
	m := pullRequestModel(t, dir, readyPullRequest(), ui.New(false, false))

	next, cmd := m.Update(tea.KeyPressMsg{Code: 'm', Text: "m"})
	require.NotNil(t, cmd)
	next, _ = next.(model).Update(cmd())
	m = next.(model)

	require.Error(t, m.mergeErr)
	assert.Contains(t, stripANSI(m.View().Content), "merge error")
	assert.Contains(t, stripANSI(m.View().Content), "not ready to merge")
}

func mutatePullRequest(pr pullrequest.Status, change func(*pullrequest.Status)) pullrequest.Status {
	change(&pr)
	return pr
}

// installFakeGH puts a gh first on PATH that records every call and then runs
// body. It returns the file the calls are recorded in.
func installFakeGH(t *testing.T, body string) string {
	t.Helper()
	dir := t.TempDir()
	recordPath := filepath.Join(dir, "calls")
	script := "#!/bin/sh\nprintf '%s\\n' \"$*\" >> '" + recordPath + "'\n" + body
	require.NoError(t, os.WriteFile(filepath.Join(dir, "gh"), []byte(script), 0o755))
	t.Setenv("PATH", dir+string(os.PathListSeparator)+os.Getenv("PATH"))
	return recordPath
}

// fakeGHCalls returns the recorded gh invocations.
func fakeGHCalls(t *testing.T, recordPath string) []string {
	t.Helper()
	data, err := os.ReadFile(recordPath)
	if os.IsNotExist(err) {
		return nil
	}
	require.NoError(t, err)
	return strings.Split(strings.TrimSpace(string(data)), "\n")
}

func TestRefreshAfterMergeFollowsTheMergeOnce(t *testing.T) {
	dir := newMergeRepo(t)
	m := pullRequestModel(t, dir, readyPullRequest(), ui.New(false, false))

	next, cmd := m.Update(refreshMsg{pullRequest: mergedPullRequest()})
	require.NotNil(t, cmd)
	m = next.(model)

	assert.Equal(t, 41, m.mergedRebased)
	assert.Contains(t, m.mergeNote, "fetching and rebasing")
	assert.True(t, pullrequest.MergeRebased(dir, 41), "a restart must not rebase again")
	assert.Nil(t, m.followMerge(), "the same merge is followed once")
}

func TestRebaseInProgressDefersTheMergeFollow(t *testing.T) {
	dir := newMergeRepo(t)
	m := pullRequestModel(t, dir, mergedPullRequest(), ui.New(false, false))
	m.daemon.Rebasing = true

	assert.Nil(t, m.followMerge())
	assert.False(t, pullrequest.MergeRebased(dir, 41))

	m.daemon.Rebasing = false
	assert.NotNil(t, m.followMerge(), "the merge is followed when the rebase ends")
}

func TestRebaseAfterMergeFailureReachesTheView(t *testing.T) {
	dir := newMergeRepo(t)
	m := pullRequestModel(t, dir, readyPullRequest(), ui.New(false, false))

	next, _ := m.Update(mergedFetchMsg{number: 41})
	m = next.(model)
	next, _ = m.Update(mergedRebaseMsg{number: 41, err: errors.New("rebase conflict")})
	m = next.(model)

	require.Error(t, m.mergeErr)
	assert.Contains(t, stripANSI(m.View().Content), "merge error")
	assert.Contains(t, stripANSI(m.View().Content), "rebase conflict")
}

// mergedPullRequest is a pull request GitHub reports merged.
func mergedPullRequest() pullrequest.Status {
	return pullrequest.Status{
		Number: 41,
		URL:    "https://github.com/owner/repo/pull/41",
		State:  pullrequest.StateMerged,
		InSync: true,
	}
}

// newMergeRepo creates a Git worktree that can record a followed merge.
func newMergeRepo(t *testing.T) string {
	t.Helper()
	gittest.WithSetenvEnviron(t)
	t.Setenv("HOME", t.TempDir())
	dir := t.TempDir()
	for _, args := range [][]string{
		{"init", "-b", "feature"},
		{"config", "user.name", "Tillit Test"},
		{"config", "user.email", "tillit@example.com"},
		{"commit", "--allow-empty", "-m", "base"},
	} {
		cmd := exec.CommandContext(t.Context(), "git", args...)
		cmd.Dir = dir
		out, err := cmd.CombinedOutput()
		require.NoError(t, err, "git %v: %s", args, out)
	}
	return dir
}

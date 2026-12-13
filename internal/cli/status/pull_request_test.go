package status

import (
	"testing"

	tea "charm.land/bubbletea/v2"
	"github.com/stretchr/testify/assert"

	"github.com/nnutter/tillit/internal/daemon"
	"github.com/nnutter/tillit/internal/pullrequest"
	"github.com/nnutter/tillit/internal/ui"
	"github.com/nnutter/tillit/internal/validator"
	"github.com/nnutter/tillit/internal/verifier"
)

// readyPullRequest is an open pull request GitHub reports clean to merge.
func readyPullRequest() pullrequest.Status {
	return pullrequest.Status{
		Number:     41,
		URL:        "https://github.com/owner/repo/pull/41",
		State:      pullrequest.StateOpen,
		Mergeable:  "MERGEABLE",
		MergeState: "CLEAN",
		Checks:     pullrequest.ChecksPassing,
		InSync:     true,
	}
}

// pullRequestModel creates a status model that watches pr for repo.
func pullRequestModel(t *testing.T, repo string, pr pullrequest.Status, theme ui.Theme) model {
	t.Helper()
	m := NewModelWithRepo(validator.BranchResult{}, verifier.BranchResult{}, daemon.State{}, theme, repo, defaultRefreshInterval)
	m.pullRequest = pr
	m.syncMainButtons()
	next, _ := m.Update(tea.WindowSizeMsg{Width: 120, Height: 30})
	return next.(model)
}

func TestViewShowsThePullRequest(t *testing.T) {
	m := pullRequestModel(t, "/tmp/repo", readyPullRequest(), ui.New(false, false))

	view := stripANSI(m.View().Content)
	assert.Contains(t, view, "PR #41 · open")
	assert.Contains(t, view, "checks passing")
	assert.Contains(t, view, "ready to merge")
	assert.Contains(t, view, "https://github.com/owner/repo/pull/41")
}

func TestViewLinksThePullRequest(t *testing.T) {
	m := pullRequestModel(t, "/tmp/repo", readyPullRequest(), ui.New(true, true))

	assert.Contains(t, m.View().Content, "\x1b]8;;https://github.com/owner/repo/pull/41",
		"the URL is a terminal hyperlink")
}

func TestViewReportsAnUnavailablePullRequest(t *testing.T) {
	m := pullRequestModel(t, "/tmp/repo", pullrequest.Status{Unavailable: "the GitHub CLI (gh) is not installed"}, ui.New(false, false))

	assert.Contains(t, stripANSI(m.View().Content), "PR unavailable: the GitHub CLI (gh) is not installed")
}

func TestViewReportsNoPullRequest(t *testing.T) {
	m := pullRequestModel(t, "/tmp/repo", pullrequest.Status{InSync: true}, ui.New(false, false))

	assert.Contains(t, stripANSI(m.View().Content), "PR: none")
}

func TestViewHidesTheUnpushedWarningAfterAMerge(t *testing.T) {
	merged := pullrequest.Status{Number: 41, State: pullrequest.StateMerged}
	m := pullRequestModel(t, "/tmp/repo", merged, ui.New(false, false))

	view := stripANSI(m.View().Content)
	assert.Contains(t, view, "PR #41 · merged")
	assert.NotContains(t, view, "not pushed", "the branch rebased after the merge")
}

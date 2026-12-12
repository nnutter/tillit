package cli_test

import (
	json "encoding/json/v2"
	"os"
	"path/filepath"
	"testing"

	"github.com/go-git/go-git/v6"
	"github.com/go-git/go-git/v6/plumbing"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// openPullRequest is what `gh pr list` reports for the branch under test.
const openPullRequest = `[{
  "number": 41,
  "url": "https://github.com/owner/repo/pull/41",
  "state": "OPEN",
  "isDraft": false,
  "mergeable": "MERGEABLE",
  "mergeStateStatus": "CLEAN",
  "reviewDecision": "APPROVED",
  "baseRefName": "main",
  "statusCheckRollup": [{"__typename": "CheckRun", "status": "COMPLETED", "conclusion": "SUCCESS"}]
}]`

func TestStatusReportsTheBranchPullRequest(t *testing.T) {
	dir := cleanRepo(t)
	pushBranch(t, dir)
	installFakeGH(t, openPullRequest)

	out := execute(t, dir, "--json")
	var report struct {
		PullRequest struct {
			Number       int    `json:"number"`
			URL          string `json:"url"`
			State        string `json:"state"`
			Checks       string `json:"checks"`
			InSync       bool   `json:"in_sync"`
			ReadyToMerge bool   `json:"ready_to_merge"`
		} `json:"pull_request"`
	}
	require.NoError(t, json.Unmarshal([]byte(out), &report))
	assert.Equal(t, 41, report.PullRequest.Number)
	assert.Equal(t, "https://github.com/owner/repo/pull/41", report.PullRequest.URL)
	assert.Equal(t, "open", report.PullRequest.State)
	assert.Equal(t, "passing", report.PullRequest.Checks)
	assert.True(t, report.PullRequest.InSync)
	assert.True(t, report.PullRequest.ReadyToMerge)

	plain := execute(t, dir, "--simple")
	assert.Contains(t, plain, "PR #41 · open")
	assert.Contains(t, plain, "https://github.com/owner/repo/pull/41")
}

func TestStatusOmitsThePullRequestOfAnUnpushedBranch(t *testing.T) {
	dir := cleanRepo(t)
	record := installFakeGH(t, openPullRequest)

	out := execute(t, dir, "--json")
	assert.NotContains(t, out, "pull_request")
	assert.NoFileExists(t, record, "an unpushed branch costs no GitHub call")

	plain := execute(t, dir, "--simple")
	assert.NotContains(t, plain, "PR #")
}

// pushBranch makes the checked out branch look pushed to origin.
func pushBranch(t *testing.T, dir string) {
	t.Helper()
	repo, err := git.PlainOpen(dir)
	require.NoError(t, err)
	defer func() { _ = repo.Close() }()
	head, err := repo.Head()
	require.NoError(t, err)
	name := "refs/remotes/origin/" + head.Name().Short()
	require.NoError(t, repo.Storer.SetReference(plumbing.NewHashReference(plumbing.ReferenceName(name), head.Hash())))
}

// installFakeGH puts a gh on PATH that prints response and records its calls in
// the returned file.
func installFakeGH(t *testing.T, response string) string {
	t.Helper()
	dir := t.TempDir()
	responsePath := filepath.Join(dir, "response.json")
	require.NoError(t, os.WriteFile(responsePath, []byte(response), 0o600))
	recordPath := filepath.Join(dir, "calls")
	script := "#!/bin/sh\nprintf '%s\\n' \"$*\" >> '" + recordPath + "'\ncat '" + responsePath + "'\n"
	require.NoError(t, os.WriteFile(filepath.Join(dir, "gh"), []byte(script), 0o755))
	t.Setenv("PATH", dir+string(os.PathListSeparator)+os.Getenv("PATH"))
	return recordPath
}

func TestStatusJSONReportsAnUnavailablePullRequest(t *testing.T) {
	dir := cleanRepo(t)
	pushBranch(t, dir)
	record := installFakeGH(t, "")
	require.NoError(t, os.WriteFile(filepath.Join(filepath.Dir(record), "gh"),
		[]byte("#!/bin/sh\nprintf 'gh: not logged in\\n' >&2\nexit 1\n"), 0o755))

	out := execute(t, dir, "--json")
	var report struct {
		PullRequest struct {
			Number       int    `json:"number"`
			State        string `json:"state"`
			Unavailable  string `json:"unavailable"`
			ReadyToMerge bool   `json:"ready_to_merge"`
		} `json:"pull_request"`
	}
	require.NoError(t, json.Unmarshal([]byte(out), &report))
	assert.Equal(t, 0, report.PullRequest.Number)
	assert.Empty(t, report.PullRequest.State)
	assert.Contains(t, report.PullRequest.Unavailable, "not logged in")
	assert.False(t, report.PullRequest.ReadyToMerge)
}

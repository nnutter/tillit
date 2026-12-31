package pullrequest

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/nnutter/gittest"
	"github.com/stretchr/testify/require"
)

// runGit runs a Git command in dir.
func runGit(t *testing.T, dir string, args ...string) string {
	t.Helper()
	cmd := exec.CommandContext(t.Context(), "git", args...)
	cmd.Dir = dir
	out, err := cmd.CombinedOutput()
	require.NoError(t, err, "git %v: %s", args, out)
	return strings.TrimSpace(string(out))
}

// initRepo creates a worktree on branch feature whose tip is pushed to origin.
// It returns the worktree path and the branch tip.
func initRepo(t *testing.T) (string, string) {
	t.Helper()
	gittest.WithSetenvEnviron(t)
	dir := t.TempDir()
	t.Setenv("HOME", t.TempDir())
	t.Setenv("GIT_CONFIG_GLOBAL", filepath.Join(dir, "missing"))
	t.Setenv("GIT_CONFIG_NOSYSTEM", "1")
	runGit(t, dir, "init", "-b", "feature")
	runGit(t, dir, "config", "user.name", "Test")
	runGit(t, dir, "config", "user.email", "test@example.com")
	runGit(t, dir, "config", "commit.gpgsign", "false")
	runGit(t, dir, "config", "branch.feature.remote", "origin")
	runGit(t, dir, "config", "branch.feature.merge", "refs/heads/feature")
	runGit(t, dir, "commit", "--allow-empty", "-m", "initial")
	head := runGit(t, dir, "rev-parse", "HEAD")
	runGit(t, dir, "update-ref", "refs/remotes/origin/feature", head)
	return dir, head
}

// installGH puts a fake gh first on PATH that prints response and records every
// call in the returned file.
func installGH(t *testing.T, response string) string {
	t.Helper()
	dir := t.TempDir()
	responsePath := filepath.Join(dir, "response.json")
	require.NoError(t, os.WriteFile(responsePath, []byte(response+"\n"), 0o600))
	recordPath := filepath.Join(dir, "calls")
	script := "#!/bin/sh\nprintf '%s\\n' \"$*\" >> '" + recordPath + "'\ncat '" + responsePath + "'\n"
	require.NoError(t, os.WriteFile(filepath.Join(dir, "gh"), []byte(script), 0o755))
	t.Setenv("PATH", dir+string(os.PathListSeparator)+os.Getenv("PATH"))
	return recordPath
}

// ghCalls returns the recorded gh invocations.
func ghCalls(t *testing.T, recordPath string) []string {
	t.Helper()
	data, err := os.ReadFile(recordPath)
	if os.IsNotExist(err) {
		return nil
	}
	require.NoError(t, err)
	return strings.Split(strings.TrimSpace(string(data)), "\n")
}

const openPullRequest = `[
  {
    "number": 41,
    "url": "https://github.com/owner/repo/pull/41",
    "state": "OPEN",
    "isDraft": false,
    "mergeable": "MERGEABLE",
    "mergeStateStatus": "CLEAN",
    "reviewDecision": "APPROVED",
    "baseRefName": "main",
    "statusCheckRollup": [
      {"__typename": "CheckRun", "status": "COMPLETED", "conclusion": "SUCCESS"},
      {"__typename": "StatusContext", "state": "SUCCESS"}
    ]
  }
]`

const openPullRequestWithPendingChecks = `[
  {
    "number": 41,
    "url": "https://github.com/owner/repo/pull/41",
    "state": "OPEN",
    "isDraft": false,
    "mergeable": "MERGEABLE",
    "mergeStateStatus": "CLEAN",
    "reviewDecision": "APPROVED",
    "baseRefName": "main",
    "statusCheckRollup": [
      {"__typename": "CheckRun", "status": "IN_PROGRESS", "conclusion": ""}
    ]
  }
]`

const mergedPullRequestWithPendingChecks = `[
  {
    "number": 41,
    "url": "https://github.com/owner/repo/pull/41",
    "state": "MERGED",
    "isDraft": false,
    "mergeable": "UNKNOWN",
    "mergeStateStatus": "UNKNOWN",
    "reviewDecision": "APPROVED",
    "baseRefName": "main",
    "statusCheckRollup": [
      {"__typename": "CheckRun", "status": "IN_PROGRESS", "conclusion": ""}
    ]
  }
]`

// mergedPullRequestWithPassingChecks is what `gh pr view` reports once the
// checks of a merged pull request finish.
const mergedPullRequestWithPassingChecks = `{
  "number": 41,
  "url": "https://github.com/owner/repo/pull/41",
  "state": "MERGED",
  "isDraft": false,
  "mergeable": "UNKNOWN",
  "mergeStateStatus": "UNKNOWN",
  "reviewDecision": "APPROVED",
  "baseRefName": "main",
  "statusCheckRollup": [
    {"__typename": "CheckRun", "status": "COMPLETED", "conclusion": "SUCCESS"}
  ]
}`

// configureRepo sets the identity a clone needs to commit.
func configureRepo(t *testing.T, dir string) {
	t.Helper()
	runGit(t, dir, "config", "user.name", "Test")
	runGit(t, dir, "config", "user.email", "test@example.com")
	runGit(t, dir, "config", "commit.gpgsign", "false")
}

// cloneWithPushedFeature creates a bare origin that holds master, a worktree
// whose feature branch is pushed to origin, and a second clone that can push
// to the same feature branch.
func cloneWithPushedFeature(t *testing.T) (work, other string) {
	t.Helper()
	gittest.WithSetenvEnviron(t)
	t.Setenv("HOME", t.TempDir())
	t.Setenv("GIT_CONFIG_GLOBAL", filepath.Join(t.TempDir(), "missing"))
	t.Setenv("GIT_CONFIG_NOSYSTEM", "1")
	seed := t.TempDir()
	runGit(t, seed, "init", "-b", "master")
	configureRepo(t, seed)
	require.NoError(t, os.WriteFile(filepath.Join(seed, "tracked.txt"), []byte("one\n"), 0o600))
	runGit(t, seed, "add", "tracked.txt")
	runGit(t, seed, "commit", "-m", "base")
	origin := filepath.Join(t.TempDir(), "origin.git")
	runGit(t, t.TempDir(), "clone", "--bare", seed, origin)

	work = t.TempDir()
	runGit(t, work, "clone", origin, ".")
	configureRepo(t, work)
	runGit(t, work, "checkout", "-b", "feature")
	runGit(t, work, "commit", "--allow-empty", "-m", "feature work")
	runGit(t, work, "push", "-u", "origin", "feature")

	other = t.TempDir()
	runGit(t, other, "clone", origin, ".")
	configureRepo(t, other)
	runGit(t, other, "checkout", "feature")
	return work, other
}

package status_test

import (
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/nnutter/gittest"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/nnutter/tillit/internal/config"
	"github.com/nnutter/tillit/internal/daemon"
	"github.com/nnutter/tillit/internal/gortex"
	"github.com/nnutter/tillit/internal/status"
	"github.com/nnutter/tillit/internal/validator"
)

func TestCollectCachesUnchangedStatusAndInvalidates(t *testing.T) {
	gittest.WithSetenvEnviron(t)
	home := t.TempDir()
	t.Setenv("HOME", home)
	disableGortexInHome(t, home)
	realGit, err := exec.LookPath("git")
	require.NoError(t, err)
	dir := initStatusRepo(t, realGit)

	first, err := status.Collect(t.Context(), dir)
	require.NoError(t, err)
	require.Len(t, first.Branch.Outcomes, 2)
	assert.False(t, first.Daemon.Running)

	gitLog := installGitWrapper(t, realGit)
	second, err := status.Collect(t.Context(), dir)
	require.NoError(t, err)
	assert.Equal(t, first, second)
	assert.Empty(t, readGitLog(t, gitLog), "idle status.Collect must not spawn git subprocesses")

	// Updating state.db invalidates the cached status snapshot.
	require.NoError(t, validator.SkipStackValidation(t.Context(), dir, first.Branch.Snapshot.Stacks[1]))
	skipped, err := status.Collect(t.Context(), dir)
	require.NoError(t, err)
	assert.Equal(t, validator.StateSkipped{}, skipped.Branch.Outcomes[1].State)

	// Editing worktree .tillit/config.json invalidates the cached status triggers.
	cfgPath := filepath.Join(dir, ".tillit", "config.json")
	require.NoError(t, os.WriteFile(cfgPath, []byte(`{"validate":{"command":["true"],"triggers":["commits"]}}`), 0o644))
	reconfigured, err := status.Collect(t.Context(), dir)
	require.NoError(t, err)
	assert.Equal(t, "commits", reconfigured.Triggers)
	assert.Equal(t, []config.Trigger{config.TriggerCommits}, reconfigured.TriggerList)
	assert.Equal(t, []string{"true"}, reconfigured.Config.Tiers[1])

	// Starting the daemon invalidates the cached daemon state.
	ctrl, err := daemon.StartInProcess(t.Context(), dir)
	require.NoError(t, err)
	t.Cleanup(ctrl.Close)
	running, err := status.Collect(t.Context(), dir)
	require.NoError(t, err)
	assert.True(t, running.Daemon.Running)
	ctrl.Close()

	// Creating a new commit invalidates the cached branch snapshot.
	runRealGit(t, realGit, dir, "commit", "--allow-empty", "-m", "second feature commit")
	newHead := runRealGit(t, realGit, dir, "rev-parse", "HEAD")
	committed, err := status.Collect(t.Context(), dir)
	require.NoError(t, err)
	assert.Equal(t, newHead, committed.Branch.Snapshot.Head)
	require.Len(t, committed.Branch.Outcomes, 3)

	// Once unchanged again, status.Collect spawns no git subprocesses.
	clearGitLog(t, gitLog)
	again, err := status.Collect(t.Context(), dir)
	require.NoError(t, err)
	assert.Equal(t, committed, again)
	assert.Empty(t, readGitLog(t, gitLog))
}

func TestCollectObservesGortexStatusOutsideBranchCache(t *testing.T) {
	gittest.WithSetenvEnviron(t)
	home := t.TempDir()
	t.Setenv("HOME", home)
	realGit, err := exec.LookPath("git")
	require.NoError(t, err)
	dir := initStatusRepo(t, realGit)
	binDir := t.TempDir()
	require.NoError(t, os.WriteFile(filepath.Join(binDir, "gortex"), []byte("#!/bin/sh\nprintf 'stopped\\n' >&2\nexit 1\n"), 0o755))
	t.Setenv("PATH", binDir+string(os.PathListSeparator)+os.Getenv("PATH"))

	snap, err := status.Collect(t.Context(), dir)
	require.NoError(t, err)
	assert.True(t, snap.Gortex.Enabled)
	assert.Equal(t, gortex.StateStopped, snap.Gortex.State)
	assert.False(t, snap.Gortex.Indexed)
}

func TestStartDaemonAndStopDaemon(t *testing.T) {
	gittest.WithSetenvEnviron(t)
	home := t.TempDir()
	t.Setenv("HOME", home)
	disableGortexInHome(t, home)
	realGit, err := exec.LookPath("git")
	require.NoError(t, err)
	dir := initStatusRepo(t, realGit)

	stopped, err := status.StopDaemon(t.Context(), dir)
	require.NoError(t, err)
	assert.False(t, stopped)

	ctrl, err := daemon.StartInProcess(t.Context(), dir)
	require.NoError(t, err)
	t.Cleanup(ctrl.Close)

	started, err := status.StartDaemon(t.Context(), dir, daemon.Options{})
	require.NoError(t, err)
	assert.False(t, started.Started)
	assert.Equal(t, os.Getpid(), started.PID)

	stopped, err = status.StopDaemon(t.Context(), dir)
	require.ErrorIs(t, err, daemon.ErrNotSupervised)
	assert.False(t, stopped)
}

func initStatusRepo(t *testing.T, realGit string) string {
	t.Helper()
	dir := t.TempDir()
	t.Setenv("GIT_CONFIG_GLOBAL", filepath.Join(dir, "missing"))
	t.Setenv("GIT_CONFIG_NOSYSTEM", "1")
	runRealGit(t, realGit, dir, "init", "-b", "feature")
	runRealGit(t, realGit, dir, "config", "user.name", "Test")
	runRealGit(t, realGit, dir, "config", "user.email", "test@example.com")
	runRealGit(t, realGit, dir, "config", "commit.gpgsign", "false")
	runRealGit(t, realGit, dir, "commit", "--allow-empty", "-m", "base")
	base := runRealGit(t, realGit, dir, "rev-parse", "HEAD")
	runRealGit(t, realGit, dir, "update-ref", "refs/remotes/origin/main", base)
	runRealGit(t, realGit, dir, "config", "branch.feature.remote", ".")
	runRealGit(t, realGit, dir, "config", "branch.feature.merge", "refs/remotes/origin/main")
	cfgDir := filepath.Join(dir, ".tillit")
	require.NoError(t, os.MkdirAll(cfgDir, 0o755))
	require.NoError(t, os.WriteFile(filepath.Join(cfgDir, "config.json"), []byte(`{"validate":{"command":["true"]}}`), 0o644))
	runRealGit(t, realGit, dir, "add", ".tillit/config.json")
	runRealGit(t, realGit, dir, "commit", "-m", "configure validation")
	return dir
}

func disableGortexInHome(t *testing.T, home string) {
	t.Helper()
	path := filepath.Join(home, ".config", "tillit", "config.json")
	require.NoError(t, os.MkdirAll(filepath.Dir(path), 0o755))
	require.NoError(t, os.WriteFile(path, []byte(`{"gortex":{"enabled":false}}`), 0o644))
}

func installGitWrapper(t *testing.T, realGit string) string {
	t.Helper()
	binDir := t.TempDir()
	logPath := filepath.Join(t.TempDir(), "git.log")
	wrapper := fmt.Sprintf("#!/bin/sh\nprintf '%%s\\n' \"$*\" >> %q\nexec %q \"$@\"\n", logPath, realGit)
	require.NoError(t, os.WriteFile(filepath.Join(binDir, "git"), []byte(wrapper), 0o700))
	t.Setenv("PATH", binDir+string(os.PathListSeparator)+os.Getenv("PATH"))
	return logPath
}

func runRealGit(t *testing.T, realGit, dir string, args ...string) string {
	t.Helper()
	cmd := exec.CommandContext(t.Context(), realGit, args...)
	cmd.Dir = dir
	out, err := cmd.CombinedOutput()
	require.NoError(t, err, "%s", out)
	return strings.TrimSpace(string(out))
}

func clearGitLog(t *testing.T, path string) {
	t.Helper()
	require.NoError(t, os.WriteFile(path, nil, 0o600))
}

func readGitLog(t *testing.T, path string) string {
	t.Helper()
	data, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return ""
	}
	require.NoError(t, err)
	return strings.TrimSpace(string(data))
}

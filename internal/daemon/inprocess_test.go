package daemon_test

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
	"time"

	"github.com/nnutter/gittest"
	"github.com/stretchr/testify/require"

	"github.com/nnutter/tillit/internal/daemon"
	"github.com/nnutter/tillit/internal/validator"
)

func TestInProcessPauseAndStopValidation(t *testing.T) {
	gittest.WithSetenvEnviron(t)
	home := t.TempDir()
	t.Setenv("HOME", home)
	disableGortexInHome(t, home)
	repo := initInProcessRepo(t)

	marker := filepath.Join(t.TempDir(), "started")
	script := fmt.Sprintf(`touch %q; exec sleep 30`, marker)
	cfgPath := filepath.Join(repo, ".git", "tillit", "config.json")
	require.NoError(t, os.MkdirAll(filepath.Dir(cfgPath), 0o755))
	require.NoError(t, os.WriteFile(cfgPath, []byte(fmt.Sprintf(`{"validate":{"command":["/bin/sh","-c",%q]}}`, script)), 0o644))

	ctrl, err := daemon.StartInProcess(t.Context(), repo)
	require.NoError(t, err)
	defer ctrl.Close()

	running, err := daemon.Running(repo)
	require.NoError(t, err)
	require.True(t, running)

	// Wait until validation has actually started running.
	require.Eventually(t, func() bool {
		_, err := os.Stat(marker)
		return err == nil
	}, daemonTimeout, 20*time.Millisecond)

	require.True(t, ctrl.StopValidation())
	require.True(t, ctrl.Paused())

	// After stopping validation while paused, all commits return to pending and stay pending.
	require.Eventually(t, func() bool {
		res, err := validator.ReportBranch(t.Context(), repo)
		if err != nil {
			return false
		}
		if len(res.Outcomes) != 2 {
			return false
		}
		return allOutcomesInState(res.Outcomes, validator.StatePending{})
	}, daemonTimeout, 20*time.Millisecond)

	// Switch to a fast passing command while paused; it should not run until resumed.
	require.NoError(t, os.WriteFile(cfgPath, []byte(`{"validate":{"command":["true"]}}`), 0o644))
	time.Sleep(400 * time.Millisecond)
	res, err := validator.ReportBranch(t.Context(), repo)
	require.NoError(t, err)
	require.Len(t, res.Outcomes, 2)
	require.Equal(t, validator.StatePending{}, res.Outcomes[0].State)
	require.Equal(t, validator.StatePending{}, res.Outcomes[1].State)

	// Resume and verify validation passes.
	ctrl.SetPaused(false)
	require.False(t, ctrl.Paused())
	require.Eventually(t, func() bool {
		res, err := validator.ReportBranch(t.Context(), repo)
		if err != nil {
			return false
		}
		if len(res.Outcomes) != 2 {
			return false
		}
		return allOutcomesInState(res.Outcomes, validator.StatePassed{})
	}, daemonTimeout, 20*time.Millisecond)

	// Closing releases the worktree lock.
	ctrl.Close()
	running, err = daemon.Running(repo)
	require.NoError(t, err)
	require.False(t, running)
}

func allOutcomesInState(outcomes []validator.BranchOutcome, state validator.State) bool {
	for _, outcome := range outcomes {
		if outcome.State != state {
			return false
		}
	}
	return true
}

func initInProcessRepo(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	runGit := func(args ...string) string {
		t.Helper()
		cmd := exec.CommandContext(t.Context(), "git", args...)
		cmd.Dir = dir
		out, err := cmd.CombinedOutput()
		require.NoError(t, err, "%s", out)
		return string(out)
	}
	runGit("init", "-b", "feature")
	runGit("config", "user.name", "Test")
	runGit("config", "user.email", "test@example.com")
	runGit("config", "commit.gpgsign", "false")
	runGit("commit", "--allow-empty", "-m", "base")
	runGit("update-ref", "refs/remotes/origin/main", "HEAD")
	runGit("symbolic-ref", "refs/remotes/origin/HEAD", "refs/remotes/origin/main")
	runGit("config", "branch.feature.remote", ".")
	runGit("config", "branch.feature.merge", "refs/remotes/origin/main")
	runGit("commit", "--allow-empty", "-m", "feature commit")
	return dir
}

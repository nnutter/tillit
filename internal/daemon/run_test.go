package daemon_test

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/nnutter/tillit/internal/daemon"
	"github.com/nnutter/tillit/internal/repository"
	"github.com/nnutter/tillit/internal/validator"
)

func branchGit(t *testing.T, dir string, args ...string) string {
	t.Helper()
	cmd := exec.CommandContext(t.Context(), "git", args...)
	cmd.Dir = dir
	out, err := cmd.CombinedOutput()
	require.NoError(t, err, "%s", out)
	return strings.TrimSpace(string(out))
}

func branchRepo(t *testing.T) (string, string) {
	t.Helper()
	dir := newRepo(t)
	branchGit(t, dir, "reset", "--hard", "HEAD")
	base := branchGit(t, dir, "rev-parse", "HEAD")
	branchGit(t, dir, "update-ref", "refs/remotes/origin/main", base)
	branchGit(t, dir, "symbolic-ref", "refs/remotes/origin/HEAD", "refs/remotes/origin/main")
	branchGit(t, dir, "config", "branch.master.remote", ".")
	branchGit(t, dir, "config", "branch.master.merge", "refs/remotes/origin/main")
	log := filepath.Join(t.TempDir(), "calls")
	require.NoError(t, os.MkdirAll(filepath.Join(dir, ".tillit"), 0o755))
	require.NoError(t, os.WriteFile(filepath.Join(dir, ".tillit", "config.json"), []byte(`{"validate":{"command":["sh","-c","echo run >> `+log+`"]}}`), 0o644))
	branchGit(t, dir, "add", ".tillit/config.json")
	branchGit(t, dir, "commit", "-m", "configure validation")
	return dir, log
}

func TestRunValidatesBranchAtStartupAndOnPoll(t *testing.T) {
	dir, log := branchRepo(t)
	lock, err := repository.AcquireWriter(dir)
	require.NoError(t, err)
	ctx, cancel := context.WithCancel(t.Context())
	done := make(chan error, 1)
	go func() { done <- daemon.Run(ctx, dir) }()
	t.Cleanup(func() { cancel(); require.NoError(t, <-done) })
	// The daemon cannot validate while another writer owns the checkout.
	time.Sleep(300 * time.Millisecond)
	_, err = os.Stat(log)
	require.ErrorIs(t, err, os.ErrNotExist)

	// Git can create the rebase state before detaching HEAD. Keep HEAD attached
	// here so a detached-HEAD error cannot mask a missing scheduling guard.
	rebaseDir := filepath.Join(dir, ".git", "rebase-apply")
	require.NoError(t, os.Mkdir(rebaseDir, 0o755))
	repository.ReleaseWriter(lock)
	require.Never(t, func() bool {
		_, err := os.Stat(log)
		return err == nil
	}, 600*time.Millisecond, 50*time.Millisecond)
	require.NoError(t, os.Remove(rebaseDir))

	require.Eventually(t, func() bool {
		data, _ := os.ReadFile(log)
		return strings.Count(string(data), "run\n") == 1
	}, daemonTimeout, 50*time.Millisecond)
	branchGit(t, dir, "commit", "--allow-empty", "-m", "another change")
	require.Eventually(t, func() bool {
		data, _ := os.ReadFile(log)
		return strings.Count(string(data), "run\n") == 2
	}, daemonTimeout, 50*time.Millisecond)
	time.Sleep(500 * time.Millisecond)
	data, err := os.ReadFile(log)
	require.NoError(t, err)
	require.Equal(t, 2, strings.Count(string(data), "run\n"))
}

func TestRunContinuesAfterMissingBoundary(t *testing.T) {
	dir, log := branchRepo(t)
	base := branchGit(t, dir, "rev-parse", "HEAD^")
	branchGit(t, dir, "update-ref", "-d", "refs/remotes/origin/main")
	ctx, cancel := context.WithCancel(t.Context())
	done := make(chan error, 1)
	go func() { done <- daemon.Run(ctx, dir) }()
	t.Cleanup(func() { cancel(); require.NoError(t, <-done) })
	_, err := validator.ReportBranch(t.Context(), dir)
	require.ErrorContains(t, err, "upstream")
	branchGit(t, dir, "update-ref", "refs/remotes/origin/main", base)
	require.Eventually(t, func() bool {
		data, _ := os.ReadFile(log)
		return strings.Contains(string(data), "run\n")
	}, daemonTimeout, 50*time.Millisecond)
}

func TestRunIdleDoesNotSpawnGitAndWakesOnChanges(t *testing.T) {
	dir, log := branchRepo(t)
	realGit, err := exec.LookPath("git")
	require.NoError(t, err)
	gitLog := installGitWrapper(t, realGit)

	ctx, cancel := context.WithCancel(t.Context())
	done := make(chan error, 1)
	go func() { done <- daemon.Run(ctx, dir) }()
	t.Cleanup(func() { cancel(); require.NoError(t, <-done) })

	// Wait for initial validation pass to complete.
	require.Eventually(t, func() bool {
		data, _ := os.ReadFile(log)
		return strings.Count(string(data), "run\n") == 1
	}, daemonTimeout, 50*time.Millisecond)
	// Allow the daemon's confirmation pass to settle.
	time.Sleep(450 * time.Millisecond)

	clearLogFile(t, gitLog)
	time.Sleep(1 * time.Second)
	require.Empty(t, readLogFile(t, gitLog), "idle daemon must not spawn git subprocesses")

	// Resetting validation writes to state.db and wakes the daemon.
	tip := runRealGit(t, realGit, dir, "rev-parse", "HEAD")
	reset, err := validator.ResetValidation(t.Context(), dir, tip)
	require.NoError(t, err)
	require.True(t, reset)
	require.Eventually(t, func() bool {
		data, _ := os.ReadFile(log)
		return strings.Count(string(data), "run\n") == 2
	}, daemonTimeout, 50*time.Millisecond)

	// A new commit wakes the daemon.
	runRealGit(t, realGit, dir, "commit", "--allow-empty", "-m", "wake on commit")
	require.Eventually(t, func() bool {
		data, _ := os.ReadFile(log)
		return strings.Count(string(data), "run\n") == 3
	}, daemonTimeout, 50*time.Millisecond)

	// An external config edit wakes the daemon.
	overrideLog := filepath.Join(t.TempDir(), "override")
	cfgPath := filepath.Join(dir, ".git", "tillit", "config.json")
	require.NoError(t, os.MkdirAll(filepath.Dir(cfgPath), 0o755))
	require.NoError(t, os.WriteFile(cfgPath, []byte(`{"validate":{"command":["sh","-c","echo override >> `+overrideLog+`"]}}`), 0o644))
	require.Eventually(t, func() bool {
		data, _ := os.ReadFile(overrideLog)
		return strings.Contains(string(data), "override\n")
	}, daemonTimeout, 50*time.Millisecond)

	// Once settled again, the daemon stops spawning git.
	time.Sleep(450 * time.Millisecond)
	clearLogFile(t, gitLog)
	time.Sleep(700 * time.Millisecond)
	require.Empty(t, readLogFile(t, gitLog), "resettled daemon must not spawn git subprocesses")
}

func TestRunReportsPausedOnFailureAndClearsWhenUnblocked(t *testing.T) {
	dir := newRepo(t)
	branchGit(t, dir, "reset", "--hard", "HEAD")
	base := branchGit(t, dir, "rev-parse", "HEAD")
	branchGit(t, dir, "update-ref", "refs/remotes/origin/main", base)
	branchGit(t, dir, "symbolic-ref", "refs/remotes/origin/HEAD", "refs/remotes/origin/main")
	branchGit(t, dir, "config", "branch.master.remote", ".")
	branchGit(t, dir, "config", "branch.master.merge", "refs/remotes/origin/main")

	script := filepath.Join(t.TempDir(), "check")
	require.NoError(t, os.WriteFile(script, []byte("#!/bin/sh\n[ ! -f broken.txt ] || [ -f fixed.txt ]\n"), 0o700))
	cfgPath := filepath.Join(dir, ".git", "tillit", "config.json")
	require.NoError(t, os.MkdirAll(filepath.Dir(cfgPath), 0o755))
	require.NoError(t, os.WriteFile(cfgPath, []byte(fmt.Sprintf(`{"validate":{"command":["sh",%q]}}`, script)), 0o644))

	require.NoError(t, os.WriteFile(filepath.Join(dir, "broken.txt"), []byte("broken\n"), 0o644))
	branchGit(t, dir, "add", "broken.txt")
	branchGit(t, dir, "commit", "-m", "fail here")

	require.NoError(t, os.WriteFile(filepath.Join(dir, "fixed.txt"), []byte("ok\n"), 0o644))
	branchGit(t, dir, "add", "fixed.txt")
	branchGit(t, dir, "commit", "-m", "downstream")

	ctx, cancel := context.WithCancel(t.Context())
	done := make(chan error, 1)
	go func() { done <- daemon.Run(ctx, dir) }()
	t.Cleanup(func() { cancel(); require.NoError(t, <-done) })

	require.Eventually(t, func() bool {
		state, err := daemon.Status(dir)
		if err != nil {
			return false
		}
		if !state.Running {
			return false
		}
		return state.PausedOnFailure
	}, daemonTimeout, 50*time.Millisecond)

	report, err := validator.ReportBranch(t.Context(), dir)
	require.NoError(t, err)
	require.Len(t, report.Outcomes, 3)
	require.Equal(t, validator.StateFailed{}, report.Outcomes[1].State)
	require.Equal(t, validator.StatePending{}, report.Outcomes[2].State)

	// Skipping the failing stack unblocks validation and clears auto-paused state.
	require.NoError(t, validator.SkipStackValidation(t.Context(), dir, report.Snapshot.Stacks[1]))
	require.Eventually(t, func() bool {
		state, err := daemon.Status(dir)
		if err != nil {
			return false
		}
		if state.PausedOnFailure {
			return false
		}
		updated, err := validator.ReportBranch(t.Context(), dir)
		if err != nil {
			return false
		}
		if len(updated.Outcomes) != 3 {
			return false
		}
		return updated.Outcomes[2].State == (validator.StatePassed{})
	}, daemonTimeout, 50*time.Millisecond)
}

func TestRunStopsOnFailureAndSettlesUnlessEager(t *testing.T) {
	realGit, err := exec.LookPath("git")
	require.NoError(t, err)

	initFailingBranch := func(t *testing.T) (string, string) {
		t.Helper()
		dir := newRepo(t)
		runRealGit(t, realGit, dir, "reset", "--hard", "HEAD")
		base := runRealGit(t, realGit, dir, "rev-parse", "HEAD")
		runRealGit(t, realGit, dir, "update-ref", "refs/remotes/origin/main", base)
		runRealGit(t, realGit, dir, "symbolic-ref", "refs/remotes/origin/HEAD", "refs/remotes/origin/main")
		runRealGit(t, realGit, dir, "config", "branch.master.remote", ".")
		runRealGit(t, realGit, dir, "config", "branch.master.merge", "refs/remotes/origin/main")

		logPath := filepath.Join(t.TempDir(), "calls")
		script := filepath.Join(t.TempDir(), "check")
		require.NoError(t, os.WriteFile(script, []byte("#!/bin/sh\nprintf '%s\\n' \"$(git rev-parse HEAD)\" >> \""+logPath+"\"\n[ ! -f broken.txt ] || [ -f fixed.txt ]\n"), 0o700))
		cfgPath := filepath.Join(dir, ".git", "tillit", "config.json")
		require.NoError(t, os.MkdirAll(filepath.Dir(cfgPath), 0o755))
		require.NoError(t, os.WriteFile(cfgPath, []byte(fmt.Sprintf(`{"validate":{"command":["sh",%q]}}`, script)), 0o644))

		require.NoError(t, os.WriteFile(filepath.Join(dir, "broken.txt"), []byte("broken\n"), 0o644))
		runRealGit(t, realGit, dir, "add", "broken.txt")
		runRealGit(t, realGit, dir, "commit", "-m", "fail here")

		require.NoError(t, os.WriteFile(filepath.Join(dir, "fixed.txt"), []byte("ok\n"), 0o644))
		runRealGit(t, realGit, dir, "add", "fixed.txt")
		runRealGit(t, realGit, dir, "commit", "-m", "downstream pending")
		return dir, logPath
	}

	t.Run("default stops and settles idle", func(t *testing.T) {
		dir, logPath := initFailingBranch(t)
		gitLog := installGitWrapper(t, realGit)

		ctx, cancel := context.WithCancel(t.Context())
		done := make(chan error, 1)
		go func() { done <- daemon.Run(ctx, dir) }()
		t.Cleanup(func() { cancel(); require.NoError(t, <-done) })

		require.Eventually(t, func() bool {
			report, err := validator.ReportBranch(t.Context(), dir)
			if err != nil {
				return false
			}
			if len(report.Outcomes) != 3 {
				return false
			}
			return report.Outcomes[1].State == (validator.StateFailed{})
		}, daemonTimeout, 50*time.Millisecond)

		// Allow confirmation pass to settle, then confirm the daemon stays idle
		// and leaves the downstream commit pending.
		time.Sleep(450 * time.Millisecond)
		clearLogFile(t, gitLog)
		time.Sleep(700 * time.Millisecond)
		require.Empty(t, readLogFile(t, gitLog), "failure-stopped daemon must settle idle")

		report, err := validator.ReportBranch(t.Context(), dir)
		require.NoError(t, err)
		require.Len(t, report.Outcomes, 3)
		require.Equal(t, validator.StatePassed{}, report.Outcomes[0].State)
		require.Equal(t, validator.StateFailed{}, report.Outcomes[1].State)
		require.Equal(t, validator.StatePending{}, report.Outcomes[2].State)
		require.Equal(t, 2, strings.Count(readLogFile(t, logPath), "\n")+1)
	})

	t.Run("eager continues validating pending commits", func(t *testing.T) {
		dir, _ := initFailingBranch(t)

		ctx, cancel := context.WithCancel(t.Context())
		done := make(chan error, 1)
		go func() { done <- daemon.RunWithOptions(ctx, dir, daemon.Options{Eager: true}) }()
		t.Cleanup(func() { cancel(); require.NoError(t, <-done) })

		require.Eventually(t, func() bool {
			report, err := validator.ReportBranch(t.Context(), dir)
			if err != nil {
				return false
			}
			if len(report.Outcomes) != 3 {
				return false
			}
			return report.Outcomes[2].State == (validator.StatePassed{})
		}, daemonTimeout, 50*time.Millisecond)

		report, err := validator.ReportBranch(t.Context(), dir)
		require.NoError(t, err)
		require.Equal(t, validator.StatePassed{}, report.Outcomes[0].State)
		require.Equal(t, validator.StateFailed{}, report.Outcomes[1].State)
		require.Equal(t, validator.StatePassed{}, report.Outcomes[2].State)
	})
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

func clearLogFile(t *testing.T, path string) {
	t.Helper()
	require.NoError(t, os.WriteFile(path, nil, 0o600))
}

func readLogFile(t *testing.T, path string) string {
	t.Helper()
	data, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return ""
	}
	require.NoError(t, err)
	return strings.TrimSpace(string(data))
}

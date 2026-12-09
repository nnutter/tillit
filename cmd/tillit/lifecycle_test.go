package main

import (
	"context"
	"encoding/json/v2"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/creack/pty"
	"github.com/stretchr/testify/require"

	"github.com/nnutter/gittest"

	"github.com/nnutter/tillit/internal/daemon"
	"github.com/nnutter/tillit/internal/repository"
)

// daemonTimeout bounds waits for daemon validation work. Each poll spawns
// several Git subprocesses, so a Git wrapper such as a Homebrew shim running
// brew shellenv can make the first validation take seconds on a loaded
// machine.
const daemonTimeout = 60 * time.Second

func TestDetachedDaemonLifecycle(t *testing.T) {
	gittest.WithSetenvEnviron(t)
	bin := filepath.Join(t.TempDir(), "tillit")
	build := exec.CommandContext(t.Context(), "go", "build", "-buildvcs=false", "-o", bin, ".")
	buildOut, err := build.CombinedOutput()
	require.NoError(t, err, "%s", buildOut)
	home := t.TempDir()
	env := cleanTestEnv(home)
	repo := newLifecycleRepo(t, env)
	other := newLifecycleRepo(t, env)
	call := func(dir string, args ...string) (string, error) {
		cmd := exec.CommandContext(t.Context(), bin, args...)
		cmd.Dir = dir
		cmd.Env = env
		out, err := cmd.CombinedOutput()
		return string(out), err
	}
	t.Cleanup(func() {
		for _, dir := range []string{repo, other} {
			cmd := exec.Command(bin, "stop", "--kill")
			cmd.Dir = dir
			cmd.Env = env
			_ = cmd.Run()
		}
	})
	for _, legacy := range []string{"spor", "timber-review"} {
		dir := filepath.Join(repo, ".git", legacy)
		require.NoError(t, os.MkdirAll(dir, 0o755))
		require.NoError(t, os.WriteFile(filepath.Join(dir, "state.db"), []byte(legacy), 0o644))
	}
	out, err := call(repo, "start")
	require.NoError(t, err, "%s", out)
	logPath := filepath.Join(repo, ".git", "tillit", "daemon.log")
	require.Contains(t, out, logPath)
	info, err := os.Stat(logPath)
	require.NoError(t, err)
	require.Equal(t, os.FileMode(0o600), info.Mode().Perm())
	require.Eventually(t, func() bool {
		data, _ := os.ReadFile(logPath)
		return strings.Contains(string(data), "validation-output")
	}, daemonTimeout, 20*time.Millisecond)
	out, err = call(repo, "start")
	require.Error(t, err)
	require.Contains(t, out, "already running")
	out, err = call(other, "start")
	require.NoError(t, err, "%s", out)
	out, err = call(other, "stop")
	require.NoError(t, err, "%s", out)
	out, err = call(other, "start")
	require.NoError(t, err, "%s", out)

	t.Run("status quit", func(t *testing.T) {
		cases := []struct {
			key     string
			running bool
		}{
			{key: "q", running: true},
			{key: "Q", running: false},
			{key: "Q", running: false},
		}
		for _, tc := range cases {
			ctx, cancel := context.WithTimeout(t.Context(), 15*time.Second)
			status := exec.CommandContext(ctx, bin, "--interactive", "--no-start")
			status.Dir = other
			status.Env = env
			status.Stdin = strings.NewReader(tc.key)
			out, err := status.CombinedOutput()
			cancel()
			require.NoError(t, err, "pressing %q: %s", tc.key, out)
			running, err := daemon.Running(other)
			require.NoError(t, err)
			require.Equal(t, tc.running, running, "after pressing %q", tc.key)
		}
	})

	gitDir := filepath.Join(repo, ".git")
	checkout, err := repository.CheckoutDir(gitDir)
	require.NoError(t, err)
	pidBytes, err := os.ReadFile(checkout + ".lock")
	require.NoError(t, err)
	pid, err := strconv.Atoi(strings.TrimSpace(string(pidBytes)))
	require.NoError(t, err)
	require.NoError(t, syscall.Kill(pid, syscall.SIGSTOP))
	out, err = call(repo, "stop")
	require.Error(t, err)
	require.Contains(t, out, "--kill")
	out, err = call(repo, "stop", "--kill")
	require.NoError(t, err, "%s", out)
	out, err = call(repo, "start")
	require.NoError(t, err, "%s", out)
	out, err = call(repo, "stop")
	require.NoError(t, err, "%s", out)

	t.Run("foreground stop", func(t *testing.T) { checkForeground(t, bin, repo, env, false) })
	t.Run("foreground interrupt", func(t *testing.T) { checkForeground(t, bin, repo, env, true) })
	for _, legacy := range []string{"spor", "timber-review"} {
		data, err := os.ReadFile(filepath.Join(repo, ".git", legacy, "state.db"))
		require.NoError(t, err)
		require.Equal(t, legacy, string(data))
	}
}

func checkForeground(t *testing.T, bin, repo string, env []string, interrupt bool) {
	t.Helper()
	cmd := exec.CommandContext(t.Context(), bin, "start", "--foreground")
	cmd.Dir = repo
	cmd.Env = env
	require.NoError(t, cmd.Start())
	t.Cleanup(func() { _ = cmd.Process.Kill() })
	result := make(chan error, 1)
	go func() { result <- cmd.Wait() }()
	status := func() (string, error) {
		check := exec.CommandContext(t.Context(), bin, "--json")
		check.Dir = repo
		check.Env = env
		out, err := check.CombinedOutput()
		if err != nil {
			return "", fmt.Errorf("read status: %w: %s", err, out)
		}
		var report struct {
			Daemon string `json:"daemon"`
		}
		if err := json.Unmarshal(out, &report); err != nil {
			return "", fmt.Errorf("decode status: %w", err)
		}
		return report.Daemon, nil
	}
	require.Eventually(t, func() bool {
		state, err := status()
		if err != nil {
			return false
		}
		return state == "running"
	}, daemonTimeout, 50*time.Millisecond)
	if interrupt {
		require.NoError(t, cmd.Process.Signal(os.Interrupt))
	} else {
		stop := exec.CommandContext(t.Context(), bin, "stop")
		stop.Dir = repo
		stop.Env = env
		out, err := stop.CombinedOutput()
		require.NoError(t, err, "%s", out)
	}
	select {
	case err := <-result:
		require.NoError(t, err)
	case <-time.After(5 * time.Second):
		require.FailNow(t, "foreground daemon did not exit")
	}
	state, err := status()
	require.NoError(t, err)
	require.Equal(t, "stopped", state)
}

func TestStopKillStopsValidationDescendants(t *testing.T) {
	gittest.WithSetenvEnviron(t)
	bin := filepath.Join(t.TempDir(), "tillit")
	build := exec.CommandContext(t.Context(), "go", "build", "-buildvcs=false", "-o", bin, ".")
	buildOut, err := build.CombinedOutput()
	require.NoError(t, err, "%s", buildOut)
	home := t.TempDir()
	env := cleanTestEnv(home)
	repo := newLifecycleRepo(t, env)
	marker := filepath.Join(repo, "descendant.pid")
	script := fmt.Sprintf("echo validation-output; echo $$ > %s; exec sleep 60", marker)
	require.NoError(t, os.WriteFile(filepath.Join(repo, ".tillit", "config.json"), []byte(fmt.Sprintf(`{"validate":{"command":[%q,"-c",%q]}}`, "/bin/sh", script)), 0o644))
	cmd := exec.CommandContext(t.Context(), "git", "commit", "-am", "sleep validation")
	cmd.Dir, cmd.Env = repo, env
	out, err := cmd.CombinedOutput()
	require.NoError(t, err, "%s", out)
	t.Cleanup(func() {
		stop := exec.Command(bin, "stop", "--kill")
		stop.Dir = repo
		stop.Env = env
		_ = stop.Run()
	})
	start := exec.CommandContext(t.Context(), bin, "start")
	start.Dir = repo
	start.Env = env
	out, err = start.CombinedOutput()
	require.NoError(t, err, "%s", out)
	require.Eventually(t, func() bool {
		_, err := os.Stat(marker)
		return err == nil
	}, daemonTimeout, 20*time.Millisecond)
	pidText, err := os.ReadFile(marker)
	require.NoError(t, err)
	pid, err := strconv.Atoi(strings.TrimSpace(string(pidText)))
	require.NoError(t, err)
	stop := exec.CommandContext(t.Context(), bin, "stop", "--kill")
	stop.Dir = repo
	stop.Env = env
	out, err = stop.CombinedOutput()
	require.NoError(t, err, "%s", out)
	require.Eventually(t, func() bool {
		err := syscall.Kill(pid, 0)
		return errors.Is(err, syscall.ESRCH)
	}, 5*time.Second, 20*time.Millisecond)
}

func TestStatusInProcessDaemonStopsChildOnSIGTERM(t *testing.T) {
	gittest.WithSetenvEnviron(t)
	bin := filepath.Join(t.TempDir(), "tillit")
	build := exec.CommandContext(t.Context(), "go", "build", "-buildvcs=false", "-o", bin, ".")
	buildOut, err := build.CombinedOutput()
	require.NoError(t, err, "%s", buildOut)
	home := t.TempDir()
	env := cleanTestEnv(home)
	repo := newLifecycleRepo(t, env)
	marker := filepath.Join(repo, "status-child.pid")
	script := fmt.Sprintf("trap '' INT TERM; echo $$ > %s; exec sleep 60", marker)
	require.NoError(t, os.WriteFile(filepath.Join(repo, ".tillit", "config.json"), []byte(fmt.Sprintf(`{"validate":{"command":[%q,"-c",%q]}}`, "/bin/sh", script)), 0o644))
	commit := exec.CommandContext(t.Context(), "git", "commit", "-am", "stubborn validation")
	commit.Dir, commit.Env = repo, env
	out, err := commit.CombinedOutput()
	require.NoError(t, err, "%s", out)

	statusCmd := exec.CommandContext(t.Context(), bin, "--interactive")
	statusCmd.Dir = repo
	statusCmd.Env = env
	// The interactive TUI requires a pty: without one, Bubble Tea cannot
	// start, the in-process daemon is closed immediately, and the
	// validation child never runs.
	ptyFile, err := pty.StartWithSize(statusCmd, &pty.Winsize{Rows: 40, Cols: 120})
	require.NoError(t, err)
	go func() { _, _ = io.Copy(io.Discard, ptyFile) }()
	t.Cleanup(func() {
		_ = ptyFile.Close()
		_ = statusCmd.Process.Kill()
	})
	done := make(chan error, 1)
	go func() { done <- statusCmd.Wait() }()

	// The base commit's validation takes several seconds before the stubborn
	// validation command runs, so the marker only appears after ~10 seconds.
	require.Eventually(t, func() bool {
		_, err := os.Stat(marker)
		return err == nil
	}, 30*time.Second, 20*time.Millisecond)

	running, err := daemon.Running(repo)
	require.NoError(t, err)
	require.True(t, running)

	pidText, err := os.ReadFile(marker)
	require.NoError(t, err)
	childPID, err := strconv.Atoi(strings.TrimSpace(string(pidText)))
	require.NoError(t, err)

	require.NoError(t, statusCmd.Process.Signal(syscall.SIGTERM))

	select {
	case err := <-done:
		require.NoError(t, err)
	case <-time.After(10 * time.Second):
		require.FailNow(t, "tillit did not exit after SIGTERM")
	}

	require.Eventually(t, func() bool {
		err := syscall.Kill(childPID, 0)
		return errors.Is(err, syscall.ESRCH)
	}, 5*time.Second, 20*time.Millisecond)

	running, err = daemon.Running(repo)
	require.NoError(t, err)
	require.False(t, running)
}

func TestStartEagerValidationMode(t *testing.T) {
	gittest.WithSetenvEnviron(t)
	bin := filepath.Join(t.TempDir(), "tillit")
	build := exec.CommandContext(t.Context(), "go", "build", "-buildvcs=false", "-o", bin, ".")
	buildOut, err := build.CombinedOutput()
	require.NoError(t, err, "%s", buildOut)
	env := cleanTestEnv(t.TempDir())
	repo := newFailingLifecycleRepo(t, env)
	call := func(args ...string) (string, error) {
		cmd := exec.CommandContext(t.Context(), bin, args...)
		cmd.Dir, cmd.Env = repo, env
		out, err := cmd.CombinedOutput()
		return string(out), err
	}
	t.Cleanup(func() { _, _ = call("stop", "--kill") })

	out, err := call("start")
	require.NoError(t, err, "%s", out)
	waitForCommitStates(t, call, []string{"passed", "failed", "pending"})
	// Default mode keeps the downstream commit pending across subsequent polls.
	time.Sleep(500 * time.Millisecond)
	require.Equal(t, []string{"passed", "failed", "pending"}, readCommitStates(t, call))

	out, err = call("stop")
	require.NoError(t, err, "%s", out)

	out, err = call("start", "--eager")
	require.NoError(t, err, "%s", out)
	waitForCommitStates(t, call, []string{"passed", "failed", "passed"})

	out, err = call("stop")
	require.NoError(t, err, "%s", out)
}

func newFailingLifecycleRepo(t *testing.T, env []string) string {
	t.Helper()
	repo := newLifecycleRepo(t, env)
	git := func(args ...string) {
		t.Helper()
		cmd := exec.CommandContext(t.Context(), "git", args...)
		cmd.Dir, cmd.Env = repo, env
		out, err := cmd.CombinedOutput()
		require.NoError(t, err, "%s", out)
	}
	script := filepath.Join(t.TempDir(), "check")
	require.NoError(t, os.WriteFile(script, []byte("#!/bin/sh\n[ ! -f broken.txt ] || [ -f fixed.txt ]\n"), 0o700))
	cfgPath := filepath.Join(repo, ".git", "tillit", "config.json")
	require.NoError(t, os.MkdirAll(filepath.Dir(cfgPath), 0o755))
	require.NoError(t, os.WriteFile(cfgPath, []byte(fmt.Sprintf(`{"validate":{"command":["sh",%q]}}`, script)), 0o644))
	git("reset", "--hard", "HEAD^")
	require.NoError(t, os.WriteFile(filepath.Join(repo, "broken.txt"), []byte("broken\n"), 0o644))
	git("add", "broken.txt")
	git("commit", "-m", "fail here")
	require.NoError(t, os.WriteFile(filepath.Join(repo, "fixed.txt"), []byte("ok\n"), 0o644))
	git("add", "fixed.txt")
	git("commit", "-m", "downstream")
	return repo
}

func waitForCommitStates(t *testing.T, call func(...string) (string, error), want []string) {
	t.Helper()
	require.Eventually(t, func() bool {
		return slices.Equal(readCommitStates(t, call), want)
	}, daemonTimeout, 50*time.Millisecond)
}

func readCommitStates(t *testing.T, call func(...string) (string, error)) []string {
	t.Helper()
	out, err := call("--json")
	require.NoError(t, err, "%s", out)
	var report struct {
		Commits []struct {
			Validation string `json:"validation"`
		} `json:"commits"`
	}
	require.NoError(t, json.Unmarshal([]byte(out), &report))
	states := make([]string, len(report.Commits))
	for i, commit := range report.Commits {
		states[i] = commit.Validation
	}
	return states
}

func cleanTestEnv(home string) []string {
	var env []string
	for _, entry := range os.Environ() {
		key, _, _ := strings.Cut(entry, "=")
		if key == "HOME" {
			continue
		}
		env = append(env, entry)
	}
	return append(env, "HOME="+home, "GIT_CONFIG_NOSYSTEM=1", "GIT_CONFIG_GLOBAL="+filepath.Join(home, "missing"))
}

func newLifecycleRepo(t *testing.T, env []string) string {
	t.Helper()
	base, err := filepath.Abs("../../.tmp")
	require.NoError(t, err)
	dir, err := os.MkdirTemp(base, "d-")
	require.NoError(t, err)
	t.Cleanup(func() { _ = os.RemoveAll(dir) })
	git := func(args ...string) string {
		t.Helper()
		cmd := exec.CommandContext(t.Context(), "git", args...)
		cmd.Dir, cmd.Env = dir, env
		out, err := cmd.CombinedOutput()
		require.NoError(t, err, "%s", out)
		return strings.TrimSpace(string(out))
	}
	git("init", "-b", "feature")
	git("config", "user.name", "Test")
	git("config", "user.email", "test@example.com")
	git("config", "commit.gpgsign", "false")
	git("commit", "--allow-empty", "-m", "base")
	baseCommit := git("rev-parse", "HEAD")
	git("update-ref", "refs/remotes/origin/main", baseCommit)
	git("symbolic-ref", "refs/remotes/origin/HEAD", "refs/remotes/origin/main")
	git("config", "branch.feature.remote", ".")
	git("config", "branch.feature.merge", "refs/remotes/origin/main")
	require.NoError(t, os.MkdirAll(filepath.Join(dir, ".tillit"), 0o755))
	require.NoError(t, os.WriteFile(filepath.Join(dir, ".tillit", "config.json"), []byte(fmt.Sprintf(`{"validate":{"command":[%q,"-c","echo validation-output; exit 0"]}}`, "/bin/sh")), 0o644))
	git("add", ".tillit/config.json")
	git("commit", "-m", "configure")
	return dir
}

package main

import (
	"context"
	json "encoding/json/v2"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"

	"github.com/creack/pty"
	"github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/stretchr/testify/require"

	"github.com/nnutter/gittest"

	"github.com/nnutter/tillit/internal/daemon"
)

func TestStatusInProcessDaemonStopsChildOnSIGTERM(t *testing.T) {
	gittest.WithSetenvEnviron(t)
	bin := buildTillit(t)
	home := t.TempDir()
	disableGortexInHome(t, home)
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

func TestDaemonFlagViewerAndQuitAndStop(t *testing.T) {
	gittest.WithSetenvEnviron(t)
	bin := buildTillit(t)
	home := t.TempDir()
	disableGortexInHome(t, home)
	env := cleanTestEnv(home)
	repo := newLifecycleRepo(t, env)
	t.Cleanup(func() { _ = daemon.Stop(context.Background(), repo, true) })

	startCmd := exec.CommandContext(t.Context(), bin, "--daemon")
	startCmd.Dir, startCmd.Env = repo, env
	out, err := startCmd.CombinedOutput()
	require.NoError(t, err, "%s", out)
	require.Contains(t, string(out), "Tillit daemon started")

	running, err := daemon.Running(repo)
	require.NoError(t, err)
	require.True(t, running)

	secondCmd := exec.CommandContext(t.Context(), bin, "--daemon")
	secondCmd.Dir, secondCmd.Env = repo, env
	out, err = secondCmd.CombinedOutput()
	require.NoError(t, err, "%s", out)
	require.Contains(t, string(out), "already running")

	runTUIAndSendKey(t, bin, repo, env, "q")
	running, err = daemon.Running(repo)
	require.NoError(t, err)
	require.True(t, running, "q must leave a detached daemon running")

	runTUIAndSendKey(t, bin, repo, env, "Q")
	require.Eventually(t, func() bool {
		running, err := daemon.Running(repo)
		if err != nil {
			return false
		}
		return !running
	}, 10*time.Second, 20*time.Millisecond, "Q must stop the detached daemon")
}

func runTUIAndSendKey(t *testing.T, bin, repo string, env []string, key string) {
	t.Helper()
	cmd := exec.CommandContext(t.Context(), bin, "--interactive")
	cmd.Dir, cmd.Env = repo, env
	ptyFile, err := pty.StartWithSize(cmd, &pty.Winsize{Rows: 40, Cols: 120})
	require.NoError(t, err)
	t.Cleanup(func() { _ = ptyFile.Close() })

	var (
		mu  sync.Mutex
		buf strings.Builder
	)
	go func() {
		chunk := make([]byte, 4096)
		for {
			n, readErr := ptyFile.Read(chunk)
			if n > 0 {
				mu.Lock()
				buf.Write(chunk[:n])
				mu.Unlock()
			}
			if readErr != nil {
				return
			}
		}
	}()
	done := make(chan error, 1)
	go func() { done <- cmd.Wait() }()

	require.Eventually(t, func() bool {
		mu.Lock()
		defer mu.Unlock()
		return strings.Contains(buf.String(), "Tillit")
	}, 10*time.Second, 20*time.Millisecond, "TUI did not render")

	_, err = io.WriteString(ptyFile, key)
	require.NoError(t, err)

	select {
	case err := <-done:
		require.NoError(t, err)
	case <-time.After(10 * time.Second):
		_ = cmd.Process.Kill()
		require.FailNow(t, "tillit did not exit after sending "+key)
	}
}

func TestMCPDaemonStartAndStop(t *testing.T) {
	gittest.WithSetenvEnviron(t)
	bin := buildTillit(t)
	home := t.TempDir()
	disableGortexInHome(t, home)
	env := cleanTestEnv(home)
	repo := newLifecycleRepo(t, env)
	t.Cleanup(func() { _ = daemon.Stop(context.Background(), repo, true) })

	cmd := exec.CommandContext(t.Context(), bin, "mcp", "--repo", repo)
	cmd.Env = env
	client := mcp.NewClient(&mcp.Implementation{Name: "test-client", Version: "1.0.0"}, nil)
	session, err := client.Connect(t.Context(), &mcp.CommandTransport{Command: cmd}, nil)
	require.NoError(t, err)
	t.Cleanup(func() { _ = session.Close() })

	startRes, err := session.CallTool(t.Context(), &mcp.CallToolParams{
		Name:      "start_daemon",
		Arguments: map[string]any{"repo": repo},
	})
	require.NoError(t, err)
	startPayload := decodeMCPActionPayload(t, startRes)
	require.Empty(t, startPayload.Error)
	require.NotNil(t, startPayload.Report)
	require.Contains(t, []string{"running", "auto-paused"}, startPayload.Report.Daemon)

	running, err := daemon.Running(repo)
	require.NoError(t, err)
	require.True(t, running)

	stopRes, err := session.CallTool(t.Context(), &mcp.CallToolParams{
		Name:      "stop_daemon",
		Arguments: map[string]any{"repo": repo},
	})
	require.NoError(t, err)
	stopPayload := decodeMCPActionPayload(t, stopRes)
	require.Empty(t, stopPayload.Error)
	require.NotNil(t, stopPayload.Report)
	require.Equal(t, "stopped", stopPayload.Report.Daemon)

	running, err = daemon.Running(repo)
	require.NoError(t, err)
	require.False(t, running)
}

type mcpDaemonActionPayload struct {
	Action  string `json:"action"`
	Summary string `json:"summary"`
	Error   string `json:"error"`
	Report  *struct {
		Daemon string `json:"daemon"`
	} `json:"report"`
}

func decodeMCPActionPayload(t *testing.T, res *mcp.CallToolResult) mcpDaemonActionPayload {
	t.Helper()
	raw, err := json.Marshal(res.StructuredContent)
	require.NoError(t, err)
	var payload mcpDaemonActionPayload
	require.NoError(t, json.Unmarshal(raw, &payload))
	return payload
}

// buildTillit builds the tillit binary that a test drives as a process.
func buildTillit(t *testing.T) string {
	t.Helper()
	bin := filepath.Join(t.TempDir(), "tillit")
	build := exec.CommandContext(t.Context(), "go", "build", "-buildvcs=false", "-o", bin, ".")
	buildOut, err := build.CombinedOutput()
	require.NoError(t, err, "%s", buildOut)
	return bin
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

func disableGortexInHome(t *testing.T, home string) {
	t.Helper()
	path := filepath.Join(home, ".config", "tillit", "config.json")
	require.NoError(t, os.MkdirAll(filepath.Dir(path), 0o755))
	require.NoError(t, os.WriteFile(path, []byte(`{"gortex":{"enabled":false}}`), 0o644))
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

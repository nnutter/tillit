package daemon_test

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/nnutter/gittest"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/nnutter/tillit/internal/daemon"
	"github.com/nnutter/tillit/internal/gortex"
	"github.com/nnutter/tillit/internal/validator"
)

func TestStartInProcessEnsuresGortexAndTracksConfigChanges(t *testing.T) {
	gittest.WithSetenvEnviron(t)
	t.Setenv("HOME", t.TempDir())
	repo := initInProcessRepo(t)
	apiDir := filepath.Join(repo, "api")
	webDir := filepath.Join(repo, "web")
	require.NoError(t, os.MkdirAll(apiDir, 0o755))
	require.NoError(t, os.MkdirAll(webDir, 0o755))
	cfgPath := filepath.Join(repo, ".tillit", "config.json")
	require.NoError(t, os.MkdirAll(filepath.Dir(cfgPath), 0o755))
	require.NoError(t, os.WriteFile(cfgPath, []byte(`{"validate":{"command":["true"]},"gortex":{"enabled":true,"track":["api"]}}`), 0o644))

	callsFile := installFakeGortex(t, false)
	ctrl, err := daemon.StartInProcess(t.Context(), repo)
	require.NoError(t, err)
	defer ctrl.Close()

	canonAPI := canonical(t, apiDir)
	canonWeb := canonical(t, webDir)
	require.Eventually(t, func() bool {
		calls := readCalls(t, callsFile)
		if !slices.Contains(calls, "--no-progress daemon start --detach") {
			return false
		}
		return slices.Contains(calls, "--no-progress track --as-worktree "+canonAPI)
	}, 10*time.Second, 20*time.Millisecond)

	// Changing gortex.track triggers Ensure again without restarting the daemon.
	require.NoError(t, os.WriteFile(cfgPath, []byte(`{"validate":{"command":["true"]},"gortex":{"enabled":true,"track":["api","web"]}}`), 0o644))
	require.Eventually(t, func() bool {
		return slices.Contains(readCalls(t, callsFile), "--no-progress track --as-worktree "+canonWeb)
	}, 10*time.Second, 20*time.Millisecond)
	require.Eventually(t, func() bool {
		return gortex.Lookup(t.Context(), repo).State != gortex.StateStarting
	}, 10*time.Second, 20*time.Millisecond)

	ctrl.Close()
	calls := readCalls(t, callsFile)
	assert.Contains(t, calls, "--no-progress untrack --confirm "+canonAPI)
	assert.Contains(t, calls, "--no-progress untrack --confirm "+canonWeb)
}

func TestRunEnsuresGortexAndIgnoresGortexFailure(t *testing.T) {
	gittest.WithSetenvEnviron(t)
	t.Setenv("HOME", t.TempDir())
	repo := initInProcessRepo(t)
	cfgPath := filepath.Join(repo, ".git", "tillit", "config.json")
	require.NoError(t, os.MkdirAll(filepath.Dir(cfgPath), 0o755))
	require.NoError(t, os.WriteFile(cfgPath, []byte(`{"validate":{"command":["true"]},"gortex":{"enabled":true}}`), 0o644))

	callsFile := installFakeGortex(t, true)
	ctx, cancel := context.WithCancel(t.Context())
	done := make(chan error, 1)
	go func() { done <- daemon.Run(ctx, repo) }()
	defer func() {
		cancel()
		require.NoError(t, <-done)
	}()

	require.Eventually(t, func() bool {
		return slices.Contains(readCalls(t, callsFile), "--no-progress daemon status --format json")
	}, 10*time.Second, 20*time.Millisecond)

	// Validation still succeeds even when Gortex setup fails.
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
	assert.NotEmpty(t, readCalls(t, callsFile))
}

func TestRunUntracksGortexOnStop(t *testing.T) {
	gittest.WithSetenvEnviron(t)
	t.Setenv("HOME", t.TempDir())
	repo := initInProcessRepo(t)
	cfgPath := filepath.Join(repo, ".git", "tillit", "config.json")
	require.NoError(t, os.MkdirAll(filepath.Dir(cfgPath), 0o755))
	require.NoError(t, os.WriteFile(cfgPath, []byte(`{"validate":{"command":["true"]},"gortex":{"enabled":true}}`), 0o644))

	callsFile := installFakeGortex(t, false)
	ctx, cancel := context.WithCancel(t.Context())
	done := make(chan error, 1)
	go func() { done <- daemon.Run(ctx, repo) }()

	canonRepo := canonical(t, repo)
	require.Eventually(t, func() bool {
		return slices.Contains(readCalls(t, callsFile), "--no-progress track --as-worktree "+canonRepo)
	}, 10*time.Second, 20*time.Millisecond)
	require.Eventually(t, func() bool {
		return gortex.Lookup(t.Context(), repo).State != gortex.StateStarting
	}, 10*time.Second, 20*time.Millisecond)

	cancel()
	require.NoError(t, <-done)
	assert.Contains(t, readCalls(t, callsFile), "--no-progress untrack --confirm "+canonRepo)
}

func TestStartInProcessRetriesAfterTransientGortexFailure(t *testing.T) {
	gittest.WithSetenvEnviron(t)
	t.Setenv("HOME", t.TempDir())
	repo := initInProcessRepo(t)
	cfgPath := filepath.Join(repo, ".tillit", "config.json")
	require.NoError(t, os.MkdirAll(filepath.Dir(cfgPath), 0o755))
	require.NoError(t, os.WriteFile(cfgPath, []byte(`{"validate":{"command":["true"]},"gortex":{"enabled":true}}`), 0o644))

	callsFile := installFakeGortex(t, false)
	failMarker := filepath.Join(filepath.Dir(callsFile), "fail_start")
	require.NoError(t, os.WriteFile(failMarker, []byte("1"), 0o600))
	ctrl, err := daemon.StartInProcess(t.Context(), repo)
	require.NoError(t, err)
	defer ctrl.Close()

	require.Eventually(t, func() bool {
		return slices.Contains(readCalls(t, callsFile), "--no-progress daemon start --detach")
	}, 5*time.Second, 20*time.Millisecond)

	// Once Gortex becomes healthy, retry backoff re-runs Ensure and tracks.
	require.NoError(t, os.Remove(failMarker))
	canonRepo := canonical(t, repo)
	require.Eventually(t, func() bool {
		return slices.Contains(readCalls(t, callsFile), "--no-progress track --as-worktree "+canonRepo)
	}, 10*time.Second, 50*time.Millisecond)
}

func installFakeGortex(t *testing.T, failStart bool) string {
	t.Helper()
	dir := t.TempDir()
	callsFile := filepath.Join(dir, "calls")
	startBody := `if [ -f "$STATE_DIR/fail_start" ]; then
      printf 'gortex failed to start\n' >&2
      exit 1
    fi
    printf '{"pid":42,"ready":true,"tracked_repos":[]}\n' > "$STATE_DIR/status.json"
    touch "$STATE_DIR/status_ok"
    exit 0`
	if failStart {
		startBody = `printf 'gortex failed to start\n' >&2
    exit 1`
	}
	script := `#!/bin/sh
set -eu
STATE_DIR="` + dir + `"
printf '%s\n' "$*" >> "$STATE_DIR/calls"
if [ "${1:-}" = "--no-progress" ]; then
  shift
fi
case "${1:-} ${2:-}" in
  "daemon status")
    if [ -f "$STATE_DIR/status_ok" ]; then
      cat "$STATE_DIR/status.json"
      exit 0
    fi
    printf 'daemon not reachable\n' >&2
    exit 1
    ;;
  "daemon start")
    ` + startBody + `
    ;;
  "track --as-worktree")
    exit 0
    ;;
  "untrack --confirm")
    exit 0
    ;;
  *)
    printf 'unexpected gortex args: %s\n' "$*" >&2
    exit 2
    ;;
esac
`
	require.NoError(t, os.WriteFile(filepath.Join(dir, "gortex"), []byte(script), 0o755))
	t.Setenv("PATH", dir+string(os.PathListSeparator)+os.Getenv("PATH"))
	return callsFile
}

func readCalls(t *testing.T, path string) []string {
	t.Helper()
	data, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	require.NoError(t, err)
	trimmed := strings.TrimSpace(string(data))
	if trimmed == "" {
		return nil
	}
	return strings.Split(trimmed, "\n")
}

func canonical(t *testing.T, path string) string {
	t.Helper()
	resolved, err := filepath.EvalSymlinks(path)
	if err != nil {
		return filepath.Clean(path)
	}
	return filepath.Clean(resolved)
}

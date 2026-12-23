package gortex_test

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/go-git/go-git/v6"
	"github.com/go-git/go-git/v6/plumbing/object"
	"github.com/nnutter/gittest"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/nnutter/tillit/internal/gortex"
)

func TestDisabledWithoutGortexOnPATH(t *testing.T) {
	dir := initRepo(t)
	t.Setenv("PATH", t.TempDir())

	status := gortex.Lookup(t.Context(), dir)
	assert.False(t, status.Enabled)
	assert.False(t, status.Reportable())
	assert.Equal(t, gortex.StateDisabled, status.State)
	require.NoError(t, gortex.Ensure(t.Context(), dir))
}

func TestExplicitlyEnabledWithoutGortexOnPATH(t *testing.T) {
	dir := initRepo(t)
	t.Setenv("PATH", t.TempDir())
	writeConfig(t, dir, `{"gortex":{"enabled":true}}`)

	status := gortex.Lookup(t.Context(), dir)
	assert.True(t, status.Enabled)
	assert.Equal(t, gortex.StateUnavailable, status.State)
	assert.Contains(t, status.Detail, "not installed")
	err := gortex.Ensure(t.Context(), dir)
	require.ErrorContains(t, err, "not installed")
}

func TestEnsureStartsDaemonAndTracksTargets(t *testing.T) {
	dir := initRepo(t)
	apiDir := filepath.Join(dir, "services", "api")
	webDir := filepath.Join(dir, "services", "web")
	require.NoError(t, os.MkdirAll(apiDir, 0o755))
	require.NoError(t, os.MkdirAll(webDir, 0o755))
	writeConfig(t, dir, `{"gortex":{"enabled":true,"track":["services/api","services/web"]}}`)

	fake := installFakeGortex(t)
	fake.setStatus(t, `{"pid":0}`, false)

	require.NoError(t, gortex.Ensure(t.Context(), dir))
	calls := fake.calls(t)
	assert.Contains(t, calls, "--no-progress daemon start --detach")
	assert.Contains(t, calls, "--no-progress track --as-worktree "+canonical(t, apiDir))
	assert.Contains(t, calls, "--no-progress track --as-worktree "+canonical(t, webDir))

	// Re-running Ensure when the daemon is up and both targets are tracked is a no-op.
	fake.clearCalls(t)
	fake.setStatus(t, fmt.Sprintf(`{"pid":99,"ready":true,"tracked_repos":[
		{"path":%q,"files":3,"nodes":10,"last_index_unix":100},
		{"path":%q,"files":4,"nodes":12,"last_index_unix":100}
	]}`, apiDir, webDir), true)
	require.NoError(t, gortex.Ensure(t.Context(), dir))
	assert.Equal(t, []string{"--no-progress daemon status --format json"}, fake.calls(t))
}

func TestEnsureHandlesConcurrentDaemonStart(t *testing.T) {
	dir := initRepo(t)
	fake := installFakeGortex(t)
	fake.setStartAlreadyRunning(t)

	require.NoError(t, gortex.Ensure(t.Context(), dir))
	calls := fake.calls(t)
	assert.Contains(t, calls, "--no-progress daemon start --detach")
	assert.Contains(t, calls, "--no-progress track --as-worktree "+canonical(t, dir))
}

func TestEnsureFallsBackToUniqueNameOnPrefixCollision(t *testing.T) {
	dir := initRepo(t)
	fake := installFakeGortex(t)
	fake.setPrefixCollisionOnce(t)

	require.NoError(t, gortex.Ensure(t.Context(), dir))

	var tracks []string
	for _, call := range fake.calls(t) {
		if strings.Contains(call, " track ") {
			tracks = append(tracks, call)
		}
	}
	require.Len(t, tracks, 2)
	assert.Equal(t, "--no-progress track --as-worktree "+canonical(t, dir), tracks[0])
	const fallbackPrefix = "--no-progress track --as-worktree --name "
	require.True(t, strings.HasPrefix(tracks[1], fallbackPrefix))
	require.True(t, strings.HasSuffix(tracks[1], " "+canonical(t, dir)))
	name := strings.TrimSuffix(strings.TrimPrefix(tracks[1], fallbackPrefix), " "+canonical(t, dir))
	assert.NotEmpty(t, name)
	assert.Contains(t, name, "@")
	assert.NotEqual(t, "tillit@gortex", name)
}

func TestEnsureRetriesRepoLoadingAndStripsUsageFromErrors(t *testing.T) {
	dir := initRepo(t)
	fake := installFakeGortex(t)
	fake.setLoadingAfterStart(t, 2)

	require.NoError(t, gortex.Ensure(t.Context(), dir))
	calls := fake.calls(t)
	assert.Contains(t, calls, "--no-progress daemon start --detach")
	assert.Contains(t, calls, "--no-progress track --as-worktree "+canonical(t, dir))

	// Lookup reports starting (not unavailable/stopped) while repo_loading.
	fake.setLoadingCount(t, 1)
	st := gortex.Lookup(t.Context(), dir)
	assert.Equal(t, gortex.StateStarting, st.State)
	assert.Empty(t, st.Detail)

	// Next Lookup succeeds immediately because StateStarting is not cached.
	st = gortex.Lookup(t.Context(), dir)
	assert.Equal(t, gortex.StateUntracked, st.State)

	// A permanent failure strips Cobra Usage/Flags from the error message.
	fake.setStatus(t, "", false)
	fake.setStartUsageError(t)
	err := gortex.Ensure(t.Context(), dir)
	require.Error(t, err)
	assert.Equal(t, "gortex daemon start: boom while starting", err.Error())
	assert.NotContains(t, err.Error(), "Usage:")
	assert.NotContains(t, err.Error(), "Flags:")
}

func TestUntrackSendsManagedTargets(t *testing.T) {
	dir := initRepo(t)
	apiDir := filepath.Join(dir, "api")
	require.NoError(t, os.MkdirAll(apiDir, 0o755))
	writeConfig(t, dir, `{"gortex":{"enabled":true,"track":["api"]}}`)

	fake := installFakeGortex(t)
	require.NoError(t, gortex.Ensure(t.Context(), dir))
	fake.clearCalls(t)

	require.NoError(t, gortex.Untrack(t.Context(), dir))
	assert.Contains(t, fake.calls(t), "--no-progress untrack --confirm "+canonical(t, apiDir))

	// A second Untrack is a no-op once the managed targets are consumed.
	fake.clearCalls(t)
	require.NoError(t, gortex.Untrack(t.Context(), dir))
	assert.Empty(t, fake.calls(t))
}

func TestLookupStatesAndFallbackView(t *testing.T) {
	dir := initRepo(t)
	canonDir := canonical(t, dir)
	fake := installFakeGortex(t)

	// Daemon stopped.
	fake.setStatus(t, "", false)
	st := gortex.Lookup(t.Context(), dir)
	assert.Equal(t, gortex.StateStopped, st.State)
	assert.False(t, st.Indexed)

	// Cache prevents re-invoking gortex within TTL.
	fake.clearCalls(t)
	st = gortex.Lookup(t.Context(), dir)
	assert.Equal(t, gortex.StateStopped, st.State)
	assert.Empty(t, fake.calls(t))

	// Changing config invalidates the cache immediately.
	writeConfig(t, dir, `{"gortex":{"enabled":true,"track":["."]}}`)
	fake.setStatus(t, fmt.Sprintf(`{"pid":99,"ready":true,"tracked_repos":[
		{"path":%q,"loading":true,"rebuilding":true,"rebuild_percent":42}
	]}`, canonDir), true)
	st = gortex.Lookup(t.Context(), dir)
	assert.Equal(t, gortex.StateIndexing, st.State)
	assert.False(t, st.Indexed)
	assert.Equal(t, 42, st.Progress)

	// Indexed and degraded.
	writeConfig(t, dir, `{"gortex":{"enabled":true}}`)
	fake.setStatus(t, fmt.Sprintf(`{"pid":99,"ready":true,"tracked_repos":[
		{"path":%q,"files":5,"nodes":25,"last_index_unix":100,"index_degraded":true,"failed_files":1}
	]}`, canonDir), true)
	st = gortex.Lookup(t.Context(), dir)
	assert.Equal(t, gortex.StateIndexed, st.State)
	assert.True(t, st.Indexed)
	assert.True(t, st.Degraded)
	assert.Equal(t, 1, st.Ready)
	assert.Equal(t, 1, st.Total)

	// Fallback to explain-view when not listed in tracked_repos.
	subDir := filepath.Join(dir, "pkg")
	require.NoError(t, os.MkdirAll(subDir, 0o755))
	writeConfig(t, dir, `{"gortex":{"enabled":true,"track":["pkg"]}}`)
	fake.setStatus(t, `{"pid":99,"ready":true,"tracked_repos":[]}`, true)
	fake.setView(t, `{"matched":true,"effective_mode":"automatic","checkout_state":"checkout_ready","route":{"state":"active","ready":true}}`)
	st = gortex.Lookup(t.Context(), dir)
	assert.Equal(t, gortex.StateIndexed, st.State)
	assert.True(t, st.Indexed)

	// Untracked when explain-view does not match.
	writeConfig(t, dir, `{"gortex":{"enabled":true,"track":["."]}}`)
	fake.setView(t, `{"matched":false}`)
	st = gortex.Lookup(t.Context(), dir)
	assert.Equal(t, gortex.StateUntracked, st.State)
	assert.False(t, st.Indexed)

	// Missing configured sub-path reports unavailable.
	writeConfig(t, dir, `{"gortex":{"enabled":true,"track":["does-not-exist"]}}`)
	st = gortex.Lookup(t.Context(), dir)
	assert.Equal(t, gortex.StateUnavailable, st.State)
	assert.Contains(t, st.Detail, "does-not-exist")
}

func TestLookupMultiTargetPartialIndexing(t *testing.T) {
	dir := initRepo(t)
	apiDir := filepath.Join(dir, "api")
	webDir := filepath.Join(dir, "web")
	require.NoError(t, os.MkdirAll(apiDir, 0o755))
	require.NoError(t, os.MkdirAll(webDir, 0o755))
	writeConfig(t, dir, `{"gortex":{"enabled":true,"track":["api","web"]}}`)

	fake := installFakeGortex(t)
	fake.setStatus(t, fmt.Sprintf(`{"pid":99,"ready":true,"tracked_repos":[
		{"path":%q,"files":3,"nodes":10,"last_index_unix":100},
		{"path":%q,"files":0,"nodes":0,"last_index_unix":0}
	]}`, apiDir, webDir), true)

	st := gortex.Lookup(t.Context(), dir)
	assert.Equal(t, gortex.StateIndexing, st.State)
	assert.False(t, st.Indexed)
	assert.Equal(t, 1, st.Ready)
	assert.Equal(t, 2, st.Total)
}

type fakeGortex struct {
	dir string
}

func (f fakeGortex) calls(t *testing.T) []string {
	t.Helper()
	data, err := os.ReadFile(filepath.Join(f.dir, "calls"))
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

func (f fakeGortex) clearCalls(t *testing.T) {
	t.Helper()
	err := os.Remove(filepath.Join(f.dir, "calls"))
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		require.NoError(t, err)
	}
}

func (f fakeGortex) setLoadingAfterStart(t *testing.T, count int) {
	t.Helper()
	require.NoError(t, os.WriteFile(filepath.Join(f.dir, "loading_after_start"), []byte(fmt.Sprintf("%d", count)), 0o600))
}

func (f fakeGortex) setLoadingCount(t *testing.T, count int) {
	t.Helper()
	require.NoError(t, os.WriteFile(filepath.Join(f.dir, "loading_left"), []byte(fmt.Sprintf("%d", count)), 0o600))
}

func (f fakeGortex) setPrefixCollisionOnce(t *testing.T) {
	t.Helper()
	require.NoError(t, os.WriteFile(filepath.Join(f.dir, "prefix_collision_once"), []byte("1"), 0o600))
}

func (f fakeGortex) setStartAlreadyRunning(t *testing.T) {
	t.Helper()
	require.NoError(t, os.WriteFile(filepath.Join(f.dir, "start_race"), []byte("1"), 0o600))
}

func (f fakeGortex) setStartUsageError(t *testing.T) {
	t.Helper()
	require.NoError(t, os.WriteFile(filepath.Join(f.dir, "start_usage_err"), []byte("1"), 0o600))
}

func (f fakeGortex) setStatus(t *testing.T, body string, ok bool) {
	t.Helper()
	require.NoError(t, os.WriteFile(filepath.Join(f.dir, "status.json"), []byte(body), 0o600))
	flag := filepath.Join(f.dir, "status_ok")
	if ok {
		require.NoError(t, os.WriteFile(flag, []byte("1"), 0o600))
		return
	}
	err := os.Remove(flag)
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		require.NoError(t, err)
	}
}

func (f fakeGortex) setView(t *testing.T, body string) {
	t.Helper()
	require.NoError(t, os.WriteFile(filepath.Join(f.dir, "view.json"), []byte(body), 0o600))
}

func installFakeGortex(t *testing.T) fakeGortex {
	t.Helper()
	dir := t.TempDir()
	script := `#!/bin/sh
set -eu
STATE_DIR="` + dir + `"
printf '%s\n' "$*" >> "$STATE_DIR/calls"
if [ "${1:-}" = "--no-progress" ]; then
  shift
fi
case "${1:-} ${2:-}" in
  "daemon status")
    if [ -f "$STATE_DIR/loading_left" ]; then
      left=$(cat "$STATE_DIR/loading_left")
      if [ "$left" -gt 0 ]; then
        printf '%d' "$((left - 1))" > "$STATE_DIR/loading_left"
        printf 'Error: status rejected: repo_loading store is opening or migrating; retry\nUsage:\n  gortex daemon status [flags]\n\nFlags:\n  --format string\n' >&2
        exit 1
      fi
    fi
    if [ -f "$STATE_DIR/status_ok" ]; then
      cat "$STATE_DIR/status.json"
      exit 0
    fi
    printf 'daemon not reachable\n' >&2
    exit 1
    ;;
  "daemon start")
    if [ -f "$STATE_DIR/start_usage_err" ]; then
      printf 'Error: boom while starting\nUsage:\n  gortex daemon start [flags]\n\nFlags:\n  --detach\n' >&2
      exit 1
    fi
    if [ -f "$STATE_DIR/start_race" ]; then
      printf '{"pid":42,"ready":true,"tracked_repos":[]}\n' > "$STATE_DIR/status.json"
      touch "$STATE_DIR/status_ok"
      printf 'daemon already running\n' >&2
      exit 1
    fi
    if [ -f "$STATE_DIR/loading_after_start" ]; then
      cp "$STATE_DIR/loading_after_start" "$STATE_DIR/loading_left"
      rm -f "$STATE_DIR/loading_after_start"
    fi
    printf '{"pid":42,"ready":true,"tracked_repos":[]}\n' > "$STATE_DIR/status.json"
    touch "$STATE_DIR/status_ok"
    exit 0
    ;;
  "track --as-worktree")
    if [ -f "$STATE_DIR/prefix_collision_once" ]; then
      case " $* " in
        *" --name "*) ;;
        *)
          rm -f "$STATE_DIR/prefix_collision_once"
          printf 'Error: track rejected: repository prefix "tillit@gortex" is already used by /old/path, which no longer exists; inspect gortex untrack /old/path before tracking again\nUsage:\n  gortex track <path> [flags]\n' >&2
          exit 1
          ;;
      esac
    fi
    exit 0
    ;;
  "untrack --confirm")
    exit 0
    ;;
  "repos explain-view")
    if [ -f "$STATE_DIR/view.json" ]; then
      cat "$STATE_DIR/view.json"
      exit 0
    fi
    printf '{"matched":false}\n'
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
	return fakeGortex{dir: dir}
}

func initRepo(t *testing.T) string {
	t.Helper()
	gittest.WithSetenvEnviron(t)
	t.Setenv("HOME", t.TempDir())
	dir := t.TempDir()
	repo, err := git.PlainInit(dir, false)
	require.NoError(t, err)
	defer func() { _ = repo.Close() }()
	wt, err := repo.Worktree()
	require.NoError(t, err)
	_, err = wt.Commit("init", &git.CommitOptions{
		AllowEmptyCommits: true,
		Author:            &object.Signature{Name: "Test", Email: "test@example.com", When: time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC)},
	})
	require.NoError(t, err)
	return dir
}

func writeConfig(t *testing.T, dir, body string) {
	t.Helper()
	path := filepath.Join(dir, ".tillit", "config.json")
	require.NoError(t, os.MkdirAll(filepath.Dir(path), 0o755))
	require.NoError(t, os.WriteFile(path, []byte(body), 0o644))
}

func canonical(t *testing.T, path string) string {
	t.Helper()
	resolved, err := filepath.EvalSymlinks(path)
	if err != nil {
		return filepath.Clean(path)
	}
	return filepath.Clean(resolved)
}

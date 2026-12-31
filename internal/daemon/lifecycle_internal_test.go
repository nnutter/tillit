package daemon

import (
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestDaemonSocketPathFallbackForLongGitDir(t *testing.T) {
	short := "/tmp/short-git-dir"
	assert.Equal(t, filepath.Join(short, "tillit", "daemon.sock"), daemonSocketPath(short))

	long := filepath.Join(t.TempDir(), strings.Repeat("segment/", 20), ".git")
	first := daemonSocketPath(long)
	second := daemonSocketPath(long)
	assert.Equal(t, first, second)
	assert.LessOrEqual(t, len(first), maxSocketPath)
	assert.True(t, strings.HasSuffix(first, string(os.PathSeparator)+"daemon.sock"))
	t.Cleanup(func() { _ = os.RemoveAll(filepath.Dir(first)) })
}

func TestVerifiedWorkerRejectsMissingInvalidAndUnrelatedPIDs(t *testing.T) {
	gitDir := filepath.Join(t.TempDir(), ".git")
	require.NoError(t, os.MkdirAll(gitDir, 0o755))

	pid, ok := verifiedWorker("/some/root", gitDir)
	assert.False(t, ok)
	assert.Zero(t, pid)

	lockPath, err := worktreeLockPath(gitDir)
	require.NoError(t, err)
	require.NoError(t, os.MkdirAll(filepath.Dir(lockPath), 0o755))

	for _, content := range []string{"not-a-pid\n", "0\n", "-5\n", strconv.Itoa(os.Getpid()) + "\n"} {
		require.NoError(t, os.WriteFile(lockPath, []byte(content), 0o644))
		pid, ok = verifiedWorker("/some/root", gitDir)
		assert.False(t, ok, "expected PID content %q to be rejected", content)
		assert.Zero(t, pid)
	}
}

func TestRebaseInProgressDetectsRebaseAndIgnoresGitAm(t *testing.T) {
	gitDir := t.TempDir()

	rebasing, err := rebaseInProgress(gitDir)
	require.NoError(t, err)
	assert.False(t, rebasing)

	mergeDir := filepath.Join(gitDir, "rebase-merge")
	require.NoError(t, os.Mkdir(mergeDir, 0o755))
	rebasing, err = rebaseInProgress(gitDir)
	require.NoError(t, err)
	assert.True(t, rebasing)
	require.NoError(t, os.Remove(mergeDir))

	applyDir := filepath.Join(gitDir, "rebase-apply")
	require.NoError(t, os.Mkdir(applyDir, 0o755))
	rebasing, err = rebaseInProgress(gitDir)
	require.NoError(t, err)
	assert.True(t, rebasing)

	// git am creates rebase-apply/applying, which is not a rebase.
	require.NoError(t, os.WriteFile(filepath.Join(applyDir, "applying"), nil, 0o644))
	rebasing, err = rebaseInProgress(gitDir)
	require.NoError(t, err)
	assert.False(t, rebasing)
}

func TestAcceptReadyWrapsAlreadyRunning(t *testing.T) {
	cases := []struct {
		name    string
		message string
	}{
		{name: "supervisor lock busy", message: "daemon already running"},
		{name: "worker lock busy", message: ErrAlreadyRunning.Error() + ": worktree /repo/.git lock /repo/.git/tillit/checkouts/x.lock"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			waited := make(chan error, 1)
			waited <- nil
			err := acceptReady(tc.message, &exec.Cmd{}, waited)
			require.Error(t, err)
			assert.ErrorIs(t, err, ErrAlreadyRunning)
		})
	}
}

func TestStopWithoutSupervisorReturnsErrNotSupervised(t *testing.T) {
	dir := t.TempDir()
	cmd := exec.CommandContext(t.Context(), "git", "init", dir)
	out, err := cmd.CombinedOutput()
	require.NoError(t, err, "%s", out)

	err = Stop(t.Context(), dir, false)
	require.Error(t, err)
	assert.ErrorIs(t, err, ErrNotSupervised)
}

package repository_test

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/nnutter/gittest"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/nnutter/tillit/internal/repository"
)

func runGit(t *testing.T, dir string, args ...string) string {
	t.Helper()
	cmd := exec.CommandContext(t.Context(), "git", args...)
	cmd.Dir = dir
	out, err := cmd.CombinedOutput()
	require.NoError(t, err, "git %v: %s", args, out)
	return strings.TrimSpace(string(out))
}

func initTestRepo(t *testing.T) string {
	t.Helper()
	gittest.WithSetenvEnviron(t)
	dir := t.TempDir()
	t.Setenv("HOME", t.TempDir())
	t.Setenv("GIT_CONFIG_GLOBAL", filepath.Join(dir, "missing"))
	t.Setenv("GIT_CONFIG_NOSYSTEM", "1")
	runGit(t, dir, "init", "-b", "main")
	runGit(t, dir, "config", "user.name", "Test")
	runGit(t, dir, "config", "user.email", "test@example.com")
	runGit(t, dir, "config", "commit.gpgsign", "false")
	runGit(t, dir, "commit", "--allow-empty", "-m", "initial")
	return dir
}

func TestOpenFromSubdirectoryAndLinkedWorktree(t *testing.T) {
	dir := initTestRepo(t)
	sub := filepath.Join(dir, "a", "b")
	require.NoError(t, os.MkdirAll(sub, 0o755))

	repo, gitDir, err := repository.Open(sub)
	require.NoError(t, err)
	require.NoError(t, repo.Close())
	expectedGitDir := filepath.Join(dir, ".git")
	assert.Equal(t, expectedGitDir, gitDir)

	common, err := repository.CommonDir(gitDir)
	require.NoError(t, err)
	assert.Equal(t, expectedGitDir, common)

	root, err := repository.WorktreeRoot(gitDir)
	require.NoError(t, err)
	assert.Equal(t, dir, root)

	linked := filepath.Join(t.TempDir(), "linked")
	runGit(t, dir, "worktree", "add", "-b", "feature", linked)
	linkedRepo, linkedGitDir, err := repository.Open(linked)
	require.NoError(t, err)
	require.NoError(t, linkedRepo.Close())

	linkedCommon, err := repository.CommonDir(linkedGitDir)
	require.NoError(t, err)
	assert.Equal(t, expectedGitDir, linkedCommon)

	linkedRoot, err := repository.WorktreeRoot(linkedGitDir)
	require.NoError(t, err)
	assert.Equal(t, linked, linkedRoot)

	mainCheckout, err := repository.CheckoutDir(gitDir)
	require.NoError(t, err)
	linkedCheckout, err := repository.CheckoutDir(linkedGitDir)
	require.NoError(t, err)
	assert.NotEqual(t, mainCheckout, linkedCheckout)
	assert.Equal(t, filepath.Dir(mainCheckout), filepath.Dir(linkedCheckout))
}

func TestOpenRespectsGitDirAndWorkTreeEnv(t *testing.T) {
	dir := initTestRepo(t)
	outside := t.TempDir()
	t.Setenv("GIT_DIR", filepath.Join(dir, ".git"))
	t.Setenv("GIT_WORK_TREE", dir)

	repo, gitDir, err := repository.Open(outside)
	require.NoError(t, err)
	require.NoError(t, repo.Close())
	assert.Equal(t, filepath.Join(dir, ".git"), gitDir)
}

func TestOpenRejectsNonRepoAndMalformedGitFile(t *testing.T) {
	gittest.WithSetenvEnviron(t)
	empty, err := os.MkdirTemp("/tmp", "tillit-nonrepo-*")
	require.NoError(t, err)
	t.Cleanup(func() { _ = os.RemoveAll(empty) })
	_, _, err = repository.Open(empty)
	require.Error(t, err)
	assert.Contains(t, err.Error(), "no git repository")

	malformed := t.TempDir()
	require.NoError(t, os.WriteFile(filepath.Join(malformed, ".git"), []byte("not a gitdir pointer\n"), 0o644))
	_, _, err = repository.Open(malformed)
	require.Error(t, err)
	assert.Contains(t, err.Error(), "not a gitdir file")
}

func TestAcquireWriterSerializesAccess(t *testing.T) {
	dir := initTestRepo(t)
	first, err := repository.AcquireWriter(dir)
	require.NoError(t, err)

	_, err = repository.AcquireWriter(dir)
	require.ErrorIs(t, err, repository.ErrWriterBusy)

	repository.ReleaseWriter(first)

	second, err := repository.AcquireWriter(dir)
	require.NoError(t, err)
	repository.ReleaseWriter(second)
}

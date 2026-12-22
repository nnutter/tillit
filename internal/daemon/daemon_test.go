package daemon_test

import (
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/go-git/go-git/v6"
	"github.com/go-git/go-git/v6/plumbing/object"
	"github.com/stretchr/testify/require"

	"github.com/nnutter/gittest"
)

const beforeFile = `package p
func f() {
	x := 1
	_ = x
}
`

const afterFile = `package p
func f() {
	y := 1
	_ = y
}
`

// daemonTimeout bounds waits for daemon validation work. Each poll spawns
// several Git subprocesses, so a Git wrapper such as a Homebrew shim running
// brew shellenv can make the first validation take seconds on a loaded
// machine.
const daemonTimeout = 60 * time.Second

func newRepo(t *testing.T) string {
	t.Helper()
	gittest.WithSetenvEnviron(t)
	home := t.TempDir()
	t.Setenv("HOME", home)
	disableGortexInHome(t, home)
	dir := t.TempDir()
	repo, err := git.PlainInit(dir, false)
	require.NoError(t, err)
	cfg, err := repo.Config()
	require.NoError(t, err)
	cfg.User.Name = "Tillit Test"
	cfg.User.Email = "tillit@example.com"
	require.NoError(t, repo.SetConfig(cfg))
	require.NoError(t, os.WriteFile(filepath.Join(dir, "main.go"), []byte(beforeFile), 0o644))
	worktree, err := repo.Worktree()
	require.NoError(t, err)
	_, err = worktree.Add("main.go")
	require.NoError(t, err)
	_, err = worktree.Commit("init", &git.CommitOptions{Author: &object.Signature{
		Name:  "Tillit Test",
		Email: "tillit@example.com",
		When:  time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC),
	}})
	require.NoError(t, err)
	require.NoError(t, os.WriteFile(filepath.Join(dir, "main.go"), []byte(afterFile), 0o644))
	worktree, err = repo.Worktree()
	require.NoError(t, err)
	_, err = worktree.Add("main.go")
	require.NoError(t, err)
	t.Cleanup(func() { _ = repo.Close() })
	return dir
}

func disableGortexInHome(t *testing.T, home string) {
	t.Helper()
	path := filepath.Join(home, ".config", "tillit", "config.json")
	require.NoError(t, os.MkdirAll(filepath.Dir(path), 0o755))
	require.NoError(t, os.WriteFile(path, []byte(`{"gortex":{"enabled":false}}`), 0o644))
}

package pullrequest

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"

	"github.com/nnutter/tillit/internal/repository"
)

// FetchCmd returns the command that updates the worktree's remote-tracking
// branches.
func FetchCmd(repo string) *exec.Cmd {
	return gitCmd(repo, "fetch")
}

// RebaseCmd returns the command that rebases the worktree's branch onto its
// upstream and keeps uncommitted changes.
func RebaseCmd(repo string) *exec.Cmd {
	return gitCmd(repo, "rebase", "--autostash")
}

func gitCmd(repo string, args ...string) *exec.Cmd {
	cmd := exec.Command("git", args...)
	cmd.Dir = repo
	cmd.Env = repository.CleanEnv()
	return cmd
}

// MergeRebased reports whether Tillit already fetched and rebased the worktree
// after the pull request numbered number merged.
func MergeRebased(repo string, number int) bool {
	gitDir, err := repository.GitDir(repo)
	if err != nil {
		return false
	}
	data, err := os.ReadFile(mergeRecordPath(gitDir))
	if err != nil {
		return false
	}
	recorded, err := strconv.Atoi(strings.TrimSpace(string(data)))
	if err != nil {
		return false
	}
	return recorded == number
}

// RecordMergeRebase records that Tillit fetched and rebased after number
// merged, so that a restart does not rebase the branch again.
func RecordMergeRebase(repo string, number int) error {
	gitDir, err := repository.GitDir(repo)
	if err != nil {
		return err
	}
	path := mergeRecordPath(gitDir)
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return err
	}
	return os.WriteFile(path, []byte(fmt.Sprintf("%d\n", number)), 0o600)
}

func mergeRecordPath(gitDir string) string {
	return filepath.Join(gitDir, "tillit", "merged-pr")
}

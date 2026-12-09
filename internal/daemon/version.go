package daemon

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
	"sync"

	"github.com/nnutter/tillit/internal/repository"
)

// State describes the worktree daemon and whether scheduling is auto-paused.
type State struct {
	Running         bool
	PID             int
	NeedsRestart    bool
	Rebasing        bool
	PausedOnFailure bool
}

var currentBinaryFingerprint = sync.OnceValue(func() string {
	exe, err := os.Executable()
	if err != nil {
		return ""
	}
	file, err := os.Open(exe)
	if err != nil {
		return ""
	}
	defer func() { _ = file.Close() }()
	sum := sha256.New()
	if _, err := io.Copy(sum, file); err != nil {
		return ""
	}
	return hex.EncodeToString(sum.Sum(nil))
})

func versionFilePath(gitDir string) string {
	return filepath.Join(gitDir, "tillit", "daemon.version")
}

func stageDaemonVersion(gitDir string) string {
	fingerprint := currentBinaryFingerprint()
	if fingerprint == "" {
		return ""
	}
	dir := filepath.Dir(versionFilePath(gitDir))
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return ""
	}
	file, err := os.CreateTemp(dir, "daemon.version.*")
	if err != nil {
		return ""
	}
	path := file.Name()
	if _, err := file.WriteString(fingerprint + "\n"); err != nil {
		_ = file.Close()
		_ = os.Remove(path)
		return ""
	}
	if err := file.Close(); err != nil {
		_ = os.Remove(path)
		return ""
	}
	return path
}

func publishDaemonVersion(stagedPath, gitDir string) {
	if stagedPath == "" {
		return
	}
	if err := os.Rename(stagedPath, versionFilePath(gitDir)); err != nil {
		_ = os.Remove(stagedPath)
	}
}

func removeStagedVersion(stagedPath string) {
	if stagedPath == "" {
		return
	}
	_ = os.Remove(stagedPath)
}

func removeDaemonVersion(gitDir string) {
	_ = os.Remove(versionFilePath(gitDir))
}

func pausedFilePath(gitDir string) string {
	return filepath.Join(gitDir, "tillit", "daemon.paused")
}

func writePausedOnFailure(gitDir string) {
	path := pausedFilePath(gitDir)
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return
	}
	_ = os.WriteFile(path, []byte("validation failed\n"), 0o600)
}

func removePausedOnFailure(gitDir string) {
	_ = os.Remove(pausedFilePath(gitDir))
}

func daemonPausedOnFailure(gitDir string) bool {
	_, err := os.Stat(pausedFilePath(gitDir))
	return err == nil
}

// Status reports the daemon state and whether a rebase prevents scheduling.
func Status(repoPath string) (State, error) {
	gitDir, err := repository.GitDir(repoPath)
	if err != nil {
		return State{}, err
	}
	return StatusAt(gitDir)
}

// StatusAt reports the daemon state for an already-resolved worktree git dir.
func StatusAt(gitDir string) (State, error) {
	running, pid, err := worktreeLockState(gitDir)
	if err != nil {
		return State{}, err
	}
	state := State{Running: running, PID: pid}
	if running {
		state.NeedsRestart = daemonVersionOutOfSync(gitDir)
		state.PausedOnFailure = daemonPausedOnFailure(gitDir)
	}
	state.Rebasing, err = rebaseInProgress(gitDir)
	return state, err
}

func daemonVersionOutOfSync(gitDir string) bool {
	want := currentBinaryFingerprint()
	if want == "" {
		return false
	}
	data, err := os.ReadFile(versionFilePath(gitDir))
	if errors.Is(err, os.ErrNotExist) {
		return true
	}
	if err != nil {
		return false
	}
	return strings.TrimSpace(string(data)) != want
}

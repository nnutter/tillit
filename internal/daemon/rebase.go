package daemon

import (
	"errors"
	"os"
	"path/filepath"
)

func rebaseInProgress(gitDir string) (bool, error) {
	apply, err := gitPathExists(filepath.Join(gitDir, "rebase-apply"))
	if err != nil {
		return false, err
	}
	if apply {
		// Git am shares the apply backend's directory and marks it with applying.
		applying, err := gitPathExists(filepath.Join(gitDir, "rebase-apply", "applying"))
		return !applying, err
	}
	return gitPathExists(filepath.Join(gitDir, "rebase-merge"))
}

func gitPathExists(path string) (bool, error) {
	_, err := os.Stat(path)
	if errors.Is(err, os.ErrNotExist) {
		return false, nil
	}
	return err == nil, err
}

func rebaseBlocksChecks(gitDir string) bool {
	rebasing, err := rebaseInProgress(gitDir)
	if err != nil {
		return true
	}
	return rebasing
}

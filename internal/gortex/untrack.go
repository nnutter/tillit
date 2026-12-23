package gortex

import (
	"context"
	"errors"
	"os/exec"
	"time"

	"github.com/nnutter/tillit/internal/repository"
)

// Untrack stops Gortex from tracking the paths that Ensure tracked for repo.
func Untrack(ctx context.Context, repo string) error {
	gitDir, err := repository.GitDir(repo)
	if err != nil {
		return err
	}
	root, err := repository.WorktreeRoot(gitDir)
	if err != nil {
		return err
	}
	canonRoot := canonicalPath(root)
	targets := takeManagedTargets(canonRoot)
	clearEnsureState(canonRoot)
	invalidateCache(canonRoot)
	if len(targets) == 0 {
		return nil
	}
	if _, err := exec.LookPath("gortex"); err != nil {
		return nil
	}
	var errs []error
	for _, target := range targets {
		if err := untrackPathWithRetry(ctx, canonRoot, target); err != nil {
			errs = append(errs, err)
		}
	}
	return errors.Join(errs...)
}

func untrackPathWithRetry(ctx context.Context, root, target string) error {
	deadline := time.Now().Add(daemonReadyTimeout)
	for {
		err := untrackPath(ctx, root, target)
		if err == nil {
			return nil
		}
		if !isRetryableDaemonError(err) {
			return err
		}
		if !time.Now().Before(deadline) {
			return err
		}
		if waitErr := waitRetryInterval(ctx); waitErr != nil {
			return waitErr
		}
	}
}

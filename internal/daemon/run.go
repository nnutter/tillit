package daemon

import (
	"context"
	"log/slog"
	"time"

	"github.com/nnutter/tillit/internal/repository"
	"github.com/nnutter/tillit/internal/validator"
	"github.com/nnutter/tillit/internal/verifier"
)

const pollInterval = 200 * time.Millisecond

// Run owns the tillit worktree lock and polls queued requests until cancelled.
// Only one daemon may hold the lock for a worktree at a time.
func Run(ctx context.Context, repoPath string) error {
	return runReady(ctx, repoPath, nil)
}

func runReady(ctx context.Context, repoPath string, ready func()) error {
	lock, gitDir, err := acquireWorktreeLock(repoPath)
	if err != nil {
		return err
	}
	defer releaseWorktreeLock(lock, gitDir)
	slog.InfoContext(ctx, "Daemon started", "repo", repoPath)
	defer slog.Info("Daemon stopped", "repo", repoPath)

	if ready != nil {
		ready()
	}
	pollLoop(ctx, nil, func() {
		runWorktreeChecks(ctx, repoPath, gitDir, nil, defaultValidate)
	})
	return nil
}

func pollLoop(ctx context.Context, wake <-chan struct{}, step func()) {
	timer := time.NewTimer(pollInterval)
	defer timer.Stop()
	for {
		step()
		// Leave an idle interval even when validation took longer than a poll.
		timer.Reset(pollInterval)
		select {
		case <-ctx.Done():
			return
		case <-wake:
			if !timer.Stop() {
				select {
				case <-timer.C:
				default:
				}
			}
		case <-timer.C:
		}
	}
}

func runWorktreeChecks(ctx context.Context, repoPath, gitDir string, paused func() bool, validate func(context.Context, string)) {
	if paused != nil {
		if paused() {
			return
		}
	}
	if rebaseBlocksChecks(gitDir) {
		return
	}
	// Status reports snapshot errors; a missing boundary must not stop polling.
	lock, err := repository.AcquireWriter(repoPath)
	if err != nil {
		return
	}
	defer repository.ReleaseWriter(lock)
	_, _ = verifier.VerifyBranch(ctx, repoPath)
	if paused != nil {
		if paused() {
			return
		}
	}
	if !rebaseBlocksChecks(gitDir) {
		validate(ctx, repoPath)
	}
}

func defaultValidate(ctx context.Context, repoPath string) {
	_, _ = validator.ValidateBranch(ctx, repoPath)
}

package daemon

import (
	"context"
	"log/slog"
	"time"

	"github.com/nnutter/tillit/internal/repository"
	"github.com/nnutter/tillit/internal/validator"
	"github.com/nnutter/tillit/internal/verifier"
)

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
	return poll(ctx, repoPath, gitDir)
}

func poll(ctx context.Context, repoPath, gitDir string) error {
	timer := time.NewTimer(200 * time.Millisecond)
	defer timer.Stop()
	for {
		runChecks(ctx, repoPath, gitDir)
		// Leave an idle interval even when validation took longer than a poll.
		timer.Reset(200 * time.Millisecond)
		select {
		case <-ctx.Done():
			return nil
		case <-timer.C:
		}
	}
}

func runChecks(ctx context.Context, repoPath, gitDir string) {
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
	if !rebaseBlocksChecks(gitDir) {
		_, _ = validator.ValidateBranch(ctx, repoPath)
	}
}

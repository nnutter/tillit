package daemon

import (
	"context"
	"log/slog"
	"sync"
	"time"

	"github.com/nnutter/tillit/internal/config"
	"github.com/nnutter/tillit/internal/repository"
	"github.com/nnutter/tillit/internal/statedb"
	"github.com/nnutter/tillit/internal/validator"
	"github.com/nnutter/tillit/internal/verifier"
)

const (
	pollInterval    = 200 * time.Millisecond
	maxErrorBackoff = 2 * time.Second
)

type validateFunc func(context.Context, string) (validator.BranchResult, error)

type worktreeStamp struct {
	git    string
	db     string
	config string
}

type pollState struct {
	settled         bool
	pausedOnFailure bool
	targetRef       string
	settledStamp    worktreeStamp
	pausedStamp     worktreeStamp
	errorStamp      worktreeStamp
	errorBackoff    time.Duration
	nextAttempt     time.Time
}

func (s *pollState) clearBackoff() {
	s.errorBackoff = 0
	s.nextAttempt = time.Time{}
	s.errorStamp = worktreeStamp{}
}

func (s *pollState) clearPausedOnFailure(gitDir string) {
	if s.pausedOnFailure {
		removePausedOnFailure(gitDir)
	}
	s.pausedOnFailure = false
	s.pausedStamp = worktreeStamp{}
}

func (s *pollState) clearSettled() {
	s.settled = false
	s.targetRef = ""
	s.settledStamp = worktreeStamp{}
}

func (s *pollState) markPausedOnFailure(gitDir string) {
	if !s.pausedOnFailure {
		writePausedOnFailure(gitDir)
	}
	s.pausedOnFailure = true
	s.pausedStamp, _ = readWorktreeStamp(gitDir, "")
}

func (s *pollState) markSettled(targetRef string, stamp worktreeStamp) {
	s.clearBackoff()
	s.settled = true
	s.targetRef = targetRef
	s.settledStamp = stamp
}

func (s *pollState) recordError(gitDir string) {
	s.clearSettled()
	if s.errorBackoff <= 0 {
		s.errorBackoff = pollInterval
	} else {
		s.errorBackoff = min(s.errorBackoff*2, maxErrorBackoff)
	}
	s.nextAttempt = time.Now().Add(s.errorBackoff)
	s.errorStamp, _ = readWorktreeStamp(gitDir, "")
}

func (s *pollState) refreshPausedOnFailure(gitDir string) {
	if !s.pausedOnFailure {
		return
	}
	current, ok := readWorktreeStamp(gitDir, "")
	if !ok {
		s.clearPausedOnFailure(gitDir)
		return
	}
	if current != s.pausedStamp {
		s.clearPausedOnFailure(gitDir)
	}
}

func (s *pollState) runChecks(ctx context.Context, repoPath, gitDir string, paused func() bool, validate validateFunc) {
	if isPaused(paused) {
		return
	}
	if rebaseBlocksChecks(gitDir) {
		s.clearSettled()
		s.clearBackoff()
		s.clearPausedOnFailure(gitDir)
		return
	}
	if s.shouldSkip(gitDir) {
		return
	}
	s.refreshPausedOnFailure(gitDir)
	// Status reports snapshot errors; a missing boundary must not stop polling.
	lock, err := repository.AcquireWriter(repoPath)
	if err != nil {
		return
	}
	defer repository.ReleaseWriter(lock)
	beforeStamp, beforeOK := readWorktreeStamp(gitDir, "")
	verRes, verErr := verifier.VerifyBranch(ctx, repoPath)
	if isPaused(paused) {
		s.clearBackoff()
		return
	}
	if rebaseBlocksChecks(gitDir) {
		s.clearSettled()
		s.clearBackoff()
		s.clearPausedOnFailure(gitDir)
		return
	}
	valRes, valErr := validate(ctx, repoPath)
	if isPaused(paused) {
		s.clearBackoff()
		return
	}
	s.updateAfterChecks(gitDir, beforeStamp, beforeOK, verRes, verErr, valRes, valErr)
}

func (s *pollState) shouldSkip(gitDir string) bool {
	if s.settled {
		current, ok := readWorktreeStamp(gitDir, s.targetRef)
		if ok {
			if current == s.settledStamp {
				return true
			}
		}
		s.clearSettled()
		return false
	}
	if s.nextAttempt.IsZero() {
		return false
	}
	current, ok := readWorktreeStamp(gitDir, "")
	if ok {
		if current != s.errorStamp {
			s.clearBackoff()
			return false
		}
	}
	return time.Now().Before(s.nextAttempt)
}

func (s *pollState) trySettle(gitDir string, beforeStamp worktreeStamp, beforeOK bool, targetRef string) {
	if beforeOK {
		afterLoose, afterLooseOK := readWorktreeStamp(gitDir, "")
		if afterLooseOK {
			if afterLoose == beforeStamp {
				if afterFull, ok := readWorktreeStamp(gitDir, targetRef); ok {
					s.markSettled(targetRef, afterFull)
					return
				}
			}
		}
	}
	s.clearBackoff()
}

func (s *pollState) updateAfterChecks(gitDir string, beforeStamp worktreeStamp, beforeOK bool, verRes verifier.BranchResult, verErr error, valRes validator.BranchResult, valErr error) {
	if verErr != nil {
		s.clearPausedOnFailure(gitDir)
		s.recordError(gitDir)
		return
	}
	if valErr != nil {
		s.clearPausedOnFailure(gitDir)
		s.recordError(gitDir)
		return
	}
	if valRes.StoppedOnFailure() {
		s.markPausedOnFailure(gitDir)
	} else {
		s.clearPausedOnFailure(gitDir)
	}
	if isAllSettled(verRes, valRes) {
		s.trySettle(gitDir, beforeStamp, beforeOK, valRes.Snapshot.Target)
		return
	}
	s.recordError(gitDir)
}

// Options configures daemon validation behavior.
type Options struct {
	// Eager continues validating pending commits after a failure occurs.
	Eager bool
}

// Run owns the tillit worktree lock and polls queued requests until cancelled.
// Only one daemon may hold the lock for a worktree at a time.
func Run(ctx context.Context, repoPath string) error {
	return RunWithOptions(ctx, repoPath, Options{})
}

// RunWithOptions owns the tillit worktree lock and polls queued requests until
// cancelled using opts.
func RunWithOptions(ctx context.Context, repoPath string, opts Options) error {
	return runReady(ctx, repoPath, opts, nil)
}

func runReady(ctx context.Context, repoPath string, opts Options, ready func()) error {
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
	var gortexWG sync.WaitGroup
	var gortexSync gortexSync
	gortexSync.trigger(ctx, &gortexWG, repoPath, gitDir)
	defer func() {
		gortexWG.Wait()
		untrackGortex(repoPath)
	}()
	var state pollState
	validate := func(ctx context.Context, path string) (validator.BranchResult, error) {
		return validator.ValidateBranchWithOptions(ctx, path, validator.ValidateOptions{Eager: opts.Eager})
	}
	pollLoop(ctx, nil, func() {
		gortexSync.trigger(ctx, &gortexWG, repoPath, gitDir)
		state.runChecks(ctx, repoPath, gitDir, nil, validate)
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

func isPaused(paused func() bool) bool {
	if paused == nil {
		return false
	}
	return paused()
}

func isAllSettled(verRes verifier.BranchResult, valRes validator.BranchResult) bool {
	if !verRes.Settled() {
		return false
	}
	return valRes.Settled()
}

func readWorktreeStamp(gitDir, targetRef string) (worktreeStamp, bool) {
	gitStamp, ok := repository.WorktreeStamp(gitDir, targetRef)
	if !ok {
		return worktreeStamp{}, false
	}
	dbStamp, ok := statedb.Stamp(gitDir)
	if !ok {
		return worktreeStamp{}, false
	}
	cfgStamp, ok := config.ExternalStamp(gitDir)
	if !ok {
		return worktreeStamp{}, false
	}
	return worktreeStamp{git: gitStamp, db: dbStamp, config: cfgStamp}, true
}

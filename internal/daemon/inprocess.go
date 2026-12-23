package daemon

import (
	"context"
	"io"
	"os"
	"sync"
	"sync/atomic"

	"github.com/nnutter/tillit/internal/daemonlog"
	"github.com/nnutter/tillit/internal/validator"
)

// Controller owns an in-process daemon loop for a worktree.
type Controller struct {
	repoPath  string
	eager     bool
	lock      *os.File
	gitDir    string
	log       io.WriteCloser
	cancel    context.CancelFunc
	paused    atomic.Bool
	wake      chan struct{}
	gortex    gortexSync
	mu        sync.Mutex
	valCancel context.CancelFunc
	wg        sync.WaitGroup
	closeOnce sync.Once
}

// Close cancels the daemon loop, waits for any active validation to stop,
// releases the worktree lock, and closes the log file.
func (c *Controller) Close() {
	c.closeOnce.Do(func() {
		c.cancel()
		c.wg.Wait()
		untrackGortex(c.repoPath)
		releaseWorktreeLock(c.lock, c.gitDir)
		_ = c.log.Close()
	})
}

// LogWriter returns the daemon log writer used for background output.
func (c *Controller) LogWriter() io.Writer {
	return c.log
}

// Paused reports whether scheduling new validation runs is paused.
func (c *Controller) Paused() bool {
	return c.paused.Load()
}

// SetPaused pauses or resumes scheduling new validation runs.
func (c *Controller) SetPaused(paused bool) {
	c.paused.Store(paused)
	if !paused {
		select {
		case c.wake <- struct{}{}:
		default:
		}
	}
}

// StopValidation cancels the currently running validation and pauses scheduling
// so it does not immediately restart. It returns true if a validation was active.
func (c *Controller) StopValidation() bool {
	c.mu.Lock()
	cancel := c.valCancel
	if cancel == nil {
		c.mu.Unlock()
		return false
	}
	c.paused.Store(true)
	c.mu.Unlock()
	cancel()
	return true
}

// TogglePause flips the paused state and returns the new value.
func (c *Controller) TogglePause() bool {
	c.mu.Lock()
	next := !c.paused.Load()
	c.SetPaused(next)
	c.mu.Unlock()
	return next
}

func (c *Controller) poll(ctx context.Context) {
	var state pollState
	pollLoop(ctx, c.wake, func() {
		c.gortex.trigger(ctx, &c.wg, c.repoPath, c.gitDir)
		state.runChecks(ctx, c.repoPath, c.gitDir, c.Paused, c.runValidation)
	})
}

func (c *Controller) runValidation(ctx context.Context, repoPath string) (validator.BranchResult, error) {
	valCtx, valCancel := context.WithCancel(ctx)
	c.mu.Lock()
	c.valCancel = valCancel
	c.mu.Unlock()
	res, err := validator.ValidateBranchWithOptions(valCtx, repoPath, validator.ValidateOptions{Eager: c.eager})
	c.mu.Lock()
	c.valCancel = nil
	c.mu.Unlock()
	valCancel()
	return res, err
}

// StartInProcess acquires the worktree lock and runs the daemon loop in-process.
// Call Close to stop any running validation and release the worktree lock.
func StartInProcess(ctx context.Context, repoPath string) (*Controller, error) {
	return StartInProcessWithOptions(ctx, repoPath, Options{})
}

// StartInProcessWithOptions acquires the worktree lock and runs the daemon loop
// in-process with opts. Call Close to stop any running validation and release
// the worktree lock.
func StartInProcessWithOptions(ctx context.Context, repoPath string, opts Options) (*Controller, error) {
	lock, gitDir, err := acquireWorktreeLock(repoPath)
	if err != nil {
		return nil, err
	}
	log, err := daemonlog.Open(gitDir)
	if err != nil {
		releaseWorktreeLock(lock, gitDir)
		return nil, err
	}
	runCtx, cancel := context.WithCancel(validator.WithOutput(ctx, log))
	c := &Controller{
		repoPath: repoPath,
		eager:    opts.Eager,
		lock:     lock,
		gitDir:   gitDir,
		log:      log,
		cancel:   cancel,
		wake:     make(chan struct{}, 1),
	}
	c.gortex.trigger(runCtx, &c.wg, c.repoPath, c.gitDir)
	c.wg.Go(func() {
		c.poll(runCtx)
	})
	return c, nil
}

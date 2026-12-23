package gortex

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"slices"
	"sync"
	"time"

	"github.com/nnutter/tillit/internal/config"
	"github.com/nnutter/tillit/internal/repository"
)

const (
	daemonReadyTimeout  = 30 * time.Second
	daemonRetryInterval = 200 * time.Millisecond
)

type ensureState struct {
	inFlight    bool
	lastErr     string
	configStamp string
}

var (
	stateMu        sync.Mutex
	ensureStates   = make(map[string]ensureState)
	managedTargets = make(map[string][]string)
)

// Ensure starts the Gortex daemon when needed and ensures the worktree root or
// its configured gortex.track sub-paths are tracked by Gortex.
func Ensure(ctx context.Context, repo string) error {
	gitDir, err := repository.GitDir(repo)
	if err != nil {
		return err
	}
	root, err := repository.WorktreeRoot(gitDir)
	if err != nil {
		return err
	}
	canonRoot := canonicalPath(root)
	cfg, err := config.Load(gitDir)
	if err != nil {
		return err
	}
	if !cfg.Gortex.Enabled {
		clearEnsureState(canonRoot)
		invalidateCache(canonRoot)
		return nil
	}
	cfgStamp, _ := config.Stamp(gitDir)
	markEnsureStarted(canonRoot, cfgStamp)
	err = ensureEnabled(ctx, canonRoot, cfg.Gortex.Track)
	markEnsureFinished(canonRoot, cfgStamp, err)
	invalidateCache(canonRoot)
	return err
}

func ensureEnabled(ctx context.Context, root string, tracks []string) error {
	if _, err := exec.LookPath("gortex"); err != nil {
		return errors.New("gortex is not installed")
	}
	status, err := ensureDaemonRunning(ctx, root)
	if err != nil {
		return err
	}
	tracked := indexTrackedRepos(status.TrackedRepos)
	targets := resolveTargets(root, tracks)
	return ensureTargetsTracked(ctx, root, targets, tracked)
}

func ensureDaemonRunning(ctx context.Context, root string) (daemonStatusResponse, error) {
	status, err := fetchDaemonStatus(ctx, root)
	if err == nil {
		return status, nil
	}
	var (
		started  bool
		startErr error
	)
	if !isRetryableDaemonError(err) {
		startErr = startDaemon(ctx, root)
		started = true
	}
	return waitForDaemonStatus(ctx, root, started, startErr)
}

func waitForDaemonStatus(ctx context.Context, root string, started bool, startErr error) (daemonStatusResponse, error) {
	deadline := time.Now().Add(daemonReadyTimeout)
	for {
		status, err := fetchDaemonStatus(ctx, root)
		if err == nil {
			return status, nil
		}
		if !shouldRetryDaemonStatus(err, started, startErr, deadline) {
			return daemonStatusResponse{}, selectDaemonError(err, startErr)
		}
		if waitErr := waitRetryInterval(ctx); waitErr != nil {
			return daemonStatusResponse{}, waitErr
		}
	}
}

func selectDaemonError(err, startErr error) error {
	if startErr == nil {
		return err
	}
	if isRetryableDaemonError(err) {
		return err
	}
	return startErr
}

func shouldRetryDaemonStatus(err error, started bool, startErr error, deadline time.Time) bool {
	if !time.Now().Before(deadline) {
		return false
	}
	if isRetryableDaemonError(err) {
		return true
	}
	if !started {
		return false
	}
	return startErr == nil
}

func waitRetryInterval(ctx context.Context) error {
	timer := time.NewTimer(daemonRetryInterval)
	defer timer.Stop()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-timer.C:
		return nil
	}
}

func indexTrackedRepos(repos []trackedRepoStatus) map[string]trackedRepoStatus {
	byPath := make(map[string]trackedRepoStatus, len(repos))
	for _, repo := range repos {
		byPath[canonicalPath(repo.Path)] = repo
	}
	return byPath
}

func ensureTargetsTracked(ctx context.Context, root string, targets []string, tracked map[string]trackedRepoStatus) error {
	var errs []error
	for _, target := range targets {
		if err := checkTargetDir(target); err != nil {
			errs = append(errs, err)
			continue
		}
		if _, ok := tracked[target]; ok {
			addManagedTarget(root, target)
			continue
		}
		if err := trackPathWithRetry(ctx, root, target); err != nil {
			errs = append(errs, err)
			continue
		}
		addManagedTarget(root, target)
	}
	return errors.Join(errs...)
}

func trackPathWithRetry(ctx context.Context, root, target string) error {
	deadline := time.Now().Add(daemonReadyTimeout)
	name := ""
	for {
		var err error
		if name == "" {
			err = trackPath(ctx, root, target)
			if isTrackPrefixCollisionError(err) {
				// A stale tracked path can keep its derived prefix reserved after
				// its worktree is gone. Use a unique path-derived prefix instead.
				name = fallbackTrackName(target)
				err = trackPathWithName(ctx, root, target, name)
			}
		} else {
			err = trackPathWithName(ctx, root, target, name)
		}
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

func checkTargetDir(target string) error {
	info, err := os.Stat(target)
	if err != nil {
		return fmt.Errorf("gortex track path %s: %w", target, err)
	}
	if !info.IsDir() {
		return fmt.Errorf("gortex track path %s is not a directory", target)
	}
	return nil
}

func markEnsureStarted(root, cfgStamp string) {
	stateMu.Lock()
	ensureStates[root] = ensureState{inFlight: true, configStamp: cfgStamp}
	stateMu.Unlock()
}

func markEnsureFinished(root, cfgStamp string, err error) {
	var lastErr string
	if err != nil {
		lastErr = err.Error()
	}
	stateMu.Lock()
	ensureStates[root] = ensureState{lastErr: lastErr, configStamp: cfgStamp}
	stateMu.Unlock()
}

func clearEnsureState(root string) {
	stateMu.Lock()
	delete(ensureStates, root)
	stateMu.Unlock()
}

func currentEnsureState(root, cfgStamp string) ensureState {
	stateMu.Lock()
	state := ensureStates[root]
	stateMu.Unlock()
	if state.configStamp != cfgStamp {
		return ensureState{}
	}
	return state
}

func addManagedTarget(root, target string) {
	stateMu.Lock()
	if !slices.Contains(managedTargets[root], target) {
		managedTargets[root] = append(managedTargets[root], target)
	}
	stateMu.Unlock()
}

func takeManagedTargets(root string) []string {
	stateMu.Lock()
	targets := managedTargets[root]
	delete(managedTargets, root)
	stateMu.Unlock()
	return slices.Clone(targets)
}

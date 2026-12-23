package gortex

import (
	"context"
	"os/exec"
	"sync"
	"time"

	"github.com/nnutter/tillit/internal/config"
	"github.com/nnutter/tillit/internal/repository"
)

const (
	maxAge        = 2 * time.Second
	lookupTimeout = 3 * time.Second
)

type cacheEntry struct {
	configStamp string
	fetchedAt   time.Time
	status      Status
}

var (
	cacheMu sync.Mutex
	cache   = make(map[string]cacheEntry)
)

// Lookup observes Gortex indexing status for repo without starting the daemon
// or mutating tracked paths.
func Lookup(ctx context.Context, repo string) Status {
	gitDir, err := repository.GitDir(repo)
	if err != nil {
		return Status{}
	}
	root, err := repository.WorktreeRoot(gitDir)
	if err != nil {
		return Status{}
	}
	cfg, err := config.Load(gitDir)
	if err != nil {
		return Status{}
	}
	if !cfg.Gortex.Enabled {
		return Status{}
	}
	canonRoot := canonicalPath(root)
	targets := resolveTargets(canonRoot, cfg.Gortex.Track)
	cfgStamp, _ := config.Stamp(gitDir)
	state := currentEnsureState(canonRoot, cfgStamp)
	if state.inFlight {
		return Status{Enabled: true, State: StateStarting, Total: len(targets)}
	}
	if cached, ok := loadCache(canonRoot, cfgStamp); ok {
		return cached
	}
	status := lookupLive(ctx, canonRoot, targets, state)
	if status.State != StateStarting {
		storeCache(canonRoot, cfgStamp, status)
	}
	return status
}

func lookupLive(ctx context.Context, root string, targets []string, state ensureState) Status {
	if _, err := exec.LookPath("gortex"); err != nil {
		return Status{Enabled: true, State: StateUnavailable, Total: len(targets), Detail: "gortex is not installed"}
	}
	probeCtx, cancel := withLookupTimeout(ctx)
	defer cancel()
	daemonStatus, err := fetchDaemonStatus(probeCtx, root)
	if err != nil {
		if isRetryableDaemonError(err) {
			return Status{Enabled: true, State: StateStarting, Total: len(targets)}
		}
		if state.lastErr != "" {
			return Status{Enabled: true, State: StateUnavailable, Total: len(targets), Detail: state.lastErr}
		}
		return Status{Enabled: true, State: StateStopped, Total: len(targets)}
	}
	return evaluateTargets(probeCtx, root, targets, daemonStatus, state)
}

func withLookupTimeout(ctx context.Context) (context.Context, context.CancelFunc) {
	if _, hasDeadline := ctx.Deadline(); hasDeadline {
		return ctx, func() {}
	}
	return context.WithTimeout(ctx, lookupTimeout)
}

type targetOutcome struct {
	state    State
	degraded bool
	progress int
	detail   string
}

type targetCounts struct {
	ready     int
	indexing  int
	starting  int
	untracked int
	missing   int
	degraded  bool
	progress  int
	detail    string
}

func (c *targetCounts) add(outcome targetOutcome) {
	switch outcome.state {
	case StateIndexed:
		c.ready++
		if outcome.degraded {
			c.degraded = true
		}
	case StateIndexing:
		c.indexing++
		if outcome.progress > c.progress {
			c.progress = outcome.progress
		}
	case StateStarting:
		c.starting++
	case StateUnavailable:
		c.missing++
		if c.detail == "" {
			c.detail = outcome.detail
		}
	default:
		c.untracked++
	}
}

func evaluateTargets(ctx context.Context, root string, targets []string, daemonStatus daemonStatusResponse, state ensureState) Status {
	tracked := indexTrackedRepos(daemonStatus.TrackedRepos)
	var counts targetCounts
	for _, target := range targets {
		outcome := evaluateTarget(ctx, root, target, tracked, daemonStatus)
		counts.add(outcome)
	}
	return aggregateStatus(len(targets), counts, state)
}

func evaluateTarget(ctx context.Context, root, target string, tracked map[string]trackedRepoStatus, daemonStatus daemonStatusResponse) targetOutcome {
	if err := checkTargetDir(target); err != nil {
		return targetOutcome{state: StateUnavailable, detail: err.Error()}
	}
	if repo, ok := tracked[target]; ok {
		return evaluateTrackedRepo(repo, daemonStatus.Ready)
	}
	return evaluateViewFallback(ctx, root, target, daemonStatus.Ready)
}

func evaluateTrackedRepo(repo trackedRepoStatus, daemonReady bool) targetOutcome {
	if repo.Missing {
		return targetOutcome{state: StateUnavailable, detail: "tracked path missing: " + repo.Path}
	}
	if repo.Rebuilding {
		return targetOutcome{state: StateIndexing, progress: repo.RebuildPercent}
	}
	if repo.Loading || isUnreadyTrackedRepo(repo, daemonReady) {
		return targetOutcome{state: StateIndexing}
	}
	return targetOutcome{
		state:    StateIndexed,
		degraded: isRepoDegraded(repo),
	}
}

func isUnreadyTrackedRepo(repo trackedRepoStatus, daemonReady bool) bool {
	if repo.Unloaded {
		return true
	}
	if !daemonReady {
		return true
	}
	return isNeverIndexed(repo)
}

func isNeverIndexed(repo trackedRepoStatus) bool {
	if repo.LastIndex != 0 {
		return false
	}
	if repo.Files != 0 {
		return false
	}
	return repo.Nodes == 0
}

func isRepoDegraded(repo trackedRepoStatus) bool {
	if repo.IndexDegraded {
		return true
	}
	if repo.FailedFiles > 0 {
		return true
	}
	return repo.IndexHealthError != ""
}

func evaluateViewFallback(ctx context.Context, root, target string, daemonReady bool) targetOutcome {
	view, err := explainView(ctx, root, target)
	if err != nil {
		return targetOutcome{state: StateUntracked}
	}
	if !view.Matched {
		return targetOutcome{state: StateUntracked}
	}
	if !daemonReady {
		return targetOutcome{state: StateIndexing}
	}
	if isViewReady(view) {
		return targetOutcome{state: StateIndexed}
	}
	return targetOutcome{state: StateIndexing}
}

func isViewReady(view viewBindingResponse) bool {
	if view.Route != nil {
		return view.Route.Ready
	}
	if view.EffectiveMode != "dedicated" {
		return false
	}
	return view.CheckoutState == "checkout_ready"
}

func hasPendingEnsureError(state ensureState, counts targetCounts, total int) bool {
	if state.lastErr == "" {
		return false
	}
	return counts.ready < total
}

func aggregateStatus(total int, counts targetCounts, state ensureState) Status {
	switch {
	case counts.missing > 0:
		return Status{
			Enabled: true,
			State:   StateUnavailable,
			Ready:   counts.ready,
			Total:   total,
			Detail:  counts.detail,
		}
	case hasPendingEnsureError(state, counts, total):
		return Status{
			Enabled: true,
			State:   StateUnavailable,
			Ready:   counts.ready,
			Total:   total,
			Detail:  state.lastErr,
		}
	case counts.ready == total:
		return Status{
			Enabled:  true,
			State:    StateIndexed,
			Indexed:  true,
			Ready:    counts.ready,
			Total:    total,
			Degraded: counts.degraded,
		}
	case counts.indexing > 0:
		return Status{
			Enabled:  true,
			State:    StateIndexing,
			Ready:    counts.ready,
			Total:    total,
			Progress: counts.progress,
		}
	case counts.starting > 0:
		return Status{
			Enabled: true,
			State:   StateStarting,
			Ready:   counts.ready,
			Total:   total,
		}
	default:
		return Status{
			Enabled: true,
			State:   StateUntracked,
			Ready:   counts.ready,
			Total:   total,
		}
	}
}

func loadCache(root, cfgStamp string) (Status, bool) {
	cacheMu.Lock()
	entry, ok := cache[root]
	cacheMu.Unlock()
	if !ok {
		return Status{}, false
	}
	if entry.configStamp != cfgStamp {
		return Status{}, false
	}
	if time.Since(entry.fetchedAt) >= maxAge {
		return Status{}, false
	}
	return entry.status, true
}

func storeCache(root, cfgStamp string, status Status) {
	cacheMu.Lock()
	cache[root] = cacheEntry{configStamp: cfgStamp, fetchedAt: time.Now(), status: status}
	cacheMu.Unlock()
}

func invalidateCache(root string) {
	cacheMu.Lock()
	delete(cache, root)
	cacheMu.Unlock()
}

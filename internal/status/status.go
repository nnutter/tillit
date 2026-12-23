// Package status collects branch validation, verification, and daemon status.
package status

import (
	"context"
	"fmt"
	"maps"
	"slices"
	"strings"
	"sync"

	"github.com/nnutter/commitstack"

	"github.com/nnutter/tillit/internal/config"
	"github.com/nnutter/tillit/internal/daemon"
	"github.com/nnutter/tillit/internal/gortex"
	"github.com/nnutter/tillit/internal/pullrequest"
	"github.com/nnutter/tillit/internal/repository"
	"github.com/nnutter/tillit/internal/statedb"
	"github.com/nnutter/tillit/internal/validator"
	"github.com/nnutter/tillit/internal/verifier"
)

const maxStatusCache = 64

type statusStamp struct {
	daemon daemon.State
	git    string
	db     string
	config string
}

type statusCacheEntry struct {
	targetRef string
	stamp     statusStamp
	snapshot  Snapshot
}

var (
	statusMu    sync.Mutex
	statusCache = make(map[string]statusCacheEntry)
)

// Snapshot holds the collected config, daemon, validation, verification,
// trigger, gortex, and pull request status.
type Snapshot struct {
	Config       config.Config
	Daemon       daemon.State
	Branch       validator.BranchResult
	Verification verifier.BranchResult
	Triggers     string
	TriggerList  []config.Trigger
	// Gortex is observed on every call, including calls that reuse the cached
	// branch status, because indexing progresses without a local Git change.
	Gortex gortex.Status
	// PullRequest is observed on every call, including calls that reuse the
	// cached branch status, because GitHub changes without a local Git change.
	PullRequest pullrequest.Status
}

// Collect gathers daemon, validation, verification, trigger, gortex, and pull
// request status for repo.
func Collect(ctx context.Context, repo string) (Snapshot, error) {
	snap, err := collectBranch(ctx, repo)
	snap.Gortex = gortex.Lookup(ctx, repo)
	snap.PullRequest = pullrequest.Lookup(ctx, pullrequest.Query{
		Repo:   repo,
		Branch: snap.Branch.Snapshot.Branch,
		Head:   snap.Branch.Snapshot.Head,
	})
	return snap, err
}

func collectBranch(ctx context.Context, repo string) (Snapshot, error) {
	gitDir, err := repository.GitDir(repo)
	if err != nil {
		return Snapshot{}, fmt.Errorf("report daemon: %w", err)
	}
	daemonState, err := daemon.StatusAt(gitDir)
	if err != nil {
		return Snapshot{}, fmt.Errorf("report daemon: %w", err)
	}
	if daemonState.Rebasing {
		return Snapshot{Daemon: daemonState}, nil
	}
	if cached, ok := cachedStatusSnapshot(gitDir, daemonState); ok {
		return cached, nil
	}
	before, beforeOK := readStatusStamp(gitDir, daemonState, "")
	branch, err := validator.ReportBranch(ctx, repo)
	if err != nil {
		return Snapshot{Daemon: daemonState}, err
	}
	NormalizeValidationRunning(&branch, daemonState.Running)
	verification, err := verifier.ReportSnapshot(ctx, repo, gitDir, branch)
	if err != nil {
		return Snapshot{Daemon: daemonState, Branch: branch}, fmt.Errorf("report verification: %w", err)
	}
	cfg, triggers, triggerList := validationConfigAt(gitDir)
	snap := Snapshot{
		Config:       cfg,
		Daemon:       daemonState,
		Branch:       branch,
		Verification: verification,
		Triggers:     triggers,
		TriggerList:  triggerList,
	}
	maybeStoreStatusSnapshot(gitDir, daemonState, before, beforeOK, snap)
	return snap, nil
}

// NormalizeValidationRunning maps a stale "running" row to "pending" when
// the daemon is not active. The daemon persists "running" while a validation
// command executes; if it later stops before finishing (crash, SIGTERM), the
// row would otherwise stay "running" forever.
func NormalizeValidationRunning(branch *validator.BranchResult, daemonRunning bool) {
	if daemonRunning {
		return
	}
	for i := range branch.Outcomes {
		if _, ok := branch.Outcomes[i].State.(validator.StateRunning); ok {
			branch.Outcomes[i].State = validator.StatePending{}
		}
		for j := range branch.Outcomes[i].Tiers {
			if _, ok := branch.Outcomes[i].Tiers[j].State.(validator.StateRunning); ok {
				branch.Outcomes[i].Tiers[j].State = validator.StatePending{}
			}
		}
	}
}

// StopExternalDaemon stops a running background daemon for repo if one is active.
func StopExternalDaemon(ctx context.Context, repo string) error {
	running, err := daemon.Running(repo)
	if err != nil {
		return fmt.Errorf("check daemon before stopping: %w", err)
	}
	if !running {
		return nil
	}
	return daemon.Stop(ctx, repo, false)
}

func validationConfigAt(gitDir string) (config.Config, string, []config.Trigger) {
	cfg, err := config.Load(gitDir)
	if err != nil {
		return config.Config{}, "", nil
	}
	values := make([]string, 0, len(cfg.Triggers))
	for _, trigger := range cfg.Triggers {
		values = append(values, string(trigger))
	}
	return cfg, strings.Join(values, ", "), slices.Clone(cfg.Triggers)
}

func cachedStatusSnapshot(gitDir string, daemonState daemon.State) (Snapshot, bool) {
	entry, ok := lookupStatusCache(gitDir)
	if !ok {
		return Snapshot{}, false
	}
	current, ok := readStatusStamp(gitDir, daemonState, entry.targetRef)
	if !ok {
		return Snapshot{}, false
	}
	if current != entry.stamp {
		return Snapshot{}, false
	}
	return cloneStatusSnapshot(entry.snapshot), true
}

func maybeStoreStatusSnapshot(gitDir string, daemonState daemon.State, before statusStamp, beforeOK bool, snap Snapshot) {
	if !beforeOK {
		return
	}
	afterLoose, afterLooseOK := readStatusStamp(gitDir, daemonState, "")
	if !afterLooseOK {
		return
	}
	if afterLoose != before {
		return
	}
	targetRef := snap.Branch.Snapshot.Target
	afterFull, afterFullOK := readStatusStamp(gitDir, daemonState, targetRef)
	if !afterFullOK {
		return
	}
	storeStatusCache(gitDir, statusCacheEntry{
		targetRef: targetRef,
		stamp:     afterFull,
		snapshot:  cloneStatusSnapshot(snap),
	})
}

func readStatusStamp(gitDir string, daemonState daemon.State, targetRef string) (statusStamp, bool) {
	gitStamp, ok := repository.WorktreeStamp(gitDir, targetRef)
	if !ok {
		return statusStamp{}, false
	}
	dbStamp, ok := statedb.Stamp(gitDir)
	if !ok {
		return statusStamp{}, false
	}
	cfgStamp, ok := config.Stamp(gitDir)
	if !ok {
		return statusStamp{}, false
	}
	return statusStamp{daemon: daemonState, git: gitStamp, db: dbStamp, config: cfgStamp}, true
}

func lookupStatusCache(gitDir string) (statusCacheEntry, bool) {
	statusMu.Lock()
	entry, ok := statusCache[gitDir]
	statusMu.Unlock()
	return entry, ok
}

func storeStatusCache(gitDir string, entry statusCacheEntry) {
	// GitHub and Gortex change without a local Git change, so their statuses are
	// observed outside the cache and never stored in it.
	entry.snapshot.Gortex = gortex.Status{}
	entry.snapshot.PullRequest = pullrequest.Status{}
	statusMu.Lock()
	if len(statusCache) >= maxStatusCache {
		clear(statusCache)
	}
	statusCache[gitDir] = entry
	statusMu.Unlock()
}

func cloneStatusSnapshot(snap Snapshot) Snapshot {
	cloned := snap
	cloned.Config = cloneConfig(snap.Config)
	cloned.TriggerList = slices.Clone(snap.TriggerList)
	cloned.Branch.Snapshot = cloneCommitstackSnapshot(snap.Branch.Snapshot)
	cloned.Branch.Outcomes = slices.Clone(snap.Branch.Outcomes)
	cloned.Verification.Snapshot = cloneCommitstackSnapshot(snap.Verification.Snapshot)
	cloned.Verification.Outcomes = slices.Clone(snap.Verification.Outcomes)
	return cloned
}

func cloneConfig(cfg config.Config) config.Config {
	cloned := cfg
	cloned.Command = slices.Clone(cfg.Command)
	cloned.Triggers = slices.Clone(cfg.Triggers)
	cloned.Env = maps.Clone(cfg.Env)
	cloned.Gortex.Track = slices.Clone(cfg.Gortex.Track)
	if cfg.Tiers != nil {
		cloned.Tiers = make(map[config.Tier][]string, len(cfg.Tiers))
		for tier, command := range cfg.Tiers {
			cloned.Tiers[tier] = slices.Clone(command)
		}
	}
	return cloned
}

func cloneCommitstackSnapshot(s commitstack.Snapshot) commitstack.Snapshot {
	cloned := s
	if s.Stacks != nil {
		cloned.Stacks = make([]commitstack.Stack, len(s.Stacks))
		for i, stack := range s.Stacks {
			stack.Commits = slices.Clone(stack.Commits)
			cloned.Stacks[i] = stack
		}
	}
	return cloned
}

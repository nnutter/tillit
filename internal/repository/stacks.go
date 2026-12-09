package repository

import (
	"context"
	"fmt"
	"slices"
	"strings"
	"sync"

	"github.com/nnutter/commitstack"
)

const maxSnapshotCache = 64

type snapshotCacheEntry struct {
	stamp       string
	configStamp string
	snapshot    commitstack.Snapshot
	baseStack   commitstack.Stack
	hasBase     bool
}

var (
	snapshotMu    sync.Mutex
	snapshotCache = make(map[string]snapshotCacheEntry)
)

// SnapshotStacks selects the upstream base commit followed by the commit stacks
// on the current branch between its upstream and its tip. An original commit
// and its fixup!, reword!, and amend! commits form one stack. start must be in
// the user's worktree, not Tillit's checkout.
func SnapshotStacks(ctx context.Context, start string) (commitstack.Snapshot, error) {
	gitDir, gitDirErr := GitDir(start)
	var prev snapshotCacheEntry
	var hasPrev bool
	if gitDirErr == nil {
		if cached, ok := cachedSnapshotFor(gitDir); ok {
			return cached, nil
		}
		prev, hasPrev = lookupSnapshotEntry(gitDir)
	}
	beforeStamp, beforeCfg, beforeOK := captureBeforeSnapshot(gitDir, gitDirErr)
	r := commitstack.New(start, nil)
	snapshot, err := r.Snapshot(ctx)
	if err != nil {
		return commitstack.Snapshot{}, err
	}
	base, hasBase, err := resolveBaseStack(ctx, r, snapshot, prev, hasPrev, beforeCfg, beforeOK)
	if err != nil {
		return commitstack.Snapshot{}, err
	}
	if hasBase {
		snapshot.Stacks = append([]commitstack.Stack{base}, snapshot.Stacks...)
	}
	if gitDirErr == nil {
		maybeStoreSnapshot(gitDir, beforeStamp, beforeCfg, beforeOK, snapshot, base, hasBase)
	}
	return snapshot, nil
}

// CheckSnapshot checks the branch, tip, and upstream boundary without loading
// the commit stacks again.
func CheckSnapshot(ctx context.Context, snapshot commitstack.Snapshot) error {
	if isCachedSnapshotCurrent(snapshot) {
		return nil
	}
	r := commitstack.New(snapshot.Repo, nil)
	view, _, err := r.BranchView(ctx)
	if err != nil {
		return fmt.Errorf("recheck branch snapshot: %w", err)
	}
	head, err := r.Resolve(ctx, "HEAD")
	if err != nil {
		return fmt.Errorf("recheck branch tip: %w", err)
	}
	if view.Branch != snapshot.Branch {
		return fmt.Errorf("branch changed from %s to %s while waiting for validation", snapshot.Branch, view.Branch)
	}
	if view.Target != snapshot.Target {
		return fmt.Errorf("upstream changed from %s to %s while waiting for validation", snapshot.Target, view.Target)
	}
	if head != snapshot.Head {
		return fmt.Errorf("branch tip changed from %s to %s while waiting for validation", snapshot.Head, head)
	}
	base, err := r.Git(ctx, "merge-base", "--all", head, view.Target)
	if err != nil {
		return fmt.Errorf("recheck upstream boundary: %w", err)
	}
	if base != snapshot.Base {
		return fmt.Errorf("upstream boundary changed from %s to %s while waiting for validation", snapshot.Base, base)
	}
	return nil
}

func cachedSnapshotFor(gitDir string) (commitstack.Snapshot, bool) {
	entry, ok := lookupSnapshotEntry(gitDir)
	if !ok {
		return commitstack.Snapshot{}, false
	}
	stamp, ok := WorktreeStamp(gitDir, entry.snapshot.Target)
	if !ok {
		return commitstack.Snapshot{}, false
	}
	if stamp != entry.stamp {
		return commitstack.Snapshot{}, false
	}
	return cloneSnapshot(entry.snapshot), true
}

func isCachedSnapshotCurrent(snapshot commitstack.Snapshot) bool {
	gitDir, err := GitDir(snapshot.Repo)
	if err != nil {
		return false
	}
	entry, ok := lookupSnapshotEntry(gitDir)
	if !ok {
		return false
	}
	if !sameSnapshotBoundary(entry.snapshot, snapshot) {
		return false
	}
	stamp, ok := WorktreeStamp(gitDir, snapshot.Target)
	if !ok {
		return false
	}
	return stamp == entry.stamp
}

func sameSnapshotBoundary(a, b commitstack.Snapshot) bool {
	if a.Branch != b.Branch {
		return false
	}
	if a.Target != b.Target {
		return false
	}
	if a.Head != b.Head {
		return false
	}
	return a.Base == b.Base
}

func captureBeforeSnapshot(gitDir string, gitDirErr error) (string, string, bool) {
	if gitDirErr != nil {
		return "", "", false
	}
	return worktreeStamps(gitDir, "")
}

func resolveBaseStack(ctx context.Context, r commitstack.Repository, snapshot commitstack.Snapshot, prev snapshotCacheEntry, hasPrev bool, beforeCfg string, beforeOK bool) (commitstack.Stack, bool, error) {
	if snapshot.Base == "" {
		return commitstack.Stack{}, false, nil
	}
	if canReuseBaseStack(prev, hasPrev, snapshot.Base, beforeCfg, beforeOK) {
		return cloneStack(prev.baseStack), true, nil
	}
	base, err := baseStack(ctx, r, snapshot)
	if err != nil {
		return commitstack.Stack{}, false, err
	}
	return base, true, nil
}

func canReuseBaseStack(prev snapshotCacheEntry, hasPrev bool, base, cfgStamp string, cfgOK bool) bool {
	if !hasPrev {
		return false
	}
	if !prev.hasBase {
		return false
	}
	if !cfgOK {
		return false
	}
	if prev.configStamp != cfgStamp {
		return false
	}
	return prev.baseStack.Tip == base
}

func maybeStoreSnapshot(gitDir, beforeStamp, beforeCfg string, beforeOK bool, snapshot commitstack.Snapshot, base commitstack.Stack, hasBase bool) {
	if !beforeOK {
		return
	}
	afterLoose, afterCfg, afterLooseOK := worktreeStamps(gitDir, "")
	if !afterLooseOK {
		return
	}
	if afterLoose != beforeStamp {
		return
	}
	if afterCfg != beforeCfg {
		return
	}
	afterFull, _, afterFullOK := worktreeStamps(gitDir, snapshot.Target)
	if !afterFullOK {
		return
	}
	storeSnapshotEntry(gitDir, snapshotCacheEntry{
		stamp:       afterFull,
		configStamp: afterCfg,
		snapshot:    cloneSnapshot(snapshot),
		baseStack:   cloneStack(base),
		hasBase:     hasBase,
	})
}

func lookupSnapshotEntry(gitDir string) (snapshotCacheEntry, bool) {
	snapshotMu.Lock()
	entry, ok := snapshotCache[gitDir]
	snapshotMu.Unlock()
	return entry, ok
}

func storeSnapshotEntry(gitDir string, entry snapshotCacheEntry) {
	snapshotMu.Lock()
	if len(snapshotCache) >= maxSnapshotCache {
		clear(snapshotCache)
	}
	snapshotCache[gitDir] = entry
	snapshotMu.Unlock()
}

func cloneSnapshot(s commitstack.Snapshot) commitstack.Snapshot {
	cloned := s
	if s.Stacks != nil {
		cloned.Stacks = make([]commitstack.Stack, len(s.Stacks))
		for i, stack := range s.Stacks {
			cloned.Stacks[i] = cloneStack(stack)
		}
	}
	return cloned
}

func cloneStack(s commitstack.Stack) commitstack.Stack {
	cloned := s
	cloned.Commits = slices.Clone(s.Commits)
	return cloned
}

func baseStack(ctx context.Context, r commitstack.Repository, snapshot commitstack.Snapshot) (commitstack.Stack, error) {
	out, err := r.GitOutput(ctx, "log", "-1", "--format=%P%x00%s%x00%(trailers:key=Change-Id,valueonly)", snapshot.Base)
	if err != nil {
		return commitstack.Stack{}, fmt.Errorf("read base commit %s: %w", snapshot.Base, err)
	}
	parts := strings.Split(out, "\x00")
	if len(parts) != 3 {
		return commitstack.Stack{}, fmt.Errorf("invalid base commit metadata for %s", snapshot.Base)
	}
	parents := strings.Fields(parts[0])
	stack := commitstack.Stack{
		Repo:     snapshot.Repo,
		Commits:  []string{snapshot.Base},
		Tip:      snapshot.Base,
		Subject:  strings.TrimSpace(parts[1]),
		Key:      snapshot.Base,
		ChangeID: strings.TrimSpace(parts[2]),
	}
	if len(parents) == 1 {
		parent := parents[0]
		patchHash, err := r.PatchHash(ctx, parent, snapshot.Base)
		if err != nil {
			return commitstack.Stack{}, fmt.Errorf("hash base commit %s: %w", snapshot.Base, err)
		}
		stack.Base = parent
		stack.PatchHash = patchHash
	}
	return stack, nil
}

// Package gortex manages the Gortex code-indexing daemon for a worktree and
// reports whether its configured paths are indexed.
package gortex

// State summarizes Gortex indexing readiness for a worktree.
type State string

const (
	// StateDisabled means Gortex integration is disabled.
	StateDisabled State = ""
	// StateStarting means Tillit is starting the Gortex daemon or tracking paths.
	StateStarting State = "starting"
	// StateStopped means the Gortex daemon is not running.
	StateStopped State = "stopped"
	// StateUntracked means the daemon is running but targets are not tracked.
	StateUntracked State = "untracked"
	// StateIndexing means the daemon is warming up or indexing targets.
	StateIndexing State = "indexing"
	// StateIndexed means every configured target path is tracked and indexed.
	StateIndexed State = "indexed"
	// StateUnavailable means Gortex could not be used or queried.
	StateUnavailable State = "unavailable"
)

// Status is what Tillit last observed about Gortex indexing for a worktree.
type Status struct {
	// Enabled reports whether Gortex indexing is enabled for the worktree.
	Enabled bool
	// State is the aggregated indexing state.
	State State
	// Indexed reports whether every configured target path has finished indexing.
	Indexed bool
	// Ready counts target paths that are indexed and ready.
	Ready int
	// Total counts configured target paths.
	Total int
	// Degraded reports whether any indexed target reported file indexing errors.
	Degraded bool
	// Progress reports rebuild progress percentage when available.
	Progress int
	// Detail provides a short reason when unavailable or degraded.
	Detail string
}

// Reportable reports whether Tillit should display Gortex status in summaries.
func (s Status) Reportable() bool {
	return s.Enabled
}

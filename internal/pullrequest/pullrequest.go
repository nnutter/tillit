// Package pullrequest reports the GitHub pull request that proposes a branch.
//
// GitHub is only asked while the branch tip matches what Git last saw on the
// remote, so an unpushed branch costs no API call.
package pullrequest

// State is a pull request's GitHub state.
type State string

const (
	// StateNone means the branch has no pull request that Tillit knows of.
	StateNone State = ""
	// StateOpen means the pull request is open.
	StateOpen State = "OPEN"
	// StateMerged means the pull request is merged.
	StateMerged State = "MERGED"
	// StateClosed means the pull request is closed without a merge.
	StateClosed State = "CLOSED"
)

// Checks summarizes the checks GitHub reports for a pull request.
type Checks string

const (
	// ChecksNone means the pull request has no checks.
	ChecksNone Checks = ""
	// ChecksPassing means every check succeeded.
	ChecksPassing Checks = "passing"
	// ChecksFailing means at least one check failed.
	ChecksFailing Checks = "failing"
	// ChecksPending means at least one check has not finished.
	ChecksPending Checks = "pending"
)

// Status is what Tillit last observed about a branch's pull request.
type Status struct {
	// Number is the pull request number on GitHub.
	Number int
	// URL links to the pull request.
	URL string
	// State is the pull request state.
	State State
	// Draft reports whether the pull request is a draft.
	Draft bool
	// Mergeable is GitHub's verdict: MERGEABLE, CONFLICTING, or UNKNOWN.
	Mergeable string
	// MergeState is GitHub's merge state: CLEAN, BLOCKED, BEHIND, DIRTY,
	// DRAFT, HAS_HOOKS, UNSTABLE, or UNKNOWN.
	MergeState string
	// Review is GitHub's review decision: APPROVED, CHANGES_REQUESTED,
	// REVIEW_REQUIRED, or empty when the repository requires no review.
	Review string
	// Checks summarizes the pull request's checks.
	Checks Checks
	// Base is the branch the pull request merges into.
	Base string
	// InSync reports whether the branch tip matches the remote branch tip.
	InSync bool
	// Unavailable explains why Tillit could not ask GitHub.
	Unavailable string
}

// Ready reports whether GitHub reports the pull request clean to merge and the
// branch tip is the commit the pull request proposes.
func (s Status) Ready() bool {
	if !s.InSync {
		return false
	}
	if !s.open() {
		return false
	}
	if s.Mergeable != "MERGEABLE" {
		return false
	}
	if s.Checks == ChecksFailing {
		return false
	}
	switch s.MergeState {
	case "CLEAN", "HAS_HOOKS":
		return true
	default:
		return false
	}
}

// Reportable reports whether Tillit has pull request information to report.
func (s Status) Reportable() bool {
	if s.Number > 0 {
		return true
	}
	return s.Unavailable != ""
}

// open reports whether a numbered pull request is open and not a draft.
func (s Status) open() bool {
	if s.Number <= 0 {
		return false
	}
	if s.State != StateOpen {
		return false
	}
	return !s.Draft
}

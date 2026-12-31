package status

import (
	"cmp"
	"maps"
	"slices"
	"strings"

	"github.com/nnutter/commitstack"

	"github.com/nnutter/tillit/internal/config"
	"github.com/nnutter/tillit/internal/daemon"
	"github.com/nnutter/tillit/internal/gortex"
	"github.com/nnutter/tillit/internal/pullrequest"
	"github.com/nnutter/tillit/internal/validator"
	"github.com/nnutter/tillit/internal/verifier"
)

const (
	autoPausedLabel = "auto-paused"
	shortHashLen    = 7
)

// Report is the machine-readable status report for a branch snapshot.
type Report struct {
	Version            int           `json:"version"`
	Daemon             string        `json:"daemon"`
	DaemonPID          int           `json:"daemon_pid,omitzero"`
	DaemonNeedsRestart bool          `json:"daemon_needs_restart,omitzero"`
	Branch             string        `json:"branch"`
	Tip                string        `json:"tip"`
	Boundary           string        `json:"boundary"`
	Config             config.Config `json:"config"`
	PullRequest        *PullRequest  `json:"pull_request,omitzero"`
	Summary            Summary       `json:"summary"`
	Commits            []Commit      `json:"commits"`
}

// PullRequest reports the branch's GitHub pull request.
type PullRequest struct {
	Number       int    `json:"number"`
	URL          string `json:"url,omitempty"`
	State        string `json:"state"`
	Draft        bool   `json:"draft,omitzero"`
	Mergeable    string `json:"mergeable,omitempty"`
	MergeState   string `json:"merge_state,omitempty"`
	Review       string `json:"review,omitempty"`
	Checks       string `json:"checks,omitempty"`
	Base         string `json:"base,omitempty"`
	InSync       bool   `json:"in_sync"`
	ReadyToMerge bool   `json:"ready_to_merge,omitzero"`
	Unavailable  string `json:"unavailable,omitempty"`
}

// Summary holds gortex, validation, and verification state counts for a branch.
type Summary struct {
	Gortex       *Gortex        `json:"gortex,omitzero"`
	Validation   map[string]int `json:"validation"`
	Verification map[string]int `json:"verification"`
}

// Gortex reports Gortex indexing status when enabled.
type Gortex struct {
	State    string `json:"state"`
	Indexed  bool   `json:"indexed"`
	Ready    int    `json:"ready,omitzero"`
	Total    int    `json:"total,omitzero"`
	Degraded bool   `json:"degraded,omitzero"`
	Detail   string `json:"detail,omitempty"`
}

// Commit describes one commit stack in a status report.
type Commit struct {
	ID string `json:"id"`
	validator.IdentityStatus
	Base         bool                    `json:"base,omitzero"`
	TestedTip    string                  `json:"tested_tip,omitempty"`
	Hash         string                  `json:"commit"`
	Subject      string                  `json:"subject"`
	Fixups       int                     `json:"fixups,omitzero"`
	Validation   string                  `json:"validation"`
	Error        string                  `json:"error,omitempty"`
	Tiers        []validator.TierOutcome `json:"tiers,omitzero"`
	Verification Verification            `json:"verification"`
}

// Verification describes the verification outcome for one commit stack.
type Verification struct {
	Status string `json:"status"`
	Reason string `json:"reason,omitempty"`
	Error  string `json:"error,omitempty"`
}

// ValidationCounts summarizes validation states across commit stacks.
type ValidationCounts struct {
	Passed  int
	Failed  int
	Pending int
	Running int
	Errors  int
	Skipped int
}

// VerificationCounts summarizes verification states across commit stacks.
type VerificationCounts struct {
	Verified int
	Rejected int
	Bypassed int
	Pending  int
	Errors   int
	Skipped  int
}

// BuildReport converts a collected Snapshot into its machine-readable Report.
func BuildReport(snap Snapshot) Report {
	branch, verification, daemonState := snap.Branch, snap.Verification, snap.Daemon
	validCounts := CountValidation(branch.Outcomes)
	verifyCounts := CountVerification(verification.Outcomes)

	byHash := make(map[string]verifier.BranchOutcome, len(verification.Outcomes))
	for _, out := range verification.Outcomes {
		byHash[out.Hash] = out
	}

	ids := StackIDs(branch.Snapshot.Stacks)
	fixups := StackFixups(branch.Snapshot.Stacks)
	commits := make([]Commit, 0, len(branch.Outcomes))
	for _, item := range branch.Outcomes {
		commits = append(commits, Commit{
			Hash:           item.Hash,
			ID:             IDForTip(ids, item.Hash),
			IdentityStatus: item.Identities,
			Base:           item.Base,
			TestedTip:      item.TestedTip,
			Subject:        item.Subject,
			Fixups:         fixups[item.Hash],
			Validation:     item.State.String(),
			Error:          item.Error,
			Tiers:          item.Tiers,
			Verification:   buildVerification(byHash[item.Hash]),
		})
	}

	return Report{
		Version:            1,
		Daemon:             DaemonLabel(daemonState),
		DaemonPID:          RunningDaemonPID(daemonState),
		DaemonNeedsRestart: daemonState.NeedsRestart,
		Branch:             branch.Snapshot.Branch,
		Tip:                branch.Snapshot.Head,
		Boundary:           branch.Snapshot.Base,
		Config:             snap.Config,
		PullRequest:        buildPullRequest(snap.PullRequest),
		Summary: Summary{
			Gortex: buildGortex(snap.Gortex),
			Validation: map[string]int{
				"passed":  validCounts.Passed,
				"failed":  validCounts.Failed,
				"pending": validCounts.Pending,
				"running": validCounts.Running,
				"error":   validCounts.Errors,
				"skipped": validCounts.Skipped,
			},
			Verification: map[string]int{
				"verified": verifyCounts.Verified,
				"rejected": verifyCounts.Rejected,
				"bypassed": verifyCounts.Bypassed,
				"pending":  verifyCounts.Pending,
				"error":    verifyCounts.Errors,
				"skipped":  verifyCounts.Skipped,
			},
		},
		Commits: commits,
	}
}

// CountValidation tallies validation states across outcomes.
func CountValidation(outcomes []validator.BranchOutcome) ValidationCounts {
	var counts ValidationCounts
	for _, o := range outcomes {
		switch o.State.(type) {
		case validator.StatePassed:
			counts.Passed++
		case validator.StateSkipped:
			counts.Skipped++
		case validator.StateFailed:
			counts.Failed++
		case validator.StateError:
			counts.Errors++
		case validator.StateRunning:
			counts.Running++
		case validator.StatePending, validator.StateRetry, nil:
			counts.Pending++
		}
	}
	return counts
}

// CountVerification tallies verification states across outcomes.
func CountVerification(outcomes []verifier.BranchOutcome) VerificationCounts {
	var counts VerificationCounts
	for _, o := range outcomes {
		if o.Error != "" {
			counts.Errors++
			continue
		}
		if o.Result == nil {
			counts.Pending++
			continue
		}
		switch o.Result.Status {
		case verifier.Verified:
			counts.Verified++
		case verifier.Rejected:
			counts.Rejected++
		case verifier.Bypassed:
			counts.Bypassed++
		case verifier.Skipped:
			counts.Skipped++
		default:
			counts.Pending++
		}
	}
	return counts
}

// DaemonLabel returns the report label for state.
func DaemonLabel(state daemon.State) string {
	if !state.Running {
		return "stopped"
	}
	if state.Rebasing {
		return autoPausedLabel
	}
	if state.PausedOnFailure {
		return autoPausedLabel
	}
	return "running"
}

// RunningDaemonPID returns the PID when state represents a running daemon with
// a positive PID, or 0 otherwise.
func RunningDaemonPID(state daemon.State) int {
	if !state.Running {
		return 0
	}
	if state.PID <= 0 {
		return 0
	}
	return state.PID
}

// PullRequestState labels a pull request state in lower case for prose.
func PullRequestState(pr pullrequest.Status) string {
	if pr.Draft {
		return "draft"
	}
	switch pr.State {
	case pullrequest.StateOpen:
		return "open"
	case pullrequest.StateMerged:
		return "merged"
	case pullrequest.StateClosed:
		return "closed"
	default:
		return ""
	}
}

// CanonicalTriggers returns all validation triggers in display order.
func CanonicalTriggers() []config.Trigger {
	return []config.Trigger{config.TriggerChange, config.TriggerCode, config.TriggerCommits}
}

// VisibleTriggers resolves the ordered validation triggers to display.
func VisibleTriggers(list []config.Trigger, text string) []config.Trigger {
	if list != nil {
		return selectedTriggers(list)
	}
	parsed := parseTriggerText(text)
	if len(parsed) == 0 {
		return CanonicalTriggers()
	}
	return selectedTriggers(parsed)
}

// VisibleTiers returns the sorted validation tiers present in branch outcomes.
func VisibleTiers(branch validator.BranchResult) []config.Tier {
	set := make(map[config.Tier]bool)
	for _, outcome := range branch.Outcomes {
		for _, tier := range outcome.Tiers {
			set[tier.Tier] = true
		}
	}
	return slices.Sorted(maps.Keys(set))
}

// StackIDs maps each stack tip hash to its compact display identifier.
func StackIDs(stacks []commitstack.Stack) map[string]string {
	ids := make(map[string]string, len(stacks))
	for _, stack := range stacks {
		ids[stack.Tip] = shortStackID(stack)
	}
	return ids
}

// StackFixups maps each stack tip hash with fixups to its fixup commit count.
func StackFixups(stacks []commitstack.Stack) map[string]int {
	fixups := make(map[string]int, len(stacks))
	for _, stack := range stacks {
		if n := len(stack.Commits) - 1; n > 0 {
			fixups[stack.Tip] = n
		}
	}
	return fixups
}

// IDForTip looks up tip's display ID, falling back to its short hash.
func IDForTip(ids map[string]string, tip string) string {
	return cmp.Or(ids[tip], shortHash(tip))
}

// StackForHash returns the stack whose tip matches hash.
func StackForHash(stacks []commitstack.Stack, hash string) (commitstack.Stack, bool) {
	for _, stack := range stacks {
		if stack.Tip == hash {
			return stack, true
		}
	}
	return commitstack.Stack{}, false
}

// CanSquashFixups reports whether the branch can safely autosquash fixups.
func CanSquashFixups(branch validator.BranchResult, daemonState daemon.State) bool {
	if daemonState.Rebasing {
		return false
	}
	if len(branch.Outcomes) == 0 {
		return false
	}
	if !HasFixups(branch.Snapshot.Stacks) {
		return false
	}
	for _, outcome := range branch.Outcomes {
		switch outcome.State.(type) {
		case validator.StatePassed, validator.StateSkipped:
		case validator.StateFailed, validator.StateRunning, validator.StatePending, validator.StateRetry, validator.StateError, nil:
			return false
		}
	}
	return true
}

// HasFailedOutcome reports whether any outcome is in the failed state.
func HasFailedOutcome(outcomes []validator.BranchOutcome) bool {
	return slices.ContainsFunc(outcomes, func(outcome validator.BranchOutcome) bool {
		_, failed := outcome.State.(validator.StateFailed)
		return failed
	})
}

// HasFixups reports whether any stack contains fixup commits.
func HasFixups(stacks []commitstack.Stack) bool {
	return slices.ContainsFunc(stacks, func(stack commitstack.Stack) bool {
		return len(stack.Commits) > 1
	})
}

func buildGortex(s gortex.Status) *Gortex {
	if !s.Reportable() {
		return nil
	}
	return new(Gortex{
		State:    string(s.State),
		Indexed:  s.Indexed,
		Ready:    s.Ready,
		Total:    s.Total,
		Degraded: s.Degraded,
		Detail:   s.Detail,
	})
}

func buildPullRequest(pr pullrequest.Status) *PullRequest {
	if !pr.Reportable() {
		return nil
	}
	return new(PullRequest{
		Number:       pr.Number,
		URL:          pr.URL,
		State:        PullRequestState(pr),
		Draft:        pr.Draft,
		Mergeable:    pr.Mergeable,
		MergeState:   pr.MergeState,
		Review:       pr.Review,
		Checks:       string(pr.Checks),
		Base:         pr.Base,
		InSync:       pr.InSync,
		ReadyToMerge: pr.Ready(),
		Unavailable:  pr.Unavailable,
	})
}

func buildVerification(out verifier.BranchOutcome) Verification {
	if out.Error != "" {
		return Verification{Status: "error", Error: out.Error}
	}
	if out.Result == nil {
		return Verification{Status: "pending"}
	}
	return Verification{
		Status: string(out.Result.Status),
		Reason: out.Result.Reason,
	}
}

func selectedTriggers(enabled []config.Trigger) []config.Trigger {
	selected := make([]config.Trigger, 0, len(enabled))
	for _, trigger := range CanonicalTriggers() {
		if slices.Contains(enabled, trigger) {
			selected = append(selected, trigger)
		}
	}
	return selected
}

func parseTriggerText(text string) []config.Trigger {
	var triggers []config.Trigger
	for part := range strings.SplitSeq(text, ",") {
		trigger := config.Trigger(strings.TrimSpace(part))
		switch trigger {
		case config.TriggerChange, config.TriggerCode, config.TriggerCommits:
			triggers = append(triggers, trigger)
		}
	}
	return triggers
}

func shortStackID(stack commitstack.Stack) string {
	if hash, ok := strings.CutPrefix(stack.ChangeID, "I"); ok {
		return "I" + shortHash(hash)
	}
	if version, hash, ok := strings.Cut(stack.PatchHash, ":"); ok {
		return version + ":" + shortHash(hash)
	}
	if first, last, ok := strings.Cut(stack.Key, ".."); ok {
		return shortHash(first) + ".." + shortHash(last)
	}
	return shortHash(stack.Key)
}

func shortHash(hash string) string {
	if len(hash) <= shortHashLen {
		return hash
	}
	return hash[:shortHashLen]
}

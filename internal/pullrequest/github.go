package pullrequest

// ghPullRequest is the subset of `gh pr list --json` output Tillit reads.
type ghPullRequest struct {
	Number            int       `json:"number"`
	URL               string    `json:"url"`
	State             string    `json:"state"`
	IsDraft           bool      `json:"isDraft"`
	Mergeable         string    `json:"mergeable"`
	MergeStateStatus  string    `json:"mergeStateStatus"`
	ReviewDecision    string    `json:"reviewDecision"`
	BaseRefName       string    `json:"baseRefName"`
	StatusCheckRollup []ghCheck `json:"statusCheckRollup"`
}

// ghCheck is one entry of a status check rollup, which mixes check runs with
// older commit statuses.
type ghCheck struct {
	TypeName   string `json:"__typename"`
	Status     string `json:"status"`
	Conclusion string `json:"conclusion"`
	State      string `json:"state"`
}

func (check ghCheck) checkRunOutcome() checkOutcome {
	switch check.Status {
	case "COMPLETED":
	default:
		return checkOutcomePending
	}
	switch check.Conclusion {
	case "SUCCESS", "NEUTRAL", "SKIPPED":
		return checkOutcomePassed
	case "FAILURE", "TIMED_OUT", "CANCELLED", "ACTION_REQUIRED", "STARTUP_FAILURE":
		return checkOutcomeFailed
	default:
		return checkOutcomePending
	}
}

func (check ghCheck) outcome() checkOutcome {
	if check.TypeName == "StatusContext" {
		return check.statusContextOutcome()
	}
	return check.checkRunOutcome()
}

func (check ghCheck) statusContextOutcome() checkOutcome {
	switch check.State {
	case "SUCCESS":
		return checkOutcomePassed
	case "FAILURE", "ERROR":
		return checkOutcomeFailed
	case "PENDING", "EXPECTED":
		return checkOutcomePending
	default:
		return checkOutcomeNone
	}
}

func (pr ghPullRequest) status() Status {
	return Status{
		Number:     pr.Number,
		URL:        pr.URL,
		State:      State(pr.State),
		Draft:      pr.IsDraft,
		Mergeable:  pr.Mergeable,
		MergeState: pr.MergeStateStatus,
		Review:     pr.ReviewDecision,
		Checks:     checksFrom(pr.StatusCheckRollup),
		Base:       pr.BaseRefName,
	}
}

// checksFrom summarizes a rollup. A failure outranks a pending check because a
// failing check keeps a failure visible while other checks finish.
func checksFrom(checks []ghCheck) Checks {
	var present, pending, failed bool
	for _, check := range checks {
		switch check.outcome() {
		case checkOutcomeNone:
		case checkOutcomePending:
			present, pending = true, true
		case checkOutcomeFailed:
			present, failed = true, true
		case checkOutcomePassed:
			present = true
		}
	}
	switch {
	case failed:
		return ChecksFailing
	case pending:
		return ChecksPending
	case present:
		return ChecksPassing
	default:
		return ChecksNone
	}
}

type checkOutcome int

const (
	checkOutcomeNone checkOutcome = iota
	checkOutcomePassed
	checkOutcomePending
	checkOutcomeFailed
)

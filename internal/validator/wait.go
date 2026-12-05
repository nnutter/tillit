package validator

import (
	"context"
	"fmt"
	"time"

	"github.com/nnutter/tillit/internal/repository"
)

const waitPollInterval = 250 * time.Millisecond

// WaitEvidence reports validation when all stacks are passed or skipped, or
// when it observes a failure or error. running reports daemon liveness.
func WaitEvidence(ctx context.Context, repoPath string, running func(string) (bool, error)) (BranchResult, error) {
	snapshot, err := repository.SnapshotStacks(ctx, repoPath)
	if err != nil {
		return BranchResult{}, err
	}
	ticker := time.NewTicker(waitPollInterval)
	defer ticker.Stop()

	for {
		// Sample liveness before reading the database so a daemon that just
		// stopped can still supply a result it committed before exiting.
		active, runningErr := running(snapshot.Repo)
		result, err := reportSnapshot(ctx, snapshot, true, true)
		if err != nil {
			return BranchResult{}, err
		}
		if err := repository.CheckSnapshot(ctx, snapshot); err != nil {
			return BranchResult{}, err
		}
		if validationComplete(result) {
			return result, nil
		}
		if runningErr != nil {
			return BranchResult{}, fmt.Errorf("check daemon status: %w", runningErr)
		}
		if !active {
			return BranchResult{}, fmt.Errorf("validation is unfinished and the Tillit daemon is stopped")
		}
		select {
		case <-ctx.Done():
			return BranchResult{}, context.Cause(ctx)
		case <-ticker.C:
		}
	}
}

func validationComplete(result BranchResult) bool {
	complete := true
	for _, outcome := range result.Outcomes {
		switch outcome.State.(type) {
		case StateFailed, StateError:
			return true
		case StatePending, StateRunning, StateRetry:
			complete = false
		case StatePassed, StateSkipped:
		}
	}
	return complete
}

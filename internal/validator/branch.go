package validator

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	json "encoding/json/v2"
	"fmt"
	"io"

	"github.com/go-git/go-git/v6"
	"github.com/nnutter/commitstack"

	"github.com/nnutter/tillit/internal/config"
	"github.com/nnutter/tillit/internal/repository"
)

type repoType = *git.Repository

// BranchOutcome describes the validation of a commit stack. Hash is the
// stack tip: the commit that contains the stack's original commit and all of
// its attached fixups.
type BranchOutcome struct {
	Hash        string         `json:"commit"`
	Base        bool           `json:"base,omitzero"`
	TestedTip   string         `json:"tested_tip,omitempty"`
	Subject     string         `json:"subject"`
	State       State          `json:"validation"`
	Error       string         `json:"error,omitempty"`
	Identities  IdentityStatus `json:"-"`
	Evidence    *Evidence      `json:"evidence,omitzero"`
	configError bool
}

// Reused reports whether the displayed evidence was collected at another tip.
func (outcome BranchOutcome) Reused() bool {
	if outcome.TestedTip == "" {
		return false
	}
	return outcome.TestedTip != outcome.Hash
}

// BranchResult ties one outcome per stack to the snapshot that selected them.
type BranchResult struct {
	Snapshot commitstack.Snapshot
	Outcomes []BranchOutcome
}

// Settled reports whether every commit stack has reached a terminal state
// (passed, skipped, failed, or a configuration error) with no pending,
// running, retry, or retriable runtime error remaining.
func (r BranchResult) Settled() bool {
	for _, outcome := range r.Outcomes {
		if !isSettledOutcome(outcome) {
			return false
		}
	}
	return true
}

func isSettledOutcome(outcome BranchOutcome) bool {
	switch outcome.State.(type) {
	case StatePassed, StateSkipped, StateFailed:
		return true
	case StateError:
		return outcome.configError
	case StatePending, StateRunning, StateRetry:
		return false
	default:
		return false
	}
}

// ValidateBranch validates a fixed branch snapshot without modifying its commits.
// Callers must serialize it with other operations using the Tillit checkout.
func ValidateBranch(ctx context.Context, repoPath string) (BranchResult, error) {
	snapshot, repo, gitDir, dest, db, err := openValidation(ctx, repoPath)
	if err != nil {
		return BranchResult{}, err
	}
	defer func() { _ = repo.Close() }()
	defer func() { _ = db.Close() }()
	return validateSnapshot(ctx, snapshot, repo, gitDir, dest, db)
}

// ResetValidation schedules a retry at the selected stack tip for any
// completed or errored validation. It returns true if a retry was scheduled.
func ResetValidation(ctx context.Context, repoPath, hash string) (bool, error) {
	snapshot, err := repository.SnapshotStacks(ctx, repoPath)
	if err != nil {
		return false, err
	}
	for _, stack := range snapshot.Stacks {
		if stack.Tip == hash {
			return ResetStackValidation(ctx, repoPath, stack)
		}
	}
	return false, nil
}

// ResetStackValidation schedules a retry for a stack already resolved by the caller.
func ResetStackValidation(ctx context.Context, repoPath string, stack commitstack.Stack) (bool, error) {
	repo, gitDir, err := repository.Open(repoPath)
	if err != nil {
		return false, err
	}
	defer func() { _ = repo.Close() }()
	return resetStackValidation(ctx, repo, gitDir, stack)
}

// SkipStackValidation records a completed skip for the selected stack's inputs.
// Verification honors the same decision through the validation report.
func SkipStackValidation(ctx context.Context, repoPath string, stack commitstack.Stack) error {
	repo, gitDir, err := repository.Open(repoPath)
	if err != nil {
		return err
	}
	defer func() { _ = repo.Close() }()
	validation, err := lookupStackValidation(ctx, validationStore{}, repo, gitDir, stack, false)
	if err != nil {
		return err
	}
	if validation.configErr != nil {
		return validation.configErr
	}
	db, err := openState(ctx, gitDir)
	if err != nil {
		return err
	}
	defer func() { _ = db.Close() }()
	if err := ensureBranchValidation(ctx, db.DB); err != nil {
		return err
	}
	_, err = recordBranchOutcome(ctx, db.DB, validation.commandKey, stack, BranchOutcome{State: StateSkipped{}})
	return err
}

func resetStackValidation(ctx context.Context, repo repoType, gitDir string, stack commitstack.Stack) (bool, error) {
	db, ok, err := openExistingState(ctx, gitDir)
	if err != nil {
		return false, err
	}
	if !ok {
		return false, nil
	}
	defer func() { _ = db.Close() }()
	store, err := readValidationStore(ctx, db.DB, false)
	if err != nil {
		return false, err
	}
	validation, err := lookupStackValidation(ctx, store, repo, gitDir, stack, false)
	if err != nil {
		return false, err
	}
	if validation.configErr != nil {
		return false, validation.configErr
	}
	if !validation.outcome.State.Resettable() {
		return false, nil
	}
	if store.needsMigration() {
		if err := ensureBranchValidation(ctx, db.DB); err != nil {
			return false, err
		}
	}
	return requestValidationRetry(ctx, db.DB, stack, validation.commandKey)
}

func openValidation(ctx context.Context, repoPath string) (commitstack.Snapshot, repoType, string, string, stateDB, error) {
	snapshot, err := repository.SnapshotStacks(ctx, repoPath)
	if err != nil {
		return snapshot, nil, "", "", stateDB{}, err
	}
	repo, gitDir, err := repository.Open(repoPath)
	if err != nil {
		return snapshot, nil, "", "", stateDB{}, err
	}
	dest, err := repository.CheckoutDir(gitDir)
	if err != nil {
		_ = repo.Close()
		return snapshot, nil, "", "", stateDB{}, err
	}
	db, err := openState(ctx, gitDir)
	if err != nil {
		_ = repo.Close()
		return snapshot, nil, "", "", stateDB{}, err
	}
	if err := ensureBranchValidation(ctx, db.DB); err != nil {
		_ = repo.Close()
		_ = db.Close()
		return snapshot, nil, "", "", stateDB{}, err
	}
	return snapshot, repo, gitDir, dest, db, nil
}

func validateSnapshot(ctx context.Context, snapshot commitstack.Snapshot, repo repoType, gitDir, dest string, db stateDB) (BranchResult, error) {
	result := BranchResult{Snapshot: snapshot}
	baseRef := githubBaseRef(snapshot.Target)
	for i, stack := range snapshot.Stacks {
		if err := ctx.Err(); err != nil {
			return result, err
		}
		isBase := stack.Tip == snapshot.Base
		outcome, wasCached, err := validateStack(ctx, db, repo, gitDir, dest, baseRef, stack, isBase)
		if err != nil {
			return result, err
		}
		result.Outcomes = append(result.Outcomes, outcome)
		if !outcome.Base && shouldStopOnFailure(wasCached, outcome.State) {
			fillRemainingPending(snapshot, i, &result)
			break
		}
	}
	return result, nil
}

func isFailedState(s State) bool {
	_, ok := s.(StateFailed)
	return ok
}
func isNotCached(b bool) bool { return !b }
func shouldStopOnFailure(wasCached bool, state State) bool {
	return isNotCached(wasCached) && isFailedState(state)
}

func fillRemainingPending(snapshot commitstack.Snapshot, index int, result *BranchResult) {
	for _, remaining := range snapshot.Stacks[index+1:] {
		result.Outcomes = append(result.Outcomes, pendingStackOutcome(remaining, remaining.Tip == snapshot.Base))
	}
}

func validateStack(ctx context.Context, db stateDB, repo repoType, gitDir, dest, baseRef string, stack commitstack.Stack, isBase bool) (BranchOutcome, bool, error) {
	validation, err := lookupStackValidation(ctx, validationStore{db: db.DB, hasIdentities: true, hasMessageHash: true}, repo, gitDir, stack, isBase)
	outcome := validation.outcome
	if err != nil {
		return outcome, false, err
	}
	if validation.commandKey == "" {
		return outcome, false, nil
	}
	if outcome.State.Cached() {
		return outcome, true, nil
	}
	if len(validation.config.Command) == 0 {
		return outcome, false, nil
	}

	// Persist a transient "running" state so tillit shows progress
	// instead of "pending" while the command executes.
	outcome.State = StateRunning{}
	outcome.Error = ""
	outcome.Evidence = nil
	started, err := recordBranchOutcome(ctx, db.DB, validation.commandKey, stack, outcome)
	if err != nil {
		return outcome, false, fmt.Errorf("record running validation: %w", err)
	}
	if !started {
		return skippedOutcome(stack, isBase), true, nil
	}
	live := openLiveLog(gitDir, outcome.Hash)
	defer live.Remove()
	if err := prepareBranchCheckout(ctx, gitDir, dest, outcome.Hash); err != nil {
		outcome.State, outcome.Error = StateError{}, err.Error()
	} else {
		outcome = runBranchCommand(ctx, gitDir, validation.config.Command, outcome, baseRef, live)
	}
	live.Close()
	if ctx.Err() != nil {
		_ = clearRunningOutcome(context.WithoutCancel(ctx), db.DB, validation.commandKey, outcome.Hash)
		return outcome, false, ctx.Err()
	}
	finished, err := finishBranchValidation(ctx, db, gitDir, dest, validation.commandKey, baseRef, stack, outcome)
	return finished, false, err
}

func finishBranchValidation(ctx context.Context, db stateDB, gitDir, dest, key, baseRef string, stack commitstack.Stack, outcome BranchOutcome) (BranchOutcome, error) {
	recorded, err := recordBranchOutcome(ctx, db.DB, key, stack, outcome)
	if err != nil {
		return outcome, fmt.Errorf("record branch validation: %w", err)
	}
	if !recorded {
		return skippedOutcome(stack, outcome.Base), nil
	}
	if isFailedState(outcome.State) {
		if err := recordReproductions(ctx, db, gitDir, dest, key, baseRef, stack, outcome); err != nil {
			return outcome, err
		}
	}
	outcome.Evidence = nil
	if outcome.State.Cached() {
		outcome.TestedTip = stack.Tip
		outcome.Identities = compareValidationIdentities(stack, validationRun{changeID: stack.ChangeID, patchHash: stack.PatchHash, messageHash: stack.MessageHash, stackKey: stack.Key}, outcome.Base)
	}
	return outcome, nil
}

func skippedOutcome(stack commitstack.Stack, isBase bool) BranchOutcome {
	outcome := pendingStackOutcome(stack, isBase)
	outcome.State = StateSkipped{}
	outcome.Identities = compareValidationIdentities(stack, validationRun{changeID: stack.ChangeID, patchHash: stack.PatchHash, messageHash: stack.MessageHash, stackKey: stack.Key}, isBase)
	return outcome
}

func recordReproductions(ctx context.Context, db stateDB, gitDir, dest, key, baseRef string, stack commitstack.Stack, outcome BranchOutcome) error {
	if outcome.Evidence == nil {
		return nil
	}
	if !collectReproductions(ctx, gitDir, dest, outcome.Hash, baseRef, outcome.Evidence) {
		return nil
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	if _, err := recordBranchOutcome(ctx, db.DB, key, stack, outcome); err != nil {
		return fmt.Errorf("record isolated reproductions: %w", err)
	}
	return nil
}

func branchConfigKey(cfg config.Config) (string, error) {
	input, err := json.Marshal(struct{ Command []string }{Command: cfg.Command})
	if err != nil {
		return "", err
	}
	sum := sha256.Sum256(input)
	return hex.EncodeToString(sum[:]), nil
}

func runBranchCommand(ctx context.Context, gitDir string, command []string, outcome BranchOutcome, baseRef string, live *liveLogWriter) BranchOutcome {
	if live != nil {
		ctx = WithOutput(ctx, io.MultiWriter(outputWriter(ctx), live))
	}
	args, goJSON := evidenceCommand(command)
	passed, output, err := runCommand(ctx, gitDir, args, goJSON, githubEnv{baseRef: baseRef, ref: outcome.Hash})
	outcome.Evidence = new(Evidence{
		Command: args, Output: output.Text, OutputTruncated: output.Truncated,
		Failures: []Failure{},
	})
	outcome.State = StatePassed{}
	if err != nil {
		outcome.State, outcome.Error = StateError{}, err.Error()
	} else if !passed {
		outcome.State, outcome.Error = StateFailed{}, "validation command failed"
		outcome.Evidence.Failures = evidenceFailures(output)
	}
	return outcome
}

func prepareBranchCheckout(ctx context.Context, gitDir, dest, hash string) error {
	ready, err := worktreeReady(dest)
	if err != nil {
		return err
	}
	if ready {
		if err := runGit(ctx, dest, "clean", "-ffdx"); err != nil {
			return err
		}
	}
	if err := checkout(ctx, gitDir, hash); err != nil {
		return err
	}
	return runGit(ctx, dest, "clean", "-ffdx")
}

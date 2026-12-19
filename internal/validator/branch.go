package validator

import (
	"context"
	"fmt"
	"io"

	"github.com/go-git/go-git/v6"
	"github.com/nnutter/commitstack"

	"github.com/nnutter/tillit/internal/config"
	"github.com/nnutter/tillit/internal/repository"
	"github.com/nnutter/tillit/internal/slots"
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
	Tiers       []TierOutcome  `json:"tiers,omitzero"`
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
	Snapshot         commitstack.Snapshot
	Outcomes         []BranchOutcome
	stoppedOnFailure bool
}

// Settled reports whether validation has no further work to run for this
// snapshot: either every commit stack reached a terminal state (passed,
// skipped, failed, or a configuration error), or non-eager validation stopped
// at a failing stack after all earlier stacks settled.
func (r BranchResult) Settled() bool {
	for _, outcome := range r.Outcomes {
		if !isSettledOutcome(outcome) {
			return false
		}
		if r.stoppedOnFailure && isFailedState(outcome.State) {
			return true
		}
	}
	return true
}

// StoppedOnFailure reports whether validation stopped early due to a failing stack.
func (r BranchResult) StoppedOnFailure() bool {
	return r.stoppedOnFailure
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

// ValidateOptions configures how branch validation handles failures.
type ValidateOptions struct {
	// Eager continues validating pending stacks after a failure occurs.
	Eager bool
}

// ValidateBranch validates a fixed branch snapshot without modifying its commits.
// Validation stops at the first failing stack unless Eager is enabled via
// ValidateBranchWithOptions. Callers must serialize it with other operations
// using the Tillit checkout.
func ValidateBranch(ctx context.Context, repoPath string) (BranchResult, error) {
	return ValidateBranchWithOptions(ctx, repoPath, ValidateOptions{})
}

// ValidateBranchWithOptions validates a fixed branch snapshot with opts.
// Callers must serialize it with other operations using the Tillit checkout.
func ValidateBranchWithOptions(ctx context.Context, repoPath string, opts ValidateOptions) (BranchResult, error) {
	snapshot, repo, gitDir, dest, db, err := openValidation(ctx, repoPath)
	if err != nil {
		return BranchResult{}, err
	}
	defer func() { _ = repo.Close() }()
	defer func() { _ = db.Close() }()
	return validateSnapshot(ctx, snapshot, repo, gitDir, dest, db, opts)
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
	for _, tier := range validation.tiers {
		_, err = recordBranchOutcome(ctx, db.DB, tier.key, tier.tier, stack, StateSkipped{}, "", nil)
		if err != nil {
			return err
		}
	}
	return nil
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
	return resetStackTiers(ctx, db, validation, stack)
}

func resetStackTiers(ctx context.Context, db stateDB, validation stackValidation, stack commitstack.Stack) (bool, error) {
	changed := false
	for _, tier := range validation.tiers {
		reset, err := requestValidationRetry(ctx, db.DB, stack, tier.key, tier.tier)
		if err != nil {
			return false, err
		}
		if reset {
			changed = true
		}
	}
	return changed, nil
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

type tierWorkKey struct {
	stack int
	tier  config.Tier
}

type tierWork struct {
	key        tierWorkKey
	stackIndex int
	tierIndex  int
}

func validateSnapshot(ctx context.Context, snapshot commitstack.Snapshot, repo repoType, gitDir, dest string, db stateDB, opts ValidateOptions) (BranchResult, error) {
	validations, err := loadStackValidations(ctx, snapshot, repo, gitDir, db)
	if err != nil {
		return BranchResult{Snapshot: snapshot}, err
	}
	baseRef := githubBaseRef(snapshot.Target)
	attempted := make(map[tierWorkKey]bool)
	for {
		if err := ctx.Err(); err != nil {
			return buildBranchResult(snapshot, validations, opts), err
		}
		work, ok := nextTierWork(validations, attempted, opts.Eager)
		if !ok {
			break
		}
		attempted[work.key] = true
		validation := &validations[work.stackIndex]
		outcome, skipped, err := validateTier(ctx, db, gitDir, dest, baseRef, snapshot.Stacks[work.stackIndex], validation, work.tierIndex)
		if err != nil {
			return buildBranchResult(snapshot, validations, opts), err
		}
		applyTierResult(validation, work.tierIndex, outcome, skipped, snapshot.Stacks[work.stackIndex])
	}
	return buildBranchResult(snapshot, validations, opts), nil
}

func loadStackValidations(ctx context.Context, snapshot commitstack.Snapshot, repo repoType, gitDir string, db stateDB) ([]stackValidation, error) {
	store := validationStore{db: db.DB, hasIdentities: true, hasMessageHash: true, hasTier: true}
	validations := make([]stackValidation, len(snapshot.Stacks))
	for i, stack := range snapshot.Stacks {
		validation, err := lookupStackValidation(ctx, store, repo, gitDir, stack, stack.Tip == snapshot.Base)
		if err != nil {
			return nil, err
		}
		validations[i] = validation
	}
	return validations, nil
}

func nextTierWork(validations []stackValidation, attempted map[tierWorkKey]bool, eager bool) (tierWork, bool) {
	frontier := validationFrontier(validations, eager)
	for _, tier := range sortedValidationTiers(validations) {
		for stackIndex := range frontier {
			work, ok := runnableTierWork(validations, attempted, stackIndex, tier)
			if ok {
				return work, true
			}
		}
	}
	return tierWork{}, false
}

func validationFrontier(validations []stackValidation, eager bool) int {
	if eager {
		return len(validations)
	}
	for i := range validations {
		if isFailedState(validations[i].outcome.State) {
			return i
		}
	}
	return len(validations)
}

func runnableTierWork(validations []stackValidation, attempted map[tierWorkKey]bool, stackIndex int, tier config.Tier) (tierWork, bool) {
	validation := &validations[stackIndex]
	tierIndex, ok := tierIndexAt(validation, tier)
	if !ok {
		return tierWork{}, false
	}
	key := tierWorkKey{stack: stackIndex, tier: tier}
	if attempted[key] {
		return tierWork{}, false
	}
	if !isTierRunnable(validation, tierIndex) {
		return tierWork{}, false
	}
	return tierWork{key: key, stackIndex: stackIndex, tierIndex: tierIndex}, true
}

func tierIndexAt(validation *stackValidation, tier config.Tier) (int, bool) {
	for i, candidate := range validation.tiers {
		if candidate.tier == tier {
			return i, true
		}
	}
	return 0, false
}

func isTierRunnable(validation *stackValidation, tierIndex int) bool {
	if isFailedState(validation.outcome.State) {
		return false
	}
	if _, skipped := validation.outcome.State.(StateSkipped); skipped {
		return false
	}
	tier := validation.outcome.Tiers[tierIndex]
	if tier.State == nil {
		return true
	}
	if tier.State.Cached() {
		return false
	}
	return lowerTiersPassed(validation, tier.Tier)
}

func lowerTiersPassed(validation *stackValidation, tier config.Tier) bool {
	for _, candidate := range validation.outcome.Tiers {
		if candidate.Tier >= tier {
			continue
		}
		if _, passed := candidate.State.(StatePassed); !passed {
			return false
		}
	}
	return true
}

func validateTier(ctx context.Context, db stateDB, gitDir, dest, baseRef string, stack commitstack.Stack, validation *stackValidation, tierIndex int) (TierOutcome, bool, error) {
	tier := validation.tiers[tierIndex]
	outcome := validation.outcome.Tiers[tierIndex]
	if outcome.State != nil {
		if outcome.State.Cached() {
			return outcome, false, nil
		}
	}
	lease, err := slots.Acquire(ctx, validation.config.MaxValidations)
	if err != nil {
		return outcome, false, err
	}
	defer lease.Release()

	outcome.State = StateRunning{}
	outcome.Error = ""
	outcome.Evidence = nil
	started, err := recordBranchOutcome(ctx, db.DB, tier.key, tier.tier, stack, outcome.State, outcome.Error, nil)
	if err != nil {
		return outcome, false, fmt.Errorf("record running validation: %w", err)
	}
	if !started {
		return TierOutcome{Tier: tier.tier, State: StateSkipped{}}, true, nil
	}
	live := openLiveLog(gitDir, stack.Tip)
	defer live.Remove()
	if err := prepareBranchCheckout(ctx, gitDir, dest, stack.Tip); err != nil {
		outcome.State, outcome.Error = StateError{}, err.Error()
	} else {
		outcome = runTierCommand(ctx, gitDir, tier.tier, tier.command, validation.config.Env, stack, baseRef, live)
	}
	live.Close()
	if ctx.Err() != nil {
		_ = clearRunningOutcome(context.WithoutCancel(ctx), db.DB, tier.key, tier.tier, stack.Tip)
		return outcome, false, ctx.Err()
	}
	return finishTierValidation(ctx, db, gitDir, dest, validation, tierIndex, baseRef, stack, outcome)
}

func finishTierValidation(ctx context.Context, db stateDB, gitDir, dest string, validation *stackValidation, tierIndex int, baseRef string, stack commitstack.Stack, outcome TierOutcome) (TierOutcome, bool, error) {
	tier := validation.tiers[tierIndex]
	recorded, err := recordBranchOutcome(ctx, db.DB, tier.key, tier.tier, stack, outcome.State, outcome.Error, outcome.Evidence)
	if err != nil {
		return outcome, false, fmt.Errorf("record branch validation: %w", err)
	}
	if !recorded {
		return TierOutcome{Tier: tier.tier, State: StateSkipped{}}, true, nil
	}
	if isFailedState(outcome.State) {
		if err := recordTierReproductions(ctx, db, gitDir, dest, validation, tier, baseRef, stack, &outcome); err != nil {
			return outcome, false, err
		}
	}
	outcome.Evidence = nil
	if outcome.State.Cached() {
		outcome.TestedTip = stack.Tip
	}
	return outcome, false, nil
}

func recordTierReproductions(ctx context.Context, db stateDB, gitDir, dest string, validation *stackValidation, tier tierValidation, baseRef string, stack commitstack.Stack, outcome *TierOutcome) error {
	if outcome.Evidence == nil {
		return nil
	}
	if !collectReproductions(ctx, gitDir, dest, stack.Tip, baseRef, validation.config.Env, outcome.Evidence) {
		return nil
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	if _, err := recordBranchOutcome(ctx, db.DB, tier.key, tier.tier, stack, outcome.State, outcome.Error, outcome.Evidence); err != nil {
		return fmt.Errorf("record isolated reproductions: %w", err)
	}
	return nil
}

func runTierCommand(ctx context.Context, gitDir string, tier config.Tier, command []string, env map[string]string, stack commitstack.Stack, baseRef string, live *liveLogWriter) TierOutcome {
	if live != nil {
		ctx = WithOutput(ctx, io.MultiWriter(outputWriter(ctx), live))
	}
	args, goJSON := evidenceCommand(command)
	passed, output, err := runCommand(ctx, gitDir, args, goJSON, validationEnv{baseRef: baseRef, ref: stack.Tip, vars: env})
	evidence := new(Evidence)
	evidence.Command = args
	evidence.Output = output.Text
	evidence.OutputTruncated = output.Truncated
	evidence.Failures = []Failure{}
	outcome := TierOutcome{Tier: tier, Evidence: evidence}
	outcome.State = StatePassed{}
	if err != nil {
		outcome.State, outcome.Error = StateError{}, err.Error()
	} else if !passed {
		outcome.State, outcome.Error = StateFailed{}, "validation command failed"
		outcome.Evidence.Failures = evidenceFailures(output)
	}
	return outcome
}

func applyTierResult(validation *stackValidation, tierIndex int, outcome TierOutcome, skipped bool, stack commitstack.Stack) {
	if skipped {
		markStackSkipped(validation, stack)
		return
	}
	validation.outcome.Tiers[tierIndex] = outcome
	refreshAggregateFields(&validation.outcome)
	if validation.outcome.State.Cached() {
		validation.outcome.Identities = currentIdentities(stack, validation.outcome.Base)
	}
}

func markStackSkipped(validation *stackValidation, stack commitstack.Stack) {
	for i := range validation.outcome.Tiers {
		validation.outcome.Tiers[i].State = StateSkipped{}
		validation.outcome.Tiers[i].Error = ""
		validation.outcome.Tiers[i].Evidence = nil
		validation.outcome.Tiers[i].TestedTip = ""
	}
	refreshAggregateFields(&validation.outcome)
	validation.outcome.Identities = currentIdentities(stack, validation.outcome.Base)
}

func buildBranchResult(snapshot commitstack.Snapshot, validations []stackValidation, opts ValidateOptions) BranchResult {
	result := BranchResult{Snapshot: snapshot}
	for _, validation := range validations {
		result.Outcomes = append(result.Outcomes, validation.outcome)
	}
	if opts.Eager {
		return result
	}
	failedIndex := firstFailedOutcome(result.Outcomes)
	if failedIndex < 0 {
		return result
	}
	result.stoppedOnFailure = true
	for i := failedIndex + 1; i < len(result.Outcomes); i++ {
		result.Outcomes[i] = pendingOutcomeFor(validations[i], snapshot.Stacks[i], snapshot.Stacks[i].Tip == snapshot.Base)
	}
	return result
}

func firstFailedOutcome(outcomes []BranchOutcome) int {
	for i := range outcomes {
		if isFailedState(outcomes[i].State) {
			return i
		}
	}
	return -1
}

func pendingOutcomeFor(validation stackValidation, stack commitstack.Stack, isBase bool) BranchOutcome {
	outcome := pendingStackOutcome(stack, isBase)
	outcome.Tiers = make([]TierOutcome, len(validation.tiers))
	for i, tier := range validation.tiers {
		outcome.Tiers[i] = TierOutcome{Tier: tier.tier, State: StatePending{}}
	}
	return outcome
}

func isFailedState(s State) bool {
	_, ok := s.(StateFailed)
	return ok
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

package validator

import (
	"cmp"
	"crypto/sha256"
	"encoding/hex"
	json "encoding/json/v2"
	"maps"
	"slices"

	"github.com/nnutter/commitstack"

	"github.com/nnutter/tillit/internal/config"
)

// TierOutcome records one validation tier's result for a commit stack.
type TierOutcome struct {
	Tier      config.Tier `json:"tier"`
	State     State       `json:"validation"`
	Error     string      `json:"error,omitempty"`
	Evidence  *Evidence   `json:"evidence,omitzero"`
	TestedTip string      `json:"tested_tip,omitempty"`
}

func branchCommandKey(command []string, env map[string]string) (string, error) {
	input, err := json.Marshal(struct {
		Command []string
		Env     map[string]string `json:",omitempty"`
	}{Command: command, Env: env}, json.Deterministic(true))
	if err != nil {
		return "", err
	}
	sum := sha256.Sum256(input)
	return hex.EncodeToString(sum[:]), nil
}

func buildStackTiers(cfg config.Config) ([]tierValidation, error) {
	tiers := make([]tierValidation, 0, len(cfg.Tiers))
	for tier, command := range cfg.Tiers {
		if tier < 1 {
			continue
		}
		if len(command) == 0 {
			continue
		}
		key, err := branchCommandKey(command, cfg.Env)
		if err != nil {
			return nil, err
		}
		tiers = append(tiers, tierValidation{tier: tier, command: slices.Clone(command), key: key})
	}
	slices.SortFunc(tiers, func(a, b tierValidation) int {
		return cmp.Compare(a.tier, b.tier)
	})
	return tiers, nil
}

func sortedValidationTiers(validations []stackValidation) []config.Tier {
	seen := make(map[config.Tier]bool)
	for i := range validations {
		for _, tier := range validations[i].tiers {
			seen[tier.tier] = true
		}
	}
	return slices.Sorted(maps.Keys(seen))
}

func refreshAggregateFields(outcome *BranchOutcome) {
	state, failure, evidence, testedTip := aggregateTierOutcomes(outcome.Tiers)
	outcome.State = state
	outcome.Error = failure
	outcome.Evidence = evidence
	outcome.TestedTip = testedTip
}

func aggregateTierOutcomes(tiers []TierOutcome) (State, string, *Evidence, string) {
	if tier, ok := firstTier(tiers, isFailedTier); ok {
		return StateFailed{}, tier.Error, tier.Evidence, aggregateTestedTip(tiers)
	}
	if tier, ok := firstTier(tiers, isErroredTier); ok {
		return StateError{}, tier.Error, tier.Evidence, aggregateTestedTip(tiers)
	}
	if tier, ok := firstTier(tiers, isRunningTier); ok {
		return StateRunning{}, tier.Error, tier.Evidence, aggregateTestedTip(tiers)
	}
	if _, ok := firstTier(tiers, isPendingTier); ok {
		return StatePending{}, "", nil, aggregateTestedTip(tiers)
	}
	if tier, ok := firstTier(tiers, isSkippedTier); ok {
		return StateSkipped{}, tier.Error, tier.Evidence, aggregateTestedTip(tiers)
	}
	return StatePassed{}, "", firstEvidence(tiers), aggregateTestedTip(tiers)
}

func firstTier(tiers []TierOutcome, match func(TierOutcome) bool) (TierOutcome, bool) {
	for _, tier := range tiers {
		if match(tier) {
			return tier, true
		}
	}
	return TierOutcome{}, false
}

func isFailedTier(tier TierOutcome) bool {
	_, ok := tier.State.(StateFailed)
	return ok
}

func isErroredTier(tier TierOutcome) bool {
	_, ok := tier.State.(StateError)
	return ok
}

func isRunningTier(tier TierOutcome) bool {
	_, ok := tier.State.(StateRunning)
	return ok
}

func isPendingTier(tier TierOutcome) bool {
	if tier.State == nil {
		return true
	}
	_, pending := tier.State.(StatePending)
	if pending {
		return true
	}
	_, retry := tier.State.(StateRetry)
	return retry
}

func isSkippedTier(tier TierOutcome) bool {
	_, ok := tier.State.(StateSkipped)
	return ok
}

func firstEvidence(tiers []TierOutcome) *Evidence {
	for _, tier := range tiers {
		if tier.Evidence != nil {
			return tier.Evidence
		}
	}
	return nil
}

func aggregateTestedTip(tiers []TierOutcome) string {
	for _, tier := range tiers {
		if tier.TestedTip != "" {
			return tier.TestedTip
		}
	}
	return ""
}

func applyTierRun(outcome TierOutcome, run validationRun) (TierOutcome, error) {
	if run.state == nil {
		return outcome, nil
	}
	if _, ok := run.state.(StateRetry); ok {
		return outcome, nil
	}
	outcome.State = run.state
	outcome.Error = run.failure
	switch run.state.(type) {
	case StatePassed, StateFailed:
		outcome.TestedTip = run.tip
	case StateError, StatePending, StateRetry, StateRunning, StateSkipped:
	}
	if run.evidence != "" {
		evidence := new(Evidence)
		if err := json.Unmarshal([]byte(run.evidence), evidence); err != nil {
			return outcome, err
		}
		outcome.Evidence = evidence
	}
	return outcome, nil
}

func currentIdentities(stack commitstack.Stack, isBase bool) IdentityStatus {
	return compareValidationIdentities(stack, validationRun{
		changeID: stack.ChangeID, patchHash: stack.PatchHash,
		messageHash: stack.MessageHash, stackKey: stack.Key,
	}, isBase)
}

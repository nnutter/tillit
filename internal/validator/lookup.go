package validator

import (
	"context"
	"errors"
	"fmt"

	"github.com/go-git/go-git/v6/plumbing"
	"github.com/go-git/go-git/v6/plumbing/object"
	"github.com/nnutter/commitstack"

	"github.com/nnutter/tillit/internal/config"
)

type tierValidation struct {
	tier    config.Tier
	command []string
	key     string
}

type stackValidation struct {
	outcome   BranchOutcome
	config    config.Config
	configErr error
	tiers     []tierValidation
}

func (v *stackValidation) readOutcome(ctx context.Context, store validationStore, stack commitstack.Stack, isBase bool) error {
	comparisons := make([]validationRun, len(v.tiers))
	if store.db != nil {
		for i, tier := range v.tiers {
			run, err := readValidationRun(ctx, store, stack, tier.key, tier.tier, v.config.Triggers)
			if err != nil {
				return fmt.Errorf("read branch validation: %w", err)
			}
			outcome, err := applyTierRun(v.outcome.Tiers[i], run)
			if err != nil {
				return fmt.Errorf("decode validation evidence: %w", err)
			}
			v.outcome.Tiers[i] = outcome
			comparison, err := comparisonRun(ctx, store, stack, tier.key, tier.tier, run)
			if err != nil {
				return fmt.Errorf("read related branch validation: %w", err)
			}
			comparisons[i] = comparison
		}
	}
	v.outcome.Identities = aggregateValidationIdentities(stack, comparisons, isBase)
	return nil
}

func lookupStackValidation(ctx context.Context, store validationStore, repo repoType, gitDir string, stack commitstack.Stack, isBase bool) (stackValidation, error) {
	validation := stackValidation{outcome: pendingStackOutcome(stack, isBase)}
	commit, err := repo.CommitObject(plumbing.NewHash(stack.Tip))
	if err != nil {
		return validation, err
	}
	data, err := historicalConfig(commit)
	if err != nil {
		return validation, err
	}
	validation.config, validation.configErr = config.LoadHistorical(gitDir, data)
	if validation.configErr != nil {
		validation.outcome.State, validation.outcome.Error = StateError{}, validation.configErr.Error()
		validation.outcome.configError = true
		return validation, nil
	}
	validation.tiers, err = buildStackTiers(validation.config)
	if err != nil {
		return validation, err
	}
	validation.outcome.Tiers = make([]TierOutcome, len(validation.tiers))
	for i, tier := range validation.tiers {
		validation.outcome.Tiers[i] = TierOutcome{Tier: tier.tier, State: StatePending{}}
	}
	if len(validation.tiers) == 0 {
		validation.outcome.State, validation.outcome.Error = StateError{}, ErrCommandNotConfigured.Error()
		validation.outcome.configError = true
		return validation, nil
	}
	if err := validation.readOutcome(ctx, store, stack, isBase); err != nil {
		return validation, err
	}
	refreshAggregateFields(&validation.outcome)
	return validation, nil
}

func pendingStackOutcome(stack commitstack.Stack, isBase bool) BranchOutcome {
	return BranchOutcome{
		Hash: stack.Tip, Base: isBase, Subject: stack.Subject, State: StatePending{},
		Identities: compareValidationIdentities(stack, validationRun{}, isBase),
	}
}

func historicalConfig(commit *object.Commit) ([]byte, error) {
	file, err := commit.File(".tillit/config.json")
	if errors.Is(err, object.ErrFileNotFound) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	content, err := file.Contents()
	if err != nil {
		return nil, err
	}
	return []byte(content), nil
}

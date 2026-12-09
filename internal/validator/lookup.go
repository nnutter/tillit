package validator

import (
	"context"
	json "encoding/json/v2"
	"errors"
	"fmt"

	"github.com/go-git/go-git/v6/plumbing"
	"github.com/go-git/go-git/v6/plumbing/object"
	"github.com/nnutter/commitstack"

	"github.com/nnutter/tillit/internal/config"
)

type stackValidation struct {
	outcome    BranchOutcome
	config     config.Config
	configErr  error
	commandKey string
}

func (v *stackValidation) readOutcome(ctx context.Context, store validationStore, stack commitstack.Stack, isBase bool) error {
	if store.db == nil {
		return nil
	}
	run, err := readValidationRun(ctx, store, stack, v.commandKey, v.config.Triggers)
	if err != nil {
		return fmt.Errorf("read branch validation: %w", err)
	}
	if err := applyValidationRun(&v.outcome, run); err != nil {
		return err
	}
	comparison, err := comparisonRun(ctx, store, stack, v.commandKey, run)
	if err != nil {
		return fmt.Errorf("read related branch validation: %w", err)
	}
	v.outcome.Identities = compareValidationIdentities(stack, comparison, isBase)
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
	validation.commandKey, err = branchConfigKey(validation.config)
	if err != nil {
		return validation, err
	}
	if err := validation.readOutcome(ctx, store, stack, isBase); err != nil {
		return validation, err
	}
	if _, skipped := validation.outcome.State.(StateSkipped); skipped {
		return validation, nil
	}
	if len(validation.config.Command) == 0 {
		validation.outcome.State, validation.outcome.Error = StateError{}, ErrCommandNotConfigured.Error()
		validation.outcome.configError = true
	}
	return validation, nil
}

func applyValidationRun(outcome *BranchOutcome, run validationRun) error {
	if run.state == nil {
		return nil
	}
	if _, ok := run.state.(StateRetry); ok {
		return nil
	}
	outcome.State, outcome.Error = run.state, run.failure
	switch run.state.(type) {
	case StatePassed, StateFailed:
		outcome.TestedTip = run.tip
	case StateError, StatePending, StateRetry, StateRunning, StateSkipped:
	}
	if run.evidence != "" {
		if err := json.Unmarshal([]byte(run.evidence), &outcome.Evidence); err != nil {
			return fmt.Errorf("decode validation evidence: %w", err)
		}
	}
	return nil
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

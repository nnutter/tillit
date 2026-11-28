package auditor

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

func lookupStackValidation(ctx context.Context, store validationStore, repo repoType, gitDir string, stack commitstack.Stack) (stackValidation, error) {
	validation := stackValidation{outcome: BranchOutcome{Hash: stack.Tip, Subject: stack.Subject, State: "pending"}}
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
		validation.outcome.State, validation.outcome.Error = "error", validation.configErr.Error()
		return validation, nil
	}
	if len(validation.config.Command) == 0 {
		validation.outcome.State, validation.outcome.Error = "error", ErrCommandNotConfigured.Error()
		return validation, nil
	}
	validation.commandKey, err = branchConfigKey(validation.config)
	if err != nil {
		return validation, err
	}
	if store.db == nil {
		return validation, nil
	}
	run, err := readValidationRun(ctx, store, stack, validation.commandKey, validation.config.Triggers)
	if err != nil {
		return validation, fmt.Errorf("read branch validation: %w", err)
	}
	if err := applyValidationRun(&validation.outcome, run); err != nil {
		return validation, err
	}
	return validation, nil
}

func applyValidationRun(outcome *BranchOutcome, run validationRun) error {
	switch run.state {
	case "", "retry":
		return nil
	}
	outcome.State, outcome.Error = run.state, run.failure
	if isCachedState(run.state) {
		outcome.TestedTip = run.tip
	}
	if run.evidence != "" {
		if err := json.Unmarshal([]byte(run.evidence), &outcome.Evidence); err != nil {
			return fmt.Errorf("decode validation evidence: %w", err)
		}
	}
	return nil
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

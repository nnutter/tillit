// Package status collects branch validation, verification, and daemon status.
package status

import (
	"context"
	"fmt"
	"strings"

	"github.com/nnutter/tillit/internal/config"
	"github.com/nnutter/tillit/internal/daemon"
	"github.com/nnutter/tillit/internal/repository"
	"github.com/nnutter/tillit/internal/validator"
	"github.com/nnutter/tillit/internal/verifier"
)

// Snapshot holds the collected daemon, validation, verification, and trigger status.
type Snapshot struct {
	Daemon       daemon.State
	Branch       validator.BranchResult
	Verification verifier.BranchResult
	Triggers     string
}

// Collect gathers daemon, validation, verification, and trigger status for repo.
func Collect(ctx context.Context, repo string) (Snapshot, error) {
	gitRepo, gitDir, err := repository.Open(repo)
	if err != nil {
		return Snapshot{}, fmt.Errorf("report daemon: %w", err)
	}
	_ = gitRepo.Close()
	daemonState, err := daemon.StatusAt(gitDir)
	if err != nil {
		return Snapshot{}, fmt.Errorf("report daemon: %w", err)
	}
	if daemonState.Rebasing {
		return Snapshot{Daemon: daemonState}, nil
	}
	branch, err := validator.ReportBranch(ctx, repo)
	if err != nil {
		return Snapshot{Daemon: daemonState}, err
	}
	NormalizeValidationRunning(&branch, daemonState.Running)
	verification, err := verifier.ReportSnapshot(ctx, repo, gitDir, branch.Snapshot)
	if err != nil {
		return Snapshot{Daemon: daemonState, Branch: branch}, fmt.Errorf("report verification: %w", err)
	}
	return Snapshot{
		Daemon:       daemonState,
		Branch:       branch,
		Verification: verification,
		Triggers:     validationTriggersAt(gitDir),
	}, nil
}

// NormalizeValidationRunning maps a stale "running" row to "pending" when
// the daemon is not active. The daemon persists "running" while a validation
// command executes; if it later stops before finishing (crash, SIGTERM), the
// row would otherwise stay "running" forever.
func NormalizeValidationRunning(branch *validator.BranchResult, daemonRunning bool) {
	if daemonRunning {
		return
	}
	for i := range branch.Outcomes {
		if _, ok := branch.Outcomes[i].State.(validator.StateRunning); ok {
			branch.Outcomes[i].State = validator.StatePending{}
		}
	}
}

// StopExternalDaemon stops a running background daemon for repo if one is active.
func StopExternalDaemon(ctx context.Context, repo string) error {
	running, err := daemon.Running(repo)
	if err != nil {
		return fmt.Errorf("check daemon before stopping: %w", err)
	}
	if !running {
		return nil
	}
	return daemon.Stop(ctx, repo, false)
}

func validationTriggersAt(gitDir string) string {
	cfg, err := config.Load(gitDir)
	if err != nil {
		return ""
	}
	values := make([]string, 0, len(cfg.Triggers))
	for _, trigger := range cfg.Triggers {
		values = append(values, string(trigger))
	}
	return strings.Join(values, ", ")
}

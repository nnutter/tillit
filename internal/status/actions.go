package status

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"strings"

	"github.com/nnutter/commitstack"

	"github.com/nnutter/tillit/internal/daemon"
	"github.com/nnutter/tillit/internal/pullrequest"
	"github.com/nnutter/tillit/internal/repository"
	"github.com/nnutter/tillit/internal/validator"
	"github.com/nnutter/tillit/internal/verifier"
)

// ErrStackNotFound reports that no commit stack tip matched the requested hash.
var ErrStackNotFound = errors.New("commit stack not found")

// ErrPullRequestNotReady reports that the pull request is not ready to merge.
var ErrPullRequestNotReady = errors.New("pull request is not ready to merge")

// ErrCannotSquash reports that the branch is not eligible to autosquash fixups.
var ErrCannotSquash = errors.New("branch cannot squash fixups")

// DaemonStartResult describes the outcome of ensuring a detached daemon is running.
type DaemonStartResult struct {
	Started bool
	PID     int
	LogPath string
}

// MergeResult describes the outcome of merging a ready pull request.
type MergeResult struct {
	Number  int
	Warning string
}

// RetryResult reports whether validation and verification were reset.
type RetryResult struct {
	ResetValidation   bool
	ResetVerification bool
}

// StartDaemon ensures a detached supervised daemon is running for repo.
func StartDaemon(ctx context.Context, repo string, opts daemon.Options) (DaemonStartResult, error) {
	state, err := daemon.Status(repo)
	if err != nil {
		return DaemonStartResult{}, fmt.Errorf("check daemon status: %w", err)
	}
	if state.Running {
		return DaemonStartResult{Started: false, PID: state.PID}, nil
	}
	logPath, err := daemon.Start(ctx, repo, opts)
	if errors.Is(err, daemon.ErrAlreadyRunning) {
		state, _ = daemon.Status(repo)
		return DaemonStartResult{Started: false, PID: state.PID}, nil
	}
	if err != nil {
		return DaemonStartResult{}, err
	}
	state, _ = daemon.Status(repo)
	return DaemonStartResult{Started: true, PID: state.PID, LogPath: logPath}, nil
}

// StopDaemon stops a running supervised daemon for repo if one is active.
// It reports whether a daemon was stopped.
func StopDaemon(ctx context.Context, repo string) (bool, error) {
	running, err := daemon.Running(repo)
	if err != nil {
		return false, fmt.Errorf("check daemon before stopping: %w", err)
	}
	if !running {
		return false, nil
	}
	if err := daemon.Stop(ctx, repo, false); err != nil {
		return false, err
	}
	return true, nil
}

// ResetStack resets validation and verification for hash, using stack when hasStack is true.
func ResetStack(ctx context.Context, repo, hash string, stack commitstack.Stack, hasStack bool) (RetryResult, error) {
	var (
		result         RetryResult
		valErr, verErr error
	)
	if hasStack {
		result.ResetValidation, valErr = validator.ResetStackValidation(ctx, repo, stack)
		result.ResetVerification, verErr = verifier.ResetStackVerification(ctx, repo, stack)
	} else {
		result.ResetValidation, valErr = validator.ResetValidation(ctx, repo, hash)
		result.ResetVerification, verErr = verifier.ResetVerification(ctx, repo, hash)
	}
	if valErr != nil {
		return RetryResult{}, valErr
	}
	if verErr != nil {
		return RetryResult{}, verErr
	}
	return result, nil
}

// RetryStack snapshots stacks for repo and resets validation and verification
// for the commit stack matching hash.
func RetryStack(ctx context.Context, repo, hash string) (RetryResult, error) {
	snapshot, err := repository.SnapshotStacks(ctx, repo)
	if err != nil {
		return RetryResult{}, fmt.Errorf("snapshot stacks: %w", err)
	}
	stack, hasStack := StackForHash(snapshot.Stacks, hash)
	return ResetStack(ctx, repo, hash, stack, hasStack)
}

// RetryFailed resets validation and verification for every failed commit stack.
func RetryFailed(ctx context.Context, repo string) (int, error) {
	branch, err := validator.ReportBranch(ctx, repo)
	if err != nil {
		return 0, fmt.Errorf("report branch: %w", err)
	}
	var count int
	for _, outcome := range branch.Outcomes {
		if _, failed := outcome.State.(validator.StateFailed); !failed {
			continue
		}
		stack, hasStack := StackForHash(branch.Snapshot.Stacks, outcome.Hash)
		res, resetErr := ResetStack(ctx, repo, outcome.Hash, stack, hasStack)
		if resetErr != nil {
			return count, fmt.Errorf("retry %s: %w", shortHash(outcome.Hash), resetErr)
		}
		if res.ResetValidation {
			count++
			continue
		}
		if res.ResetVerification {
			count++
		}
	}
	return count, nil
}

// SkipStack marks validation and verification skipped for the stack tip matching hash.
func SkipStack(ctx context.Context, repo, hash string) error {
	snapshot, err := repository.SnapshotStacks(ctx, repo)
	if err != nil {
		return fmt.Errorf("snapshot stacks: %w", err)
	}
	stack, ok := StackForHash(snapshot.Stacks, hash)
	if !ok {
		return fmt.Errorf("%w: %s", ErrStackNotFound, shortHash(hash))
	}
	if err := validator.SkipStackValidation(ctx, repo, stack); err != nil {
		return fmt.Errorf("skip validation: %w", err)
	}
	return nil
}

// MergePullRequest merges the branch's pull request when GitHub reports it
// ready, then attempts a best-effort fetch and rebase onto upstream.
func MergePullRequest(ctx context.Context, repo string) (MergeResult, error) {
	snap, err := Collect(ctx, repo)
	if err != nil {
		return MergeResult{}, fmt.Errorf("collect status: %w", err)
	}
	if !snap.PullRequest.Ready() {
		return MergeResult{}, ErrPullRequestNotReady
	}
	number := snap.PullRequest.Number
	if err := pullrequest.Merge(ctx, repo, number); err != nil {
		return MergeResult{}, fmt.Errorf("merge pull request #%d: %w", number, err)
	}
	warning := postMergeSync(ctx, repo, number)
	return MergeResult{Number: number, Warning: warning}, nil
}

func postMergeSync(ctx context.Context, repo string, number int) string {
	fetchCmd := pullrequest.FetchCmd(repo)
	if out, err := runWithContext(ctx, fetchCmd); err != nil {
		return formatCommandWarning(fmt.Sprintf("fetch after merging #%d failed", number), out, err)
	}
	rebaseCmd := pullrequest.RebaseCmd(repo)
	if out, err := runWithContext(ctx, rebaseCmd); err != nil {
		return formatCommandWarning(fmt.Sprintf("rebase after merging #%d failed", number), out, err)
	}
	if err := pullrequest.RecordMergeRebase(repo, number); err != nil {
		return fmt.Sprintf("record merge rebase for #%d: %v", number, err)
	}
	return ""
}

// SquashFixupsCmd builds the Git command that autosquashes fixup commits in repo.
// It inherits the caller's environment so interactive callers and tests can
// override GIT_SEQUENCE_EDITOR.
func SquashFixupsCmd(repo string) *exec.Cmd {
	cmd := exec.Command("git", "rebase", "--interactive", "--fork-point", "--autostash", "--autosquash")
	cmd.Dir = repo
	cmd.Env = append(os.Environ(), "GIT_EDITOR=/usr/bin/true")
	return cmd
}

// SquashFixups verifies that repo can autosquash fixups and runs the rebase
// non-interactively with a clean Git environment.
func SquashFixups(ctx context.Context, repo string) (string, error) {
	snap, err := Collect(ctx, repo)
	if err != nil {
		return "", fmt.Errorf("collect status: %w", err)
	}
	if !CanSquashFixups(snap.Branch, snap.Daemon) {
		return "", ErrCannotSquash
	}
	template := SquashFixupsCmd(repo)
	template.Env = append(repository.CleanEnv(), "GIT_EDITOR=/usr/bin/true", "GIT_SEQUENCE_EDITOR=/usr/bin/true", "GIT_TERMINAL_PROMPT=0")
	out, err := runWithContext(ctx, template)
	output := strings.TrimSpace(string(out))
	if err != nil {
		if output != "" {
			return output, fmt.Errorf("squash fixups: %s: %w", output, err)
		}
		return "", fmt.Errorf("squash fixups: %w", err)
	}
	return output, nil
}

func runWithContext(ctx context.Context, template *exec.Cmd) ([]byte, error) {
	cmd := exec.CommandContext(ctx, template.Path, template.Args[1:]...) //nolint:gosec // args are constructed internally from fixed git commands
	cmd.Dir = template.Dir
	cmd.Env = template.Env
	return cmd.CombinedOutput()
}

func formatCommandWarning(prefix string, out []byte, err error) string {
	text := strings.TrimSpace(string(out))
	if text == "" {
		return fmt.Sprintf("%s: %v", prefix, err)
	}
	return fmt.Sprintf("%s: %v (%s)", prefix, err, text)
}

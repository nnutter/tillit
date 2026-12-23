package cli_test

import (
	"fmt"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/go-git/go-git/v6"
	"github.com/go-git/go-git/v6/plumbing"
	"github.com/go-git/go-git/v6/plumbing/object"
	"github.com/stretchr/testify/require"

	"github.com/nnutter/tillit/internal/daemon"
	"github.com/nnutter/tillit/internal/validator"
)

func TestRetryCommandSchedulesRetryByHashOrChangeID(t *testing.T) {
	dir := cleanRepo(t)
	repo, err := git.PlainOpen(dir)
	require.NoError(t, err)
	t.Cleanup(func() { _ = repo.Close() })
	head, err := repo.Head()
	require.NoError(t, err)
	base := head.Hash().String()

	marker := filepath.Join(t.TempDir(), "pass")
	writeConfig(t, dir, []string{"sh", "-c", `[ "$GITHUB_REF" = "$1" ] || [ -f "$2" ]`, "validation", base, marker}, "")

	changeIDs := []string{
		"I1111111111111111111111111111111111111111",
		"I2222222222222222222222222222222222222222",
		"I3333333333333333333333333333333333333333",
		"I4444444444444444444444444444444444444444",
	}
	tips := make([]string, len(changeIDs))
	for i, changeID := range changeIDs {
		tips[i] = commitMessage(t, repo, fmt.Sprintf("change %d\n\nChange-Id: %s", i+1, changeID))
	}

	initial, err := validator.ValidateBranchWithOptions(t.Context(), dir, validator.ValidateOptions{Eager: true})
	require.NoError(t, err)
	require.Len(t, initial.Outcomes, len(changeIDs)+1)
	require.Equal(t, validator.StatePassed{}, initial.Outcomes[0].State)
	for i := range changeIDs {
		require.Equal(t, validator.StateFailed{}, initial.Outcomes[i+1].State)
	}
	require.NoError(t, os.WriteFile(marker, nil, 0o644))

	selectors := []struct {
		selector string
		tip      string
	}{
		{selector: tips[0], tip: tips[0]},
		{selector: tips[1][:7], tip: tips[1]},
		{selector: changeIDs[2], tip: tips[2]},
		{selector: changeIDs[3][:5], tip: tips[3]},
	}
	for _, tc := range selectors {
		out := execute(t, dir, "retry", tc.selector)
		require.Contains(t, out, tc.tip)
	}

	pending, err := validator.ReportBranch(t.Context(), dir)
	require.NoError(t, err)
	require.Equal(t, validator.StatePassed{}, pending.Outcomes[0].State)
	for i := range changeIDs {
		require.Equal(t, validator.StatePending{}, pending.Outcomes[i+1].State)
	}

	alreadyPending := execute(t, dir, "retry", tips[0])
	require.Contains(t, alreadyPending, "already pending")

	rerun, err := validator.ValidateBranchWithOptions(t.Context(), dir, validator.ValidateOptions{Eager: true})
	require.NoError(t, err)
	for _, outcome := range rerun.Outcomes {
		require.Equal(t, validator.StatePassed{}, outcome.State)
	}
}

func TestRetryCommandRevalidatesWithRunningDaemon(t *testing.T) {
	dir := cleanRepo(t)
	disableGortex(t)
	repo, err := git.PlainOpen(dir)
	require.NoError(t, err)
	t.Cleanup(func() { _ = repo.Close() })
	head, err := repo.Head()
	require.NoError(t, err)
	base := head.Hash().String()

	marker := filepath.Join(t.TempDir(), "pass")
	writeConfig(t, dir, []string{"sh", "-c", `[ "$GITHUB_REF" = "$1" ] || [ -f "$2" ]`, "validation", base, marker}, "")
	changeID := "I1111111111111111111111111111111111111111"
	tip := commitMessage(t, repo, "change\n\nChange-Id: "+changeID)

	ctrl, err := daemon.StartInProcess(t.Context(), dir)
	require.NoError(t, err)
	t.Cleanup(ctrl.Close)
	outcomeState := func() string {
		result, err := validator.ReportBranch(t.Context(), dir)
		if err != nil {
			return ""
		}
		if len(result.Outcomes) != 2 {
			return ""
		}
		return result.Outcomes[1].State.String()
	}
	require.Eventually(t, func() bool {
		return outcomeState() == "failed"
	}, 10*time.Second, 50*time.Millisecond)

	require.NoError(t, os.WriteFile(marker, nil, 0o644))
	out := execute(t, dir, "retry", changeID)
	require.Contains(t, out, tip)
	require.Eventually(t, func() bool {
		return outcomeState() == "passed"
	}, 10*time.Second, 50*time.Millisecond)
}

func TestRetryCommandRejectsUnknownAndAmbiguousSelectors(t *testing.T) {
	dir := cleanRepo(t)
	repo, err := git.PlainOpen(dir)
	require.NoError(t, err)
	t.Cleanup(func() { _ = repo.Close() })
	commitMessage(t, repo, "first\n\nChange-Id: I1111111111111111111111111111111111111111")
	commitMessage(t, repo, "second\n\nChange-Id: I2222222222222222222222222222222222222222")

	cases := []struct {
		name     string
		selector string
		want     string
	}{
		{name: "unknown change id", selector: "I9999999999999999999999999999999999999999", want: "Change-Id"},
		{name: "unknown hash", selector: "ffffffffffffffffffffffffffffffffffffffff", want: "commit hash"},
		{name: "ambiguous change id prefix", selector: "I", want: "ambiguous"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			_, err := runCLI(t, dir, "retry", tc.selector)
			require.ErrorContains(t, err, tc.want)
		})
	}
}

func commitMessage(t *testing.T, repo *git.Repository, message string) string {
	t.Helper()
	wt, err := repo.Worktree()
	require.NoError(t, err)
	hash, err := wt.Commit(message, &git.CommitOptions{
		Author:            new(object.Signature{Name: "Test", Email: "test@example.com", When: time.Now()}),
		AllowEmptyCommits: true,
	})
	require.NoError(t, err)
	require.NotEqual(t, plumbing.ZeroHash, hash)
	return hash.String()
}

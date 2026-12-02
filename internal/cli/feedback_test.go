package cli_test

import (
	json "encoding/json/v2"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/go-git/go-git/v6"
	"github.com/go-git/go-git/v6/plumbing/object"
	"github.com/stretchr/testify/require"

	"github.com/nnutter/tillit/internal/validator"
)

func TestFeedbackReportsGoFailureWithoutRunningChecks(t *testing.T) {
	dir := cleanRepo(t)
	writeConfig(t, dir, []string{"go", "test", "-short", "-run", "TestExample|TestOrderDependent", "./..."}, "")
	head := commitFailingGoTest(t, dir)

	pending := execute(t, dir, "feedback", "--json")
	require.Contains(t, pending, `"validation":"pending"`)
	_, err := validator.ValidateBranch(t.Context(), dir)
	require.NoError(t, err)
	info, err := os.Stat(filepath.Join(dir, ".git", "tillit", "state.db"))
	require.NoError(t, err)
	require.Equal(t, os.FileMode(0o600), info.Mode().Perm())

	// Feedback must not invoke the toolchain again, even if it's available.
	t.Setenv("GOFLAGS", "-unrecognized-test-option")
	out := execute(t, dir, "feedback", "--json")
	var report struct {
		Version int            `json:"version"`
		Summary map[string]int `json:"summary"`
		Commits []struct {
			Hash     string              `json:"commit"`
			Base     bool                `json:"base"`
			State    string              `json:"validation"`
			Evidence *validator.Evidence `json:"evidence"`
		} `json:"commits"`
	}
	require.NoError(t, json.Unmarshal([]byte(out), &report))
	require.Equal(t, 1, report.Version)
	require.Equal(t, 1, report.Summary["passed"])
	require.Equal(t, 1, report.Summary["failed"])
	require.Len(t, report.Commits, 2)
	require.True(t, report.Commits[0].Base)
	require.Equal(t, "passed", report.Commits[0].State)
	commit := report.Commits[1]
	require.Equal(t, head, commit.Hash)
	require.Equal(t, "failed", commit.State)
	require.NotNil(t, commit.Evidence)
	require.True(t, commit.Evidence.OutputTruncated)
	require.NotContains(t, commit.Evidence.Output, "intentional failure")
	require.Equal(t, []string{"go", "test", "-json", "-short", "-run", "TestExample|TestOrderDependent", "./..."}, commit.Evidence.Command)
	require.Len(t, commit.Evidence.Failures, 3)
	testFailures := checkBuildFailure(t, commit.Evidence.Failures)
	checkIsolatedFailure(t, testFailures[0])
	checkOrderDependentFailure(t, testFailures[1])
	require.Contains(t, execute(t, dir, "feedback"), "intentional failure")
}

func TestFeedbackExplainsFailedBaseCommit(t *testing.T) {
	dir := cleanRepo(t)
	writeConfig(t, dir, []string{"false"}, "")
	repo, err := git.PlainOpen(dir)
	require.NoError(t, err)
	defer func() { _ = repo.Close() }()
	wt, err := repo.Worktree()
	require.NoError(t, err)
	_, err = wt.Commit("feature change", &git.CommitOptions{
		Author:            new(object.Signature{Name: "Test", Email: "test@example.com", When: time.Now()}),
		AllowEmptyCommits: true,
	})
	require.NoError(t, err)
	_, err = validator.ValidateBranch(t.Context(), dir)
	require.NoError(t, err)

	rawJSON := execute(t, dir, "feedback", "--json")
	var report struct {
		Commits []struct {
			Base  bool   `json:"base"`
			State string `json:"validation"`
			Note  string `json:"note"`
		} `json:"commits"`
	}
	require.NoError(t, json.Unmarshal([]byte(rawJSON), &report))
	require.Len(t, report.Commits, 2)
	require.True(t, report.Commits[0].Base)
	require.Equal(t, "failed", report.Commits[0].State)
	require.Contains(t, report.Commits[0].Note, "cannot be amended")
	require.Contains(t, report.Commits[0].Note, "first in Git history")
	require.False(t, report.Commits[1].Base)
	require.Empty(t, report.Commits[1].Note)

	plain := execute(t, dir, "feedback")
	require.Contains(t, plain, "(base): validation command failed")
	require.Contains(t, plain, "cannot be amended")
	require.Contains(t, plain, "first in Git history")
}

func checkBuildFailure(t *testing.T, failures []validator.Failure) []validator.Failure {
	t.Helper()
	var tests []validator.Failure
	for _, failure := range failures {
		if failure.Kind == "test" {
			tests = append(tests, failure)
			continue
		}
		require.Equal(t, "build", failure.Kind)
		require.Contains(t, failure.Package, "/broken")
		require.Contains(t, failure.Output, "undefined: missing")
	}
	require.Len(t, tests, 2)
	return tests
}

func checkIsolatedFailure(t *testing.T, failure validator.Failure) {
	t.Helper()
	require.Equal(t, "test", failure.Kind)
	require.Equal(t, "example.com/fixture", failure.Package)
	require.Equal(t, "TestExample/fail+[case]", failure.Test)
	require.Contains(t, failure.Output, "intentional failure")
	require.NotContains(t, failure.Output, "passing sibling")
	require.Len(t, failure.Reproductions, 1)
	rerun := failure.Reproductions[0]
	require.Equal(t, []string{"go", "test", "-json", "-count=1", "-short", "-run", `^TestExample$/^fail\+\[case\]$`, "example.com/fixture"}, rerun.Command)
	require.Equal(t, "reproduced", rerun.State, "%s", rerun.Output)
	require.Contains(t, rerun.Output, "intentional failure")
	require.NotContains(t, rerun.Output, "passing sibling")
}

func checkOrderDependentFailure(t *testing.T, failure validator.Failure) {
	t.Helper()
	require.Equal(t, "TestOrderDependent", failure.Test)
	require.Len(t, failure.Reproductions, 2)
	require.Equal(t, "passed", failure.Reproductions[0].State)
	broader := failure.Reproductions[1]
	require.Equal(t, "reproduced", broader.State, "%s", broader.Output)
	require.Contains(t, broader.Command, "TestExample|TestOrderDependent")
	require.Contains(t, broader.TestOutput, "earlier test changed the result")
}

func commitFailingGoTest(t *testing.T, dir string) string {
	t.Helper()
	const source = `package p
import (
	"strings"
	"testing"
)
var earlierTestRan bool
func TestExample(t *testing.T) {
	earlierTestRan = true
	t.Run("passing", func(t *testing.T) {
		for range 300 {
			t.Log("passing sibling", strings.Repeat("x", 4096))
		}
	})
	t.Run("fail+[case]", func(t *testing.T) { t.Error("intentional failure") })
}
func TestOrderDependent(t *testing.T) {
	if earlierTestRan && testing.Short() {
		t.Error("earlier test changed the result")
	}
}
`
	repo, err := git.PlainOpen(dir)
	require.NoError(t, err)
	defer func() { _ = repo.Close() }()
	wt, err := repo.Worktree()
	require.NoError(t, err)
	for name, body := range map[string]string{
		"go.mod":           "module example.com/fixture\n\ngo 1.25\n",
		"main_test.go":     source,
		"broken/broken.go": "package broken\nvar _ = missing\n",
	} {
		path := filepath.Join(dir, name)
		require.NoError(t, os.MkdirAll(filepath.Dir(path), 0o755))
		require.NoError(t, os.WriteFile(path, []byte(body), 0o644))
		_, err := wt.Add(name)
		require.NoError(t, err)
	}
	head, err := wt.Commit("add failing test", &git.CommitOptions{
		Author: new(object.Signature{Name: "Test", Email: "test@example.com", When: time.Now()}),
	})
	require.NoError(t, err)
	return head.String()
}

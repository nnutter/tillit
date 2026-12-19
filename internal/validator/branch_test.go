package validator_test

import (
	"encoding/json/v2"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/nnutter/gittest"

	"github.com/nnutter/tillit/internal/repository"
	"github.com/nnutter/tillit/internal/validator"
)

func TestValidateBranchRetriesInfrastructureErrors(t *testing.T) {
	gittest.WithSetenvEnviron(t)
	dir := t.TempDir()
	t.Setenv("HOME", t.TempDir())
	t.Setenv("GIT_CONFIG_GLOBAL", filepath.Join(dir, "missing"))
	t.Setenv("GIT_CONFIG_NOSYSTEM", "1")
	runGit(t, dir, "init", "-b", "feature")
	runGit(t, dir, "config", "user.name", "Test")
	runGit(t, dir, "config", "user.email", "test@example.com")
	runGit(t, dir, "commit", "--allow-empty", "-m", "base")
	base := strings.TrimSpace(runGit(t, dir, "rev-parse", "HEAD"))
	runGit(t, dir, "update-ref", "refs/remotes/origin/main", base)
	runGit(t, dir, "symbolic-ref", "refs/remotes/origin/HEAD", "refs/remotes/origin/main")
	runGit(t, dir, "config", "branch.feature.remote", ".")
	runGit(t, dir, "config", "branch.feature.merge", "refs/remotes/origin/main")
	script := filepath.Join(t.TempDir(), "check")
	data, err := json.Marshal(map[string]any{"validate": map[string]any{"command": []string{script}}})
	require.NoError(t, err)
	writeFile(t, filepath.Join(dir, ".tillit", "config.json"), string(data))
	runGit(t, dir, "add", ".tillit/config.json")
	runGit(t, dir, "commit", "-m", "check")
	gitDir := strings.TrimSpace(runGit(t, dir, "rev-parse", "--absolute-git-dir"))
	dest, err := repository.CheckoutDir(gitDir)
	require.NoError(t, err)
	writeFile(t, dest, "blocks checkout")

	result, err := validator.ValidateBranch(t.Context(), dir)
	require.NoError(t, err)
	require.Len(t, result.Outcomes, 2)
	require.True(t, result.Outcomes[0].Base)
	require.Equal(t, validator.StateError{}, result.Outcomes[1].State)
	report, err := validator.ReportBranch(t.Context(), dir)
	require.NoError(t, err)
	require.Equal(t, result.Outcomes, report.Outcomes)

	require.NoError(t, os.Remove(dest))
	result, err = validator.ValidateBranch(t.Context(), dir)
	require.NoError(t, err)
	require.Equal(t, validator.StateError{}, result.Outcomes[1].State)
	require.Contains(t, result.Outcomes[1].Error, script)
	report, err = validator.ReportBranch(t.Context(), dir)
	require.NoError(t, err)
	require.Equal(t, result.Outcomes, report.Outcomes)

	writeFile(t, script, "#!/bin/sh\nexit 0\n")
	require.NoError(t, os.Chmod(script, 0o755))
	result, err = validator.ValidateBranch(t.Context(), dir)
	require.NoError(t, err)
	require.Equal(t, validator.StatePassed{}, result.Outcomes[1].State)
	require.Empty(t, result.Outcomes[1].Error)
	report, err = validator.ReportBranch(t.Context(), dir)
	require.NoError(t, err)
	require.Equal(t, result.Outcomes, report.Outcomes)
}

func TestValidateBranchHistoricalConfigAndCache(t *testing.T) {
	gittest.WithSetenvEnviron(t)
	dir := t.TempDir()
	t.Setenv("HOME", t.TempDir())
	t.Setenv("GIT_CONFIG_GLOBAL", filepath.Join(dir, "missing"))
	t.Setenv("GIT_CONFIG_NOSYSTEM", "1")
	runGit(t, dir, "init", "-b", "feature")
	runGit(t, dir, "config", "user.name", "Test")
	runGit(t, dir, "config", "user.email", "test@example.com")
	runGit(t, dir, "commit", "--allow-empty", "-m", "base")
	base := strings.TrimSpace(runGit(t, dir, "rev-parse", "HEAD"))
	runGit(t, dir, "update-ref", "refs/remotes/origin/main", base)
	runGit(t, dir, "symbolic-ref", "refs/remotes/origin/HEAD", "refs/remotes/origin/main")
	runGit(t, dir, "config", "branch.feature.remote", ".")
	runGit(t, dir, "config", "branch.feature.merge", "refs/remotes/origin/main")
	log := filepath.Join(t.TempDir(), "log")
	script := filepath.Join(t.TempDir(), "check")
	writeFile(t, script, "#!/bin/sh\nprintf '%s %s %s\\n' \"$(git rev-parse HEAD)\" \"$PWD\" \"$1\" >> \""+log+"\"\n[ \"$1\" != fail ]\n")
	configPath := filepath.Join(dir, ".tillit", "config.json")
	writeBranchConfig := func(value string) {
		t.Helper()
		data, err := json.Marshal(map[string]any{"validate": map[string]any{"command": []string{"sh", script, value}}})
		require.NoError(t, err)
		require.NoError(t, os.MkdirAll(filepath.Dir(configPath), 0o755))
		require.NoError(t, os.WriteFile(configPath, data, 0o644))
		runGit(t, dir, "add", ".tillit/config.json")
	}
	writeBranchConfig("pass")
	runGit(t, dir, "commit", "-m", "passes")
	first := strings.TrimSpace(runGit(t, dir, "rev-parse", "HEAD"))
	writeBranchConfig("fail")
	runGit(t, dir, "commit", "-m", "fails")
	second := strings.TrimSpace(runGit(t, dir, "rev-parse", "HEAD"))
	linked := filepath.Join(t.TempDir(), "linked")
	runGit(t, dir, "checkout", "--detach", base)
	runGit(t, dir, "worktree", "add", linked, "feature")
	writeFile(t, filepath.Join(linked, "dirty"), "preserve")
	before := runGit(t, linked, "status", "--porcelain")
	report, err := validator.ReportBranch(t.Context(), linked)
	require.NoError(t, err)
	require.Len(t, report.Outcomes, 3)
	require.Equal(t, base, report.Outcomes[0].Hash)
	require.True(t, report.Outcomes[0].Base)
	require.Equal(t, validator.StateError{}, report.Outcomes[0].State)
	require.Equal(t, first, report.Outcomes[1].Hash)
	require.Equal(t, second, report.Outcomes[2].Hash)
	require.Equal(t, validator.StatePending{}, report.Outcomes[1].State)
	require.Equal(t, validator.StatePending{}, report.Outcomes[2].State)
	_, err = os.Stat(log)
	require.ErrorIs(t, err, os.ErrNotExist)
	result, err := validator.ValidateBranch(t.Context(), linked)
	require.NoError(t, err)
	require.Equal(t, second, result.Snapshot.Head)
	require.Len(t, result.Outcomes, 3)
	require.Equal(t, first, result.Outcomes[1].TestedTip)
	require.Equal(t, second, result.Outcomes[2].TestedTip)
	require.Equal(t, validator.StatePassed{}, result.Outcomes[1].State)
	require.Equal(t, validator.StateFailed{}, result.Outcomes[2].State)
	lines := logLines(t, log)
	require.Len(t, lines, 2)
	require.Contains(t, lines[0], first+" ")
	require.Contains(t, lines[0], " pass")
	require.Contains(t, lines[1], second+" ")
	require.Contains(t, lines[1], " fail")
	require.NotContains(t, lines[0], linked)
	gitDir := strings.TrimSpace(runGit(t, linked, "rev-parse", "--absolute-git-dir"))
	dest, err := repository.CheckoutDir(gitDir)
	require.NoError(t, err)
	marker := filepath.Join(dest, "cached-validation-marker")
	writeFile(t, marker, "preserve")
	cached, err := validator.ValidateBranch(t.Context(), linked)
	require.NoError(t, err)
	require.Equal(t, result.Outcomes, cached.Outcomes)
	require.Equal(t, "preserve", readFile(t, marker))
	require.Equal(t, lines, logLines(t, log))
	require.Equal(t, before, runGit(t, linked, "status", "--porcelain"))
	require.Equal(t, "preserve", readFile(t, filepath.Join(linked, "dirty")))
	require.Equal(t, second, strings.TrimSpace(runGit(t, linked, "rev-parse", "HEAD")))
	report, err = validator.ReportBranch(t.Context(), linked)
	require.NoError(t, err)
	require.Equal(t, result.Outcomes, report.Outcomes)
	require.Equal(t, lines, logLines(t, log))
	require.Equal(t, before, runGit(t, linked, "status", "--porcelain"))

	// A malformed historical file must not prevent later commits from running.
	writeFile(t, filepath.Join(linked, ".tillit", "config.json"), "{")
	runGit(t, linked, "add", ".tillit/config.json")
	runGit(t, linked, "commit", "-m", "bad config")
	bad := strings.TrimSpace(runGit(t, linked, "rev-parse", "HEAD"))
	runGit(t, linked, "rm", ".tillit/config.json")
	runGit(t, linked, "commit", "-m", "external config")
	last := strings.TrimSpace(runGit(t, linked, "rev-parse", "HEAD"))
	external := filepath.Join(gitDir, "tillit", "config.json")
	writeExternal := func(value string) {
		t.Helper()
		data, marshalErr := json.Marshal(map[string]any{"validate": map[string]any{"command": []string{"sh", script, value}}})
		require.NoError(t, marshalErr)
		require.NoError(t, os.MkdirAll(filepath.Dir(external), 0o755))
		require.NoError(t, os.WriteFile(external, data, 0o644))
	}
	writeExternal("fail")
	result, err = validator.ValidateBranchWithOptions(t.Context(), linked, validator.ValidateOptions{Eager: true})
	require.NoError(t, err)
	require.Equal(t, validator.StateFailed{}, result.Outcomes[0].State)
	require.Equal(t, bad, result.Outcomes[3].Hash)
	require.Equal(t, validator.StateError{}, result.Outcomes[3].State)
	require.Equal(t, last, result.Outcomes[4].Hash)
	require.Equal(t, validator.StateFailed{}, result.Outcomes[4].State)
	require.Len(t, logLines(t, log), 4)
	_, err = validator.ValidateBranchWithOptions(t.Context(), linked, validator.ValidateOptions{Eager: true})
	require.NoError(t, err)
	require.Len(t, logLines(t, log), 4)
	writeExternal("pass")
	report, err = validator.ReportBranch(t.Context(), linked)
	require.NoError(t, err)
	require.Equal(t, validator.StatePending{}, report.Outcomes[0].State)
	require.Equal(t, validator.StateError{}, report.Outcomes[3].State)
	require.Equal(t, validator.StatePending{}, report.Outcomes[4].State)
	require.Len(t, logLines(t, log), 4)
	result, err = validator.ValidateBranchWithOptions(t.Context(), linked, validator.ValidateOptions{Eager: true})
	require.NoError(t, err)
	require.Equal(t, validator.StatePassed{}, result.Outcomes[0].State)
	require.Equal(t, validator.StatePassed{}, result.Outcomes[4].State)
	require.Len(t, logLines(t, log), 6)
}

func TestReportBranchGroupsFixupsIntoOneStack(t *testing.T) {
	gittest.WithSetenvEnviron(t)
	dir := t.TempDir()
	t.Setenv("HOME", t.TempDir())
	t.Setenv("GIT_CONFIG_GLOBAL", filepath.Join(dir, "missing"))
	t.Setenv("GIT_CONFIG_NOSYSTEM", "1")
	runGit(t, dir, "init", "-b", "feature")
	runGit(t, dir, "config", "user.name", "Test")
	runGit(t, dir, "config", "user.email", "test@example.com")
	runGit(t, dir, "commit", "--allow-empty", "-m", "base")
	base := strings.TrimSpace(runGit(t, dir, "rev-parse", "HEAD"))
	runGit(t, dir, "update-ref", "refs/remotes/origin/main", base)
	runGit(t, dir, "config", "branch.feature.remote", ".")
	runGit(t, dir, "config", "branch.feature.merge", "refs/remotes/origin/main")
	writeFile(t, filepath.Join(dir, "a.txt"), "one\n")
	runGit(t, dir, "add", ".")
	runGit(t, dir, "commit", "-m", "add a")
	writeFile(t, filepath.Join(dir, "a.txt"), "two\n")
	runGit(t, dir, "commit", "-a", "-m", "fixup! add a")
	tip := strings.TrimSpace(runGit(t, dir, "rev-parse", "HEAD"))

	report, err := validator.ReportBranch(t.Context(), dir)
	require.NoError(t, err)
	require.Len(t, report.Outcomes, 2)
	require.True(t, report.Outcomes[0].Base)
	require.Equal(t, base, report.Outcomes[0].Hash)
	require.Equal(t, tip, report.Outcomes[1].Hash)
	require.Equal(t, "add a", report.Outcomes[1].Subject)
}

func TestResetValidation(t *testing.T) {
	dir := validationRepo(t)

	marker := filepath.Join(t.TempDir(), "should-pass")
	script := filepath.Join(t.TempDir(), "check")
	writeFile(t, script, "#!/bin/sh\n[ \"$1\" = pass ] || [ -f \""+marker+"\" ]\n")

	writeConfig := func(mode string) {
		t.Helper()
		data, err := json.Marshal(map[string]any{"validate": map[string]any{"command": []string{"sh", script, mode}, "triggers": []string{"change"}}})
		require.NoError(t, err)
		writeFile(t, filepath.Join(dir, ".tillit", "config.json"), string(data))
		runGit(t, dir, "add", ".tillit/config.json")
	}
	writeConfig("pass")
	runGit(t, dir, "commit", "-m", "passes")
	passedHash := strings.TrimSpace(runGit(t, dir, "rev-parse", "HEAD"))

	writeConfig("flaky")
	runGit(t, dir, "commit", "-m", stackMessage("flaky", true))
	failedHash := strings.TrimSpace(runGit(t, dir, "rev-parse", "HEAD"))

	// Resetting before any state database exists is a safe no-op.
	reset, err := validator.ResetValidation(t.Context(), dir, failedHash)
	require.NoError(t, err)
	require.False(t, reset)

	result, err := validator.ValidateBranch(t.Context(), dir)
	require.NoError(t, err)
	require.Equal(t, validator.StatePassed{}, result.Outcomes[1].State)
	require.Equal(t, validator.StateFailed{}, result.Outcomes[2].State)

	// Resetting a passed commit schedules it to re-run.
	reset, err = validator.ResetValidation(t.Context(), dir, passedHash)
	require.NoError(t, err)
	require.True(t, reset)
	pendingPassed, err := validator.ReportBranch(t.Context(), dir)
	require.NoError(t, err)
	require.Equal(t, validator.StatePending{}, pendingPassed.Outcomes[1].State)

	// The failed run still supplies the comparison while retry is pending.
	reset, err = validator.ResetValidation(t.Context(), dir, failedHash)
	require.NoError(t, err)
	require.True(t, reset)
	pending, err := validator.ReportBranch(t.Context(), dir)
	require.NoError(t, err)
	require.Equal(t, validator.StatePending{}, pending.Outcomes[2].State)
	require.Equal(t, result.Outcomes[2].Identities, pending.Outcomes[2].Identities)
	result, err = validator.ValidateBranch(t.Context(), dir)
	require.NoError(t, err)
	require.Equal(t, validator.StatePassed{}, result.Outcomes[1].State)
	require.Equal(t, validator.StateFailed{}, result.Outcomes[2].State)

	runGit(t, dir, "commit", "--amend", "-m", stackMessage("rewritten flaky", true))
	current := strings.TrimSpace(runGit(t, dir, "rev-parse", "HEAD"))
	report, err := validator.ReportEvidence(t.Context(), dir)
	require.NoError(t, err)
	require.Equal(t, current, report.Outcomes[2].Hash)
	require.Equal(t, failedHash, report.Outcomes[2].TestedTip)
	require.Equal(t, validator.StateFailed{}, report.Outcomes[2].State)
	require.NotNil(t, report.Outcomes[2].Evidence)

	reset, err = validator.ResetValidation(t.Context(), dir, current)
	require.NoError(t, err)
	require.True(t, reset)

	report, err = validator.ReportBranch(t.Context(), dir)
	require.NoError(t, err)
	require.Equal(t, validator.StatePassed{}, report.Outcomes[1].State)
	require.Equal(t, validator.StatePending{}, report.Outcomes[2].State)
	require.Empty(t, report.Outcomes[2].Error)

	// Subsequent validation reruns the reset commit and observes the new outcome.
	writeFile(t, marker, "ok")
	result, err = validator.ValidateBranch(t.Context(), dir)
	require.NoError(t, err)
	require.Equal(t, validator.StatePassed{}, result.Outcomes[1].State)
	require.Equal(t, validator.StatePassed{}, result.Outcomes[2].State)
	require.Equal(t, current, result.Outcomes[2].TestedTip)
}

func TestValidateBranchSetsGitHubEnv(t *testing.T) {
	type testCase struct {
		name         string
		upstreamRef  string
		expectedBase string
	}
	cases := []testCase{
		{
			name:         "origin remote branch",
			upstreamRef:  "refs/remotes/origin/main",
			expectedBase: "main",
		},
		{
			name:         "remote branch with slash",
			upstreamRef:  "refs/remotes/origin/release/v1",
			expectedBase: "release/v1",
		},
		{
			name:         "non-origin remote branch",
			upstreamRef:  "refs/remotes/upstream/master",
			expectedBase: "master",
		},
		{
			name:         "local upstream branch",
			upstreamRef:  "refs/heads/main",
			expectedBase: "main",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			gittest.WithSetenvEnviron(t)
			t.Setenv("GITHUB_BASE_REF", "inherited-base")
			t.Setenv("GITHUB_REF", "refs/heads/inherited")

			dir := t.TempDir()
			t.Setenv("HOME", t.TempDir())
			t.Setenv("GIT_CONFIG_GLOBAL", filepath.Join(dir, "missing"))
			t.Setenv("GIT_CONFIG_NOSYSTEM", "1")
			runGit(t, dir, "init", "-b", "feature")
			runGit(t, dir, "config", "user.name", "Test")
			runGit(t, dir, "config", "user.email", "test@example.com")
			runGit(t, dir, "commit", "--allow-empty", "-m", "base")
			runGit(t, dir, "update-ref", tc.upstreamRef, "HEAD")
			runGit(t, dir, "config", "branch.feature.remote", ".")
			runGit(t, dir, "config", "branch.feature.merge", tc.upstreamRef)

			logPath := filepath.Join(t.TempDir(), "env.log")
			script := filepath.Join(t.TempDir(), "check")
			writeFile(t, script, "#!/bin/sh\nprintf '%s %s\\n' \"$GITHUB_BASE_REF\" \"$GITHUB_REF\" >> \""+logPath+"\"\n")
			data, err := json.Marshal(map[string]any{"validate": map[string]any{"command": []string{"sh", script}}})
			require.NoError(t, err)
			writeFile(t, filepath.Join(dir, ".tillit", "config.json"), string(data))
			runGit(t, dir, "add", ".tillit/config.json")
			runGit(t, dir, "commit", "-m", "first")
			first := strings.TrimSpace(runGit(t, dir, "rev-parse", "HEAD"))

			writeFile(t, filepath.Join(dir, "file.txt"), "hello\n")
			runGit(t, dir, "add", "file.txt")
			runGit(t, dir, "commit", "-m", "second")
			second := strings.TrimSpace(runGit(t, dir, "rev-parse", "HEAD"))

			result, err := validator.ValidateBranch(t.Context(), dir)
			require.NoError(t, err)
			require.Len(t, result.Outcomes, 3)
			require.True(t, result.Outcomes[0].Base)
			require.Equal(t, validator.StatePassed{}, result.Outcomes[1].State)
			require.Equal(t, validator.StatePassed{}, result.Outcomes[2].State)

			require.Equal(t, []string{
				tc.expectedBase + " " + first,
				tc.expectedBase + " " + second,
			}, logLines(t, logPath))
		})
	}
}

func TestValidateBranchStopsAfterFailedBaseUnlessEager(t *testing.T) {
	dir := validationRepo(t)
	logPath := filepath.Join(t.TempDir(), "runs.log")
	script := filepath.Join(t.TempDir(), "check")
	writeFile(t, script, "#!/bin/sh\nprintf '%s\\n' \"$(git rev-parse HEAD)\" >> \""+logPath+"\"\n[ -f fixed.txt ]\n")
	data, err := json.Marshal(map[string]any{"validate": map[string]any{"command": []string{"sh", script}}})
	require.NoError(t, err)
	writeFile(t, filepath.Join(dir, ".git", "tillit", "config.json"), string(data))

	base := strings.TrimSpace(runGit(t, dir, "rev-parse", "HEAD"))
	writeFile(t, filepath.Join(dir, "fixed.txt"), "ok\n")
	runGit(t, dir, "add", "fixed.txt")
	runGit(t, dir, "commit", "-m", "fix upstream failure")
	fix := strings.TrimSpace(runGit(t, dir, "rev-parse", "HEAD"))

	result, err := validator.ValidateBranch(t.Context(), dir)
	require.NoError(t, err)
	require.True(t, result.Settled())
	require.Len(t, result.Outcomes, 2)
	require.True(t, result.Outcomes[0].Base)
	require.Equal(t, validator.StateFailed{}, result.Outcomes[0].State)
	require.Empty(t, result.Outcomes[0].Identities.Warning)
	require.False(t, result.Outcomes[1].Base)
	require.Equal(t, validator.StatePending{}, result.Outcomes[1].State)
	require.Equal(t, []string{base}, logLines(t, logPath))

	// A subsequent default pass sees the cached base failure and keeps later stacks pending.
	cached, err := validator.ValidateBranch(t.Context(), dir)
	require.NoError(t, err)
	require.True(t, cached.Settled())
	require.Equal(t, validator.StateFailed{}, cached.Outcomes[0].State)
	require.Equal(t, validator.StatePending{}, cached.Outcomes[1].State)
	require.Equal(t, []string{base}, logLines(t, logPath))

	// Eager validation continues past the failed base commit.
	eager, err := validator.ValidateBranchWithOptions(t.Context(), dir, validator.ValidateOptions{Eager: true})
	require.NoError(t, err)
	require.True(t, eager.Settled())
	require.Equal(t, validator.StateFailed{}, eager.Outcomes[0].State)
	require.Equal(t, validator.StatePassed{}, eager.Outcomes[1].State)
	require.Equal(t, "Change-Id is missing", eager.Outcomes[1].Identities.Warning)
	require.Equal(t, []string{base, fix}, logLines(t, logPath))
}

func TestValidateBranchStopsAfterBranchFailureUnlessEagerOrSkipped(t *testing.T) {
	dir := validationRepo(t)
	logPath := filepath.Join(t.TempDir(), "runs.log")
	script := filepath.Join(t.TempDir(), "check")
	writeFile(t, script, "#!/bin/sh\nprintf '%s\\n' \"$(git rev-parse HEAD)\" >> \""+logPath+"\"\n[ ! -f broken.txt ] || [ -f fixed.txt ]\n")
	data, err := json.Marshal(map[string]any{"validate": map[string]any{"command": []string{"sh", script}}})
	require.NoError(t, err)
	writeFile(t, filepath.Join(dir, ".git", "tillit", "config.json"), string(data))

	base := strings.TrimSpace(runGit(t, dir, "rev-parse", "HEAD"))
	writeFile(t, filepath.Join(dir, "broken.txt"), "fail\n")
	runGit(t, dir, "add", "broken.txt")
	runGit(t, dir, "commit", "-m", "introduce failure")
	broken := strings.TrimSpace(runGit(t, dir, "rev-parse", "HEAD"))

	writeFile(t, filepath.Join(dir, "fixed.txt"), "ok\n")
	runGit(t, dir, "add", "fixed.txt")
	runGit(t, dir, "commit", "-m", "pending follow-up")
	followUp := strings.TrimSpace(runGit(t, dir, "rev-parse", "HEAD"))

	first, err := validator.ValidateBranch(t.Context(), dir)
	require.NoError(t, err)
	require.True(t, first.Settled())
	require.Len(t, first.Outcomes, 3)
	require.Equal(t, validator.StatePassed{}, first.Outcomes[0].State)
	require.Equal(t, validator.StateFailed{}, first.Outcomes[1].State)
	require.Equal(t, validator.StatePending{}, first.Outcomes[2].State)
	require.Equal(t, []string{base, broken}, logLines(t, logPath))

	// Cached failures still stop default validation so pending commits do not run.
	second, err := validator.ValidateBranch(t.Context(), dir)
	require.NoError(t, err)
	require.True(t, second.Settled())
	require.Equal(t, validator.StatePassed{}, second.Outcomes[0].State)
	require.Equal(t, validator.StateFailed{}, second.Outcomes[1].State)
	require.Equal(t, validator.StatePending{}, second.Outcomes[2].State)
	require.Equal(t, []string{base, broken}, logLines(t, logPath))

	// Skipping the failing stack unblocks downstream validation in default mode.
	require.NoError(t, validator.SkipStackValidation(t.Context(), dir, first.Snapshot.Stacks[1]))
	unblocked, err := validator.ValidateBranch(t.Context(), dir)
	require.NoError(t, err)
	require.True(t, unblocked.Settled())
	require.Equal(t, validator.StatePassed{}, unblocked.Outcomes[0].State)
	require.Equal(t, validator.StateSkipped{}, unblocked.Outcomes[1].State)
	require.Equal(t, validator.StatePassed{}, unblocked.Outcomes[2].State)
	require.Equal(t, []string{base, broken, followUp}, logLines(t, logPath))
}

func TestValidateBranchSetsGoMaxProcs(t *testing.T) {
	t.Setenv("GOMAXPROCS", "8")

	dir := validationRepo(t)
	logPath := filepath.Join(t.TempDir(), "gomaxprocs.log")
	script := filepath.Join(t.TempDir(), "check")
	writeFile(t, script, "#!/bin/sh\nprintf '%s\\n' \"$GOMAXPROCS\" >> \""+logPath+"\"\n")
	data, err := json.Marshal(map[string]any{"validate": map[string]any{"command": []string{"sh", script}}})
	require.NoError(t, err)
	writeFile(t, filepath.Join(dir, ".git", "tillit", "config.json"), string(data))

	writeFile(t, filepath.Join(dir, "file.txt"), "hello\n")
	runGit(t, dir, "add", "file.txt")
	runGit(t, dir, "commit", "-m", "check gomaxprocs")

	result, err := validator.ValidateBranch(t.Context(), dir)
	require.NoError(t, err)
	require.Len(t, result.Outcomes, 2)
	require.Equal(t, validator.StatePassed{}, result.Outcomes[0].State)
	require.Equal(t, validator.StatePassed{}, result.Outcomes[1].State)
	require.Equal(t, []string{"2", "2"}, logLines(t, logPath))
}

func TestValidateBranchHonorsGlobalMaxValidations(t *testing.T) {
	gittest.WithSetenvEnviron(t)
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("GIT_CONFIG_GLOBAL", filepath.Join(home, "missing"))
	t.Setenv("GIT_CONFIG_NOSYSTEM", "1")
	writeFile(t, filepath.Join(home, ".config", "tillit", "config.json"), `{"limits": {"max_validations": 1}}`)
	release := filepath.Join(t.TempDir(), "release")
	script := `touch "$1"; while [ ! -f "$2" ]; do sleep 0.02; done`
	newRepo := func(start string) string {
		t.Helper()
		dir := t.TempDir()
		runGit(t, dir, "init", "-b", "feature")
		runGit(t, dir, "config", "user.name", "Test")
		runGit(t, dir, "config", "user.email", "test@example.com")
		runGit(t, dir, "commit", "--allow-empty", "-m", "base")
		base := strings.TrimSpace(runGit(t, dir, "rev-parse", "HEAD"))
		runGit(t, dir, "update-ref", "refs/remotes/origin/main", base)
		runGit(t, dir, "config", "branch.feature.remote", ".")
		runGit(t, dir, "config", "branch.feature.merge", "refs/remotes/origin/main")
		runGit(t, dir, "commit", "--allow-empty", "-m", "change")
		data, err := json.Marshal(map[string]any{"validate": map[string]any{
			"command": []string{"sh", "-c", script, "sh", start, release},
		}})
		require.NoError(t, err)
		writeFile(t, filepath.Join(dir, ".git", "tillit", "config.json"), string(data))
		return dir
	}

	firstStart := filepath.Join(t.TempDir(), "first-started")
	secondStart := filepath.Join(t.TempDir(), "second-started")
	firstRepo := newRepo(firstStart)
	secondRepo := newRepo(secondStart)

	firstDone := make(chan error, 1)
	go func() {
		_, err := validator.ValidateBranch(t.Context(), firstRepo)
		firstDone <- err
	}()
	require.Eventually(t, func() bool {
		_, err := os.Stat(firstStart)
		return err == nil
	}, 5*time.Second, 10*time.Millisecond, "first validation did not start")

	secondDone := make(chan error, 1)
	go func() {
		_, err := validator.ValidateBranch(t.Context(), secondRepo)
		secondDone <- err
	}()
	time.Sleep(250 * time.Millisecond)
	_, err := os.Stat(secondStart)
	require.ErrorIs(t, err, os.ErrNotExist, "second validation started while the only slot was held")

	writeFile(t, release, "go\n")
	require.NoError(t, <-firstDone)
	require.NoError(t, <-secondDone)
	_, err = os.Stat(secondStart)
	require.NoError(t, err, "second validation did not run after the slot was released")
}

func TestValidateBranchAppliesConfiguredEnv(t *testing.T) {
	t.Setenv("ANALYSIS_CONTEXT", "local")

	dir := validationRepo(t)
	logPath := filepath.Join(t.TempDir(), "env.log")
	script := filepath.Join(t.TempDir(), "check")
	writeFile(t, script, "#!/bin/sh\nprintf '%s\\n' \"$ANALYSIS_CONTEXT\" >> \""+logPath+"\"\n")
	configPath := filepath.Join(dir, ".git", "tillit", "config.json")
	writeFile(t, configPath, validationConfigJSON(t, script, "ci"))
	writeFile(t, filepath.Join(dir, "file.txt"), "hello\n")
	runGit(t, dir, "add", "file.txt")
	runGit(t, dir, "commit", "-m", "configure env")

	result, err := validator.ValidateBranch(t.Context(), dir)
	require.NoError(t, err)
	require.Len(t, result.Outcomes, 2)
	require.Equal(t, validator.StatePassed{}, result.Outcomes[1].State)
	require.Equal(t, []string{"ci", "ci"}, logLines(t, logPath))

	// A changed environment is a different validation input, so it runs again.
	writeFile(t, configPath, validationConfigJSON(t, script, "other"))
	_, err = validator.ValidateBranch(t.Context(), dir)
	require.NoError(t, err)
	require.Equal(t, []string{"ci", "ci", "other", "other"}, logLines(t, logPath))
}

func validationConfigJSON(t *testing.T, script, context string) string {
	t.Helper()
	data, err := json.Marshal(map[string]any{"validate": map[string]any{
		"command": []string{"sh", script},
		"env":     map[string]string{"ANALYSIS_CONTEXT": context},
	}})
	require.NoError(t, err)
	return string(data)
}

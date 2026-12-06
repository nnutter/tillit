package validator_test

import (
	"database/sql"
	"encoding/json/v2"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/nnutter/tillit/internal/validator"
	"github.com/nnutter/tillit/internal/verifier"
)

func TestSkippedChecksFollowValidationTriggers(t *testing.T) {
	cases := []struct {
		name    string
		trigger string
		reuse   bool
	}{
		{name: "change matches after a message rewrite", trigger: "change", reuse: true},
		{name: "code reruns after a message rewrite", trigger: "code"},
		{name: "commits require the same stack", trigger: "commits"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			ctx := t.Context()
			dir := validationRepo(t)
			log := filepath.Join(t.TempDir(), "log")
			writeTriggerConfig(t, dir, log, "", []string{tc.trigger})
			writeFile(t, filepath.Join(dir, "file.txt"), "first\n")
			runGit(t, dir, "add", "file.txt")
			runGit(t, dir, "commit", "-m", stackMessage("first", true))

			before, err := validator.ReportBranch(ctx, dir)
			require.NoError(t, err)
			require.Len(t, before.Snapshot.Stacks, 2)
			require.NoError(t, validator.SkipStackValidation(ctx, dir, before.Snapshot.Stacks[1]))
			require.Equal(t, validator.StateSkipped{}, validateOne(t, dir).State)

			runGit(t, dir, "commit", "--amend", "-m", stackMessage("rewritten", true))
			current, err := validator.ReportBranch(ctx, dir)
			require.NoError(t, err)
			require.Len(t, current.Outcomes, 2)
			verification, err := verifier.VerifyBranch(ctx, dir)
			require.NoError(t, err)
			require.Len(t, verification.Outcomes, 2)
			require.NotNil(t, verification.Outcomes[1].Result)
			if tc.reuse {
				require.Equal(t, validator.StateSkipped{}, current.Outcomes[1].State)
				require.Equal(t, verifier.Skipped, verification.Outcomes[1].Result.Status)
				reset, err := validator.ResetValidation(ctx, dir, current.Outcomes[1].Hash)
				require.NoError(t, err)
				require.True(t, reset)
			} else {
				require.Equal(t, validator.StatePending{}, current.Outcomes[1].State)
				require.Equal(t, verifier.Bypassed, verification.Outcomes[1].Result.Status)
			}
			require.Equal(t, validator.StatePassed{}, validateOne(t, dir).State)
			require.Equal(t, []string{before.Snapshot.Base, current.Snapshot.Head}, logLines(t, log))
		})
	}
}

func TestValidationTriggersSelectCompletedRuns(t *testing.T) {
	cases := []struct {
		name          string
		triggers      []string
		changeID      bool
		editPatch     bool
		editMessage   bool
		reword        bool
		changeCommand bool
		reuse         bool
	}{
		{name: "default matches across a metadata rewrite", changeID: true, reuse: true},
		{name: "default runs for a message rewrite", changeID: true, editMessage: true},
		{name: "default runs for a reword commit", changeID: true, editMessage: true, reword: true},
		{name: "default runs for a patch edit", changeID: true, editPatch: true},
		{name: "commits runs for a metadata rewrite", triggers: []string{"commits"}, changeID: true},
		{name: "change ignores a message rewrite", triggers: []string{"change"}, changeID: true, editMessage: true, reuse: true},
		{name: "change ignores a patch edit", triggers: []string{"change"}, changeID: true, editPatch: true, reuse: true},
		{name: "code matches across a metadata rewrite", triggers: []string{"code"}, reuse: true},
		{name: "code runs for a message rewrite", triggers: []string{"code"}, editMessage: true},
		{name: "code runs for a patch edit", triggers: []string{"code"}, editPatch: true},
		{name: "change and code match across a metadata rewrite", triggers: []string{"change", "code"}, changeID: true, reuse: true},
		{name: "change and code run for a message rewrite", triggers: []string{"change", "code"}, changeID: true, editMessage: true},
		{name: "change and code both need to match", triggers: []string{"change", "code"}, changeID: true, editPatch: true},
		{name: "missing change falls back to commits", triggers: []string{"change"}},
		{name: "code still matches with no change ID", triggers: []string{"change", "code"}, reuse: true},
		{name: "different command needs its own run", triggers: []string{"change"}, changeID: true, changeCommand: true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			dir := validationRepo(t)
			log := filepath.Join(t.TempDir(), "log")
			writeTriggerConfig(t, dir, log, "", tc.triggers)
			path := filepath.Join(dir, "file.txt")
			writeFile(t, path, "first\n")
			runGit(t, dir, "add", "file.txt")
			runGit(t, dir, "commit", "--date=2026-01-01T00:00:00Z", "-m", stackMessage("first", tc.changeID))
			first := validateOne(t, dir)
			if tc.editPatch {
				writeFile(t, path, "edited\n")
				runGit(t, dir, "add", "file.txt")
			}
			if tc.changeCommand {
				writeTriggerConfig(t, dir, log, "changed", tc.triggers)
			}
			switch {
			case tc.reword:
				runGit(t, dir, "commit", "--allow-empty", "-m", "reword! first\n\n"+stackMessage("rewritten", tc.changeID))
			case tc.editMessage:
				runGit(t, dir, "commit", "--amend", "-m", stackMessage("rewritten", tc.changeID))
			default:
				runGit(t, dir, "commit", "--amend", "--no-edit", "--date=2026-01-02T00:00:00Z")
			}
			current := strings.TrimSpace(runGit(t, dir, "rev-parse", "HEAD"))

			base := strings.TrimSpace(runGit(t, dir, "rev-parse", "refs/remotes/origin/main"))
			report, err := validator.ReportBranch(t.Context(), dir)
			require.NoError(t, err)
			require.Len(t, report.Outcomes, 2)
			require.True(t, report.Outcomes[0].Base)
			require.Equal(t, current, report.Outcomes[1].Hash)
			wantRuns := []string{base, first.Hash}
			wantTip := first.Hash
			checkRewriteIdentities(t, tc.changeID, tc.editPatch, tc.editMessage, tc.changeCommand, report.Outcomes[1].Identities)
			if tc.reuse {
				require.Equal(t, validator.StatePassed{}, report.Outcomes[1].State)
				require.Equal(t, first.Hash, report.Outcomes[1].TestedTip)
			} else {
				require.Equal(t, validator.StatePending{}, report.Outcomes[1].State)
				if tc.changeCommand {
					wantRuns = append(wantRuns, base)
				}
				wantRuns = append(wantRuns, current)
				wantTip = current
			}
			require.Equal(t, wantTip, validateOne(t, dir).TestedTip)
			require.Equal(t, wantRuns, logLines(t, log))
		})
	}
}

func checkRewriteIdentities(t *testing.T, hasChange, editPatch, editMessage, changedCommand bool, got validator.IdentityStatus) {
	t.Helper()
	want := validator.IdentityStatus{Change: "ok", Code: "ok", Commits: "stale"}
	switch {
	case changedCommand:
		want = validator.IdentityStatus{Change: "new", Code: "new", Commits: "new"}
	case editPatch:
		want.Code = "stale"
	case editMessage:
		want.Code = "stale"
	}
	if !hasChange {
		want.Change = "—"
		want.Warning = "Change-Id is missing"
		if editPatch {
			want.Code, want.Commits = "new", "new"
		}
	}
	require.Equal(t, want, got)
}

func TestValidationUsesNewestMatchingRun(t *testing.T) {
	dir := validationRepo(t)
	log := filepath.Join(t.TempDir(), "log")
	writeTriggerConfig(t, dir, log, "", []string{"commits"})
	base := strings.TrimSpace(runGit(t, dir, "rev-parse", "refs/remotes/origin/main"))
	runGit(t, dir, "commit", "--allow-empty", "-m", stackMessage("first", true))
	first := validateOne(t, dir)
	runGit(t, dir, "commit", "--amend", "--allow-empty", "-m", stackMessage("second", true))
	second := validateOne(t, dir)
	writeTriggerConfig(t, dir, log, "", []string{"change"})
	runGit(t, dir, "reset", "--hard", first.Hash)
	require.Equal(t, second.Hash, validateOne(t, dir).TestedTip)
	require.Equal(t, []string{base, first.Hash, second.Hash}, logLines(t, log))
}

func TestValidationReadsLegacyExactTip(t *testing.T) {
	dir := validationRepo(t)
	gitDir := filepath.Join(dir, ".git")
	writeFile(t, filepath.Join(gitDir, "tillit", "config.json"), `{"validate":{"command":["true"],"triggers":["change"]}}`)
	runGit(t, dir, "commit", "--allow-empty", "-m", stackMessage("first", true))
	tip := strings.TrimSpace(runGit(t, dir, "rev-parse", "HEAD"))
	db, err := sql.Open("sqlite", filepath.Join(gitDir, "tillit", "state.db"))
	require.NoError(t, err)
	defer func() { _ = db.Close() }()
	_, err = db.ExecContext(t.Context(), `CREATE TABLE branch_validation (
		commit_hash TEXT NOT NULL, input TEXT NOT NULL, state TEXT NOT NULL, error TEXT NOT NULL,
		PRIMARY KEY (commit_hash, input)
	)`)
	require.NoError(t, err)
	// The pre-trigger command key is the SHA-256 of {"Command":["true"]}.
	_, err = db.ExecContext(t.Context(), `INSERT INTO branch_validation VALUES (?, ?, 'failed', 'legacy failure')`,
		tip, "9425fd86620576ee4c2786262d88a7c6066749f56b9c020f0a6850ff4b53b5f6")
	require.NoError(t, err)
	report, err := validator.ReportBranch(t.Context(), dir)
	require.NoError(t, err)
	require.Len(t, report.Outcomes, 2)
	require.True(t, report.Outcomes[0].Base)
	require.Equal(t, "legacy failure", report.Outcomes[1].Error)
	require.Equal(t, tip, report.Outcomes[1].TestedTip)
	migrated, err := validator.ValidateBranch(t.Context(), dir)
	require.NoError(t, err)
	require.Equal(t, validator.StatePassed{}, migrated.Outcomes[0].State)
	require.Equal(t, report.Outcomes[1], migrated.Outcomes[1])
	runGit(t, dir, "commit", "--amend", "--allow-empty", "-m", stackMessage("rewrite", true))
	require.Equal(t, validator.StatePassed{}, validateOne(t, dir).State)
}

func TestValidationMigratesPreMessageHashTable(t *testing.T) {
	dir := validationRepo(t)
	gitDir := filepath.Join(dir, ".git")
	writeFile(t, filepath.Join(gitDir, "tillit", "config.json"), `{"validate":{"command":["true"],"triggers":["code"]}}`)
	writeFile(t, filepath.Join(dir, "file.txt"), "first\n")
	runGit(t, dir, "add", "file.txt")
	runGit(t, dir, "commit", "--date=2026-01-01T00:00:00Z", "-m", stackMessage("first", true))

	before, err := validator.ReportBranch(t.Context(), dir)
	require.NoError(t, err)
	require.Len(t, before.Snapshot.Stacks, 2)
	stack := before.Snapshot.Stacks[1]

	db, err := sql.Open("sqlite", filepath.Join(gitDir, "tillit", "state.db"))
	require.NoError(t, err)
	defer func() { _ = db.Close() }()
	_, err = db.ExecContext(t.Context(), `CREATE TABLE branch_validation (
		commit_hash TEXT NOT NULL, input TEXT NOT NULL, state TEXT NOT NULL, error TEXT NOT NULL,
		evidence TEXT NOT NULL DEFAULT '', change_id TEXT NOT NULL DEFAULT '', patch_hash TEXT NOT NULL DEFAULT '',
		stack_key TEXT NOT NULL DEFAULT '', completed_at INTEGER NOT NULL DEFAULT 0, PRIMARY KEY (commit_hash, input)
	)`)
	require.NoError(t, err)
	_, err = db.ExecContext(t.Context(), `INSERT INTO branch_validation VALUES (?, ?, 'passed', '', '', ?, ?, ?, 1)`,
		stack.Tip, "9425fd86620576ee4c2786262d88a7c6066749f56b9c020f0a6850ff4b53b5f6", stack.ChangeID, stack.PatchHash, stack.Key)
	require.NoError(t, err)

	report, err := validator.ReportBranch(t.Context(), dir)
	require.NoError(t, err)
	require.Equal(t, validator.StatePending{}, report.Outcomes[1].State)
	require.Equal(t, validator.IdentityStatus{Change: "ok", Code: "stale", Commits: "ok"}, report.Outcomes[1].Identities)

	validated := validateOne(t, dir)
	require.Equal(t, validator.StatePassed{}, validated.State)
	require.Equal(t, validator.IdentityStatus{Change: "ok", Code: "ok", Commits: "ok"}, validated.Identities)

	runGit(t, dir, "commit", "--amend", "--no-edit", "--date=2026-01-02T00:00:00Z")
	reused, err := validator.ReportBranch(t.Context(), dir)
	require.NoError(t, err)
	require.Equal(t, validator.StatePassed{}, reused.Outcomes[1].State)
	require.Equal(t, stack.Tip, reused.Outcomes[1].TestedTip)
}

func validateOne(t *testing.T, dir string) validator.BranchOutcome {
	t.Helper()
	out, err := validator.ValidateBranch(t.Context(), dir)
	require.NoError(t, err)
	require.Len(t, out.Outcomes, 2)
	return out.Outcomes[1]
}

func writeTriggerConfig(t *testing.T, dir, log, arg string, triggers []string) {
	t.Helper()
	validate := map[string]any{"command": []string{"sh", "-c", `git rev-parse HEAD >> "$1"`, "check", log, arg}}
	if triggers != nil {
		validate["triggers"] = triggers
	}
	data, err := json.Marshal(map[string]any{"validate": validate})
	require.NoError(t, err)
	writeFile(t, filepath.Join(dir, ".git", "tillit", "config.json"), string(data))
}

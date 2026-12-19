package status

import (
	"bytes"
	json "encoding/json/v2"
	"testing"

	"github.com/nnutter/commitstack"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/nnutter/tillit/internal/daemon"
	statusdata "github.com/nnutter/tillit/internal/status"
	"github.com/nnutter/tillit/internal/ui"
	"github.com/nnutter/tillit/internal/validator"
	"github.com/nnutter/tillit/internal/verifier"
)

func TestRenderStaticPlainColorAndRebasing(t *testing.T) {
	branch, verification := sampleStatusData()
	branch.Snapshot.Stacks = []commitstack.Stack{
		{Tip: "aaaaaaa1111111", Commits: []string{"1", "2"}, ChangeID: "I1234567890"},
		{Tip: "bbbbbbb2222222", Commits: []string{"3"}},
	}

	var plain bytes.Buffer
	require.NoError(t, renderStatic(&plain, statusdata.Snapshot{Branch: branch, Verification: verification, Daemon: daemon.State{Running: true, PID: 4242}, Triggers: "change, code"}, ui.New(false, false)))
	assert.Contains(t, plain.String(), "Tillit running (pid 4242)")
	assert.Contains(t, plain.String(), "Triggers: change, code")
	assert.Contains(t, plain.String(), "Fixups: 1")
	assert.Contains(t, plain.String(), "Warning: Change-Id is missing")

	var colored bytes.Buffer
	require.NoError(t, renderStatic(&colored, statusdata.Snapshot{Branch: branch, Verification: verification, Daemon: daemon.State{Running: true, PID: 4242, NeedsRestart: true}}, ui.New(true, true)))
	stripped := stripANSI(colored.String())
	assert.Contains(t, stripped, "Tillit ▶ running (pid 4242) (needs restart)")
	assert.Contains(t, stripped, "Triggers: unavailable")
	assert.Contains(t, stripped, "1 stack has fixup commits to squash")
	assert.Contains(t, stripped, "Change-Id is missing")

	var rebasing bytes.Buffer
	require.NoError(t, renderStatic(&rebasing, statusdata.Snapshot{Daemon: daemon.State{Running: true, PID: 4242, Rebasing: true, NeedsRestart: true}}, ui.New(false, false)))
	assert.Contains(t, rebasing.String(), "auto-paused (Git rebase in progress) (pid 4242) (needs restart)")

	var failedPause bytes.Buffer
	require.NoError(t, renderStatic(&failedPause, statusdata.Snapshot{Branch: branch, Verification: verification, Daemon: daemon.State{Running: true, PID: 4242, PausedOnFailure: true, NeedsRestart: true}, Triggers: "change, code"}, ui.New(false, false)))
	assert.Contains(t, failedPause.String(), "Tillit auto-paused (validation failed) (pid 4242) (needs restart)")
	assert.Contains(t, failedPause.String(), "Triggers: change, code")

	assert.Equal(t, "Tillit paused (pid 4242)", statusTitle(daemon.State{Running: true, PID: 4242}, true, ui.New(false, false)))
	assert.Equal(t, "Tillit stopped", statusTitle(daemon.State{PID: 4242, PausedOnFailure: true}, false, ui.New(false, false)))
}

func TestRenderStaticEmptyBranch(t *testing.T) {
	var plain bytes.Buffer
	require.NoError(t, renderStatic(&plain, statusdata.Snapshot{Triggers: "commits"}, ui.New(false, false)))
	assert.Contains(t, plain.String(), "No commits selected for this branch.")
}

func TestRenderJSONReportsVerificationErrorAndPending(t *testing.T) {
	branch := validator.BranchResult{
		Snapshot: commitstack.Snapshot{Branch: "feature", Head: "aaaaaaa", Base: "0000000"},
		Outcomes: []validator.BranchOutcome{
			{Hash: "aaaaaaa", Subject: "broken", State: validator.StateRunning{}},
		},
	}
	verification := verifier.BranchResult{
		Snapshot: branch.Snapshot,
		Outcomes: []verifier.BranchOutcome{
			{Hash: "aaaaaaa", Error: "git failed"},
		},
	}

	var buf bytes.Buffer
	require.NoError(t, renderJSON(&buf, statusdata.Snapshot{Branch: branch, Verification: verification, Daemon: daemon.State{Running: true, PID: 4242, Rebasing: true}}))
	var rep statusReport
	require.NoError(t, json.Unmarshal(buf.Bytes(), &rep))
	assert.Equal(t, "auto-paused", rep.Daemon)
	assert.Equal(t, 4242, rep.DaemonPID)
	assert.Equal(t, 1, rep.Summary.Validation["running"])
	assert.Equal(t, 1, rep.Summary.Verification["error"])
	require.Len(t, rep.Commits, 1)
	assert.Equal(t, "error", rep.Commits[0].Verification.Status)
	assert.Equal(t, "git failed", rep.Commits[0].Verification.Error)

	var failedPauseJSON bytes.Buffer
	require.NoError(t, renderJSON(&failedPauseJSON, statusdata.Snapshot{Branch: branch, Verification: verification, Daemon: daemon.State{Running: true, PID: 4242, PausedOnFailure: true}}))
	var failedPauseRep statusReport
	require.NoError(t, json.Unmarshal(failedPauseJSON.Bytes(), &failedPauseRep))
	assert.Equal(t, "auto-paused", failedPauseRep.Daemon)
	assert.Equal(t, 4242, failedPauseRep.DaemonPID)

	var stopped bytes.Buffer
	require.NoError(t, renderJSON(&stopped, statusdata.Snapshot{Branch: branch, Verification: verification, Daemon: daemon.State{PID: 4242}}))
	assert.NotContains(t, stopped.String(), "daemon_pid")
}

func TestNormalizeValidationRunning(t *testing.T) {
	branch := validator.BranchResult{
		Outcomes: []validator.BranchOutcome{
			{Hash: "1", State: validator.StateRunning{}},
			{Hash: "2", State: validator.StatePassed{}},
		},
	}

	statusdata.NormalizeValidationRunning(&branch, true)
	assert.Equal(t, validator.StateRunning{}, branch.Outcomes[0].State)

	statusdata.NormalizeValidationRunning(&branch, false)
	assert.Equal(t, validator.StatePending{}, branch.Outcomes[0].State)
	assert.Equal(t, validator.StatePassed{}, branch.Outcomes[1].State)
}

func TestFormatFeedbackIncludesEvidenceAndReproductions(t *testing.T) {
	outcome := validator.BranchOutcome{
		Hash:      "aaaaaaa1111111",
		TestedTip: "ccccccc3333333",
		Subject:   "failing change",
		State:     validator.StateFailed{},
		Error:     "validation command failed",
		Evidence: &validator.Evidence{
			Command:         []string{"go", "test", "-json", "./..."},
			OutputTruncated: true,
			Failures: []validator.Failure{
				{
					Kind:            "test",
					Package:         "example.com/p",
					Test:            "TestBroken",
					Output:          "expected 1, got 2\n",
					OutputTruncated: true,
					Reproductions: []validator.Reproduction{
						{State: "reproduced", Command: []string{"go", "test", "-run", "^TestBroken$", "example.com/p"}},
					},
				},
			},
		},
	}

	rendered := formatFeedback(outcome, ui.New(false, false))
	assert.Contains(t, rendered, "Tested tip ccccccc3333333")
	assert.Contains(t, rendered, "test example.com/p TestBroken")
	assert.Contains(t, rendered, "expected 1, got 2")
	assert.Contains(t, rendered, "Failure output truncated")
	assert.Contains(t, rendered, "Rerun (reproduced):")
	assert.Contains(t, rendered, "Command transcript truncated")
}

func TestRenderJSONIncludesValidationTiers(t *testing.T) {
	branch := validator.BranchResult{
		Snapshot: commitstack.Snapshot{Branch: "feature", Head: "aaaaaaa", Base: "0000000"},
		Outcomes: []validator.BranchOutcome{
			{
				Hash: "aaaaaaa", Subject: "tiered", State: validator.StateFailed{},
				Tiers: []validator.TierOutcome{
					{Tier: 1, State: validator.StatePassed{}},
					{Tier: 2, State: validator.StateFailed{}, Error: "validation command failed"},
				},
			},
		},
	}
	var buf bytes.Buffer
	require.NoError(t, renderJSON(&buf, statusdata.Snapshot{Branch: branch}))
	var rep struct {
		Commits []struct {
			Tiers []struct {
				Tier       int    `json:"tier"`
				Validation string `json:"validation"`
				Error      string `json:"error"`
			} `json:"tiers"`
		} `json:"commits"`
	}
	require.NoError(t, json.Unmarshal(buf.Bytes(), &rep))
	require.Len(t, rep.Commits, 1)
	require.Len(t, rep.Commits[0].Tiers, 2)
	assert.Equal(t, 1, rep.Commits[0].Tiers[0].Tier)
	assert.Equal(t, "passed", rep.Commits[0].Tiers[0].Validation)
	assert.Equal(t, 2, rep.Commits[0].Tiers[1].Tier)
	assert.Equal(t, "failed", rep.Commits[0].Tiers[1].Validation)
	assert.Equal(t, "validation command failed", rep.Commits[0].Tiers[1].Error)
}

func TestFormatFeedbackShowsEachValidationTier(t *testing.T) {
	outcome := validator.BranchOutcome{
		Hash:    "aaaaaaa1111111",
		Subject: "tiered change",
		State:   validator.StateFailed{},
		Tiers: []validator.TierOutcome{
			{
				Tier:  1,
				State: validator.StatePassed{},
				Evidence: &validator.Evidence{
					Command: []string{"echo", "tier one"},
					Output:  "tier one output\n",
				},
			},
			{
				Tier:  2,
				State: validator.StateFailed{},
				Error: "validation command failed",
				Evidence: &validator.Evidence{
					Command: []string{"echo", "tier two"},
					Output:  "tier two output\n",
				},
			},
		},
	}

	rendered := formatFeedback(outcome, ui.New(false, false))
	assert.Contains(t, rendered, "Tier 1: passed")
	assert.Contains(t, rendered, "Tier 2: failed")
	assert.Contains(t, rendered, "tier one output")
	assert.Contains(t, rendered, "tier two output")
}

package validator_test

import (
	"encoding/json/v2"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/nnutter/tillit/internal/config"
	"github.com/nnutter/tillit/internal/validator"
)

func TestValidationRunsTiersAcrossChangesInOrder(t *testing.T) {
	dir := validationRepo(t)
	log := filepath.Join(t.TempDir(), "tiers.log")
	script := writeTierScript(t, `printf '%s %s\n' "$1" "$(git rev-parse HEAD)" >> "$2"`)
	writeTierConfig(t, dir, map[int][]string{
		0: {"sh", script, "T0", log},
		1: {"sh", script, "T1", log},
		2: {"sh", script, "T2", log},
	})
	base := currentHead(t, dir)
	runGit(t, dir, "commit", "--allow-empty", "-m", stackMessage("first", false))
	first := currentHead(t, dir)
	runGit(t, dir, "commit", "--allow-empty", "-m", stackMessage("second", false))
	second := currentHead(t, dir)

	result, err := validator.ValidateBranch(t.Context(), dir)
	require.NoError(t, err)
	require.Equal(t, []string{
		"T1 " + base,
		"T1 " + first,
		"T1 " + second,
		"T2 " + base,
		"T2 " + first,
		"T2 " + second,
	}, logLines(t, log))
	require.Len(t, result.Outcomes, 3)
	for _, outcome := range result.Outcomes {
		require.Equal(t, validator.StatePassed{}, outcome.State)
		require.Len(t, outcome.Tiers, 2)
		require.Equal(t, config.Tier(1), outcome.Tiers[0].Tier)
		require.Equal(t, config.Tier(2), outcome.Tiers[1].Tier)
		require.Equal(t, validator.StatePassed{}, outcome.Tiers[0].State)
		require.Equal(t, validator.StatePassed{}, outcome.Tiers[1].State)
	}
}

func TestValidationRunsHigherTiersUpToFailedChange(t *testing.T) {
	cases := []struct {
		name  string
		eager bool
		want  []string
	}{
		{
			name: "default",
			want: []string{
				"T1 base",
				"T1 first",
				"T1 second",
				"T2 base",
				"T2 first",
			},
		},
		{
			name:  "eager",
			eager: true,
			want: []string{
				"T1 base",
				"T1 first",
				"T1 second",
				"T1 third",
				"T2 base",
				"T2 first",
				"T2 third",
			},
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			dir := validationRepo(t)
			log := filepath.Join(t.TempDir(), "tiers.log")
			script := writeTierScript(t, `printf '%s %s\n' "$1" "$(git rev-parse HEAD)" >> "$2"
if [ "$1" = T1 ] && [ "$(git rev-parse HEAD)" = "$3" ]; then
  exit 1
fi
`)
			base := currentHead(t, dir)
			runGit(t, dir, "commit", "--allow-empty", "-m", stackMessage("first", false))
			first := currentHead(t, dir)
			runGit(t, dir, "commit", "--allow-empty", "-m", stackMessage("second", false))
			second := currentHead(t, dir)
			runGit(t, dir, "commit", "--allow-empty", "-m", stackMessage("third", false))
			third := currentHead(t, dir)
			writeTierConfig(t, dir, map[int][]string{
				1: {"sh", script, "T1", log, second},
				2: {"sh", script, "T2", log, second},
			})

			result, err := validator.ValidateBranchWithOptions(t.Context(), dir, validator.ValidateOptions{Eager: tc.eager})
			require.NoError(t, err)
			require.Equal(t, expandExpected(tc.want, base, first, second, third), logLines(t, log))
			require.Equal(t, validator.StateFailed{}, result.Outcomes[2].State)
			require.Equal(t, validator.StateFailed{}, result.Outcomes[2].Tiers[0].State)
			require.Equal(t, validator.StatePending{}, result.Outcomes[2].Tiers[1].State)
			if tc.eager {
				require.Equal(t, validator.StatePassed{}, result.Outcomes[3].State)
			} else {
				require.Equal(t, validator.StatePending{}, result.Outcomes[3].State)
				require.True(t, result.StoppedOnFailure())
			}
		})
	}
}

func TestSkippingFailedTierUnblocksLaterChanges(t *testing.T) {
	dir := validationRepo(t)
	log := filepath.Join(t.TempDir(), "tiers.log")
	script := writeTierScript(t, `printf '%s %s\n' "$1" "$(git rev-parse HEAD)" >> "$2"
if [ "$1" = T1 ] && [ "$(git rev-parse HEAD)" = "$3" ] && [ ! -f "$4" ]; then
  exit 1
fi
`)
	marker := filepath.Join(t.TempDir(), "fixed")
	runGit(t, dir, "commit", "--allow-empty", "-m", stackMessage("first", false))
	first := currentHead(t, dir)
	runGit(t, dir, "commit", "--allow-empty", "-m", stackMessage("second", false))
	runGit(t, dir, "commit", "--allow-empty", "-m", stackMessage("third", false))
	third := currentHead(t, dir)
	writeTierConfig(t, dir, map[int][]string{
		1: {"sh", script, "T1", log, first, marker},
		2: {"sh", script, "T2", log, first, marker},
	})

	result, err := validator.ValidateBranch(t.Context(), dir)
	require.NoError(t, err)
	require.Equal(t, validator.StateFailed{}, result.Outcomes[1].State)
	require.Equal(t, validator.StatePending{}, result.Outcomes[2].State)

	require.NoError(t, validator.SkipStackValidation(t.Context(), dir, result.Snapshot.Stacks[1]))
	skipped, err := validator.ReportBranch(t.Context(), dir)
	require.NoError(t, err)
	require.Equal(t, validator.StateSkipped{}, skipped.Outcomes[1].State)
	for _, tier := range skipped.Outcomes[1].Tiers {
		require.Equal(t, validator.StateSkipped{}, tier.State)
	}

	require.NoError(t, os.WriteFile(marker, nil, 0o644))
	after, err := validator.ValidateBranch(t.Context(), dir)
	require.NoError(t, err)
	require.Equal(t, validator.StateSkipped{}, after.Outcomes[1].State)
	require.Equal(t, validator.StatePassed{}, after.Outcomes[2].State)
	lines := logLines(t, log)
	require.Contains(t, lines, "T1 "+third)
	require.Contains(t, lines, "T2 "+third)
}

func TestRetryResetsEachTierAndPrioritizesLowerTiers(t *testing.T) {
	dir := validationRepo(t)
	log := filepath.Join(t.TempDir(), "tiers.log")
	script := writeTierScript(t, `printf '%s %s\n' "$1" "$(git rev-parse HEAD)" >> "$2"
if [ "$1" = T1 ] && [ "$(git rev-parse HEAD)" = "$3" ] && [ ! -f "$4" ]; then
  exit 1
fi
`)
	marker := filepath.Join(t.TempDir(), "fixed")
	runGit(t, dir, "commit", "--allow-empty", "-m", stackMessage("first", false))
	first := currentHead(t, dir)
	runGit(t, dir, "commit", "--allow-empty", "-m", stackMessage("second", false))
	second := currentHead(t, dir)
	writeTierConfig(t, dir, map[int][]string{
		1: {"sh", script, "T1", log, first, marker},
		2: {"sh", script, "T2", log, first, marker},
	})
	firstResult, err := validator.ValidateBranch(t.Context(), dir)
	require.NoError(t, err)
	require.Equal(t, validator.StateFailed{}, firstResult.Outcomes[1].State)

	require.NoError(t, os.WriteFile(marker, nil, 0o644))
	reset, err := validator.ResetValidation(t.Context(), dir, first)
	require.NoError(t, err)
	require.True(t, reset)
	pending, err := validator.ReportBranch(t.Context(), dir)
	require.NoError(t, err)
	require.Equal(t, validator.StatePending{}, pending.Outcomes[1].State)

	beforeReset := len(logLines(t, log))
	result, err := validator.ValidateBranch(t.Context(), dir)
	require.NoError(t, err)
	require.Equal(t, validator.StatePassed{}, result.Outcomes[1].State)
	afterReset := logLinesSince(t, log, beforeReset)
	require.Equal(t, []string{
		"T1 " + first,
		"T1 " + second,
		"T2 " + first,
		"T2 " + second,
	}, afterReset)
}

func TestValidationReusesTiersIndependently(t *testing.T) {
	dir := validationRepo(t)
	log := filepath.Join(t.TempDir(), "tiers.log")
	script := writeTierScript(t, `printf '%s %s\n' "$1" "$(git rev-parse HEAD)" >> "$2"`)
	runGit(t, dir, "commit", "--allow-empty", "-m", stackMessage("first", false))
	first := currentHead(t, dir)
	writeTierConfig(t, dir, map[int][]string{
		1: {"sh", script, "T1", log},
		2: {"sh", script, "T2", log},
	})
	base := firstParent(t, dir)
	result, err := validator.ValidateBranch(t.Context(), dir)
	require.NoError(t, err)
	require.Equal(t, validator.StatePassed{}, result.Outcomes[1].State)
	require.Equal(t, []string{
		"T1 " + base,
		"T1 " + first,
		"T2 " + base,
		"T2 " + first,
	}, logLines(t, log))

	writeTierConfig(t, dir, map[int][]string{
		1: {"sh", script, "T1", log},
		2: {"sh", script, "T2-changed", log},
	})
	before := len(logLines(t, log))
	result, err = validator.ValidateBranch(t.Context(), dir)
	require.NoError(t, err)
	require.Equal(t, validator.StatePassed{}, result.Outcomes[1].State)
	require.Equal(t, []string{
		"T2-changed " + base,
		"T2-changed " + first,
	}, logLinesSince(t, log, before))
}

func writeTierScript(t *testing.T, body string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "tier-check")
	require.NoError(t, os.WriteFile(path, []byte(body), 0o644))
	return path
}

func writeTierConfig(t *testing.T, dir string, tiers map[int][]string) {
	t.Helper()
	validate := make(map[string]any)
	for tier, command := range tiers {
		validate["tier"+strconv.Itoa(tier)] = map[string]any{"command": command}
	}
	data, err := json.Marshal(map[string]any{"validate": validate})
	require.NoError(t, err)
	writeFile(t, filepath.Join(dir, ".git", "tillit", "config.json"), string(data))
}

func currentHead(t *testing.T, dir string) string {
	t.Helper()
	return strings.TrimSpace(runGit(t, dir, "rev-parse", "HEAD"))
}

func firstParent(t *testing.T, dir string) string {
	t.Helper()
	return strings.TrimSpace(runGit(t, dir, "rev-parse", "HEAD^"))
}

func logLinesSince(t *testing.T, path string, before int) []string {
	t.Helper()
	lines := logLines(t, path)
	if before >= len(lines) {
		return nil
	}
	return lines[before:]
}

func expandExpected(lines []string, base, first, second, third string) []string {
	replacements := map[string]string{
		"base": base, "first": first, "second": second, "third": third,
	}
	expanded := make([]string, 0, len(lines))
	for _, line := range lines {
		fields := strings.Fields(line)
		for i, field := range fields {
			if value, ok := replacements[field]; ok {
				fields[i] = value
			}
		}
		expanded = append(expanded, strings.Join(fields, " "))
	}
	return expanded
}

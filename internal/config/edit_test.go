package config_test

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/nnutter/tillit/internal/config"
)

func TestAppendAndRemoveListValues(t *testing.T) {
	gitDir := tempGitDir(t)
	require.NoError(t, config.Set(gitDir, config.ScopeGlobal, "validate.command", config.Value{List: []string{"from-global"}}))
	require.NoError(t, config.Append(gitDir, config.ScopeWorktree, "validate.command", "go"))
	require.NoError(t, config.Append(gitDir, config.ScopeWorktree, "validate.command", "test"))
	require.NoError(t, config.Append(gitDir, config.ScopeWorktree, "validate.command", "go"))

	command, err := config.Get(gitDir, config.ScopeWorktree, "validate.command")
	require.NoError(t, err)
	require.Equal(t, "go\ntest\ngo\n", command)

	require.NoError(t, config.Remove(gitDir, config.ScopeWorktree, "validate.command", "go", true))
	command, err = config.Get(gitDir, config.ScopeEffective, "validate.command")
	require.NoError(t, err)
	require.Equal(t, "test\n", command)

	err = config.Remove(gitDir, config.ScopeWorktree, "validate.command", "missing", true)
	require.ErrorContains(t, err, "match")
	require.ErrorContains(t, err, "missing")
	command, err = config.Get(gitDir, config.ScopeEffective, "validate.command")
	require.NoError(t, err)
	require.Equal(t, "test\n", command)

	require.NoError(t, config.Remove(gitDir, config.ScopeWorktree, "validate.command", "test", true))
	_, err = config.Get(gitDir, config.ScopeEffective, "validate.command")
	require.ErrorContains(t, err, "unset")
	command, err = config.Get(gitDir, config.ScopeWorktree, "validate.command")
	require.NoError(t, err)
	require.Empty(t, command)
	file, err := config.Show(gitDir, config.ScopeWorktree)
	require.NoError(t, err)
	require.Contains(t, file, "\"command\": []")
	require.NotContains(t, configText(t, gitDir, config.ScopeEffective), "from-global")
}

func TestRemoveKeyRestoresTheLowerLayer(t *testing.T) {
	gitDir := tempGitDir(t)
	require.NoError(t, config.Set(gitDir, config.ScopeGlobal, "validate.command", config.Value{List: []string{"from-global"}}))
	require.NoError(t, config.Set(gitDir, config.ScopeWorktree, "validate.command", config.Value{List: []string{"from-worktree"}}))
	require.NoError(t, config.Remove(gitDir, config.ScopeWorktree, "validate.command", "", false))

	command, err := config.Get(gitDir, config.ScopeEffective, "validate.command")
	require.NoError(t, err)
	require.Equal(t, "from-global\n", command)
	err = config.Remove(gitDir, config.ScopeWorktree, "validate.command", "", false)
	require.ErrorContains(t, err, "unset")
}

func TestEditRejectsUnknownKeys(t *testing.T) {
	gitDir := tempGitDir(t)
	err := config.Set(gitDir, config.ScopeWorktree, "validate.nope", config.Value{List: []string{"x"}})
	require.ErrorContains(t, err, "key")
	require.ErrorContains(t, err, "nope")
	err = config.Set(gitDir, config.ScopeWorktree, "validate.command", config.Value{})
	require.ErrorContains(t, err, "value")
	_, err = os.Stat(filepath.Join(gitDir, "tillit", "config.json"))
	require.ErrorIs(t, err, os.ErrNotExist)
}

func configText(t *testing.T, gitDir string, scope config.Scope) string {
	t.Helper()
	text, err := config.Show(gitDir, scope)
	require.NoError(t, err)
	return text
}

func TestMaxValidationsEditsGlobalConfig(t *testing.T) {
	gitDir := tempGitDir(t)
	const key = "limits.max_validations"

	effective, err := config.Get(gitDir, config.ScopeEffective, key)
	require.NoError(t, err)
	require.Equal(t, "2\n", effective)
	_, err = config.Get(gitDir, config.ScopeGlobal, key)
	require.ErrorContains(t, err, "unset")

	err = config.Set(gitDir, config.ScopeWorktree, key, config.Value{Int: new(3)})
	require.ErrorContains(t, err, "global")
	require.NoFileExists(t, filepath.Join(gitDir, "tillit", "config.json"))

	for _, raw := range []string{"0", "-1", "1.5", `"2"`, "null"} {
		_, err = config.ParseSetValue(key, raw)
		require.ErrorContains(t, err, key)
	}

	value, err := config.ParseSetValue(key, "3")
	require.NoError(t, err)
	require.NoError(t, config.Set(gitDir, config.ScopeGlobal, key, value))
	setGlobal, err := config.Get(gitDir, config.ScopeGlobal, key)
	require.NoError(t, err)
	require.Equal(t, "3\n", setGlobal)
	effective, err = config.Get(gitDir, config.ScopeEffective, key)
	require.NoError(t, err)
	require.Equal(t, "3\n", effective)
	require.Equal(t, 3, load(t, gitDir).MaxValidations)

	require.NoError(t, config.Remove(gitDir, config.ScopeGlobal, key, "", false))
	_, err = config.Get(gitDir, config.ScopeGlobal, key)
	require.ErrorContains(t, err, "unset")
	effective, err = config.Get(gitDir, config.ScopeEffective, key)
	require.NoError(t, err)
	require.Equal(t, "2\n", effective)
	require.Equal(t, 2, load(t, gitDir).MaxValidations)
}

func TestTriggersReplaceAcrossLayersAndPreserveCommands(t *testing.T) {
	gitDir := tempGitDir(t)
	cfg := load(t, gitDir)
	require.Equal(t, []config.Trigger{config.TriggerChange, config.TriggerCode}, cfg.Triggers)
	require.NoError(t, config.Set(gitDir, config.ScopeGlobal, "validate.triggers", config.Value{List: []string{"change"}}))
	require.NoError(t, config.Set(gitDir, config.ScopeWorktree, "validate.command", config.Value{List: []string{"echo", "check"}}))
	require.NoError(t, config.Set(gitDir, config.ScopeWorktree, "validate.triggers", config.Value{List: []string{"code"}}))
	cfg = load(t, gitDir)
	require.Equal(t, []string{"echo", "check"}, cfg.Command)
	require.Equal(t, []config.Trigger{config.TriggerCode}, cfg.Triggers)

	historical, err := config.LoadHistorical(gitDir, []byte(`{"validate":{"triggers":["commits"]}}`))
	require.NoError(t, err)
	require.Equal(t, []config.Trigger{config.TriggerCommits}, historical.Triggers)
	require.Equal(t, cfg.Command, historical.Command)

	require.ErrorContains(t, config.Remove(gitDir, config.ScopeWorktree, "validate.triggers", "code", true), "nonempty")
	require.NoError(t, config.Remove(gitDir, config.ScopeWorktree, "validate.triggers", "", false))
	cfg = load(t, gitDir)
	require.Equal(t, []config.Trigger{config.TriggerChange}, cfg.Triggers)
	require.Equal(t, []string{"echo", "check"}, cfg.Command)
}

func TestRejectsInvalidTriggersInHistoricalConfig(t *testing.T) {
	gitDir := tempGitDir(t)
	for _, value := range []string{`[]`, `null`, `["unknown"]`, `"change"`} {
		_, err := config.LoadHistorical(gitDir, []byte(`{"validate":{"triggers":`+value+`}}`))
		require.ErrorContains(t, err, "triggers")
	}
}

func TestWorktreeRootScopeEditsDotTillitConfig(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	root := t.TempDir()
	gitDir := filepath.Join(root, ".git")
	require.NoError(t, os.MkdirAll(gitDir, 0o755))

	require.NoError(t, config.Set(gitDir, config.ScopeWorktree, "validate.command", config.Value{List: []string{"from-worktree"}}))
	require.NoError(t, config.Set(gitDir, config.ScopeWorktreeRoot, "validate.command", config.Value{List: []string{"from-root"}}))
	require.FileExists(t, filepath.Join(root, ".tillit", "config.json"))

	command, err := config.Get(gitDir, config.ScopeEffective, "validate.command")
	require.NoError(t, err)
	require.Equal(t, "from-root\n", command)

	require.NoError(t, config.Remove(gitDir, config.ScopeWorktreeRoot, "validate.command", "", false))
	command, err = config.Get(gitDir, config.ScopeEffective, "validate.command")
	require.NoError(t, err)
	require.Equal(t, "from-worktree\n", command)
}

func TestTierCommandsEditAndLayer(t *testing.T) {
	gitDir := tempGitDir(t)
	const tier1 = "validate.tier1.command"
	require.NoError(t, config.Set(gitDir, config.ScopeWorktree, tier1, config.Value{List: []string{"go", "test"}}))
	require.NoError(t, config.Append(gitDir, config.ScopeWorktree, tier1, "./..."))
	require.Equal(t, "go\ntest\n./...\n", mustGet(t, gitDir, config.ScopeWorktree, tier1))
	require.Equal(t, "go\ntest\n./...\n", mustGet(t, gitDir, config.ScopeEffective, tier1))
	// validate.command remains an effective alias for tier 1.
	require.Equal(t, "go\ntest\n./...\n", mustGet(t, gitDir, config.ScopeEffective, "validate.command"))

	require.NoError(t, config.Set(gitDir, config.ScopeGlobal, "validate.tier2.command", config.Value{List: []string{"heavy"}}))
	require.NoError(t, config.Set(gitDir, config.ScopeGlobal, "validate.command", config.Value{List: []string{"legacy"}}))
	cfg := load(t, gitDir)
	require.Equal(t, map[config.Tier][]string{
		config.Tier(1): {"go", "test", "./..."},
		config.Tier(2): {"heavy"},
	}, cfg.Tiers)
	require.Equal(t, []string{"go", "test", "./..."}, cfg.Command)

	// A later explicit tier command overrides the legacy alias.
	require.NoError(t, config.Set(gitDir, config.ScopeWorktreeRoot, tier1, config.Value{List: []string{"override"}}))
	require.Equal(t, []string{"override"}, load(t, gitDir).Tiers[1])
	require.Equal(t, "override\n", mustGet(t, gitDir, config.ScopeEffective, "validate.command"))

	// Show writes nested tier objects for the scope's own document.
	shown := configText(t, gitDir, config.ScopeWorktree)
	require.Contains(t, shown, `"tier1"`)
	require.Contains(t, shown, `"command"`)
}

func mustGet(t *testing.T, gitDir string, scope config.Scope, key string) string {
	t.Helper()
	value, err := config.Get(gitDir, scope, key)
	require.NoError(t, err)
	return value
}

func TestEnvironmentEditsRoundTrip(t *testing.T) {
	gitDir := tempGitDir(t)
	require.NoError(t, config.Set(gitDir, config.ScopeWorktree, "validate.env", config.Value{Env: map[string]string{
		"GOFLAGS": "-mod=mod", "ANALYSIS_CONTEXT": "ci",
	}}))

	text, err := config.Get(gitDir, config.ScopeWorktree, "validate.env")
	require.NoError(t, err)
	require.JSONEq(t, `{"ANALYSIS_CONTEXT":"ci","GOFLAGS":"-mod=mod"}`, text)
	require.Equal(t, map[string]string{"ANALYSIS_CONTEXT": "ci", "GOFLAGS": "-mod=mod"}, load(t, gitDir).Env)

	require.NoError(t, config.Remove(gitDir, config.ScopeWorktree, "validate.env", "", false))
	_, err = config.Get(gitDir, config.ScopeWorktree, "validate.env")
	require.ErrorContains(t, err, "unset")
	require.Empty(t, load(t, gitDir).Env)
}

func TestEnvironmentRejectsElementsAndInvalidNames(t *testing.T) {
	gitDir := tempGitDir(t)
	err := config.Set(gitDir, config.ScopeWorktree, "validate.env", config.Value{Env: map[string]string{"A=B": "x"}})
	require.ErrorContains(t, err, "name")
	require.ErrorContains(t, err, "A=B")
	err = config.Append(gitDir, config.ScopeWorktree, "validate.env", "A")
	require.ErrorContains(t, err, "JSON object")
	err = config.Remove(gitDir, config.ScopeWorktree, "validate.env", "A", true)
	require.ErrorContains(t, err, "element")
	_, err = os.Stat(filepath.Join(gitDir, "tillit", "config.json"))
	require.ErrorIs(t, err, os.ErrNotExist)
}

func TestGortexEnabledAndTrackEditRoundTrip(t *testing.T) {
	t.Setenv("PATH", t.TempDir())
	gitDir := tempGitDir(t)

	require.Equal(t, "false\n", mustGet(t, gitDir, config.ScopeEffective, "gortex.enabled"))
	require.Equal(t, ".\n", mustGet(t, gitDir, config.ScopeEffective, "gortex.track"))
	_, err := config.Get(gitDir, config.ScopeWorktree, "gortex.enabled")
	require.ErrorContains(t, err, "unset")

	require.NoError(t, config.Set(gitDir, config.ScopeWorktree, "gortex.enabled", config.Value{Bool: new(true)}))
	require.Equal(t, "true\n", mustGet(t, gitDir, config.ScopeWorktree, "gortex.enabled"))
	require.Equal(t, "true\n", mustGet(t, gitDir, config.ScopeEffective, "gortex.enabled"))
	require.Contains(t, configText(t, gitDir, config.ScopeEffective), `"enabled": true`)

	require.NoError(t, config.Set(gitDir, config.ScopeWorktree, "gortex.enabled", config.Value{Bool: new(false)}))
	require.Equal(t, "false\n", mustGet(t, gitDir, config.ScopeWorktree, "gortex.enabled"))
	require.Contains(t, configText(t, gitDir, config.ScopeWorktree), `"enabled": false`)
	require.Contains(t, configText(t, gitDir, config.ScopeEffective), `"enabled": false`)

	require.ErrorContains(t, config.Append(gitDir, config.ScopeWorktree, "gortex.enabled", "true"), "boolean")
	require.ErrorContains(t, config.Remove(gitDir, config.ScopeWorktree, "gortex.enabled", "false", true), "element")
	require.NoError(t, config.Remove(gitDir, config.ScopeWorktree, "gortex.enabled", "", false))
	_, err = config.Get(gitDir, config.ScopeWorktree, "gortex.enabled")
	require.ErrorContains(t, err, "unset")

	require.NoError(t, config.Set(gitDir, config.ScopeWorktree, "gortex.track", config.Value{List: []string{"api"}}))
	require.NoError(t, config.Append(gitDir, config.ScopeWorktree, "gortex.track", "web"))
	require.Equal(t, "api\nweb\n", mustGet(t, gitDir, config.ScopeEffective, "gortex.track"))
	require.NoError(t, config.Remove(gitDir, config.ScopeWorktree, "gortex.track", "api", true))
	require.Equal(t, "web\n", mustGet(t, gitDir, config.ScopeEffective, "gortex.track"))
	require.NoError(t, config.Remove(gitDir, config.ScopeWorktree, "gortex.track", "", false))
	require.Equal(t, ".\n", mustGet(t, gitDir, config.ScopeEffective, "gortex.track"))
}

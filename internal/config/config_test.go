package config_test

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/nnutter/tillit/internal/config"
)

func TestLoadWorktreeOverridesTheCommonDir(t *testing.T) {
	gitDir := tempGitDir(t)
	common := t.TempDir()
	require.NoError(t, os.WriteFile(filepath.Join(gitDir, "commondir"), []byte(common+"\n"), 0o644))
	writeConfig(t, filepath.Join(common, "tillit", "config.json"), `{
		"validate": {"command": ["from-common"]}
	}`)
	writeConfig(t, filepath.Join(gitDir, "tillit", "config.json"), `{
		"validate": {"command": ["from-worktree"]}
	}`)

	cfg := load(t, gitDir)
	require.Equal(t, []string{"from-worktree"}, cfg.Command)
}

func TestLoadRejectsLegacyAuditorSettings(t *testing.T) {
	gitDir := tempGitDir(t)
	path := filepath.Join(gitDir, "tillit", "config.json")
	writeConfig(t, path, `{"auditor":{"validate":{"command":["true"]}}}`)
	_, err := config.Load(gitDir)
	require.ErrorContains(t, err, path)
	require.ErrorContains(t, err, "auditor")
	require.ErrorContains(t, err, "validate")
	_, err = config.Show(gitDir, config.ScopeWorktree)
	require.ErrorContains(t, err, "validate")
	err = config.Set(gitDir, config.ScopeWorktree, "validate.command", config.Value{List: []string{"true"}})
	require.ErrorContains(t, err, "auditor")
	err = config.Set(gitDir, config.ScopeWorktree, "auditor.validate.command", config.Value{List: []string{"true"}})
	require.ErrorContains(t, err, "auditor")
	require.ErrorContains(t, err, "validate")
}

func TestLoadValidationLimitDefaultsAndReadsOnlyGlobalConfig(t *testing.T) {
	gitDir := tempGitDir(t)
	cfg := load(t, gitDir)
	require.Equal(t, 2, config.DefaultMaxValidations)
	require.Equal(t, config.DefaultMaxValidations, cfg.MaxValidations)

	home, err := os.UserHomeDir()
	require.NoError(t, err)
	writeConfig(t, filepath.Join(home, ".config", "tillit", "config.json"), `{
		"limits": {"max_validations": 4}
	}`)
	cfg = load(t, gitDir)
	require.Equal(t, 4, cfg.MaxValidations)
	historical, err := config.LoadHistorical(gitDir, nil)
	require.NoError(t, err)
	require.Equal(t, 4, historical.MaxValidations)
}

func TestLoadRejectsValidationLimitOutsideGlobalConfig(t *testing.T) {
	gitDir := tempGitDir(t)
	path := filepath.Join(gitDir, "tillit", "config.json")
	writeConfig(t, path, `{"limits": {"max_validations": 1}}`)
	_, err := config.Load(gitDir)
	require.ErrorContains(t, err, path)
	require.ErrorContains(t, err, "global")
	_, err = config.LoadHistorical(gitDir, []byte(`{"limits": {"max_validations": 1}}`))
	require.ErrorContains(t, err, "global")
}

func tempGitDir(t *testing.T) string {
	t.Helper()
	t.Setenv("HOME", t.TempDir())
	return t.TempDir()
}

func load(t *testing.T, gitDir string) config.Config {
	t.Helper()
	cfg, err := config.Load(gitDir)
	require.NoError(t, err)
	return cfg
}

func writeConfig(t *testing.T, path, body string) {
	t.Helper()
	require.NoError(t, os.MkdirAll(filepath.Dir(path), 0o755))
	require.NoError(t, os.WriteFile(path, []byte(body), 0o644))
}

func TestStampsDetectLayerChanges(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	root := t.TempDir()
	gitDir := filepath.Join(root, ".git")
	require.NoError(t, os.MkdirAll(gitDir, 0o755))

	ext0, ok := config.ExternalStamp(gitDir)
	require.True(t, ok)
	all0, ok := config.Stamp(gitDir)
	require.True(t, ok)

	// Worktree root .tillit/config.json changes Stamp but not ExternalStamp.
	writeConfig(t, filepath.Join(root, ".tillit", "config.json"), `{"validate":{"command":["true"]}}`)
	ext1, ok := config.ExternalStamp(gitDir)
	require.True(t, ok)
	all1, ok := config.Stamp(gitDir)
	require.True(t, ok)
	require.Equal(t, ext0, ext1)
	require.NotEqual(t, all0, all1)

	// External config layer changes both ExternalStamp and Stamp.
	writeConfig(t, filepath.Join(gitDir, "tillit", "config.json"), `{"validate":{"command":["false"]}}`)
	ext2, ok := config.ExternalStamp(gitDir)
	require.True(t, ok)
	all2, ok := config.Stamp(gitDir)
	require.True(t, ok)
	require.NotEqual(t, ext1, ext2)
	require.NotEqual(t, all1, all2)

	// Global config layer changes both ExternalStamp and Stamp.
	writeConfig(t, filepath.Join(home, ".config", "tillit", "config.json"), `{"validate":{"triggers":["code"]}}`)
	ext3, ok := config.ExternalStamp(gitDir)
	require.True(t, ok)
	all3, ok := config.Stamp(gitDir)
	require.True(t, ok)
	require.NotEqual(t, ext2, ext3)
	require.NotEqual(t, all2, all3)
}

func TestEnvironmentReplacesTheDictionaryAcrossLayers(t *testing.T) {
	gitDir := tempGitDir(t)
	home, err := os.UserHomeDir()
	require.NoError(t, err)
	writeConfig(t, filepath.Join(home, ".config", "tillit", "config.json"), `{"validate":{"env":{"ANALYSIS_CONTEXT":"ci","GOFLAGS":"-mod=mod"}}}`)
	writeConfig(t, filepath.Join(gitDir, "tillit", "config.json"), `{"validate":{"env":{"ONLY":"repository"}}}`)

	cfg := load(t, gitDir)
	require.Equal(t, map[string]string{"ONLY": "repository"}, cfg.Env)

	historical, err := config.LoadHistorical(gitDir, []byte(`{"validate":{"env":{"FROM":"commit"}}}`))
	require.NoError(t, err)
	require.Equal(t, map[string]string{"FROM": "commit"}, historical.Env)
}

func TestLoadRejectsInvalidEnvironmentNames(t *testing.T) {
	gitDir := tempGitDir(t)
	path := filepath.Join(gitDir, "tillit", "config.json")
	writeConfig(t, path, `{"validate":{"env":{"A=B":"x"}}}`)

	_, err := config.Load(gitDir)
	require.ErrorContains(t, err, path)
	require.ErrorContains(t, err, "validate.env")
	require.ErrorContains(t, err, "A=B")
}

func TestGortexDefaultsAndLayerPrecedence(t *testing.T) {
	t.Setenv("PATH", t.TempDir())
	gitDir := tempGitDir(t)
	cfg := load(t, gitDir)
	require.False(t, cfg.Gortex.Enabled)
	require.Equal(t, []string{"."}, cfg.Gortex.Track)

	binDir := t.TempDir()
	require.NoError(t, os.WriteFile(filepath.Join(binDir, "gortex"), []byte("#!/bin/sh\n"), 0o755))
	t.Setenv("PATH", binDir)
	cfg = load(t, gitDir)
	require.True(t, cfg.Gortex.Enabled)
	require.Equal(t, []string{"."}, cfg.Gortex.Track)

	home, err := os.UserHomeDir()
	require.NoError(t, err)
	writeConfig(t, filepath.Join(home, ".config", "tillit", "config.json"), `{"gortex":{"enabled":false,"track":["services/api"]}}`)
	cfg = load(t, gitDir)
	require.False(t, cfg.Gortex.Enabled)
	require.Equal(t, []string{"services/api"}, cfg.Gortex.Track)

	common := t.TempDir()
	require.NoError(t, os.WriteFile(filepath.Join(gitDir, "commondir"), []byte(common+"\n"), 0o644))
	writeConfig(t, filepath.Join(common, "tillit", "config.json"), `{"gortex":{"enabled":true,"track":["pkg/a","pkg/b"]}}`)
	cfg = load(t, gitDir)
	require.True(t, cfg.Gortex.Enabled)
	require.Equal(t, []string{"pkg/a", "pkg/b"}, cfg.Gortex.Track)

	writeConfig(t, filepath.Join(gitDir, "tillit", "config.json"), `{"gortex":{"track":[]}}`)
	cfg = load(t, gitDir)
	require.True(t, cfg.Gortex.Enabled)
	require.Equal(t, []string{"."}, cfg.Gortex.Track)

	root := t.TempDir()
	writeConfig(t, filepath.Join(root, ".tillit", "config.json"), `{"gortex":{"enabled":false,"track":["cmd"]}}`)
	cfg, err = config.LoadAt(gitDir, root)
	require.NoError(t, err)
	require.False(t, cfg.Gortex.Enabled)
	require.Equal(t, []string{"cmd"}, cfg.Gortex.Track)
}

func TestLoadRejectsInvalidGortexTrackPaths(t *testing.T) {
	cases := []struct {
		name string
		raw  string
		want string
	}{
		{name: "empty", raw: `[""]`, want: "empty"},
		{name: "absolute", raw: `["/tmp/repo"]`, want: "relative"},
		{name: "escape", raw: `["../other"]`, want: "within"},
		{name: "nul", raw: `["a\u0000b"]`, want: "NUL"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			gitDir := tempGitDir(t)
			path := filepath.Join(gitDir, "tillit", "config.json")
			writeConfig(t, path, `{"gortex":{"track":`+tc.raw+`}}`)

			_, err := config.Load(gitDir)
			require.ErrorContains(t, err, path)
			require.ErrorContains(t, err, "gortex.track")
			require.ErrorContains(t, err, tc.want)
		})
	}
}

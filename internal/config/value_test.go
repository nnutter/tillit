package config_test

import (
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/nnutter/tillit/internal/config"
)

func TestParseSetValueReadsJSON(t *testing.T) {
	values, err := config.ParseSetValue("validate.command", `[
		"mise",
		"run",
		"all",
		"hello world",
		"a\"b"
	]`)
	require.NoError(t, err)
	require.Equal(t, []string{"mise", "run", "all", "hello world", `a"b`}, values.List)

	_, err = config.ParseSetValue("validate.command", `"mise run all"`)
	require.ErrorContains(t, err, "JSON")
	require.ErrorContains(t, err, "array")
	_, err = config.ParseSetValue("validate.command", "mise")
	require.ErrorContains(t, err, "JSON")
	_, err = config.ParseSetValue("validate.command", "null")
	require.ErrorContains(t, err, "array")
	_, err = config.ParseSetValue("validate.nope", `["x"]`)
	require.ErrorContains(t, err, "nope")
}

func TestParseSetValueReadsJSONObject(t *testing.T) {
	value, err := config.ParseSetValue("validate.env", `{"ANALYSIS_CONTEXT":"ci"}`)
	require.NoError(t, err)
	require.Equal(t, map[string]string{"ANALYSIS_CONTEXT": "ci"}, value.Env)

	for _, text := range []string{`["A"]`, `"A"`, `null`} {
		_, err := config.ParseSetValue("validate.env", text)
		require.ErrorContains(t, err, "JSON object")
	}
}

func TestParseSetValueReadsGortexBooleanAndTrack(t *testing.T) {
	enabled, err := config.ParseSetValue("gortex.enabled", "true")
	require.NoError(t, err)
	require.NotNil(t, enabled.Bool)
	require.True(t, *enabled.Bool)

	disabled, err := config.ParseSetValue("gortex.enabled", "false")
	require.NoError(t, err)
	require.NotNil(t, disabled.Bool)
	require.False(t, *disabled.Bool)

	for _, text := range []string{`"true"`, `1`, `null`} {
		_, err := config.ParseSetValue("gortex.enabled", text)
		require.ErrorContains(t, err, "boolean")
	}

	track, err := config.ParseSetValue("gortex.track", `["services/api","web"]`)
	require.NoError(t, err)
	require.Equal(t, []string{"services/api", "web"}, track.List)

	for _, text := range []string{`["/abs"]`, `["../escape"]`, `[""]`} {
		_, err := config.ParseSetValue("gortex.track", text)
		require.ErrorContains(t, err, "gortex.track")
	}
}

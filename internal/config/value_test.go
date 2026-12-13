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

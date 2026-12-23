package cli_test

import (
	json "encoding/json/v2"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestStatusReportsGortexIndexedAndIndexing(t *testing.T) {
	dir := cleanRepo(t)
	canonDir, err := filepath.EvalSymlinks(dir)
	require.NoError(t, err)

	statusFile := installFakeGortexCLI(t)
	require.NoError(t, os.WriteFile(statusFile, []byte(fmt.Sprintf(
		`{"pid":77,"ready":true,"tracked_repos":[{"path":%q,"files":3,"nodes":15,"last_index_unix":100}]}`,
		canonDir,
	)), 0o600))

	out := execute(t, dir, "--json")
	var report struct {
		Summary struct {
			Gortex *struct {
				State   string `json:"state"`
				Indexed bool   `json:"indexed"`
			} `json:"gortex"`
		} `json:"summary"`
	}
	require.NoError(t, json.Unmarshal([]byte(out), &report))
	require.NotNil(t, report.Summary.Gortex)
	assert.Equal(t, "indexed", report.Summary.Gortex.State)
	assert.True(t, report.Summary.Gortex.Indexed)

	plain := execute(t, dir, "--simple")
	gIdx := strings.Index(plain, "gortex: indexed")
	vaIdx := strings.Index(plain, "validation:")
	assert.Positive(t, gIdx)
	assert.Less(t, gIdx, vaIdx)

	// Explicitly disabling Gortex omits it from the status summary and plain output.
	execute(t, dir, "config", "set", "gortex.enabled", "false")
	disabledJSON := execute(t, dir, "--json")
	var disabled map[string]any
	require.NoError(t, json.Unmarshal([]byte(disabledJSON), &disabled))
	summary, ok := disabled["summary"].(map[string]any)
	require.True(t, ok)
	assert.NotContains(t, summary, "gortex")
	disabledPlain := execute(t, dir, "--simple")
	assert.NotContains(t, disabledPlain, "gortex:")
}

func installFakeGortexCLI(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	statusFile := filepath.Join(dir, "status.json")
	script := `#!/bin/sh
set -eu
if [ "${1:-}" = "--no-progress" ]; then
  shift
fi
if [ "${1:-} ${2:-}" = "daemon status" ]; then
  cat "` + statusFile + `"
  exit 0
fi
printf 'unexpected gortex args: %s\n' "$*" >&2
exit 2
`
	require.NoError(t, os.WriteFile(filepath.Join(dir, "gortex"), []byte(script), 0o755))
	t.Setenv("PATH", dir+string(os.PathListSeparator)+os.Getenv("PATH"))
	return statusFile
}

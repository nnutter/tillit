package validator_test

import (
	"encoding/json/v2"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/nnutter/tillit/internal/validator"
)

func TestValidateBranchStreamsAndCleansUpLiveLog(t *testing.T) {
	dir := validationRepo(t)
	ready := filepath.Join(t.TempDir(), "ready")
	release := filepath.Join(t.TempDir(), "release")

	script := `printf 'step 1\n'; touch "$1"; while [ ! -f "$2" ]; do sleep 0.02; done; printf 'step 2\n'`
	cfg, err := json.Marshal(map[string]any{
		"validate": map[string]any{
			"command": []string{"sh", "-c", script, "sh", ready, release},
		},
	})
	require.NoError(t, err)
	writeFile(t, filepath.Join(dir, ".tillit", "config.json"), string(cfg))
	runGit(t, dir, "add", ".tillit/config.json")
	runGit(t, dir, "commit", "-m", "add validation command")
	head := strings.TrimSpace(runGit(t, dir, "rev-parse", "HEAD"))

	done := make(chan error, 1)
	go func() {
		ctx := validator.WithOutput(t.Context(), io.Discard)
		_, runErr := validator.ValidateBranch(ctx, dir)
		done <- runErr
	}()

	require.Eventually(t, func() bool {
		_, statErr := os.Stat(ready)
		return statErr == nil
	}, 5*time.Second, 10*time.Millisecond, "validation command did not start")

	var live validator.LiveLog
	require.Eventually(t, func() bool {
		var readErr error
		live, readErr = validator.ReadLiveLog(dir, head)
		if readErr != nil {
			return false
		}
		if !live.Active {
			return false
		}
		return strings.Contains(live.Output, "step 1")
	}, 5*time.Second, 10*time.Millisecond, "live log did not stream initial output")
	assert.False(t, live.Truncated)

	writeFile(t, release, "go\n")
	require.NoError(t, <-done)

	after, err := validator.ReadLiveLog(dir, head)
	require.NoError(t, err)
	assert.False(t, after.Active, "live log should be removed after validation completes")
	assert.Empty(t, after.Output)
}

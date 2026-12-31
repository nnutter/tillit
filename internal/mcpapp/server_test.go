package mcpapp_test

import (
	json "encoding/json/v2"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/nnutter/gittest"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/nnutter/tillit/internal/daemon"
	"github.com/nnutter/tillit/internal/mcpapp"
)

func connectInMemory(t *testing.T, opts mcpapp.Options) *mcp.ClientSession {
	t.Helper()
	ctx := t.Context()
	server := mcpapp.NewServer(opts)
	client := mcp.NewClient(&mcp.Implementation{Name: "test-client", Version: "1.0.0"}, nil)
	serverTransport, clientTransport := mcp.NewInMemoryTransports()
	serverSession, err := server.Connect(ctx, serverTransport, nil)
	require.NoError(t, err)
	clientSession, err := client.Connect(ctx, clientTransport, nil)
	require.NoError(t, err)
	t.Cleanup(func() {
		_ = clientSession.Close()
		_ = serverSession.Close()
	})
	return clientSession
}

func decodeStructured[T any](t *testing.T, res *mcp.CallToolResult) T {
	t.Helper()
	raw, err := json.Marshal(res.StructuredContent)
	require.NoError(t, err)
	var out T
	require.NoError(t, json.Unmarshal(raw, &out))
	return out
}

func runGit(t *testing.T, dir string, args ...string) string {
	t.Helper()
	cmd := exec.CommandContext(t.Context(), "git", args...)
	cmd.Dir = dir
	out, err := cmd.CombinedOutput()
	require.NoError(t, err, "git %v failed: %s", args, string(out))
	return strings.TrimSpace(string(out))
}

func setupTrackedRepo(t *testing.T) (string, string) {
	t.Helper()
	gittest.WithSetenvEnviron(t)
	t.Setenv("HOME", t.TempDir())
	base := t.TempDir()
	remoteDir := filepath.Join(base, "origin.git")
	repoDir := filepath.Join(base, "repo")
	require.NoError(t, os.MkdirAll(remoteDir, 0o700))
	require.NoError(t, os.MkdirAll(repoDir, 0o700))

	runGit(t, remoteDir, "init", "--bare")

	runGit(t, repoDir, "init", "-b", "main")
	runGit(t, repoDir, "config", "user.name", "Test User")
	runGit(t, repoDir, "config", "user.email", "test@example.com")
	require.NoError(t, os.WriteFile(filepath.Join(repoDir, "file.txt"), []byte("base\n"), 0o600))
	runGit(t, repoDir, "add", "file.txt")
	runGit(t, repoDir, "commit", "-m", "Base commit")
	runGit(t, repoDir, "remote", "add", "origin", remoteDir)
	runGit(t, repoDir, "push", "-u", "origin", "main")

	runGit(t, repoDir, "checkout", "-b", "feature")
	runGit(t, repoDir, "branch", "--set-upstream-to=origin/main", "feature")
	require.NoError(t, os.WriteFile(filepath.Join(repoDir, "file.txt"), []byte("v1\n"), 0o600))
	runGit(t, repoDir, "add", "file.txt")
	runGit(t, repoDir, "commit", "-m", "Feature commit\n\nChange-Id: I1111111111111111111111111111111111111111")
	tip := runGit(t, repoDir, "rev-parse", "HEAD")
	return repoDir, tip
}

func TestResourceMetadataAndHTMLOverride(t *testing.T) {
	ctx := t.Context()
	overridePath := filepath.Join(t.TempDir(), "custom.html")
	require.NoError(t, os.WriteFile(overridePath, []byte("<!doctype html><html><body>override</body></html>"), 0o600))

	embeddedClient := connectInMemory(t, mcpapp.Options{Version: "0.1.0"})
	listRes, err := embeddedClient.ListResources(ctx, nil)
	require.NoError(t, err)
	require.Len(t, listRes.Resources, 1)
	assert.Equal(t, mcpapp.ResourceURI, listRes.Resources[0].URI)
	assert.Equal(t, mcpapp.ResourceMIMEType, listRes.Resources[0].MIMEType)
	assert.Equal(t, map[string]any{"prefersBorder": false}, listRes.Resources[0].Meta["ui"])
	assert.Equal(t, map[string]any{"scrollable": false}, listRes.Resources[0].Meta["com.google.antigravity/ui"])

	readRes, err := embeddedClient.ReadResource(ctx, &mcp.ReadResourceParams{URI: mcpapp.ResourceURI})
	require.NoError(t, err)
	require.Len(t, readRes.Contents, 1)
	assert.Equal(t, mcpapp.ResourceMIMEType, readRes.Contents[0].MIMEType)
	assert.Contains(t, readRes.Contents[0].Text, "<!doctype html>")

	overrideClient := connectInMemory(t, mcpapp.Options{Version: "0.1.0", AppHTMLPath: overridePath})
	overrideRead, err := overrideClient.ReadResource(ctx, &mcp.ReadResourceParams{URI: mcpapp.ResourceURI})
	require.NoError(t, err)
	require.Len(t, overrideRead.Contents, 1)
	assert.Contains(t, overrideRead.Contents[0].Text, "override")
}

func TestToolMetadataContracts(t *testing.T) {
	ctx := t.Context()
	client := connectInMemory(t, mcpapp.Options{Version: "0.1.0"})
	toolsRes, err := client.ListTools(ctx, nil)
	require.NoError(t, err)

	byName := make(map[string]*mcp.Tool, len(toolsRes.Tools))
	for _, tool := range toolsRes.Tools {
		byName[tool.Name] = tool
	}

	showStatus := byName["show_status"]
	require.NotNil(t, showStatus)
	assert.Equal(t, map[string]any{"resourceUri": mcpapp.ResourceURI}, showStatus.Meta["ui"])
	assert.Nil(t, showStatus.Meta["com.google.antigravity/ui"])

	openPanel := byName["open_status_panel"]
	require.NotNil(t, openPanel)
	assert.Equal(t, map[string]any{"resourceUri": mcpapp.ResourceURI}, openPanel.Meta["ui"])
	agUI, ok := openPanel.Meta["com.google.antigravity/ui"].(map[string]any)
	require.True(t, ok)
	entrypoints, ok := agUI["entrypoints"].([]any)
	require.True(t, ok)
	require.Len(t, entrypoints, 1)
	assert.Equal(t, map[string]any{"type": "aux_pane", "title": "Tillit Status"}, entrypoints[0])

	appOnlyTools := []string{
		"get_status",
		"get_commit_detail",
		"retry_commit",
		"retry_failed",
		"skip_commit",
		"merge_pr",
		"squash_fixups",
		"start_daemon",
		"stop_daemon",
	}
	for _, name := range appOnlyTools {
		tool := byName[name]
		require.NotNil(t, tool, "missing tool %s", name)
		assert.Equal(t, map[string]any{"visibility": []any{"app"}}, tool.Meta["ui"], "tool %s must be app-only", name)
	}
}

func TestStatusDetailAndStackActions(t *testing.T) {
	ctx := t.Context()
	repoDir, tip := setupTrackedRepo(t)
	client := connectInMemory(t, mcpapp.Options{Version: "0.1.0", DefaultRepo: repoDir})

	// Panel launch works with empty arguments and resolves DefaultRepo.
	panelRes, err := client.CallTool(ctx, &mcp.CallToolParams{
		Name:      "open_status_panel",
		Arguments: map[string]any{},
	})
	require.NoError(t, err)
	panel := decodeStructured[mcpapp.StatusPayload](t, panelRes)
	assert.Equal(t, "panel", panel.Surface)
	assert.Equal(t, repoDir, panel.Repo)
	assert.Empty(t, panel.Error)
	require.NotNil(t, panel.Report)
	assert.Equal(t, "feature", panel.Report.Branch)
	assert.NotEmpty(t, panel.Report.Commits)
	assert.NotEmpty(t, panel.AvailableRepos)

	// Inline card sets surface to "card".
	cardRes, err := client.CallTool(ctx, &mcp.CallToolParams{
		Name:      "show_status",
		Arguments: map[string]any{"repo": repoDir},
	})
	require.NoError(t, err)
	card := decodeStructured[mcpapp.StatusPayload](t, cardRes)
	assert.Equal(t, "card", card.Surface)
	assert.Equal(t, repoDir, card.Repo)

	// Detail lookup returns commit metadata.
	detailRes, err := client.CallTool(ctx, &mcp.CallToolParams{
		Name:      "get_commit_detail",
		Arguments: map[string]any{"repo": repoDir, "commit": tip},
	})
	require.NoError(t, err)
	detail := decodeStructured[mcpapp.CommitDetailPayload](t, detailRes)
	assert.Equal(t, tip, detail.Commit)
	assert.Equal(t, "Feature commit", detail.Subject)

	// Skip and retry mutate state cleanly without starting the daemon.
	skipRes, err := client.CallTool(ctx, &mcp.CallToolParams{
		Name:      "skip_commit",
		Arguments: map[string]any{"repo": repoDir, "commit": tip},
	})
	require.NoError(t, err)
	skipPayload := decodeStructured[mcpapp.ActionResultPayload](t, skipRes)
	assert.Equal(t, "skip_commit", skipPayload.Action)
	assert.Empty(t, skipPayload.Error)

	retryRes, err := client.CallTool(ctx, &mcp.CallToolParams{
		Name:      "retry_commit",
		Arguments: map[string]any{"repo": repoDir, "commit": tip},
	})
	require.NoError(t, err)
	retryPayload := decodeStructured[mcpapp.ActionResultPayload](t, retryRes)
	assert.Equal(t, "retry_commit", retryPayload.Action)
	assert.Empty(t, retryPayload.Error)

	retryFailedRes, err := client.CallTool(ctx, &mcp.CallToolParams{
		Name:      "retry_failed",
		Arguments: map[string]any{"repo": repoDir},
	})
	require.NoError(t, err)
	retryFailedPayload := decodeStructured[mcpapp.ActionResultPayload](t, retryFailedRes)
	assert.Equal(t, "retry_failed", retryFailedPayload.Action)
	assert.Empty(t, retryFailedPayload.Error)
}

func TestDaemonToolsHandleStoppedAndUnsupervisedDaemon(t *testing.T) {
	ctx := t.Context()
	repoDir, _ := setupTrackedRepo(t)
	client := connectInMemory(t, mcpapp.Options{Version: "0.1.0", DefaultRepo: repoDir})

	stoppedRes, err := client.CallTool(ctx, &mcp.CallToolParams{
		Name:      "stop_daemon",
		Arguments: map[string]any{"repo": repoDir},
	})
	require.NoError(t, err)
	stoppedPayload := decodeStructured[mcpapp.ActionResultPayload](t, stoppedRes)
	assert.Equal(t, "stop_daemon", stoppedPayload.Action)
	assert.Empty(t, stoppedPayload.Error)
	assert.Contains(t, stoppedPayload.Summary, "already stopped")

	ctrl, err := daemon.StartInProcess(ctx, repoDir)
	require.NoError(t, err)
	t.Cleanup(ctrl.Close)

	unsupRes, err := client.CallTool(ctx, &mcp.CallToolParams{
		Name:      "stop_daemon",
		Arguments: map[string]any{"repo": repoDir},
	})
	require.NoError(t, err)
	unsupPayload := decodeStructured[mcpapp.ActionResultPayload](t, unsupRes)
	assert.Equal(t, "stop_daemon", unsupPayload.Action)
	assert.Contains(t, unsupPayload.Error, "not supervised")
}

func TestStatusReturnsStructuredErrorWithoutUpstream(t *testing.T) {
	gittest.WithSetenvEnviron(t)
	t.Setenv("HOME", t.TempDir())
	ctx := t.Context()
	repoDir := t.TempDir()
	runGit(t, repoDir, "init", "-b", "orphan-feature")

	client := connectInMemory(t, mcpapp.Options{Version: "0.1.0"})
	res, err := client.CallTool(ctx, &mcp.CallToolParams{
		Name:      "show_status",
		Arguments: map[string]any{"repo": repoDir},
	})
	require.NoError(t, err)
	payload := decodeStructured[mcpapp.StatusPayload](t, res)
	assert.Equal(t, repoDir, payload.Repo)
	assert.Contains(t, payload.Error, "upstream")
}

func TestWorktreeDiscoveryDefaultsToMostRecentAntigravityWorktree(t *testing.T) {
	gittest.WithSetenvEnviron(t)
	t.Setenv("HOME", t.TempDir())
	appData := t.TempDir()
	t.Setenv("ANTIGRAVITY_APP_DATA_DIR", appData)
	t.Setenv("TILLIT_MCP_WORKTREE_DIRS", "")

	nonGitDir := t.TempDir()
	t.Chdir(nonGitDir)

	older := filepath.Join(appData, "worktrees", "proj", "older")
	newer := filepath.Join(appData, "worktrees", "proj", "newer")
	initSimpleWorktree(t, older, "older-branch")
	initSimpleWorktree(t, newer, "newer-branch")

	past := time.Now().Add(-2 * time.Hour)
	future := time.Now().Add(-1 * time.Minute)
	setTreeTime(t, older, past)
	setTreeTime(t, newer, future)

	client := connectInMemory(t, mcpapp.Options{Version: "0.1.0"})
	res, err := client.CallTool(t.Context(), &mcp.CallToolParams{
		Name:      "open_status_panel",
		Arguments: map[string]any{},
	})
	require.NoError(t, err)
	payload := decodeStructured[mcpapp.StatusPayload](t, res)
	assert.Equal(t, newer, payload.Repo)
	require.GreaterOrEqual(t, len(payload.AvailableRepos), 2)
	assert.Equal(t, newer, payload.AvailableRepos[0].Path)
	assert.True(t, payload.AvailableRepos[0].Current)
	assert.Equal(t, older, payload.AvailableRepos[1].Path)
}

func TestWorktreeDiscoveryExcludesBareAndInternalCheckouts(t *testing.T) {
	gittest.WithSetenvEnviron(t)
	t.Setenv("HOME", t.TempDir())
	t.Setenv("ANTIGRAVITY_APP_DATA_DIR", t.TempDir())
	t.Setenv("TILLIT_MCP_WORKTREE_DIRS", "")

	base := t.TempDir()
	bareDir := filepath.Join(base, "repo.git")
	linkedDir := filepath.Join(base, "linked")
	internalDir := filepath.Join(bareDir, ".git", "tillit", "checkouts", "deadbeef")
	require.NoError(t, os.MkdirAll(bareDir, 0o700))
	require.NoError(t, os.MkdirAll(filepath.Dir(internalDir), 0o700))

	seedDir := filepath.Join(base, "seed")
	initSimpleWorktree(t, seedDir, "main")
	runGit(t, bareDir, "init", "--bare")
	runGit(t, seedDir, "remote", "add", "origin", bareDir)
	runGit(t, seedDir, "push", "origin", "main")
	runGit(t, bareDir, "worktree", "add", linkedDir, "main")
	runGit(t, bareDir, "worktree", "add", "--detach", internalDir, "main")

	client := connectInMemory(t, mcpapp.Options{Version: "0.1.0"})
	res, err := client.CallTool(t.Context(), &mcp.CallToolParams{
		Name:      "show_status",
		Arguments: map[string]any{"repo": linkedDir},
	})
	require.NoError(t, err)
	payload := decodeStructured[mcpapp.StatusPayload](t, res)

	paths := make([]string, 0, len(payload.AvailableRepos))
	for _, opt := range payload.AvailableRepos {
		paths = append(paths, opt.Path)
	}
	assert.Contains(t, paths, linkedDir)
	assert.NotContains(t, paths, bareDir)
	assert.NotContains(t, paths, internalDir)
}

func TestWorktreeDiscoveryAllowsTempWorktreeUnderCheckoutPath(t *testing.T) {
	gittest.WithSetenvEnviron(t)
	t.Setenv("HOME", t.TempDir())
	appData := filepath.Join(t.TempDir(), ".git", "tillit", "checkouts", "runner", ".tmp", "app-data")
	t.Setenv("ANTIGRAVITY_APP_DATA_DIR", appData)
	t.Setenv("TILLIT_MCP_WORKTREE_DIRS", "")
	t.Chdir(t.TempDir())

	nested := filepath.Join(appData, "worktrees", "proj", "nested")
	initSimpleWorktree(t, nested, "nested-branch")

	client := connectInMemory(t, mcpapp.Options{Version: "0.1.0"})
	res, err := client.CallTool(t.Context(), &mcp.CallToolParams{
		Name:      "open_status_panel",
		Arguments: map[string]any{},
	})
	require.NoError(t, err)
	payload := decodeStructured[mcpapp.StatusPayload](t, res)
	assert.Equal(t, nested, payload.Repo)
}

func initSimpleWorktree(t *testing.T, dir, branch string) {
	t.Helper()
	require.NoError(t, os.MkdirAll(dir, 0o700))
	runGit(t, dir, "init", "-b", branch)
	runGit(t, dir, "config", "user.name", "Test User")
	runGit(t, dir, "config", "user.email", "test@example.com")
	require.NoError(t, os.WriteFile(filepath.Join(dir, "file.txt"), []byte(branch+"\n"), 0o600))
	runGit(t, dir, "add", "file.txt")
	runGit(t, dir, "commit", "-m", "Initial "+branch)
}

func setTreeTime(t *testing.T, dir string, ts time.Time) {
	t.Helper()
	for _, rel := range []string{"", ".git", ".git/HEAD", ".git/index"} {
		target := filepath.Join(dir, rel)
		if _, err := os.Stat(target); err == nil {
			require.NoError(t, os.Chtimes(target, ts, ts))
		}
	}
}

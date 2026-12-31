package cli_test

import (
	"bytes"
	"os/exec"
	"path/filepath"
	"testing"

	"github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/nnutter/tillit/internal/cli"
	"github.com/nnutter/tillit/internal/mcpapp"
)

func TestMCPHelp(t *testing.T) {
	var out bytes.Buffer
	root := cli.New("test")
	root.SetOut(&out)
	root.SetErr(&out)
	root.SetArgs([]string{"mcp", "--help"})
	require.NoError(t, root.ExecuteContext(t.Context()))
	assert.Contains(t, out.String(), "Serve the Tillit status MCP App over stdio")
	assert.Contains(t, out.String(), "--repo")
	assert.Contains(t, out.String(), "--app-html")
}

func TestMCPStdioHandshakeAndDiscovery(t *testing.T) {
	ctx := t.Context()
	bin := filepath.Join(t.TempDir(), "tillit")
	buildCmd := exec.CommandContext(ctx, "go", "build", "-o", bin, "../../cmd/tillit")
	buildOut, err := buildCmd.CombinedOutput()
	require.NoError(t, err, "build tillit: %s", string(buildOut))

	client := mcp.NewClient(&mcp.Implementation{Name: "cli-test", Version: "1.0.0"}, nil)
	transport := &mcp.CommandTransport{
		Command: exec.CommandContext(ctx, bin, "mcp"),
	}
	session, err := client.Connect(ctx, transport, nil)
	require.NoError(t, err)
	t.Cleanup(func() { _ = session.Close() })

	toolsRes, err := session.ListTools(ctx, nil)
	require.NoError(t, err)
	names := make([]string, 0, len(toolsRes.Tools))
	for _, tool := range toolsRes.Tools {
		names = append(names, tool.Name)
	}
	assert.Contains(t, names, "show_status")
	assert.Contains(t, names, "open_status_panel")
	assert.Contains(t, names, "get_commit_detail")

	res, err := session.ReadResource(ctx, &mcp.ReadResourceParams{URI: mcpapp.ResourceURI})
	require.NoError(t, err)
	require.Len(t, res.Contents, 1)
	assert.Equal(t, mcpapp.ResourceMIMEType, res.Contents[0].MIMEType)
	assert.Contains(t, res.Contents[0].Text, "<!doctype html>")
}

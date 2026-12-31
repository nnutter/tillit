// Package mcpapp serves the Tillit status MCP App resource and tools.
package mcpapp

import (
	_ "embed"
)

const (
	// ResourceURI is the MCP App resource URI for the Tillit status UI.
	ResourceURI = "ui://tillit/status.html"
	// ResourceMIMEType is the MIME type required for MCP App HTML documents.
	ResourceMIMEType = "text/html;profile=mcp-app"
)

//go:embed dist/app.html
var embeddedHTML string

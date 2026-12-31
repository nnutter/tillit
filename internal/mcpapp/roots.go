package mcpapp

import (
	"context"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"strings"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/nnutter/tillit/internal/repository"
)

func resolveRepo(ctx context.Context, session *mcp.ServerSession, explicit, defaultRepo string) (string, []string) {
	roots := listClientRoots(ctx, session)
	if explicit != "" {
		return cleanAbsPath(explicit), roots
	}
	if defaultRepo != "" {
		return cleanAbsPath(defaultRepo), roots
	}
	for _, root := range roots {
		if isDir(root) {
			return root, roots
		}
	}
	cwd, err := os.Getwd()
	if err != nil {
		return ".", roots
	}
	return cleanAbsPath(cwd), roots
}

func discoverRepos(ctx context.Context, currentRepo string, roots []string) []RepoOption {
	seen := make(map[string]bool)
	var options []RepoOption
	add := func(path, branch string) {
		abs := cleanAbsPath(path)
		if abs == "" {
			return
		}
		if seen[abs] {
			return
		}
		seen[abs] = true
		options = append(options, RepoOption{
			Path:    abs,
			Branch:  branch,
			Current: abs == currentRepo,
		})
	}

	for _, wt := range listGitWorktrees(ctx, currentRepo) {
		add(wt.Path, wt.Branch)
	}
	if currentRepo != "" {
		add(currentRepo, "")
	}
	for _, root := range roots {
		for _, wt := range listGitWorktrees(ctx, root) {
			add(wt.Path, wt.Branch)
		}
		add(root, "")
	}
	return options
}

func listClientRoots(ctx context.Context, session *mcp.ServerSession) []string {
	if session == nil {
		return nil
	}
	//lint:ignore SA1019 Roots remain supported by MCP hosts such as Antigravity during the deprecation window.
	res, err := session.ListRoots(ctx, nil)
	if err != nil {
		return nil
	}
	if res == nil {
		return nil
	}
	paths := make([]string, 0, len(res.Roots))
	for _, root := range res.Roots {
		if p := fileURIToPath(root.URI); p != "" {
			paths = append(paths, cleanAbsPath(p))
		}
	}
	return paths
}

func fileURIToPath(raw string) string {
	parsed, err := url.Parse(raw)
	if err != nil {
		return ""
	}
	if parsed.Scheme != "file" {
		return ""
	}
	return parsed.Path
}

func listGitWorktrees(ctx context.Context, repo string) []RepoOption {
	if !isDir(repo) {
		return nil
	}
	cmd := exec.CommandContext(ctx, "git", "worktree", "list", "--porcelain")
	cmd.Dir = repo
	cmd.Env = repository.CleanEnv()
	out, err := cmd.Output()
	if err != nil {
		return nil
	}
	return parseWorktreePorcelain(string(out))
}

func parseWorktreePorcelain(output string) []RepoOption {
	var (
		worktrees []RepoOption
		current   RepoOption
	)
	flush := func() {
		if current.Path != "" {
			worktrees = append(worktrees, current)
			current = RepoOption{}
		}
	}
	for line := range strings.SplitSeq(output, "\n") {
		line = strings.TrimSpace(line)
		if line == "" {
			flush()
			continue
		}
		if path, ok := strings.CutPrefix(line, "worktree "); ok {
			flush()
			current.Path = path
			continue
		}
		if ref, ok := strings.CutPrefix(line, "branch "); ok {
			current.Branch = strings.TrimPrefix(ref, "refs/heads/")
		}
	}
	flush()
	return worktrees
}

func cleanAbsPath(path string) string {
	if path == "" {
		return ""
	}
	abs, err := filepath.Abs(path)
	if err != nil {
		return filepath.Clean(path)
	}
	return filepath.Clean(abs)
}

func isDir(path string) bool {
	if path == "" {
		return false
	}
	info, err := os.Stat(path)
	if err != nil {
		return false
	}
	return info.IsDir()
}

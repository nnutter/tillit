package mcpapp

import (
	"cmp"
	"context"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/nnutter/tillit/internal/repository"
)

type discoveredWorktree struct {
	option   RepoOption
	activity time.Time
}

func resolveRepo(ctx context.Context, session *mcp.ServerSession, explicit, defaultRepo string) (string, []string) {
	roots := listClientRoots(ctx, session)
	if explicit != "" {
		return cleanAbsPath(explicit), roots
	}
	if defaultRepo != "" {
		return cleanAbsPath(defaultRepo), roots
	}
	for _, root := range roots {
		if isGitWorktree(root) {
			return root, roots
		}
	}
	if cwd, err := os.Getwd(); err == nil {
		if abs := cleanAbsPath(cwd); isGitWorktree(abs) {
			return abs, roots
		}
	}
	if discovered := scanConfiguredWorktrees(); len(discovered) > 0 {
		return discovered[0].Path, roots
	}
	if cwd, err := os.Getwd(); err == nil {
		return cleanAbsPath(cwd), roots
	}
	return ".", roots
}

func discoverRepos(ctx context.Context, currentRepo string, roots []string) []RepoOption {
	entries := make(map[string]RepoOption)
	addWithSiblings := func(path string) {
		for _, wt := range listGitWorktrees(ctx, path) {
			addWorktreeOption(entries, currentRepo, wt)
		}
		addWorktreeOption(entries, currentRepo, RepoOption{Path: path})
	}

	addWithSiblings(currentRepo)
	for _, wt := range scanConfiguredWorktrees() {
		addWithSiblings(wt.Path)
	}
	for _, root := range roots {
		addWithSiblings(root)
	}

	options := sortByActivity(entries)
	if len(options) == 0 {
		if currentRepo != "" {
			return []RepoOption{{Path: cleanAbsPath(currentRepo), Current: true}}
		}
	}
	return options
}

func addWorktreeOption(entries map[string]RepoOption, currentRepo string, opt RepoOption) {
	abs := cleanAbsPath(opt.Path)
	if abs == "" {
		return
	}
	if isInternalCheckout(abs) {
		return
	}
	if !isGitWorktree(abs) {
		return
	}
	existing, ok := entries[abs]
	if !ok {
		opt.Path = abs
		opt.Current = abs == currentRepo
		entries[abs] = opt
		return
	}
	if existing.Branch == "" {
		existing.Branch = opt.Branch
		entries[abs] = existing
	}
}

func sortByActivity(entries map[string]RepoOption) []RepoOption {
	items := make([]discoveredWorktree, 0, len(entries))
	for _, opt := range entries {
		items = append(items, discoveredWorktree{
			option:   opt,
			activity: worktreeActivity(opt.Path),
		})
	}
	slices.SortFunc(items, func(a, b discoveredWorktree) int {
		if order := b.activity.Compare(a.activity); order != 0 {
			return order
		}
		return cmp.Compare(a.option.Path, b.option.Path)
	})
	options := make([]RepoOption, 0, len(items))
	for _, item := range items {
		options = append(options, item.option)
	}
	return options
}

func scanConfiguredWorktrees() []RepoOption {
	entries := make(map[string]RepoOption)
	for _, base := range worktreeScanDirs() {
		for _, path := range findWorktreesInDir(base, 2) {
			abs := cleanAbsPath(path)
			if isInternalCheckout(abs) {
				continue
			}
			entries[abs] = RepoOption{Path: abs}
		}
	}
	return sortByActivity(entries)
}

func worktreeScanDirs() []string {
	var dirs []string
	if appData := antigravityAppDataDir(); appData != "" {
		dirs = append(dirs, filepath.Join(appData, "worktrees"))
	}
	if extra := os.Getenv("TILLIT_MCP_WORKTREE_DIRS"); extra != "" {
		for dir := range strings.SplitSeq(extra, string(os.PathListSeparator)) {
			if trimmed := strings.TrimSpace(dir); trimmed != "" {
				dirs = append(dirs, trimmed)
			}
		}
	}
	return dirs
}

func antigravityAppDataDir() string {
	if explicit := os.Getenv("ANTIGRAVITY_APP_DATA_DIR"); explicit != "" {
		return explicit
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return ""
	}
	return filepath.Join(home, ".gemini", "antigravity")
}

func findWorktreesInDir(dir string, maxDepth int) []string {
	if maxDepth < 0 {
		return nil
	}
	if !isDir(dir) {
		return nil
	}
	if isGitWorktree(dir) {
		return []string{dir}
	}
	if maxDepth == 0 {
		return nil
	}
	children, err := os.ReadDir(dir)
	if err != nil {
		return nil
	}
	var found []string
	for _, child := range children {
		if !child.IsDir() {
			continue
		}
		if strings.HasPrefix(child.Name(), ".") {
			continue
		}
		found = append(found, findWorktreesInDir(filepath.Join(dir, child.Name()), maxDepth-1)...)
	}
	return found
}

func worktreeActivity(path string) time.Time {
	var latest time.Time
	latest = newestModTime(latest, path)
	gitDir, err := repository.GitDir(path)
	if err != nil {
		return latest
	}
	latest = newestModTime(latest, filepath.Join(gitDir, "HEAD"))
	latest = newestModTime(latest, filepath.Join(gitDir, "index"))
	latest = newestModTime(latest, filepath.Join(gitDir, "tillit", "state.db"))
	return latest
}

func newestModTime(current time.Time, path string) time.Time {
	info, err := os.Stat(path)
	if err != nil {
		return current
	}
	if info.ModTime().After(current) {
		return info.ModTime()
	}
	return current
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

type porcelainEntry struct {
	option RepoOption
	bare   bool
}

func parseWorktreePorcelain(output string) []RepoOption {
	var (
		worktrees []RepoOption
		current   porcelainEntry
	)
	flush := func() {
		if shouldIncludeWorktree(current) {
			worktrees = append(worktrees, current.option)
		}
		current = porcelainEntry{}
	}
	for line := range strings.SplitSeq(output, "\n") {
		applyPorcelainLine(strings.TrimSpace(line), &current, flush)
	}
	flush()
	return worktrees
}

func applyPorcelainLine(line string, current *porcelainEntry, flush func()) {
	if line == "" {
		flush()
		return
	}
	if path, ok := strings.CutPrefix(line, "worktree "); ok {
		flush()
		current.option.Path = path
		return
	}
	if line == "bare" {
		current.bare = true
		return
	}
	if ref, ok := strings.CutPrefix(line, "branch "); ok {
		current.option.Branch = strings.TrimPrefix(ref, "refs/heads/")
	}
}

func shouldIncludeWorktree(entry porcelainEntry) bool {
	if entry.option.Path == "" {
		return false
	}
	if entry.bare {
		return false
	}
	return !isInternalCheckout(entry.option.Path)
}

func isInternalCheckout(path string) bool {
	slashed := filepath.ToSlash(path)
	_, rest, ok := strings.CutLast(slashed, "/.git/tillit/checkouts/")
	if !ok {
		return false
	}
	if rest == "" {
		return false
	}
	return !strings.Contains(rest, "/")
}

func isGitWorktree(path string) bool {
	if !isDir(path) {
		return false
	}
	_, err := os.Stat(filepath.Join(path, ".git"))
	return err == nil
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

package gortex

import (
	"context"
	json "encoding/json/v2"
	"errors"
	"fmt"
	"hash/fnv"
	"os/exec"
	"path/filepath"
	"strings"

	"github.com/nnutter/tillit/internal/repository"
)

type daemonStatusResponse struct {
	PID              int                 `json:"pid"`
	Ready            bool                `json:"ready"`
	IndexHealthError string              `json:"index_health_error"`
	IndexDegraded    bool                `json:"index_degraded"`
	FailedFiles      int                 `json:"failed_files"`
	TrackedRepos     []trackedRepoStatus `json:"tracked_repos"`
}

type trackedRepoStatus struct {
	Prefix           string `json:"prefix"`
	Path             string `json:"path"`
	Files            int    `json:"files"`
	Nodes            int    `json:"nodes"`
	Edges            int    `json:"edges"`
	LastIndex        int64  `json:"last_index_unix"`
	Missing          bool   `json:"missing"`
	Unloaded         bool   `json:"unloaded"`
	Loading          bool   `json:"loading"`
	Rebuilding       bool   `json:"rebuilding"`
	RebuildPhase     string `json:"rebuild_phase"`
	RebuildPercent   int    `json:"rebuild_percent"`
	IndexHealthError string `json:"index_health_error"`
	FailedFiles      int    `json:"failed_files"`
	IndexDegraded    bool   `json:"index_degraded"`
}

type viewBindingResponse struct {
	Path          string             `json:"path"`
	Matched       bool               `json:"matched"`
	CheckoutState string             `json:"checkout_state"`
	EffectiveMode string             `json:"effective_mode"`
	Route         *viewRouteResponse `json:"route"`
	Composed      bool               `json:"composed"`
	Reason        string             `json:"reason"`
}

type viewRouteResponse struct {
	State string `json:"state"`
	Ready bool   `json:"ready"`
}

func runGortex(ctx context.Context, dir string, args ...string) ([]byte, error) {
	fullArgs := append([]string{"--no-progress"}, args...)
	// #nosec G204 -- invokes the configured gortex CLI binary with fixed subcommands.
	cmd := exec.CommandContext(ctx, "gortex", fullArgs...)
	cmd.Dir = dir
	cmd.Env = repository.CleanEnv()
	out, err := cmd.Output()
	if err != nil {
		return nil, fmt.Errorf("gortex %s: %s", commandLabel(args), gortexErrorText(err))
	}
	return out, nil
}

func commandLabel(args []string) string {
	var words []string
	for _, arg := range args {
		if strings.HasPrefix(arg, "-") {
			break
		}
		if strings.ContainsAny(arg, "/\\.") {
			break
		}
		words = append(words, arg)
	}
	if len(words) == 0 {
		return "command"
	}
	return strings.Join(words, " ")
}

func gortexErrorText(err error) string {
	exitErr, ok := errors.AsType[*exec.ExitError](err)
	if !ok {
		return singleLine(err.Error())
	}
	detail := extractCLIError(string(exitErr.Stderr))
	if detail == "" {
		return singleLine(exitErr.Error())
	}
	return detail
}

func extractCLIError(stderr string) string {
	text := strings.TrimSpace(stderr)
	if strings.HasPrefix(text, "Usage:") {
		return ""
	}
	text, _, _ = strings.Cut(text, "\nUsage:")
	var first string
	for line := range strings.SplitSeq(text, "\n") {
		trimmed := strings.TrimSpace(line)
		if trimmed == "" {
			continue
		}
		if msg, ok := strings.CutPrefix(trimmed, "Error:"); ok {
			return singleLine(msg)
		}
		if first == "" {
			first = singleLine(trimmed)
		}
	}
	return first
}

func singleLine(text string) string {
	return strings.Join(strings.Fields(text), " ")
}

func isRetryableDaemonError(err error) bool {
	if err == nil {
		return false
	}
	msg := err.Error()
	if strings.Contains(msg, "repo_loading") {
		return true
	}
	if strings.Contains(msg, "store is opening or migrating") {
		return true
	}
	return strings.Contains(msg, "identity_pending")
}

func isTrackPrefixCollisionError(err error) bool {
	if err == nil {
		return false
	}
	msg := err.Error()
	if strings.Contains(msg, "prefix_collision") {
		return true
	}
	return strings.Contains(msg, "repository prefix ") && strings.Contains(msg, " is already used by ")
}

func fetchDaemonStatus(ctx context.Context, dir string) (daemonStatusResponse, error) {
	out, err := runGortex(ctx, dir, "daemon", "status", "--format", "json")
	if err != nil {
		return daemonStatusResponse{}, err
	}
	var status daemonStatusResponse
	if err := json.Unmarshal(out, &status); err != nil {
		return daemonStatusResponse{}, fmt.Errorf("read gortex daemon status: %w", err)
	}
	return status, nil
}

func startDaemon(ctx context.Context, dir string) error {
	_, err := runGortex(ctx, dir, "daemon", "start", "--detach")
	return err
}

func trackPath(ctx context.Context, dir, absPath string) error {
	_, err := runGortex(ctx, dir, "track", "--as-worktree", absPath)
	return err
}

func trackPathWithName(ctx context.Context, dir, absPath, name string) error {
	_, err := runGortex(ctx, dir, "track", "--as-worktree", "--name", name, absPath)
	return err
}

func untrackPath(ctx context.Context, dir, absPath string) error {
	_, err := runGortex(ctx, dir, "untrack", "--confirm", absPath)
	return err
}

func fallbackTrackName(target string) string {
	base := sanitizeTrackNamePart(filepath.Base(target))
	if base == "" {
		base = "repo"
	}
	sum := fnv.New32a()
	_, _ = sum.Write([]byte(canonicalPath(target)))
	return fmt.Sprintf("%s@%08x", base, sum.Sum32())
}

func sanitizeTrackNamePart(text string) string {
	const allowed = "abcdefghijklmnopqrstuvwxyzABCDEFGHIJKLMNOPQRSTUVWXYZ0123456789._-"
	sanitized := strings.Map(func(r rune) rune {
		if strings.ContainsRune(allowed, r) {
			return r
		}
		return '-'
	}, text)
	return strings.Trim(sanitized, "-")
}

func explainView(ctx context.Context, dir, absPath string) (viewBindingResponse, error) {
	out, err := runGortex(ctx, dir, "repos", "explain-view", absPath, "--index", absPath, "--format", "json")
	if err != nil {
		return viewBindingResponse{}, err
	}
	var view viewBindingResponse
	if err := json.Unmarshal(out, &view); err != nil {
		return viewBindingResponse{}, fmt.Errorf("read gortex view binding: %w", err)
	}
	return view, nil
}

func canonicalPath(path string) string {
	abs, err := filepath.Abs(path)
	if err != nil {
		return filepath.Clean(path)
	}
	resolved, err := filepath.EvalSymlinks(abs)
	if err != nil {
		return filepath.Clean(abs)
	}
	return filepath.Clean(resolved)
}

func resolveTargets(root string, tracks []string) []string {
	canonRoot := canonicalPath(root)
	if len(tracks) == 0 {
		return []string{canonRoot}
	}
	seen := make(map[string]struct{}, len(tracks))
	targets := make([]string, 0, len(tracks))
	for _, rel := range tracks {
		target := canonicalPath(filepath.Join(canonRoot, rel))
		if _, exists := seen[target]; exists {
			continue
		}
		seen[target] = struct{}{}
		targets = append(targets, target)
	}
	return targets
}

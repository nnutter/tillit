package validator

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"maps"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/nnutter/tillit/internal/repository"
	"github.com/nnutter/tillit/internal/subprocess"
)

var ErrCommandNotConfigured = errors.New("validate command is not configured")

type outputWriterKey struct{}

// WithOutput directs streamed validation command output to w instead of os.Stderr.
func WithOutput(ctx context.Context, w io.Writer) context.Context {
	return context.WithValue(ctx, outputWriterKey{}, w)
}

func outputWriter(ctx context.Context) io.Writer {
	w, ok := ctx.Value(outputWriterKey{}).(io.Writer)
	if !ok {
		return os.Stderr
	}
	if w == nil {
		return os.Stderr
	}
	return w
}

func checkout(ctx context.Context, gitDir, hash string) error {
	dest, err := repository.CheckoutDir(gitDir)
	if err != nil {
		return err
	}
	ready, err := worktreeReady(dest)
	if err != nil {
		return err
	}
	if !ready {
		return addWorktree(ctx, gitDir, dest, hash)
	}
	return runGit(ctx, dest, "checkout", "--force", "--detach", hash)
}

func worktreeReady(dest string) (bool, error) {
	_, err := os.Stat(filepath.Join(dest, ".git"))
	if errors.Is(err, os.ErrNotExist) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	return true, nil
}

func addWorktree(ctx context.Context, gitDir, dest, hash string) error {
	if err := os.MkdirAll(filepath.Dir(dest), 0o755); err != nil {
		return err
	}
	common, err := repository.CommonDir(gitDir)
	if err != nil {
		return err
	}
	return runGit(ctx, common, "--git-dir", common, "worktree", "add", "--detach", dest, hash)
}

// validationEnv holds the values tillit sets for a validation command.
type validationEnv struct {
	baseRef string
	ref     string
	vars    map[string]string
}

func runCommand(ctx context.Context, gitDir string, command []string, collectGoEvents bool, env validationEnv) (bool, commandOutput, error) {
	if len(command) == 0 {
		return false, commandOutput{}, ErrCommandNotConfigured
	}
	dest, err := repository.CheckoutDir(gitDir)
	if err != nil {
		return false, commandOutput{}, err
	}
	cmd := subprocess.CommandContext(ctx, command[0], command[1:]...)
	cmd.Dir = dest
	cmd.Env = validationCommandEnv(env)
	var capture outputCapture
	var events goEvents
	var stream io.Writer = io.MultiWriter(&capture, outputWriter(ctx))
	if collectGoEvents {
		stream = io.MultiWriter(stream, &events)
	}
	cmd.Stdout, cmd.Stderr = stream, stream
	hash, _ := gitOutput(ctx, dest, "rev-parse", "HEAD")
	started := time.Now()
	slog.InfoContext(ctx, "Starting validation", "commit", strings.TrimSpace(hash))
	err = cmd.Run()
	slog.InfoContext(ctx, "Validation finished", "commit", strings.TrimSpace(hash), "passed", err == nil, "duration", time.Since(started))
	output := capture.result()
	if collectGoEvents {
		output.Failures = events.result()
	}
	return commandResult(ctx, output, err)
}

func commandResult(ctx context.Context, output commandOutput, err error) (bool, commandOutput, error) {
	if err == nil {
		return true, output, nil
	}
	if ctx.Err() != nil {
		return false, output, ctx.Err()
	}
	if _, ok := errors.AsType[*exec.ExitError](err); ok {
		return false, output, nil
	}
	return false, output, err
}

const outputLimit = 1 << 20

type commandOutput struct {
	Text      string
	Truncated bool
	Failures  []Failure
}

type outputCapture struct {
	buffer    bytes.Buffer
	truncated bool
}

func (c *outputCapture) Write(p []byte) (int, error) {
	size := min(len(p), outputLimit-c.buffer.Len())
	_, _ = c.buffer.Write(p[:size])
	if size < len(p) {
		c.truncated = true
	}
	return len(p), nil
}

func (c *outputCapture) result() commandOutput {
	return commandOutput{
		Text:      strings.ToValidUTF8(c.buffer.String(), "\uFFFD"),
		Truncated: c.truncated,
	}
}

func runGit(ctx context.Context, dir string, args ...string) error {
	_, err := gitOutput(ctx, dir, args...)
	return err
}

func gitOutput(ctx context.Context, dir string, args ...string) (string, error) {
	cmd := gitCommand(ctx, dir, args...)
	out, err := cmd.Output()
	if err != nil {
		return "", gitError(args, err)
	}
	return string(out), nil
}

func gitCommand(ctx context.Context, dir string, args ...string) *exec.Cmd {
	prefix := []string{"-c", "core.hooksPath=/dev/null", "-c", "commit.gpgsign=false"}
	cmd := exec.CommandContext(ctx, "git", append(prefix, args...)...)
	cmd.Dir = dir
	cmd.Env = commandEnv()
	return cmd
}

func gitError(args []string, err error) error {
	name := "git"
	if len(args) > 0 {
		name = args[0]
	}
	exit, ok := errors.AsType[*exec.ExitError](err)
	if ok {
		return exitError(name, exit)
	}
	return fmt.Errorf("%s: %w", name, err)
}

func exitError(name string, exit *exec.ExitError) error {
	text := strings.TrimSpace(string(exit.Stderr))
	if text == "" {
		return fmt.Errorf("%s: %w", name, exit)
	}
	return fmt.Errorf("%s: %s", name, text)
}

func commandEnv() []string {
	return repository.CleanEnv()
}

const validationGoMaxProcs = "2"

func validationCommandEnv(env validationEnv) []string {
	variables := setEnvVar(applyGitHubEnv(commandEnv(), env), "GOMAXPROCS", validationGoMaxProcs)
	for _, name := range slices.Sorted(maps.Keys(env.vars)) {
		variables = setEnvVar(variables, name, env.vars[name])
	}
	return variables
}

//constable:pure
func setEnvVar(env []string, key, value string) []string {
	kept := make([]string, 0, len(env)+1)
	for _, entry := range env {
		entryKey, _, _ := strings.Cut(entry, "=")
		if entryKey == key {
			continue
		}
		kept = append(kept, entry)
	}
	return append(kept, key+"="+value)
}

//constable:pure
func githubBaseRef(target string) string {
	if rest, ok := strings.CutPrefix(target, "refs/remotes/"); ok {
		if _, branch, ok := strings.Cut(rest, "/"); ok {
			return branch
		}
		return rest
	}
	if branch, ok := strings.CutPrefix(target, "refs/heads/"); ok {
		return branch
	}
	return target
}

//constable:pure
func applyGitHubEnv(env []string, gh validationEnv) []string {
	kept := make([]string, 0, len(env)+2)
	for _, entry := range env {
		key, _, _ := strings.Cut(entry, "=")
		if isOverriddenGitHubEnv(key, gh) {
			continue
		}
		kept = append(kept, entry)
	}
	if gh.baseRef != "" {
		kept = append(kept, "GITHUB_BASE_REF="+gh.baseRef)
	}
	if gh.ref != "" {
		kept = append(kept, "GITHUB_REF="+gh.ref)
	}
	return kept
}

//constable:pure
func isOverriddenGitHubEnv(key string, gh validationEnv) bool {
	switch key {
	case "GITHUB_BASE_REF":
		return gh.baseRef != ""
	case "GITHUB_REF":
		return gh.ref != ""
	default:
		return false
	}
}

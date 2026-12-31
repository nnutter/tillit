package cli_test

import (
	"bytes"
	"context"
	"encoding/json/v2"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/go-git/go-git/v6"
	gitconfig "github.com/go-git/go-git/v6/config"
	"github.com/go-git/go-git/v6/plumbing"
	"github.com/go-git/go-git/v6/plumbing/object"
	"github.com/stretchr/testify/require"

	"github.com/nnutter/gittest"

	"github.com/nnutter/tillit/internal/cli"
	"github.com/nnutter/tillit/internal/daemon"
	"github.com/nnutter/tillit/internal/validator"
)

func TestStatusShowsEveryBranchCommit(t *testing.T) {
	dir := cleanRepo(t)
	writeConfig(t, dir, []string{"false"}, "")
	execute(t, dir, "config", "set", "validate.triggers", `["commits","code"]`)
	repo, err := git.PlainOpen(dir)
	require.NoError(t, err)
	defer func() { _ = repo.Close() }()
	wt, err := repo.Worktree()
	require.NoError(t, err)
	sig := &object.Signature{Name: "Test", Email: "test@example.com", When: time.Now()}
	first, err := wt.Commit("first failure", &git.CommitOptions{Author: sig, AllowEmptyCommits: true})
	require.NoError(t, err)
	_, err = validator.ValidateBranchWithOptions(t.Context(), dir, validator.ValidateOptions{Eager: true})
	require.NoError(t, err)
	second, err := wt.Commit("later pending", &git.CommitOptions{Author: sig, AllowEmptyCommits: true})
	require.NoError(t, err)
	out := execute(t, dir, "--simple")
	header, rest, _ := strings.Cut(out, "\n")
	metadata, _, _ := strings.Cut(rest, "\n")
	require.Equal(t, "Tillit stopped", header)
	require.Contains(t, metadata, "Triggers: commits, code   branch: ")
	require.Contains(t, out, "| Base")
	require.Contains(t, out, first.String()[:7]+" first failure failed")
	require.Contains(t, out, second.String()[:7]+" later pending pending")
	require.Contains(t, out, "Change: — | Code: — | Commits: ok | Warning: Change-Id is missing")
	running, err := daemon.Running(dir)
	require.NoError(t, err)
	require.False(t, running)
}

func TestStatusJSON(t *testing.T) {
	dir := cleanRepo(t)
	writeConfig(t, dir, []string{"false"}, "")
	repo, err := git.PlainOpen(dir)
	require.NoError(t, err)
	defer func() { _ = repo.Close() }()
	wt, err := repo.Worktree()
	require.NoError(t, err)
	sig := &object.Signature{Name: "Test", Email: "test@example.com", When: time.Now()}
	first, err := wt.Commit("first failure", &git.CommitOptions{Author: sig, AllowEmptyCommits: true})
	require.NoError(t, err)
	_, err = validator.ValidateBranchWithOptions(t.Context(), dir, validator.ValidateOptions{Eager: true})
	require.NoError(t, err)
	second, err := wt.Commit("later pending", &git.CommitOptions{Author: sig, AllowEmptyCommits: true})
	require.NoError(t, err)

	out := execute(t, dir, "--json")
	var report struct {
		Version  int    `json:"version"`
		Daemon   string `json:"daemon"`
		Branch   string `json:"branch"`
		Tip      string `json:"tip"`
		Boundary string `json:"boundary"`
		Summary  struct {
			Validation   map[string]int `json:"validation"`
			Verification map[string]int `json:"verification"`
		} `json:"summary"`
		Commits []struct {
			validator.IdentityStatus
			Base         bool   `json:"base"`
			TestedTip    string `json:"tested_tip"`
			ID           string `json:"id"`
			Commit       string `json:"commit"`
			Subject      string `json:"subject"`
			Validation   string `json:"validation"`
			Verification struct {
				Status string `json:"status"`
			} `json:"verification"`
		} `json:"commits"`
	}
	require.NoError(t, json.Unmarshal([]byte(out), &report))
	require.Equal(t, 1, report.Version)
	require.Equal(t, "stopped", report.Daemon)
	require.Equal(t, second.String(), report.Tip)
	require.Equal(t, 2, report.Summary.Validation["failed"])
	require.Equal(t, 1, report.Summary.Validation["pending"])
	require.Equal(t, 3, report.Summary.Verification["bypassed"])
	require.Len(t, report.Commits, 3)
	require.Equal(t, report.Boundary, report.Commits[0].Commit)
	require.True(t, report.Commits[0].Base)
	require.Equal(t, "failed", report.Commits[0].Validation)
	require.Equal(t, "bypassed", report.Commits[0].Verification.Status)
	require.Equal(t, first.String(), report.Commits[1].Commit)
	require.False(t, report.Commits[1].Base)
	require.Equal(t, first.String()[:7], report.Commits[1].ID)
	require.Equal(t, "failed", report.Commits[1].Validation)
	require.Equal(t, first.String(), report.Commits[1].TestedTip)
	require.Equal(t, validator.IdentityStatus{Change: "—", Code: "—", Commits: "ok", Warning: "Change-Id is missing"}, report.Commits[1].IdentityStatus)
	require.Equal(t, "bypassed", report.Commits[1].Verification.Status)
	require.Equal(t, second.String(), report.Commits[2].Commit)
	require.Equal(t, "pending", report.Commits[2].Validation)
	running, err := daemon.Running(dir)
	require.NoError(t, err)
	require.False(t, running)
}

func TestStatusDuringRebaseInLinkedWorktree(t *testing.T) {
	dir := cleanRepo(t)
	disableGortex(t)
	linked := filepath.Join(t.TempDir(), "linked")
	runGit := func(worktree string, args ...string) {
		t.Helper()
		cmd := exec.CommandContext(t.Context(), "git", args...)
		cmd.Dir = worktree
		out, err := cmd.CombinedOutput()
		require.NoError(t, err, "%s", out)
	}
	runGit(dir, "worktree", "add", "-b", "feature", linked)
	runGit(linked, "branch", "--set-upstream-to", "master")
	runGit(linked, "commit", "--allow-empty", "-m", "feature change")
	rebase := exec.CommandContext(t.Context(), "git", "rebase", "--exec", "false", "HEAD^")
	rebase.Dir = linked
	out, err := rebase.CombinedOutput()
	require.Error(t, err)
	require.Contains(t, string(out), "execution failed")

	ctrl, err := daemon.StartInProcess(t.Context(), linked)
	require.NoError(t, err)
	t.Cleanup(ctrl.Close)
	pid := os.Getpid()
	require.Contains(t, execute(t, linked, "--simple"), fmt.Sprintf("Tillit auto-paused (Git rebase in progress) (pid %d)\n", pid))
	var report struct {
		Daemon    string `json:"daemon"`
		DaemonPID int    `json:"daemon_pid"`
	}
	require.NoError(t, json.Unmarshal([]byte(execute(t, linked, "--json")), &report))
	require.Equal(t, "auto-paused", report.Daemon)
	require.Equal(t, pid, report.DaemonPID)
	require.Contains(t, execute(t, dir, "--simple"), "Tillit stopped\n")

	runGit(linked, "rebase", "--abort")
	require.Contains(t, execute(t, linked, "--simple"), fmt.Sprintf("Tillit running (pid %d)\n", pid))
}

func TestStatusReportsFixupCommits(t *testing.T) {
	dir := cleanRepo(t)
	repo, err := git.PlainOpen(dir)
	require.NoError(t, err)
	defer func() { _ = repo.Close() }()
	wt, err := repo.Worktree()
	require.NoError(t, err)
	sig := &object.Signature{Name: "Test", Email: "test@example.com", When: time.Now()}
	_, err = wt.Commit("stacked change", &git.CommitOptions{Author: sig, AllowEmptyCommits: true})
	require.NoError(t, err)
	_, err = wt.Commit("fixup! stacked change", &git.CommitOptions{Author: sig, AllowEmptyCommits: true})
	require.NoError(t, err)
	_, err = wt.Commit("clean change", &git.CommitOptions{Author: sig, AllowEmptyCommits: true})
	require.NoError(t, err)

	simple := execute(t, dir, "--simple")
	var stackedLine, cleanLine string
	for line := range strings.SplitSeq(simple, "\n") {
		if strings.Contains(line, "stacked change") {
			stackedLine = line
		}
		if strings.Contains(line, "clean change") {
			cleanLine = line
		}
	}
	require.Contains(t, stackedLine, "| Fixups: 1")
	require.NotContains(t, cleanLine, "Fixups:")

	rawJSON := execute(t, dir, "--json")
	var report struct {
		Commits []struct {
			Fixups *int `json:"fixups"`
		} `json:"commits"`
	}
	require.NoError(t, json.Unmarshal([]byte(rawJSON), &report))
	require.Len(t, report.Commits, 3)
	require.Nil(t, report.Commits[0].Fixups, "base commit should omit fixups from JSON")
	require.NotNil(t, report.Commits[1].Fixups)
	require.Equal(t, 1, *report.Commits[1].Fixups)
	require.Nil(t, report.Commits[2].Fixups, "clean commit should omit fixups from JSON")
}

func TestStatusShowsDaemonNeedsRestart(t *testing.T) {
	dir := cleanRepo(t)
	disableGortex(t)
	ctx, cancel := context.WithCancel(t.Context())
	done := make(chan error, 1)
	go func() { done <- daemon.Run(ctx, dir) }()
	t.Cleanup(func() { cancel(); require.NoError(t, <-done) })

	require.Eventually(t, func() bool {
		state, err := daemon.Status(dir)
		if err != nil {
			return false
		}
		if !state.Running {
			return false
		}
		return !state.NeedsRestart
	}, time.Second, 10*time.Millisecond)

	versionPath := filepath.Join(dir, ".git", "tillit", "daemon.version")
	require.NoError(t, os.WriteFile(versionPath, []byte("stale-fingerprint\n"), 0o600))

	simple := execute(t, dir, "--simple")
	header, _, _ := strings.Cut(simple, "\n")
	require.Equal(t, fmt.Sprintf("Tillit running (pid %d) (needs restart)", os.Getpid()), header)

	rawJSON := execute(t, dir, "--json")
	var report struct {
		Daemon             string `json:"daemon"`
		DaemonPID          int    `json:"daemon_pid"`
		DaemonNeedsRestart bool   `json:"daemon_needs_restart"`
	}
	require.NoError(t, json.Unmarshal([]byte(rawJSON), &report))
	require.Equal(t, "running", report.Daemon)
	require.Equal(t, os.Getpid(), report.DaemonPID)
	require.True(t, report.DaemonNeedsRestart)
}

func TestStatusReportsAutomaticBranchVerification(t *testing.T) {
	for _, configured := range []bool{false, true} {
		t.Run(fmt.Sprint(configured), func(t *testing.T) {
			dir := initRepo(t, []byte("package p\nfunc f() int { var x = 1; return x }\n"), []byte("package p\nfunc f() int { var y = 1; return y }\n"))
			disableGortex(t)
			if configured {
				writeConfig(t, dir, []string{"sh", "-c", "! grep -q 'var y' main.go"}, "")
			}
			repo, err := git.PlainOpen(dir)
			require.NoError(t, err)
			defer func() { _ = repo.Close() }()
			wt, err := repo.Worktree()
			require.NoError(t, err)
			sig := &object.Signature{Name: "Test", Email: "test@example.com", When: time.Now()}
			_, err = wt.Commit("rename", &git.CommitOptions{Author: sig})
			require.NoError(t, err)
			require.NoError(t, os.WriteFile(filepath.Join(dir, "main.go"), []byte("package p\nfunc f() int { var z = 1; return z }\n"), 0o644))
			_, err = wt.Add("main.go")
			require.NoError(t, err)
			require.NoError(t, os.WriteFile(filepath.Join(dir, "extra.txt"), []byte("change"), 0o644))
			_, err = wt.Add("extra.txt")
			require.NoError(t, err)
			mixed, err := wt.Commit("other change", &git.CommitOptions{Author: sig})
			require.NoError(t, err)
			before := execute(t, dir, "--no-start")
			require.Regexp(t, `v2:[a-f0-9]{7} rename `, before)
			require.Contains(t, before, "verification: pending")
			ctx, cancel := context.WithCancel(t.Context())
			done := make(chan error, 1)
			go func() { done <- daemon.Run(ctx, dir) }()
			t.Cleanup(func() { cancel(); require.NoError(t, <-done) })
			var out string
			ok := false
			for range 100 {
				out, err = runCLI(t, dir, "--no-start")
				if err == nil && strings.Contains(out, "verification: verified") && strings.Contains(out, "verification: bypassed: commit must modify exactly one file") {
					ok = true
					break
				}
				time.Sleep(100 * time.Millisecond)
			}
			require.True(t, ok, "status: %s; error: %v", out, err)
			out = execute(t, dir, "--no-start")
			require.Regexp(t, `v2:[a-f0-9]{7} other change `, out)
			if configured {
				require.Eventually(t, func() bool {
					out = execute(t, dir, "--no-start")
					if !strings.Contains(out, " rename failed") {
						return false
					}
					return strings.Contains(out, "Tillit auto-paused (validation failed)")
				}, 10*time.Second, 100*time.Millisecond, "status: %s", out)
			} else {
				require.Contains(t, out, "validate command is not configured")
			}
			head, err := repo.Head()
			require.NoError(t, err)
			require.Equal(t, mixed, head.Hash())
			status, err := wt.Status()
			require.NoError(t, err)
			require.True(t, status.IsClean())
		})
	}
}

func TestStatusRejectsInvalidFlags(t *testing.T) {
	dir := cleanRepo(t)
	type testCase struct {
		name string
		args []string
		want string
	}
	cases := []testCase{
		{name: "daemon and no-start", args: []string{"--daemon", "--no-start"}, want: "mutually exclusive"},
		{name: "daemon and simple", args: []string{"--daemon", "--simple"}, want: "mutually exclusive"},
		{name: "daemon and json", args: []string{"--daemon", "--json"}, want: "mutually exclusive"},
		{name: "daemon and interactive", args: []string{"--daemon", "--interactive"}, want: "mutually exclusive"},
		{name: "interactive and simple", args: []string{"--interactive", "--simple"}, want: "mutually exclusive"},
		{name: "interactive and json", args: []string{"--interactive", "--json"}, want: "mutually exclusive"},
		{name: "simple and json", args: []string{"--simple", "--json"}, want: "mutually exclusive"},
		{name: "zero interval", args: []string{"--interval", "0s"}, want: "interval"},
		{name: "negative interval", args: []string{"--interval", "-1s"}, want: "interval"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			_, err := runCLI(t, dir, tc.args...)
			require.ErrorContains(t, err, tc.want)
		})
	}
}

func TestVersion(t *testing.T) {
	require.Equal(t, "0.1.0", cli.New("0.1.0").Version)
}

func TestRemovedCommandsAreNotAvailable(t *testing.T) {
	dir := cleanRepo(t)
	help := execute(t, dir, "--help")
	require.Contains(t, help, "Available Commands")
	for _, name := range []string{"status", "gh", "start", "stop"} {
		t.Run(name, func(t *testing.T) {
			_, err := runCLI(t, dir, name)
			require.ErrorContains(t, err, fmt.Sprintf("unknown command %q", name))
			require.NotContains(t, help, "  "+name+" ")
		})
	}
}

func execute(t *testing.T, dir string, args ...string) string {
	t.Helper()
	out, err := runCLI(t, dir, args...)
	require.NoError(t, err)
	return out
}

func runCLI(t *testing.T, dir string, args ...string) (string, error) {
	t.Helper()
	t.Chdir(dir)
	root := cli.New("0.1.0")
	// Match Fang, which silences Cobra's usage and error text.
	root.SilenceUsage = true
	root.SilenceErrors = true
	var out bytes.Buffer
	root.SetOut(&out)
	root.SetErr(&bytes.Buffer{})
	root.SetArgs(args)
	err := root.ExecuteContext(t.Context())
	return out.String(), err
}

func cleanRepo(t *testing.T) string {
	t.Helper()
	return initRepo(t, []byte(before), []byte(before))
}

func initRepo(t *testing.T, committed, staged []byte) string {
	t.Helper()
	gittest.WithSetenvEnviron(t)
	t.Setenv("HOME", t.TempDir())
	dir := t.TempDir()
	repo, err := git.PlainInit(dir, false)
	require.NoError(t, err)
	cfg, err := repo.Config()
	require.NoError(t, err)
	cfg.User.Name = "Tillit Test"
	cfg.User.Email = "tillit@example.com"
	require.NoError(t, repo.SetConfig(cfg))
	require.NoError(t, os.WriteFile(filepath.Join(dir, "main.go"), committed, 0o644))
	worktree, err := repo.Worktree()
	require.NoError(t, err)
	_, err = worktree.Add("main.go")
	require.NoError(t, err)
	base, err := worktree.Commit("init", &git.CommitOptions{Author: &object.Signature{
		Name:  "Tillit Test",
		Email: "tillit@example.com",
		When:  time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC),
	}})
	require.NoError(t, err)
	require.NoError(t, repo.Storer.SetReference(plumbing.NewHashReference("refs/remotes/origin/main", base)))
	require.NoError(t, repo.Storer.SetReference(plumbing.NewSymbolicReference("refs/remotes/origin/HEAD", "refs/remotes/origin/main")))
	cfg.Branches["master"] = &gitconfig.Branch{Name: "master", Remote: ".", Merge: "refs/remotes/origin/main"}
	require.NoError(t, repo.SetConfig(cfg))
	if !bytes.Equal(committed, staged) {
		require.NoError(t, os.WriteFile(filepath.Join(dir, "main.go"), staged, 0o644))
		_, err = worktree.Add("main.go")
		require.NoError(t, err)
	}
	t.Cleanup(func() { _ = repo.Close() })
	return dir
}

func writeConfig(t *testing.T, dir string, command []string, mode string) {
	t.Helper()
	body, err := json.Marshal(validateDocument{Validate: validateSettings{Command: command, Mode: mode}})
	require.NoError(t, err)
	path := filepath.Join(dir, ".git", "tillit", "config.json")
	require.NoError(t, os.MkdirAll(filepath.Dir(path), 0o755))
	require.NoError(t, os.WriteFile(path, body, 0o644))
}

func disableGortex(t *testing.T) {
	t.Helper()
	home, err := os.UserHomeDir()
	require.NoError(t, err)
	path := filepath.Join(home, ".config", "tillit", "config.json")
	require.NoError(t, os.MkdirAll(filepath.Dir(path), 0o755))
	require.NoError(t, os.WriteFile(path, []byte(`{"gortex":{"enabled":false}}`), 0o644))
}

type validateDocument struct {
	Validate validateSettings `json:"validate"`
}

type validateSettings struct {
	Command []string `json:"command"`
	Mode    string   `json:"mode,omitempty"`
}

const before = `package p
import "fmt"
func f() {
	x := 1
	fmt.Println(x)
}
`

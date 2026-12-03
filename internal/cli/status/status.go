package status

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"os"
	"strings"
	"time"

	tea "charm.land/bubbletea/v2"
	"github.com/spf13/cobra"
	"golang.org/x/term"

	"github.com/nnutter/tillit/internal/config"
	"github.com/nnutter/tillit/internal/daemon"
	"github.com/nnutter/tillit/internal/repository"
	"github.com/nnutter/tillit/internal/ui"
	"github.com/nnutter/tillit/internal/validator"
	"github.com/nnutter/tillit/internal/verifier"
)

// New builds the status command.
func New() *cobra.Command {
	cmd := &cobra.Command{
		Use:   "status",
		Short: "Show validation and verification of branch commits",
		Long: `Show validation and verification of branch commits.

By default, status renders an interactive TUI (Bubble Tea + Bubbles + Lip Gloss)
when attached to a terminal, and a plain, scriptable summary otherwise.
Use --simple for plain output, --json for machine-readable JSON,
and --interactive to force the TUI.
The design language is centralized in internal/ui/theme.go and uses
semantic colors for every state (passed/failed/pending/running/error, verified/rejected/bypassed).
The TUI auto-refreshes every 250ms (configurable with --interval) so that
validation states transition pending → running → passed/failed without restart.
Status runs the daemon in-process when attached to a terminal and no daemon
is already running, so quitting status also stops the daemon; use --no-start
to disable auto-start (--simple and --json imply --no-start).
The daemon pauses scheduling during a Git rebase and resumes when it ends.
In the TUI, select a commit and press <enter> to see its feedback in a pop-over
(scroll with ↑/↓, esc/enter to close). Press r on a commit to reset its
validation and verification to pending for retry.
When running the daemon in-process, press p to pause or resume scheduling and
s to stop a running validation.
Press q to quit (or Q to quit and stop an external daemon).
`,
		Args: cobra.NoArgs,
		RunE: run,
	}
	cmd.Flags().Bool("interactive", false, "force interactive TUI")
	cmd.Flags().Bool("simple", false, "render plain text without TUI or colors (implies --no-start)")
	cmd.Flags().Bool("json", false, "render status as JSON (implies --no-start)")
	cmd.Flags().Duration("interval", defaultRefreshInterval, "refresh interval for interactive TUI")
	cmd.Flags().Bool("no-start", false, "do not start the daemon if it is not already running")
	return cmd
}

func run(cmd *cobra.Command, _ []string) error {
	const repo = "."
	interactiveFlag, simpleFlag, jsonFlag, interval, noStart, err := parseFlags(cmd)
	if err != nil {
		return err
	}

	daemonState, branch, verification, triggers, err := collectStatus(cmd.Context(), repo)
	if err != nil {
		return err
	}

	if jsonFlag {
		return renderJSON(cmd.OutOrStdout(), branch, verification, daemonState)
	}

	// Determine output mode.
	// - --simple forces plain (tests, piping, scripting).
	// - --interactive forces TUI even if piped (best-effort).
	// - Otherwise, auto-detect TTY: interactive when terminal, plain otherwise.
	isTTY := isTerminal(cmd.OutOrStdout())
	// Also consider stdin TTY for interactive detection.
	if !isTTY {
		// If output is piped to a file or buffer, not a TTY.
		// Fall back to checking os.Stdout directly for --interactive explicit.
		isTTY = interactiveFlag && isTerminal(os.Stdin)
	}

	if simpleFlag {
		theme := ui.New(false, false)
		return renderStatic(cmd.OutOrStdout(), branch, verification, daemonState, triggers, theme)
	}

	if shouldUseInteractive(interactiveFlag, isTTY) {
		// Interactive path - requires Bubble Tea.
		theme := ui.Default()
		resume := buildProgramResume(repo, interactiveFlag, interval, noStart)
		// Allow bubbletea to update theme on BackgroundColorMsg.
		return runInteractive(cmd, repo, branch, verification, daemonState, triggers, theme, interval, noStart, resume)
	}

	// Non-TTY auto plain - but still with improved header/summary (plain theme).
	// This keeps historic substrings for scripts/tests while adding the
	// semantic summary and branch info.
	theme := ui.New(false, false)
	return renderStatic(cmd.OutOrStdout(), branch, verification, daemonState, triggers, theme)
}

func parseFlags(cmd *cobra.Command) (bool, bool, bool, time.Duration, bool, error) {
	interactiveFlag, err := cmd.Flags().GetBool("interactive")
	if err != nil {
		return false, false, false, 0, false, err
	}
	simpleFlag, err := cmd.Flags().GetBool("simple")
	if err != nil {
		return false, false, false, 0, false, err
	}
	jsonFlag, err := cmd.Flags().GetBool("json")
	if err != nil {
		return false, false, false, 0, false, err
	}
	interval, err := cmd.Flags().GetDuration("interval")
	if err != nil {
		return false, false, false, 0, false, err
	}
	noStart, err := cmd.Flags().GetBool("no-start")
	if err != nil {
		return false, false, false, 0, false, err
	}
	if err := validateFlags(interactiveFlag, simpleFlag, jsonFlag, interval); err != nil {
		return false, false, false, 0, false, err
	}
	return interactiveFlag, simpleFlag, jsonFlag, interval, noStart, nil
}

func validateFlags(interactive, simple, asJSON bool, interval time.Duration) error {
	var modes int
	if interactive {
		modes++
	}
	if simple {
		modes++
	}
	if asJSON {
		modes++
	}
	if modes > 1 {
		return errors.New("status output flags --interactive, --simple, and --json are mutually exclusive")
	}
	if interval <= 0 {
		return errors.New("--interval must be positive")
	}
	return nil
}

func validationTriggersAt(gitDir string) string {
	cfg, err := config.Load(gitDir)
	if err != nil {
		return ""
	}
	values := make([]string, 0, len(cfg.Triggers))
	for _, trigger := range cfg.Triggers {
		values = append(values, string(trigger))
	}
	return strings.Join(values, ", ")
}

func shouldUseInteractive(a, b bool) bool { return isTruthy(a) || isTruthy(b) }
func isTruthy(b bool) bool                { return b }
func shouldStartInProcess(running, noStart bool) bool {
	if running {
		return false
	}
	return !noStart
}

func collectStatus(ctx context.Context, repo string) (daemon.State, validator.BranchResult, verifier.BranchResult, string, error) {
	gitRepo, gitDir, err := repository.Open(repo)
	if err != nil {
		return daemon.State{}, validator.BranchResult{}, verifier.BranchResult{}, "", fmt.Errorf("report daemon: %w", err)
	}
	_ = gitRepo.Close()
	daemonState, err := daemon.StatusAt(gitDir)
	if err != nil {
		return daemon.State{}, validator.BranchResult{}, verifier.BranchResult{}, "", fmt.Errorf("report daemon: %w", err)
	}
	if daemonState.Rebasing {
		return daemonState, validator.BranchResult{}, verifier.BranchResult{}, "", nil
	}
	branch, err := validator.ReportBranch(ctx, repo)
	if err != nil {
		return daemonState, validator.BranchResult{}, verifier.BranchResult{}, "", err
	}
	normalizeValidationRunning(&branch, daemonState.Running)
	verification, err := verifier.ReportSnapshot(ctx, repo, gitDir, branch.Snapshot)
	if err != nil {
		return daemonState, branch, verifier.BranchResult{}, "", fmt.Errorf("report verification: %w", err)
	}
	return daemonState, branch, verification, validationTriggersAt(gitDir), nil
}

func startInProcessDaemon(cmd *cobra.Command, repo string, state daemon.State) (*daemon.Controller, daemon.State) {
	ctrl, err := daemon.StartInProcess(cmd.Context(), repo)
	if err == nil {
		state.Running = true
		return ctrl, state
	}
	if errors.Is(err, daemon.ErrAlreadyRunning) {
		if updated, checkErr := daemon.Status(repo); checkErr == nil {
			return nil, updated
		}
		return nil, daemon.State{Running: true}
	}
	_, _ = fmt.Fprintf(cmd.ErrOrStderr(), "tillit status: start daemon: %v\n", err)
	if updated, checkErr := daemon.Status(repo); checkErr == nil {
		return nil, updated
	}
	return nil, daemon.State{}
}

func isTerminal(w io.Writer) bool {
	if f, ok := w.(*os.File); ok {
		return term.IsTerminal(int(f.Fd()))
	}
	return false
}

func runInteractive(cmd *cobra.Command, repo string, branch validator.BranchResult, verification verifier.BranchResult, daemonState daemon.State, triggers string, theme ui.Theme, interval time.Duration, noStart bool, resume *tea.ProgramResume) error {
	var ctrl *daemon.Controller
	if shouldStartInProcess(daemonState.Running, noStart) {
		ctrl, daemonState = startInProcessDaemon(cmd, repo, daemonState)
	}
	if ctrl != nil {
		prevLogger := slog.Default()
		slog.SetDefault(slog.New(slog.NewTextHandler(ctrl.LogWriter(), nil)))
		defer slog.SetDefault(prevLogger)
		defer ctrl.Close()
	}

	m := NewModelWithRepo(branch, verification, daemonState, theme, repo, interval)
	m.triggers = triggers
	m.resume = resume
	if ctrl != nil {
		m.setController(ctrl)
	}

	// Bubble Tea v2: View sets AltScreen declaratively.
	// We supply output/input and context from cobra so OS signals and tests stop cleanly.
	out := cmd.OutOrStdout()
	in := cmd.InOrStdin()

	p := tea.NewProgram(m,
		tea.WithContext(cmd.Context()),
		tea.WithOutput(out),
		tea.WithInput(in),
	)
	finalModel, err := p.Run()
	if err != nil {
		if cmd.Context().Err() != nil {
			return nil
		}
		// If Bubble Tea cannot start (e.g., non-TTY piped), fall back to
		// the lipgloss table rendering so the user still gets a
		// well-designed output.
		if fbErr := renderStatic(out, branch, verification, daemonState, triggers, theme); fbErr != nil {
			return fmt.Errorf("run TUI and fallback: %w; %v", err, fbErr)
		}
		return nil
	}
	if ctrl != nil {
		return nil
	}
	return stopExternalDaemon(cmd, repo, finalModel.(model))
}

func stopExternalDaemon(cmd *cobra.Command, repo string, final model) error {
	if !final.stopDaemon {
		return nil
	}
	running, err := daemon.Running(repo)
	if err != nil {
		return fmt.Errorf("check daemon before stopping: %w", err)
	}
	if !running {
		return nil
	}
	return daemon.Stop(cmd.Context(), repo, false)
}

// normalizeValidationRunning maps a stale "running" row to "pending" when
// the daemon is not active. The daemon persists "running" while a validation
// command executes; if it later stops before finishing (crash, SIGTERM), the
// row would otherwise stay "running" forever.
func normalizeValidationRunning(branch *validator.BranchResult, daemonRunning bool) {
	if daemonRunning {
		return
	}
	for i := range branch.Outcomes {
		if _, ok := branch.Outcomes[i].State.(validator.StateRunning); ok {
			branch.Outcomes[i].State = validator.StatePending{}
		}
	}
}

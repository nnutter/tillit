package status

import (
	"errors"
	"fmt"
	"io"
	"log/slog"
	"os"
	"time"

	tea "charm.land/bubbletea/v2"
	charmlog "charm.land/log/v2"
	"github.com/spf13/cobra"
	"golang.org/x/term"

	"github.com/nnutter/tillit/internal/daemon"
	statusdata "github.com/nnutter/tillit/internal/status"
	"github.com/nnutter/tillit/internal/ui"
)

// Configure attaches the status behavior, help text, and flags to cmd.
func Configure(cmd *cobra.Command) {
	opts := new(options)
	cmd.Long = `Show validation and verification of branch commits.

By default, tillit renders an interactive TUI (Bubble Tea + Bubbles + Lip Gloss)
when attached to a terminal, and a plain, scriptable summary otherwise.
Use --simple for plain output, --json for machine-readable JSON,
and --interactive to force the TUI.
The TUI auto-refreshes every 250ms (configurable with --interval) so that
validation states transition pending → running → passed/failed without restart.
Use --daemon to start a detached daemon in the background so tillit and
tillit mcp attach in viewer mode; q leaves it running while Q quits and
stops it.
Without --daemon, tillit runs the daemon in-process when attached to a
terminal and no daemon is already running, so quitting also stops the
daemon; use --no-start to disable auto-start (--simple and --json imply
--no-start).
By default, validation stops after a failing commit and leaves later commits
pending; pass --eager to keep validating pending commits after a failure.
The daemon pauses scheduling during a Git rebase and resumes when it ends.
The view switches between full and compact as the terminal resizes.
Press v to switch manually until the terminal crosses the layout width again.
Hold h to show commit hashes. In terminals without key releases, h toggles them.
Press G or End to go to the end of the table or the feedback view.
After 15 seconds without moving the selection, the table follows the commit that is running validation.
In the TUI, select a commit and press <enter> to see its feedback in a pop-over
(scroll with ↑/↓, esc/enter to close). Press s to skip validation and verification
for the selected change. The skip follows the configured validation triggers.
Press r to retry the selected change, including skipped changes, or R to
retry all failed commits.
When all commits have passed or been skipped and fixup commits exist, press A
to squash fixups with an interactive autosquash rebase.
The view names the GitHub pull request that proposes the branch and links to it.
When GitHub reports the pull request clean to merge, press m or use the Merge
button to merge it with a merge commit. Tillit then fetches and rebases once
after the merge so the branch follows the upstream it merged into.
Press P to view the daemon process tree.
Click or tap footer buttons in the main view and pop-overs, or use Tab / Shift+Tab
(and Enter or Space) to navigate and activate them. Press ? to toggle key map help.
When running the daemon in-process, press p to pause or resume scheduling and
S to stop a running validation.
Press q to quit (or Q to quit and stop the daemon).
Press ctrl+c or ctrl+d twice within 3 seconds to quit from any view.
`
	cmd.RunE = opts.RunE
	cmd.Flags().Bool("daemon", false, "launch the daemon detached in the background")
	cmd.Flags().Bool("interactive", false, "force interactive TUI")
	cmd.Flags().Bool("simple", false, "render plain text without TUI or colors (implies --no-start)")
	cmd.Flags().Bool("json", false, "render status as JSON (implies --no-start)")
	cmd.Flags().Duration("interval", defaultRefreshInterval, "refresh interval for interactive TUI")
	cmd.Flags().Bool("no-start", false, "do not start the daemon if it is not already running")
	cmd.Flags().Bool("eager", false, "keep running validation on pending commits after a failure")
}

type options struct {
	daemon      bool
	interactive bool
	simple      bool
	asJSON      bool
	interval    time.Duration
	noStart     bool
	eager       bool
}

func (o *options) RunE(cmd *cobra.Command, _ []string) error {
	const repo = "."
	if err := o.parse(cmd); err != nil {
		return err
	}
	if o.daemon {
		return runDaemon(cmd, repo, o.eager)
	}

	snap, err := statusdata.Collect(cmd.Context(), repo)
	if err != nil {
		return err
	}

	if o.asJSON {
		return renderJSON(cmd.OutOrStdout(), snap)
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
		isTTY = o.interactive && isTerminal(os.Stdin)
	}

	if o.simple {
		theme := ui.New(false, false)
		return renderStatic(cmd.OutOrStdout(), snap, theme)
	}

	if shouldUseInteractive(o.interactive, isTTY) {
		// Interactive path - requires Bubble Tea.
		theme := ui.Default()
		resume := buildProgramResume(repo, o.interactive, o.interval, o.noStart, o.eager)
		// Allow bubbletea to update theme on BackgroundColorMsg.
		return runInteractive(cmd, repo, snap, theme, o.interval, o.noStart, o.eager, resume)
	}

	// Non-TTY auto plain - but still with improved header/summary (plain theme).
	// This keeps historic substrings for scripts/tests while adding the
	// semantic summary and branch info.
	theme := ui.New(false, false)
	return renderStatic(cmd.OutOrStdout(), snap, theme)
}

func (o *options) parse(cmd *cobra.Command) error {
	daemonMode, err := cmd.Flags().GetBool("daemon")
	if err != nil {
		return err
	}
	interactive, err := cmd.Flags().GetBool("interactive")
	if err != nil {
		return err
	}
	simple, err := cmd.Flags().GetBool("simple")
	if err != nil {
		return err
	}
	asJSON, err := cmd.Flags().GetBool("json")
	if err != nil {
		return err
	}
	interval, err := cmd.Flags().GetDuration("interval")
	if err != nil {
		return err
	}
	noStart, err := cmd.Flags().GetBool("no-start")
	if err != nil {
		return err
	}
	eager, err := cmd.Flags().GetBool("eager")
	if err != nil {
		return err
	}
	o.daemon = daemonMode
	o.interactive = interactive
	o.simple = simple
	o.asJSON = asJSON
	o.interval = interval
	o.noStart = noStart
	o.eager = eager
	return o.validate()
}

func (o *options) validate() error {
	var modes int
	if o.daemon {
		modes++
	}
	if o.interactive {
		modes++
	}
	if o.simple {
		modes++
	}
	if o.asJSON {
		modes++
	}
	if modes > 1 {
		return errors.New("output flags --daemon, --interactive, --simple, and --json are mutually exclusive")
	}
	if o.daemon {
		if o.noStart {
			return errors.New("--daemon and --no-start are mutually exclusive")
		}
	}
	if o.interval <= 0 {
		return errors.New("--interval must be positive")
	}
	return nil
}

func runDaemon(cmd *cobra.Command, repo string, eager bool) error {
	res, err := statusdata.StartDaemon(cmd.Context(), repo, daemon.Options{Eager: eager})
	if err != nil {
		return err
	}
	_, err = fmt.Fprintln(cmd.OutOrStdout(), formatDaemonStartMessage(res))
	return err
}

func formatDaemonStartMessage(res statusdata.DaemonStartResult) string {
	if res.Started {
		if res.PID > 0 {
			return fmt.Sprintf("Tillit daemon started (PID %d, log: %s)", res.PID, res.LogPath)
		}
		return fmt.Sprintf("Tillit daemon started (log: %s)", res.LogPath)
	}
	if res.PID > 0 {
		return fmt.Sprintf("Tillit daemon already running (PID %d)", res.PID)
	}
	return "Tillit daemon already running"
}

func shouldUseInteractive(a, b bool) bool { return isTruthy(a) || isTruthy(b) }
func isTruthy(b bool) bool                { return b }
func shouldStartInProcess(running, noStart bool) bool {
	if running {
		return false
	}
	return !noStart
}

func startInProcessDaemon(cmd *cobra.Command, repo string, state daemon.State, eager bool) (*daemon.Controller, daemon.State) {
	ctrl, err := daemon.StartInProcessWithOptions(cmd.Context(), repo, daemon.Options{Eager: eager})
	if err == nil {
		state.Running = true
		state.PID = os.Getpid()
		return ctrl, state
	}
	if errors.Is(err, daemon.ErrAlreadyRunning) {
		if updated, checkErr := daemon.Status(repo); checkErr == nil {
			return nil, updated
		}
		return nil, daemon.State{Running: true}
	}
	slog.WarnContext(cmd.Context(), "Failed to start in-process daemon", "err", err)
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

func runInteractive(cmd *cobra.Command, repo string, snap statusdata.Snapshot, theme ui.Theme, interval time.Duration, noStart, eager bool, resume *tea.ProgramResume) error {
	daemonState, branch, verification := snap.Daemon, snap.Branch, snap.Verification
	var ctrl *daemon.Controller
	if shouldStartInProcess(daemonState.Running, noStart) {
		ctrl, daemonState = startInProcessDaemon(cmd, repo, daemonState, eager)
	}
	if ctrl != nil {
		prevLogger := slog.Default()
		slog.SetDefault(slog.New(charmlog.New(ctrl.LogWriter())))
		defer slog.SetDefault(prevLogger)
		defer ctrl.Close()
	}

	m := NewModelWithRepo(branch, verification, daemonState, theme, repo, interval)
	m.triggers = snap.Triggers
	m.triggerList = snap.TriggerList
	m.gortex = snap.Gortex
	m.pullRequest = snap.PullRequest
	m.syncMainButtons()
	m.rebuildTableLocked()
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
		if fbErr := renderStatic(out, snap, theme); fbErr != nil {
			return fmt.Errorf("run TUI and fallback: %w; %v", err, fbErr)
		}
		return nil
	}
	if ctrl != nil {
		return nil
	}
	if !finalModel.(model).stopDaemon {
		return nil
	}
	return statusdata.StopExternalDaemon(cmd.Context(), repo)
}

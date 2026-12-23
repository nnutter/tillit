package status

import (
	json "encoding/json/v2"
	"fmt"
	"io"
	"strings"

	"charm.land/bubbles/v2/table"
	"github.com/nnutter/commitstack"

	"github.com/nnutter/tillit/internal/config"
	"github.com/nnutter/tillit/internal/daemon"
	"github.com/nnutter/tillit/internal/gortex"
	"github.com/nnutter/tillit/internal/pullrequest"
	statusdata "github.com/nnutter/tillit/internal/status"
	"github.com/nnutter/tillit/internal/ui"
	"github.com/nnutter/tillit/internal/validator"
	"github.com/nnutter/tillit/internal/verifier"
)

const (
	autoPaused    = "auto-paused"
	rebaseReason  = "Git rebase in progress"
	failureReason = "validation failed"
)

// renderStatic writes the non-interactive status view.
func renderStatic(w io.Writer, snap statusdata.Snapshot, theme ui.Theme) error {
	if snap.Daemon.Rebasing {
		_, err := fmt.Fprintln(w, statusTitle(snap.Daemon, false, theme))
		return err
	}
	if theme.ColorEnabled {
		return renderColor(w, snap, theme)
	}
	return renderPlain(w, snap, theme)
}

func statusTitle(daemonState daemon.State, paused bool, theme ui.Theme) string {
	title := theme.Title.Render("Tillit") + " "
	if paused {
		badge := theme.DaemonPausedBadge("paused")
		if pidBadge := theme.DaemonPIDBadge(runningDaemonPID(daemonState)); pidBadge != "" {
			badge += " " + pidBadge
		}
		return title + badge
	}
	if daemonState.Rebasing {
		return title + rebasingBadge(daemonState, theme)
	}
	if isPausedOnFailure(daemonState) {
		return title + autoPausedBadge(daemonState, failureReason, theme)
	}
	return title + theme.DaemonBadge(daemonState.Running, daemonState.PID, daemonState.NeedsRestart)
}

func isPausedOnFailure(state daemon.State) bool {
	if !state.Running {
		return false
	}
	return state.PausedOnFailure
}

func rebasingBadge(state daemon.State, theme ui.Theme) string {
	if !state.Running {
		return theme.DaemonBadge(false, 0, false) + " (" + rebaseReason + ")"
	}
	return autoPausedBadge(state, rebaseReason, theme)
}

func autoPausedBadge(state daemon.State, reason string, theme ui.Theme) string {
	badge := theme.DaemonPausedBadge(autoPaused + " (" + reason + ")")
	if pidBadge := theme.DaemonPIDBadge(state.PID); pidBadge != "" {
		badge += " " + pidBadge
	}
	if state.NeedsRestart {
		badge += " " + theme.DaemonNeedsRestart.Render("(needs restart)")
	}
	return badge
}

func runningDaemonPID(state daemon.State) int {
	if !state.Running {
		return 0
	}
	if state.PID <= 0 {
		return 0
	}
	return state.PID
}

func triggersLabel(triggers string) string {
	if triggers == "" {
		triggers = "unavailable"
	}
	return "Triggers: " + triggers
}

func styledStatusMetadata(triggers string, snapshot commitstack.Snapshot, theme ui.Theme) string {
	line := triggersLabel(triggers)
	if snapshot.Branch != "" {
		line += fmt.Sprintf("   Branch: %s   Head: %s   Base: %s",
			snapshot.Branch, ui.ShortHash(snapshot.Head), ui.ShortHash(snapshot.Base))
	}
	return theme.BranchInfo.Render(line)
}

// pullRequestState labels a pull request state in lower case for prose.
func pullRequestState(pr pullrequest.Status) string {
	if pr.Draft {
		return "draft"
	}
	switch pr.State {
	case pullrequest.StateOpen:
		return "open"
	case pullrequest.StateMerged:
		return "merged"
	case pullrequest.StateClosed:
		return "closed"
	default:
		return ""
	}
}

// formatPullRequestLine renders the pull request metadata line, or nothing
// when the branch has no pull request information to show.
func formatPullRequestLine(pr pullrequest.Status, theme ui.Theme) string {
	if pr.Number <= 0 {
		return formatMissingPullRequest(pr, theme)
	}
	state := pullRequestState(pr)
	parts := []string{
		fmt.Sprintf("PR #%d", pr.Number),
		theme.PullRequestStyle(state).Render(state),
	}
	if pr.Checks != pullrequest.ChecksNone {
		parts = append(parts, "checks "+string(pr.Checks))
	}
	if pr.Ready() {
		parts = append(parts, "ready to merge")
	}
	if showsUnpushed(pr) {
		parts = append(parts, "not pushed")
	}
	line := theme.BranchInfo.Render(strings.Join(parts, " · "))
	if pr.URL != "" {
		line += " · " + theme.PullRequestLink(pr.URL)
	}
	return line
}

// showsUnpushed reports whether the view should warn that the branch has
// commits the pull request does not include. A merged pull request is final, so
// a branch that rebased after the merge is not a warning.
func showsUnpushed(pr pullrequest.Status) bool {
	if !pr.InSync {
		return pr.State != pullrequest.StateMerged
	}
	return false
}

// compactPullRequestLine renders a one-line pull request badge for the compact view.
func compactPullRequestLine(pr pullrequest.Status, theme ui.Theme) string {
	if pr.Number <= 0 {
		return ""
	}
	state := pullRequestState(pr)
	line := fmt.Sprintf("#%d %s", pr.Number, theme.PullRequestStyle(state).Render(state))
	if checks := checkValidationState(pr.Checks); checks != "" {
		line += " " + theme.ValidationStyle(checks).Render(theme.ValidationIcon(checks))
	}
	if showsUnpushed(pr) {
		line += " " + theme.BaseMarker.Render("(not pushed)")
	}
	return theme.BranchInfo.Render(line)
}

// checkValidationState maps a check summary onto the validation states the
// theme already styles.
func checkValidationState(checks pullrequest.Checks) string {
	switch checks {
	case pullrequest.ChecksPassing:
		return "passed"
	case pullrequest.ChecksFailing:
		return "failed"
	case pullrequest.ChecksPending:
		return "pending"
	default:
		return ""
	}
}

func formatMissingPullRequest(pr pullrequest.Status, theme ui.Theme) string {
	switch {
	case pr.Unavailable != "":
		return theme.BranchInfo.Render("PR unavailable: " + pr.Unavailable)
	case pr.InSync:
		return theme.BranchInfo.Render("PR: none")
	default:
		return ""
	}
}

func renderPlain(w io.Writer, snap statusdata.Snapshot, theme ui.Theme) error {
	branch, verification, daemonState, triggers := snap.Branch, snap.Verification, snap.Daemon, snap.Triggers
	var b strings.Builder

	b.WriteString(statusTitle(daemonState, false, theme))
	b.WriteByte('\n')

	b.WriteString(triggersLabel(triggers))
	if len(branch.Snapshot.Branch) > 0 {
		fmt.Fprintf(&b, "   branch: %s", branch.Snapshot.Branch)
		// Tip and boundary are helpful for debugging.
		if branch.Snapshot.Head != "" {
			fmt.Fprintf(&b, "   head: %s", branch.Snapshot.Head)
		}
		if branch.Snapshot.Base != "" {
			fmt.Fprintf(&b, "   base: %s", branch.Snapshot.Base)
		}
	}
	b.WriteByte('\n')
	if line := formatPullRequestLine(snap.PullRequest, theme); line != "" {
		b.WriteString(line)
		b.WriteByte('\n')
	}
	b.WriteString(strings.Repeat("=", 30) + "\n\n")

	// Summary - plain counts, helpful scanning.
	// This replaces invisible counts previously. Always printed.
	summary := plainSummary(snap.Gortex, branch, verification)
	b.WriteString(summary)
	b.WriteString("\n\n")

	// Print one row per stack with its display ID, state, and identity comparisons.
	byHash := make(map[string]verifier.BranchOutcome, len(verification.Outcomes))
	for _, out := range verification.Outcomes {
		byHash[out.Hash] = out
	}
	ids := stackIDs(branch.Snapshot.Stacks)
	fixups := stackFixups(branch.Snapshot.Stacks)
	for _, item := range branch.Outcomes {
		b.WriteString(formatPlainRow(idForTip(ids, item.Hash), item, byHash[item.Hash], fixups[item.Hash]))
		b.WriteByte('\n')
	}
	if len(branch.Outcomes) == 0 {
		b.WriteString("No commits selected for this branch.\n")
	}

	_, err := io.WriteString(w, b.String())
	return err
}

func formatPlainRow(id string, item validator.BranchOutcome, vOut verifier.BranchOutcome, fixups int) string {
	line := fmt.Sprintf("%s %s %s", id, item.Subject, item.State)
	if item.Error != "" {
		line = fmt.Sprintf("%s: %s", line, item.Error)
	}
	line = fmt.Sprintf("%s | verification: %s | Change: %s | Code: %s | Commits: %s",
		line, plainVerification(vOut), item.Identities.Change, item.Identities.Code, item.Identities.Commits)
	if item.Identities.Warning != "" {
		line += " | Warning: " + item.Identities.Warning
	}
	if item.Base {
		line += " | Base"
	}
	if fixups > 0 {
		line += fmt.Sprintf(" | Fixups: %d", fixups)
	}
	return line
}

func identityWarning(branch validator.BranchResult) string {
	for _, outcome := range branch.Outcomes {
		if outcome.Identities.Warning != "" {
			return "\nWarning: " + outcome.Identities.Warning + " for stacks marked — in Change."
		}
	}
	return ""
}

func fixupNotice(branch validator.BranchResult) string {
	var count int
	for _, stack := range branch.Snapshot.Stacks {
		if len(stack.Commits) > 1 {
			count++
		}
	}
	if count == 0 {
		return ""
	}
	if count == 1 {
		return "\nNote: 1 stack has fixup commits to squash (+N in ID)."
	}
	return fmt.Sprintf("\nNote: %d stacks have fixup commits to squash (+N in ID).", count)
}

func plainSummary(gortexStatus gortex.Status, branch validator.BranchResult, verification verifier.BranchResult) string {
	var prefix string
	if gortexStatus.Reportable() {
		prefix = "gortex: " + formatGortexSummary(gortexStatus) + "  •  "
	}
	return fmt.Sprintf("summary: %d commits — %svalidation: %s  •  verification: %s",
		len(branch.Outcomes), prefix, plainValidationCounts(countValidation(branch.Outcomes)), plainVerificationCounts(countVerification(verification.Outcomes)))
}

func plainVerification(out verifier.BranchOutcome) string {
	if out.Error != "" {
		return "error: " + out.Error
	}
	if out.Result == nil {
		return "pending"
	}
	state := string(out.Result.Status)
	if out.Result.Reason != "" {
		state += ": " + out.Result.Reason
	}
	return state
}

// renderColor draws the full styled view (TTY or forced color).
// It uses bubble's table component for commits, lipgloss for header
// and daemon badges, and the semantic theme for state colors.
func renderColor(w io.Writer, snap statusdata.Snapshot, theme ui.Theme) error {
	branch, verification, daemonState, triggers := snap.Branch, snap.Verification, snap.Daemon, snap.Triggers
	var b strings.Builder

	b.WriteString(statusTitle(daemonState, false, theme))
	b.WriteByte('\n')
	b.WriteString(styledStatusMetadata(triggers, branch.Snapshot, theme))
	b.WriteString("\n")
	if line := formatPullRequestLine(snap.PullRequest, theme); line != "" {
		b.WriteString(line)
		b.WriteString("\n")
	}
	b.WriteString("\n")

	b.WriteString(buildSummary(snap.Gortex, branch, verification, theme))
	b.WriteString("\n\n")

	// Table for commits - bubbles/table.
	cols, rows := buildTableData(branch, verification, theme, visibleTriggers(snap.TriggerList, triggers), -1, defaultTableWidth, false)
	t := table.New(
		table.WithColumns(cols),
		table.WithRows(rows),
		table.WithWidth(defaultTableWidth),
		table.WithHeight(min(20, len(rows)+6)),
		table.WithFocused(false),
		table.WithStyles(tableStyles(theme, false)),
	)
	// Table header is already styled via tableStyles.
	b.WriteString(t.View())
	b.WriteString(identityWarning(branch))
	b.WriteString(fixupNotice(branch))
	b.WriteString("\n\n")

	// Footer hint - help style.
	helpLine := theme.Help.Render("Tip: navigate with ↑/↓ when interactive  •  q to quit (TUI)  •  tillit feedback --json for details")
	b.WriteString(helpLine)
	b.WriteString("\n")

	// Document padding.
	content := theme.Document.PaddingTop(0).Render(b.String())
	_, err := io.WriteString(w, content)
	return err
}

type statusReport struct {
	Version            int                `json:"version"`
	Daemon             string             `json:"daemon"`
	DaemonPID          int                `json:"daemon_pid,omitzero"`
	DaemonNeedsRestart bool               `json:"daemon_needs_restart,omitzero"`
	Branch             string             `json:"branch"`
	Tip                string             `json:"tip"`
	Boundary           string             `json:"boundary"`
	Config             config.Config      `json:"config"`
	PullRequest        *statusPullRequest `json:"pull_request,omitzero"`
	Summary            statusSummary      `json:"summary"`
	Commits            []statusCommit     `json:"commits"`
}

// statusPullRequest reports the branch's GitHub pull request.
type statusPullRequest struct {
	Number       int    `json:"number"`
	URL          string `json:"url,omitempty"`
	State        string `json:"state"`
	Draft        bool   `json:"draft,omitzero"`
	Mergeable    string `json:"mergeable,omitempty"`
	MergeState   string `json:"merge_state,omitempty"`
	Review       string `json:"review,omitempty"`
	Checks       string `json:"checks,omitempty"`
	Base         string `json:"base,omitempty"`
	InSync       bool   `json:"in_sync"`
	ReadyToMerge bool   `json:"ready_to_merge,omitzero"`
	Unavailable  string `json:"unavailable,omitempty"`
}

type statusSummary struct {
	Gortex       *statusGortex  `json:"gortex,omitzero"`
	Validation   map[string]int `json:"validation"`
	Verification map[string]int `json:"verification"`
}

type statusGortex struct {
	State    string `json:"state"`
	Indexed  bool   `json:"indexed"`
	Ready    int    `json:"ready,omitzero"`
	Total    int    `json:"total,omitzero"`
	Degraded bool   `json:"degraded,omitzero"`
	Detail   string `json:"detail,omitempty"`
}

type statusCommit struct {
	ID string `json:"id"`
	validator.IdentityStatus
	Base         bool                    `json:"base,omitzero"`
	TestedTip    string                  `json:"tested_tip,omitempty"`
	Hash         string                  `json:"commit"`
	Subject      string                  `json:"subject"`
	Fixups       int                     `json:"fixups,omitzero"`
	Validation   string                  `json:"validation"`
	Error        string                  `json:"error,omitempty"`
	Tiers        []validator.TierOutcome `json:"tiers,omitzero"`
	Verification statusVerification      `json:"verification"`
}

type statusVerification struct {
	Status string `json:"status"`
	Reason string `json:"reason,omitempty"`
	Error  string `json:"error,omitempty"`
}

func renderJSON(w io.Writer, snap statusdata.Snapshot) error {
	branch, verification, daemonState := snap.Branch, snap.Verification, snap.Daemon
	validCounts := countValidation(branch.Outcomes)
	verifyCounts := countVerification(verification.Outcomes)

	byHash := make(map[string]verifier.BranchOutcome, len(verification.Outcomes))
	for _, out := range verification.Outcomes {
		byHash[out.Hash] = out
	}

	ids := stackIDs(branch.Snapshot.Stacks)
	fixups := stackFixups(branch.Snapshot.Stacks)
	commits := make([]statusCommit, 0, len(branch.Outcomes))
	for _, item := range branch.Outcomes {
		commits = append(commits, statusCommit{
			Hash:           item.Hash,
			ID:             idForTip(ids, item.Hash),
			IdentityStatus: item.Identities,
			Base:           item.Base,
			TestedTip:      item.TestedTip,
			Subject:        item.Subject,
			Fixups:         fixups[item.Hash],
			Validation:     item.State.String(),
			Error:          item.Error,
			Tiers:          item.Tiers,
			Verification:   jsonVerification(byHash[item.Hash]),
		})
	}

	rep := statusReport{
		Version:            1,
		Daemon:             daemonStatusLabel(daemonState),
		DaemonPID:          runningDaemonPID(daemonState),
		DaemonNeedsRestart: daemonState.NeedsRestart,
		Branch:             branch.Snapshot.Branch,
		Tip:                branch.Snapshot.Head,
		Boundary:           branch.Snapshot.Base,
		Config:             snap.Config,
		PullRequest:        jsonPullRequest(snap.PullRequest),
		Summary: statusSummary{
			Gortex: jsonGortex(snap.Gortex),
			Validation: map[string]int{
				"passed":  validCounts.passed,
				"failed":  validCounts.failed,
				"pending": validCounts.pending,
				"running": validCounts.running,
				"error":   validCounts.errors,
				"skipped": validCounts.skipped,
			},
			Verification: map[string]int{
				"verified": verifyCounts.verified,
				"rejected": verifyCounts.rejected,
				"bypassed": verifyCounts.bypassed,
				"pending":  verifyCounts.pending,
				"error":    verifyCounts.errors,
				"skipped":  verifyCounts.skipped,
			},
		},
		Commits: commits,
	}
	return json.MarshalWrite(w, rep)
}

// jsonGortex reports Gortex status, or nil when Gortex indexing is disabled.
func jsonGortex(s gortex.Status) *statusGortex {
	if !s.Reportable() {
		return nil
	}
	return &statusGortex{
		State:    string(s.State),
		Indexed:  s.Indexed,
		Ready:    s.Ready,
		Total:    s.Total,
		Degraded: s.Degraded,
		Detail:   s.Detail,
	}
}

// jsonPullRequest reports the pull request, or nil when the branch has no pull
// request information to report.
func jsonPullRequest(pr pullrequest.Status) *statusPullRequest {
	if !pr.Reportable() {
		return nil
	}
	return &statusPullRequest{
		Number:       pr.Number,
		URL:          pr.URL,
		State:        pullRequestState(pr),
		Draft:        pr.Draft,
		Mergeable:    pr.Mergeable,
		MergeState:   pr.MergeState,
		Review:       pr.Review,
		Checks:       string(pr.Checks),
		Base:         pr.Base,
		InSync:       pr.InSync,
		ReadyToMerge: pr.Ready(),
		Unavailable:  pr.Unavailable,
	}
}

func daemonStatusLabel(state daemon.State) string {
	if !state.Running {
		return "stopped"
	}
	if state.Rebasing {
		return autoPaused
	}
	if state.PausedOnFailure {
		return autoPaused
	}
	return "running"
}

func jsonVerification(out verifier.BranchOutcome) statusVerification {
	if out.Error != "" {
		return statusVerification{Status: "error", Error: out.Error}
	}
	if out.Result == nil {
		return statusVerification{Status: "pending"}
	}
	return statusVerification{
		Status: string(out.Result.Status),
		Reason: out.Result.Reason,
	}
}

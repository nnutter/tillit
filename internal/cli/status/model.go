package status

import (
	"context"
	"fmt"
	"strings"
	"time"

	"charm.land/bubbles/v2/help"
	"charm.land/bubbles/v2/key"
	"charm.land/bubbles/v2/table"
	"charm.land/bubbles/v2/viewport"
	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"
	"github.com/nnutter/commitstack"

	"github.com/nnutter/tillit/internal/daemon"
	"github.com/nnutter/tillit/internal/ui"
	"github.com/nnutter/tillit/internal/validator"
	"github.com/nnutter/tillit/internal/verifier"
)

// KeyMap implements help.KeyMap for the status view.
type KeyMap struct {
	Up          key.Binding
	Down        key.Binding
	PageUp      key.Binding
	PageDown    key.Binding
	Top         key.Binding
	Bottom      key.Binding
	Detail      key.Binding
	Retry       key.Binding
	Pause       key.Binding
	Stop        key.Binding
	Quit        key.Binding
	QuitAndStop key.Binding
	Help        key.Binding
	ForceQuit   key.Binding
}

func (k KeyMap) FullHelp() [][]key.Binding {
	return [][]key.Binding{
		{k.Up, k.Down, k.PageUp, k.PageDown, k.Top, k.Bottom},
		{k.Detail, k.Retry, k.Pause, k.Stop, k.Help},
		{k.Quit, k.QuitAndStop, k.ForceQuit},
	}
}

func (k KeyMap) ShortHelp() []key.Binding {
	return []key.Binding{k.Up, k.Down, k.Detail, k.Retry, k.Pause, k.Stop, k.Help}
}

func defaultKeyMap() KeyMap {
	return KeyMap{
		Up: key.NewBinding(
			key.WithKeys("up", "k"),
			key.WithHelp("↑/k", "up"),
		),
		Down: key.NewBinding(
			key.WithKeys("down", "j"),
			key.WithHelp("↓/j", "down"),
		),
		PageUp: key.NewBinding(
			key.WithKeys("b", "pgup"),
			key.WithHelp("b/pgup", "page up"),
		),
		PageDown: key.NewBinding(
			key.WithKeys("f", "pgdown", "space"),
			key.WithHelp("f/pgdn", "page down"),
		),
		Top: key.NewBinding(
			key.WithKeys("g", "home"),
			key.WithHelp("g/home", "go to start"),
		),
		Bottom: key.NewBinding(
			key.WithKeys("G", "end"),
			key.WithHelp("G/end", "go to end"),
		),
		Detail: key.NewBinding(
			key.WithKeys("enter"),
			key.WithHelp("enter", "view feedback"),
		),
		Retry: key.NewBinding(
			key.WithKeys("r"),
			key.WithHelp("r", "retry"),
		),
		Pause: key.NewBinding(
			key.WithKeys("p"),
			key.WithHelp("p", "pause/resume"),
			key.WithDisabled(),
		),
		Stop: key.NewBinding(
			key.WithKeys("s"),
			key.WithHelp("s", "stop validation"),
			key.WithDisabled(),
		),
		Quit: key.NewBinding(
			key.WithKeys("q", "esc"),
			key.WithHelp("q", "quit"),
		),
		QuitAndStop: key.NewBinding(
			key.WithKeys("Q"),
			key.WithHelp("Q", "quit and stop daemon"),
		),
		Help: key.NewBinding(
			key.WithKeys("?"),
			key.WithHelp("?", "full help"),
		),
		ForceQuit: key.NewBinding(
			key.WithKeys("ctrl+c"),
			key.WithHelp("ctrl+c", "force quit"),
		),
	}
}

type daemonController interface {
	Paused() bool
	TogglePause() bool
	StopValidation() bool
}

// model is the Bubble Tea model for `tillit status`.
// It periodically refreshes from the daemon so that pending/running states
// transition to passed/failed without manual restart.
type model struct {
	theme        ui.Theme
	branch       validator.BranchResult
	verification verifier.BranchResult
	daemon       daemon.State
	triggers     string

	repo       string
	interval   time.Duration
	fetchErr   error
	stopDaemon bool
	quitting   bool
	resume     *tea.ProgramResume
	controller daemonController
	paused     bool
	refreshGen uint64

	width  int
	height int

	table table.Model
	help  help.Model
	keys  KeyMap

	// Pop-over feedback detail.
	showDetail     bool
	detailHash     string
	detailOutcome  validator.BranchOutcome
	detailViewport viewport.Model
	detailLoading  bool
	pendingG       bool // for vim-style gg
}

func (m model) Init() tea.Cmd {
	if m.repo == "" {
		return nil
	}
	return m.refreshCmd()
}

func (m model) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	switch msg := msg.(type) {
	case refreshMsg:
		return updateRefreshMsg(&m, msg)
	case feedbackMsg:
		return updateFeedbackMsg(&m, msg)
	case retryMsg:
		return updateRetryMsg(&m, msg)
	case tea.WindowSizeMsg:
		return updateWindowSizeMsg(&m, msg)
	case tea.BackgroundColorMsg:
		return updateBackgroundMsg(&m, msg)
	case tea.KeyPressMsg:
		return updateKeyMsg(&m, msg)
	default:
		return updateOtherMsg(&m, msg)
	}
}

func (m model) View() tea.View {
	var b strings.Builder

	b.WriteString(statusTitle(m.daemon, m.paused, m.theme))
	b.WriteByte('\n')
	b.WriteString(styledStatusMetadata(m.triggers, m.branch.Snapshot, m.theme))
	b.WriteString("\n\n")

	b.WriteString(buildSummary(m.branch, m.verification, m.theme))
	b.WriteString("\n\n")

	// Table.
	b.WriteString(m.table.View())
	b.WriteString(identityWarning(m.branch))
	b.WriteString(fixupNotice(m.branch))
	b.WriteString("\n\n")

	// Help footer.
	b.WriteString(m.help.View(m.keys))
	if m.fetchErr != nil {
		b.WriteString("\n")
		b.WriteString(m.theme.Help.Render(fmt.Sprintf("refresh error: %v", m.fetchErr)))
	}

	// Apply document padding.
	content := b.String()
	if m.theme.ColorEnabled {
		content = m.theme.Document.PaddingTop(0).Render(content)
	}

	// Overlay the feedback pop-over when a commit is selected.
	if m.showDetail {
		overlay := m.renderDetail()
		if overlay != "" {
			content = overlayWith(content, overlay, m.width, m.height)
		}
	}

	v := tea.NewView(content)
	v.AltScreen = true
	v.WindowTitle = "Tillit"
	v.ProgramStatus = validationProgramStatus(m.branch.Outcomes, m.quitting)
	if !m.quitting {
		v.ProgramResume = m.resume
	}
	return v
}

func (m *model) rebuildTableLocked() {
	cols, rows := buildTableData(m.branch, m.verification, m.theme, m.table.Cursor(), m.tableWidth())
	m.table.SetColumns(cols)
	m.table.SetRows(rows)
}

func (m model) refreshCmd() tea.Cmd {
	if m.repo == "" {
		return nil
	}
	repo := m.repo
	interval := m.interval
	gen := m.refreshGen
	return tea.Tick(interval, func(_ time.Time) tea.Msg {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		msg := fetchStatusMsg(ctx, repo)
		msg.gen = gen
		return msg
	})
}

func (m model) renderDetail() string {
	// Title for the pop-over.
	outcome := m.detailOutcome
	// Fall back to the branch outcome if feedback not yet loaded.
	if outcome.Hash == "" && isDetailHashNonEmpty(&m) {
		for _, o := range m.branch.Outcomes {
			if o.Hash == m.detailHash {
				outcome = o
				break
			}
		}
	}
	title := fmt.Sprintf("Feedback — %s  %s", ui.ShortHash(outcome.Hash), outcome.Subject)
	if m.detailLoading {
		title += "  (loading…)"
	}

	// Build the pop-over body with a scrollable viewport.
	inner := strings.Builder{}
	inner.WriteString(m.theme.DetailTitle.Render(title))
	inner.WriteString("\n")
	if m.detailLoading {
		inner.WriteString(m.detailViewport.View())
	} else {
		inner.WriteString(m.detailViewport.View())
	}
	inner.WriteString("\n")
	inner.WriteString(m.theme.DetailFooter.Render(detailFooter(outcome.State, m.theme.ColorEnabled)))

	body := inner.String()
	if m.theme.ColorEnabled {
		body = m.theme.DetailBorder.Render(body)
		// Also render with a faint background dim via lipgloss?
	}
	return body
}

func (m *model) setController(ctrl daemonController) {
	m.controller = ctrl
	if ctrl == nil {
		return
	}
	m.paused = ctrl.Paused()
	m.keys.Pause.SetEnabled(true)
	m.keys.Stop.SetEnabled(true)
	m.keys.QuitAndStop.SetEnabled(false)
}

func (m *model) syncSelectionIndicator() {
	if len(m.branch.Outcomes) == 0 {
		return
	}
	rows := m.table.Rows()
	cursor := m.table.Cursor()
	changed := false
	for i := range rows {
		if len(rows[i]) == 0 {
			continue
		}
		want := " "
		if i == cursor {
			want = m.theme.SymSelected
		}
		if rows[i][0] == want {
			continue
		}
		rows[i][0] = want
		changed = true
	}
	if changed {
		m.table.UpdateViewport()
	}
}

func (m model) tableWidth() int {
	if m.width <= 0 {
		return defaultTableWidth
	}
	return max(40, m.width-4)
}

type refreshMsg struct {
	gen          uint64
	branch       validator.BranchResult
	verification verifier.BranchResult
	daemon       daemon.State
	triggers     string
	fetchErr     error
}

type feedbackMsg struct {
	hash    string
	outcome validator.BranchOutcome
	err     error
}

type retryMsg struct {
	hash              string
	resetValidation   bool
	resetVerification bool
	err               error
}

// NewModel creates a status model.
func NewModel(branch validator.BranchResult, verification verifier.BranchResult, daemonState daemon.State, theme ui.Theme) model {
	return NewModelWithRepo(branch, verification, daemonState, theme, "", defaultRefreshInterval)
}

// NewModelWithRepo creates a status model with periodic refresh.
func NewModelWithRepo(branch validator.BranchResult, verification verifier.BranchResult, daemonState daemon.State, theme ui.Theme, repo string, interval time.Duration) model {
	if interval <= 0 {
		interval = defaultRefreshInterval
	}
	m := model{
		theme:        theme,
		branch:       branch,
		verification: verification,
		daemon:       daemonState,
		repo:         repo,
		interval:     interval,
		keys:         defaultKeyMap(),
	}

	// Build table columns/rows.
	cols, rows := buildTableData(branch, verification, theme, 0, defaultTableWidth)
	m.table = table.New(
		table.WithColumns(cols),
		table.WithRows(rows),
		table.WithWidth(80),
		table.WithHeight(20),
		table.WithFocused(true),
		table.WithStyles(tableStyles(theme)),
		table.WithKeyMap(table.DefaultKeyMap()),
	)
	// Apply our keymap to help.
	m.help = help.New()
	m.help.SetWidth(80)
	m.detailViewport = viewport.New(viewport.WithWidth(70), viewport.WithHeight(16))
	m.detailViewport.SoftWrap = true
	m.detailViewport.KeyMap = detailViewportKeyMap()
	return m
}

func detailViewportKeyMap() viewport.KeyMap {
	km := viewport.DefaultKeyMap()
	km.PageUp = key.NewBinding(
		key.WithKeys("ctrl+b", "b", "pgup"),
		key.WithHelp("^b/b/pgup", "page up"),
	)
	km.PageDown = key.NewBinding(
		key.WithKeys("ctrl+f", "f", "pgdown"),
		key.WithHelp("^f/f/pgdn", "page down"),
	)
	return km
}

func fetchStatusMsg(ctx context.Context, repo string) refreshMsg {
	daemonState, err := daemon.Status(repo)
	if err != nil {
		return refreshMsg{fetchErr: fmt.Errorf("report daemon: %w", err)}
	}
	branch, err := validator.ReportBranch(ctx, repo)
	if err != nil {
		return refreshMsg{fetchErr: err}
	}
	normalizeValidationRunning(&branch, daemonState.Running)
	verification, err := verifier.ReportBranch(ctx, repo)
	if err != nil {
		return refreshMsg{fetchErr: fmt.Errorf("report verification: %w", err)}
	}
	if !sameSnapshot(branch.Snapshot, verification.Snapshot) {
		return refreshMsg{fetchErr: fmt.Errorf("branch changed while collecting status; retry")}
	}
	return refreshMsg{
		branch:       branch,
		verification: verification,
		daemon:       daemonState,
		triggers:     validationTriggers(repo),
	}
}

func fetchFeedbackMsg(ctx context.Context, repo, hash string) feedbackMsg {
	result, err := validator.ReportEvidence(ctx, repo)
	if err != nil {
		return feedbackMsg{hash: hash, err: err}
	}
	for _, outcome := range result.Outcomes {
		if outcome.Hash == hash {
			return feedbackMsg{hash: hash, outcome: outcome}
		}
	}
	return feedbackMsg{hash: hash, err: fmt.Errorf("commit not found in feedback: %s", hash)}
}

func resetStackMsg(ctx context.Context, repo, hash string, stack commitstack.Stack, hasStack bool) retryMsg {
	var (
		resetVal, resetVer bool
		valErr, verErr     error
	)
	if hasStack {
		resetVal, valErr = validator.ResetStackValidation(ctx, repo, stack)
		resetVer, verErr = verifier.ResetStackVerification(ctx, repo, stack)
	} else {
		resetVal, valErr = validator.ResetValidation(ctx, repo, hash)
		resetVer, verErr = verifier.ResetVerification(ctx, repo, hash)
	}
	if valErr != nil {
		return retryMsg{hash: hash, err: valErr}
	}
	if verErr != nil {
		return retryMsg{hash: hash, err: verErr}
	}
	return retryMsg{hash: hash, resetValidation: resetVal, resetVerification: resetVer}
}

func isNonEmpty(s string) bool { return s != "" }
func hasFailureTitle(f validator.Failure) bool {
	return isNonEmpty(f.Kind) || isNonEmpty(f.Package) || isNonEmpty(f.Test)
}

func formatFeedbackHeader(outcome validator.BranchOutcome, theme ui.Theme) string {
	var b strings.Builder
	header := fmt.Sprintf("Commit %s  %s", ui.ShortHash(outcome.Hash), outcome.Subject)
	if outcome.Base {
		header += " (base)"
	}
	b.WriteString(theme.DetailTitle.Render(header))
	if outcome.Reused() {
		fmt.Fprintf(&b, "\nTested tip %s", outcome.TestedTip)
	}
	b.WriteString("\n")
	b.WriteString(theme.Subtitle.Render(fmt.Sprintf("hash %s  validation: %s", outcome.Hash, outcome.State)))
	b.WriteString("\n")
	if hasError(outcome.Error) {
		b.WriteString(outcome.Error)
		b.WriteString("\n")
	}
	if isFailedBaseOutcome(outcome) {
		b.WriteString("Upstream base commit failed and cannot be amended; create a fix commit first in Git history instead.\n")
	}
	return b.String()
}

func isFailedBaseOutcome(outcome validator.BranchOutcome) bool {
	if !outcome.Base {
		return false
	}
	return outcome.State == "failed"
}

func formatFeedbackBody(ev *validator.Evidence) string {
	var b strings.Builder
	b.WriteString("\n")
	b.WriteString(fmt.Sprintf("  Command: %q\n", ev.Command))
	if len(ev.Failures) == 0 {
		b.WriteString(strings.TrimRight(ev.Output, "\n"))
		b.WriteString("\n")
	}
	for _, f := range ev.Failures {
		if hasFailureTitle(f) {
			b.WriteString(fmt.Sprintf(" %s %s %s\n", f.Kind, f.Package, f.Test))
		}
		if isNonEmpty(f.Output) {
			b.WriteString(strings.TrimRight(f.Output, "\n"))
			b.WriteString("\n")
		}
		if f.OutputTruncated {
			b.WriteString("    Failure output truncated\n")
		}
		for _, r := range f.Reproductions {
			b.WriteString(fmt.Sprintf("    Rerun (%s): %q\n", r.State, r.Command))
		}
	}
	if ev.OutputTruncated {
		b.WriteString("  Command transcript truncated\n")
	}
	return b.String()
}

func formatFeedback(outcome validator.BranchOutcome, theme ui.Theme) string {
	var b strings.Builder
	b.WriteString(formatFeedbackHeader(outcome, theme))
	if outcome.Evidence == nil {
		b.WriteString("\n")
		b.WriteString("No feedback recorded for this commit.\n")
		b.WriteString("It is either pending/running (daemon still validating)\nor has passed without evidence (check `tillit feedback --json`).\n")
		return b.String()
	}
	b.WriteString(formatFeedbackBody(outcome.Evidence))
	return b.String()
}

func tableStyles(theme ui.Theme) table.Styles {
	// Derive from theme; fall back to defaults when plain.
	if !theme.ColorEnabled {
		return table.DefaultStyles()
	}
	return table.Styles{
		Header:   theme.TableHeader,
		Cell:     theme.TableCell,
		Selected: theme.TableSelected,
	}
}

const (
	defaultTableWidth = 80
	minSubjectWidth   = 14
	fixedColumnsWidth = 57 // Include two padding cells per column, including Subject.
)

func buildTableData(branch validator.BranchResult, verification verifier.BranchResult, theme ui.Theme, cursor, tableWidth int) ([]table.Column, []table.Row) {
	ids := stackIDs(branch.Snapshot.Stacks)
	fixups := stackFixups(branch.Snapshot.Stacks)
	idWidth := 7
	for tip, id := range ids {
		idWidth = max(idWidth, tableIDWidth(id, fixups[tip]))
	}
	subjectWidth := max(minSubjectWidth, tableWidth-fixedColumnsWidth-idWidth)
	cols := []table.Column{
		{Title: "", Width: 1},
		{Title: "ID", Width: idWidth},
		{Title: "Validation", Width: 10},
		{Title: "Verification", Width: 12},
		{Title: "Change", Width: 6},
		{Title: "Code", Width: 5},
		{Title: "Commits", Width: 7},
		{Title: "Subject", Width: subjectWidth},
	}

	return cols, buildTableRows(branch, verification, theme, cursor, subjectWidth, ids, fixups)
}

func buildTableRows(branch validator.BranchResult, verification verifier.BranchResult, theme ui.Theme, cursor, subjectWidth int, ids map[string]string, fixups map[string]int) []table.Row {
	byHash := make(map[string]verifier.BranchOutcome, len(verification.Outcomes))
	for _, out := range verification.Outcomes {
		byHash[out.Hash] = out
	}

	var rows []table.Row
	for i, item := range branch.Outcomes {
		indicator := " "
		if i == cursor {
			indicator = theme.SymSelected
		}
		id := formatTableID(idForTip(ids, item.Hash), fixups[item.Hash], theme)
		val := theme.ValidationBadge(item.State)
		vOut := byHash[item.Hash]
		verif := verificationBadge(vOut, theme)
		change, code, commits := item.Identities.Change, item.Identities.Code, item.Identities.Commits
		if item.Base {
			badge := theme.BaseBadge()
			change, code, commits = badge, badge, badge
		}
		subject := truncateSubject(item.Subject, subjectWidth)

		rows = append(rows, table.Row{indicator, id, val, verif, change, code, commits, subject})
	}
	if len(rows) == 0 {
		rows = []table.Row{{" ", "", "", "", "", "", "", "No commits selected for this branch"}}
	}
	return rows
}

func verificationBadge(out verifier.BranchOutcome, theme ui.Theme) string {
	if out.Error != "" {
		return theme.VerificationBadge("error")
	}
	if out.Result == nil {
		return theme.VerificationBadge("pending")
	}
	return theme.VerificationBadge(string(out.Result.Status))
}

func truncateSubject(s string, max int) string {
	if len(s) <= max {
		return s
	}
	if max <= 3 {
		return s[:max]
	}
	return s[:max-3] + "..."
}

func overlayWith(base, overlay string, width, height int) string {
	// Use lipgloss.Place to center overlay over base when we have dimensions.
	if !shouldOverlay(width, height) {
		return overlay
	}
	return lipgloss.Place(width, height, lipgloss.Center, lipgloss.Center, overlay,
		lipgloss.WithWhitespaceChars(" "),
		lipgloss.WithWhitespaceStyle(lipgloss.NewStyle()),
	)
}

func detailFooter(_ string, colorEnabled bool) string {
	sep := "  "
	footer := "gg/G top/bottom  ^b/^f page  up/down scroll  esc to close"
	if colorEnabled {
		sep = "  •  "
		footer = "gg/G top/bottom  •  ^b/^f page  •  ↑/↓ scroll  •  esc to close"
	}
	return "r retry" + sep + footer
}

func updateRefreshMsg(m *model, msg refreshMsg) (tea.Model, tea.Cmd) {
	if msg.gen < m.refreshGen {
		return *m, m.refreshCmd()
	}
	m.fetchErr = msg.fetchErr
	if msg.fetchErr == nil {
		m.branch = msg.branch
		m.verification = msg.verification
		m.daemon = msg.daemon
		m.triggers = msg.triggers
		m.rebuildTableLocked()
		if isShowingDetail(m) {
			return *m, m.refreshCmd()
		}
	}
	return *m, m.refreshCmd()
}

func updateFeedbackMsg(m *model, msg feedbackMsg) (tea.Model, tea.Cmd) {
	m.detailLoading = false
	m.detailOutcome = msg.outcome
	if msg.err != nil {
		m.detailViewport.SetContent(fmt.Sprintf("Error loading feedback: %v", msg.err))
	} else {
		m.detailViewport.SetContent(formatFeedback(msg.outcome, m.theme))
		m.detailViewport.GotoTop()
	}
	return *m, nil
}

func updateRetryMsg(m *model, msg retryMsg) (tea.Model, tea.Cmd) {
	if msg.err != nil {
		m.fetchErr = fmt.Errorf("retry validation: %w", msg.err)
		return *m, nil
	}
	if !msg.anyReset() {
		return *m, nil
	}
	m.refreshGen++
	if msg.resetValidation {
		clearValidationOutcome(m, msg.hash)
	}
	if msg.resetVerification {
		clearVerificationOutcome(m, msg.hash)
	}
	if m.showDetail {
		if m.detailHash == msg.hash {
			m.showDetail = false
			m.detailHash = ""
			m.pendingG = false
		}
	}
	m.rebuildTableLocked()
	return *m, nil
}

func (r retryMsg) anyReset() bool {
	if r.resetValidation {
		return true
	}
	return r.resetVerification
}

func clearValidationOutcome(m *model, hash string) {
	for i := range m.branch.Outcomes {
		if m.branch.Outcomes[i].Hash == hash {
			m.branch.Outcomes[i].State = "pending"
			m.branch.Outcomes[i].Error = ""
			m.branch.Outcomes[i].Evidence = nil
			m.branch.Outcomes[i].TestedTip = ""
			return
		}
	}
}

func clearVerificationOutcome(m *model, hash string) {
	for i := range m.verification.Outcomes {
		if m.verification.Outcomes[i].Hash == hash {
			m.verification.Outcomes[i].Result = nil
			m.verification.Outcomes[i].Error = ""
			return
		}
	}
}

func updateWindowSizeMsg(m *model, msg tea.WindowSizeMsg) (tea.Model, tea.Cmd) {
	m.width = msg.Width
	m.height = msg.Height
	w := m.tableWidth()
	h := max(8, msg.Height-12)
	m.table.SetWidth(w)
	m.table.SetHeight(h)
	m.rebuildTableLocked()
	m.help.SetWidth(w)
	vw := max(40, w-10)
	vh := max(8, h-8)
	m.detailViewport.SetWidth(vw)
	m.detailViewport.SetHeight(vh)
	var cmd tea.Cmd
	m.table, cmd = m.table.Update(msg)
	return *m, cmd
}

func updateBackgroundMsg(m *model, msg tea.BackgroundColorMsg) (tea.Model, tea.Cmd) {
	m.theme = ui.New(m.theme.ColorEnabled, msg.IsDark())
	m.table.SetStyles(tableStyles(m.theme))
	m.help.Styles = help.DefaultStyles(msg.IsDark())
	if m.showDetail {
		m.detailViewport.SetContent(formatFeedback(m.detailOutcome, m.theme))
		m.detailViewport.GotoTop()
	}
	return *m, nil
}

func updateOtherMsg(m *model, msg tea.Msg) (tea.Model, tea.Cmd) {
	var cmd tea.Cmd
	if m.showDetail {
		m.detailViewport, cmd = m.detailViewport.Update(msg)
	} else {
		m.table, cmd = m.table.Update(msg)
		m.syncSelectionIndicator()
	}
	return *m, cmd
}

func updateKeyMsg(m *model, msg tea.KeyPressMsg) (tea.Model, tea.Cmd) {
	if key.Matches(msg, m.keys.QuitAndStop) {
		m.stopDaemon = true
		m.quitting = true
		return *m, tea.Quit
	}
	if m.showDetail {
		return updateDetailKey(m, msg)
	}
	switch {
	case key.Matches(msg, m.keys.ForceQuit):
		m.quitting = true
		return *m, tea.Quit
	case key.Matches(msg, m.keys.Quit):
		m.quitting = true
		return *m, tea.Quit
	case key.Matches(msg, m.keys.Help):
		m.help.ShowAll = !m.help.ShowAll
		return *m, nil
	case key.Matches(msg, m.keys.Detail):
		return openDetail(m)
	case key.Matches(msg, m.keys.Retry):
		return retrySelected(m)
	case key.Matches(msg, m.keys.Pause):
		return togglePause(m)
	case key.Matches(msg, m.keys.Stop):
		return stopValidation(m)
	}
	var cmd tea.Cmd
	m.table, cmd = m.table.Update(msg)
	m.syncSelectionIndicator()
	return *m, cmd
}

func updateDetailKey(m *model, msg tea.KeyPressMsg) (tea.Model, tea.Cmd) {
	switch {
	case key.Matches(msg, m.keys.ForceQuit):
		m.quitting = true
		return *m, tea.Quit
	case key.Matches(msg, m.keys.Quit):
		m.showDetail = false
		m.detailHash = ""
		m.pendingG = false
		return *m, nil
	case key.Matches(msg, m.keys.Detail):
		m.showDetail = false
		m.detailHash = ""
		m.pendingG = false
		return *m, nil
	case key.Matches(msg, m.keys.Retry):
		return retryDetail(m)
	}
	// gg goes to top, G goes to bottom.
	if msg.String() == "g" {
		if m.pendingG {
			m.pendingG = false
			m.detailViewport.GotoTop()
			return *m, nil
		}
		m.pendingG = true
		return *m, nil
	}
	if msg.String() == "G" {
		m.pendingG = false
		m.detailViewport.GotoBottom()
		return *m, nil
	}
	// Reset pendingG on any other key (vim-style cancels gg).
	m.pendingG = false
	var cmd tea.Cmd
	m.detailViewport, cmd = m.detailViewport.Update(msg)
	return *m, cmd
}

func togglePause(m *model) (tea.Model, tea.Cmd) {
	if m.controller == nil {
		return *m, nil
	}
	m.paused = m.controller.TogglePause()
	return *m, nil
}

func stopValidation(m *model) (tea.Model, tea.Cmd) {
	if m.controller == nil {
		return *m, nil
	}
	if !m.controller.StopValidation() {
		return *m, nil
	}
	m.paused = m.controller.Paused()
	return *m, m.refreshCmd()
}

func openDetail(m *model) (tea.Model, tea.Cmd) {
	if m.repo == "" {
		return *m, nil
	}
	cursor := m.table.Cursor()
	if !isCursorValid(cursor, len(m.branch.Outcomes)) {
		return *m, nil
	}
	m.showDetail = true
	m.detailHash = m.branch.Outcomes[cursor].Hash
	m.detailLoading = true
	m.detailViewport.SetContent("Loading feedback…")
	m.detailViewport.GotoTop()
	if m.width > 0 {
		m.detailViewport.SetWidth(max(40, m.width-10))
		m.detailViewport.SetHeight(max(8, m.height-8))
	}
	return *m, tea.Batch(
		func() tea.Msg {
			ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
			defer cancel()
			return fetchFeedbackMsg(ctx, m.repo, m.detailHash)
		},
		nil,
	)
}

func retrySelected(m *model) (tea.Model, tea.Cmd) {
	if m.repo == "" {
		return *m, nil
	}
	cursor := m.table.Cursor()
	if !isCursorValid(cursor, len(m.branch.Outcomes)) {
		return *m, nil
	}
	return retryOutcome(m, m.branch.Outcomes[cursor])
}

func retryDetail(m *model) (tea.Model, tea.Cmd) {
	if m.repo == "" {
		return *m, nil
	}
	for _, outcome := range m.branch.Outcomes {
		if outcome.Hash == m.detailHash {
			return retryOutcome(m, outcome)
		}
	}
	return *m, nil
}

func stackForHash(stacks []commitstack.Stack, hash string) (commitstack.Stack, bool) {
	for _, stack := range stacks {
		if stack.Tip == hash {
			return stack, true
		}
	}
	return commitstack.Stack{}, false
}

func retryOutcome(m *model, outcome validator.BranchOutcome) (tea.Model, tea.Cmd) {
	if outcome.State == "running" {
		return *m, nil
	}
	m.refreshGen++
	repo := m.repo
	hash := outcome.Hash
	stack, hasStack := stackForHash(m.branch.Snapshot.Stacks, hash)
	return *m, func() tea.Msg {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		return resetStackMsg(ctx, repo, hash, stack, hasStack)
	}
}

func isColorDisabled(t ui.Theme) bool { return !t.ColorEnabled }
func hasError(s string) bool          { return s != "" }
func isPositive(n int) bool           { return n > 0 }
func isDetailHashNonEmpty(m *model) bool {
	return m != nil && isNonEmpty(m.detailHash)
}

func isShowingDetail(m *model) bool {
	return m.showDetail && isDetailHashNonEmpty(m)
}
func isNonNegative(n int) bool { return n >= 0 }
func isLessThan(a, b int) bool { return a < b }
func isCursorValid(cursor, length int) bool {
	return isNonNegative(cursor) && isLessThan(cursor, length)
}

func shouldOverlay(width, height int) bool {
	return isPositive(width) && isPositive(height)
}

func countValidation(outcomes []validator.BranchOutcome) (passed, failed, pending, running, errCount int) {
	for _, o := range outcomes {
		switch o.State {
		case "passed":
			passed++
		case "failed":
			failed++
		case "error":
			errCount++
		case "running":
			running++
		default:
			pending++
		}
	}
	return
}

func countVerification(outcomes []verifier.BranchOutcome) (verified, rejected, bypassed, vpending, verr int) {
	for _, o := range outcomes {
		if o.Error != "" {
			verr++
			continue
		}
		if o.Result == nil {
			vpending++
			continue
		}
		switch o.Result.Status {
		case verifier.Verified:
			verified++
		case verifier.Rejected:
			rejected++
		case verifier.Bypassed:
			bypassed++
		default:
			vpending++
		}
	}
	return
}

func buildSummary(branch validator.BranchResult, verification verifier.BranchResult, theme ui.Theme) string {
	passed, failed, pending, running, errCount := countValidation(branch.Outcomes)
	verified, rejected, bypassed, vpending, verr := countVerification(verification.Outcomes)

	if isColorDisabled(theme) {
		return fmt.Sprintf("Validation:   %d passed, %d failed, %d pending, %d running, %d error\nVerification: %d verified, %d rejected, %d bypassed, %d pending, %d error",
			passed, failed, pending, running, errCount,
			verified, rejected, bypassed, vpending, verr)
	}
	return buildColoredSummary(passed, failed, pending, running, errCount, verified, rejected, bypassed, vpending, verr, theme)
}

func buildColoredSummary(passed, failed, pending, running, errCount, verified, rejected, bypassed, vpending, verr int, theme ui.Theme) string {
	label := theme.SummaryLabel

	validParts := lipgloss.JoinHorizontal(lipgloss.Left,
		label.Render("Validation:   "),
		theme.ValidationPassed.Render(fmt.Sprintf("%d passed", passed)), ", ",
		theme.ValidationFailed.Render(fmt.Sprintf("%d failed", failed)), ", ",
		label.Render(fmt.Sprintf("%d pending", pending)),
		", ", theme.ValidationRunning.Render(fmt.Sprintf("%d running", running)),
	)
	if isPositive(errCount) {
		validParts = lipgloss.JoinHorizontal(lipgloss.Left,
			validParts, ", ", theme.ValidationError.Render(fmt.Sprintf("%d error", errCount)),
		)
	}
	verifParts := lipgloss.JoinHorizontal(lipgloss.Left,
		label.Render("Verification: "),
		theme.VerificationVerified.Render(fmt.Sprintf("%d verified", verified)), ", ",
		theme.VerificationRejected.Render(fmt.Sprintf("%d rejected", rejected)), ", ",
		theme.VerificationBypassed.Render(fmt.Sprintf("%d bypassed", bypassed)),
	)
	verifParts = appendPendingVerif(verifParts, vpending, verr, theme, label)
	return validParts + "\n" + verifParts
}

func appendPendingVerif(parts string, vpending, verr int, theme ui.Theme, label lipgloss.Style) string {
	if isPositive(vpending) || isPositive(verr) {
		parts = lipgloss.JoinHorizontal(lipgloss.Left,
			parts, ", ", label.Render(fmt.Sprintf("%d pending", vpending)),
		)
		if isPositive(verr) {
			parts = lipgloss.JoinHorizontal(lipgloss.Left,
				parts, ", ", theme.VerificationError.Render(fmt.Sprintf("%d error", verr)),
			)
		}
	}
	return parts
}

// Ensure imports used.
var (
	_ = validator.BranchResult{}
	_ = verifier.BranchResult{}
)

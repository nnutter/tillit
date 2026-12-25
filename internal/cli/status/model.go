package status

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"slices"
	"strings"
	"time"
	"unicode"

	"charm.land/bubbles/v2/help"
	"charm.land/bubbles/v2/key"
	"charm.land/bubbles/v2/table"
	"charm.land/bubbles/v2/viewport"
	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"
	"github.com/nnutter/commitstack"

	"github.com/nnutter/tillit/internal/config"
	"github.com/nnutter/tillit/internal/daemon"
	"github.com/nnutter/tillit/internal/gortex"
	"github.com/nnutter/tillit/internal/pullrequest"
	statusdata "github.com/nnutter/tillit/internal/status"
	"github.com/nnutter/tillit/internal/ui"
	"github.com/nnutter/tillit/internal/validator"
	"github.com/nnutter/tillit/internal/verifier"
	"github.com/nnutter/tillit/internal/xdesignet"
)

// KeyMap implements help.KeyMap for the status view.
type KeyMap struct {
	Up          key.Binding
	Down        key.Binding
	PageUp      key.Binding
	PageDown    key.Binding
	Top         key.Binding
	Bottom      key.Binding
	Tab         key.Binding
	ToggleView  key.Binding
	ShowHashes  key.Binding
	Detail      key.Binding
	Processes   key.Binding
	Retry       key.Binding
	RetryFailed key.Binding
	RetryAll    key.Binding
	Skip        key.Binding
	Merge       key.Binding
	Squash      key.Binding
	Pause       key.Binding
	Stop        key.Binding
	Quit        key.Binding
	QuitAndStop key.Binding
	Help        key.Binding
	ForceQuit   key.Binding
}

func (k KeyMap) FullHelp() [][]key.Binding {
	return [][]key.Binding{
		{k.Up, k.Down, k.PageUp, k.PageDown, k.Top, k.Bottom, k.Quit, k.QuitAndStop},
		{k.ToggleView, k.ShowHashes, k.Detail, k.Processes, k.Retry, k.RetryFailed, k.Skip, k.Merge, k.Squash, k.Pause, k.Stop, k.Help},
	}
}

func (k KeyMap) ShortHelp() []key.Binding {
	return []key.Binding{k.ToggleView, k.Up, k.Down, k.Detail, k.Retry, k.RetryFailed, k.Skip, k.Merge, k.Squash, k.Help}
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
		Tab: key.NewBinding(
			key.WithKeys("tab", "shift+tab"),
			key.WithHelp("tab/shift+tab", "buttons"),
		),
		ToggleView: key.NewBinding(
			key.WithKeys("v"),
			key.WithHelp("v", "view"),
		),
		ShowHashes: key.NewBinding(
			key.WithKeys("h"),
			key.WithHelp("h", "hashes"),
		),
		Detail: key.NewBinding(
			key.WithKeys("enter"),
			key.WithHelp("enter", "feedback"),
		),
		Processes: key.NewBinding(
			key.WithKeys("P"),
			key.WithHelp("P", "processes"),
		),
		Retry: key.NewBinding(
			key.WithKeys("r"),
			key.WithHelp("r", "retry"),
		),
		RetryFailed: key.NewBinding(
			key.WithKeys("R"),
			key.WithHelp("R", "retry failed"),
		),
		RetryAll: key.NewBinding(
			key.WithKeys("ctrl+r"),
		),
		Skip: key.NewBinding(
			key.WithKeys("s"),
			key.WithHelp("s", "skip"),
		),
		Merge: key.NewBinding(
			key.WithKeys("m"),
			key.WithHelp("m", "merge"),
		),
		Squash: key.NewBinding(
			key.WithKeys("A"),
			key.WithHelp("A", "squash fixups"),
		),
		Pause: key.NewBinding(
			key.WithKeys("p"),
			key.WithHelp("p", "pause/resume"),
		),
		Stop: key.NewBinding(
			key.WithKeys("S"),
			key.WithHelp("S", "stop validation"),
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
			key.WithKeys("ctrl+c", "ctrl+d"),
			key.WithHelp("ctrl+c/ctrl+d", "quit (press twice)"),
		),
	}
}

type daemonController interface {
	Paused() bool
	TogglePause() bool
	StopValidation() bool
}

// model is the Bubble Tea model for `tillit`.
// It periodically refreshes from the daemon so that pending/running states
// transition to passed/failed without manual restart.
type model struct {
	theme        ui.Theme
	branch       validator.BranchResult
	verification verifier.BranchResult
	daemon       daemon.State
	triggers     string
	triggerList  []config.Trigger
	gortex       gortex.Status
	pullRequest  pullrequest.Status

	repo      string
	interval  time.Duration
	fetchErr  error
	squashErr error
	mergeErr  error
	mergeNote string
	// mergedRebased is the pull request whose merge Tillit already followed
	// with a fetch and rebase.
	mergedRebased int
	stopDaemon    bool
	quitting      bool
	resume        *tea.ProgramResume
	controller    daemonController
	paused        bool
	refreshGen    uint64

	// exitKey labels the exit key that waits for a confirming press, and
	// exitPressedAt records when that key was pressed. exitPressGen makes
	// an expiry from an earlier press a no-op.
	exitKey       string
	exitPressedAt time.Time
	exitPressGen  uint64

	// selectionTouchedAt records when the user last changed or acted on
	// the selected change. The table follows the running change after
	// followDelay. The zero value means the wait has already elapsed.
	selectionTouchedAt time.Time

	width  int
	height int

	table       table.Model
	help        help.Model
	keys        KeyMap
	mainButtons xdesignet.ButtonBar
	compact     bool

	showHashes    bool
	hashesToggled bool
	hashesHeld    bool
	keyReleases   bool

	// Pop-over feedback detail.
	showDetail     bool
	detailHash     string
	detailOutcome  validator.BranchOutcome
	detailViewport viewport.Model
	detailButtons  xdesignet.ButtonBar
	detailShowHelp bool
	detailLoading  bool
	detailLive     bool
	detailFollow   bool
	detailLiveLog  validator.LiveLog
	detailGen      uint64
	pendingG       bool // for vim-style gg

	// Pop-over process tree.
	showProcesses   bool
	processPID      int
	processViewport viewport.Model
	processButtons  xdesignet.ButtonBar
	processShowHelp bool
	processLoading  bool
	processGen      uint64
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
	case feedbackMsg, liveLogMsg:
		return updateDetailDataMsg(&m, msg)
	case processTreeMsg:
		return updateProcessTreeMsg(&m, msg)
	case retryMsg, retryBatchMsg, skipMsg, squashMsg, mergeMsg,
		mergedFetchMsg, mergedRebaseMsg:
		return updateActionMsg(&m, msg)
	case exitConfirmExpiredMsg:
		return updateExitConfirmExpired(&m, msg)
	case tea.WindowSizeMsg:
		return updateWindowSizeMsg(&m, msg)
	case tea.BackgroundColorMsg:
		return updateBackgroundMsg(&m, msg)
	case tea.KeyPressMsg, tea.KeyReleaseMsg, tea.KeyboardEnhancementsMsg, tea.BlurMsg, tea.MouseClickMsg, tea.MouseMotionMsg:
		return updateInputMsg(&m, msg)
	default:
		return updateOtherMsg(&m, msg)
	}
}

func (m model) View() tea.View {
	var content string
	if overlay := m.renderOverlay(); overlay != "" {
		content = m.renderOverlayView(overlay)
	} else {
		content, _, _ = m.renderMainView()
	}

	v := tea.NewView(content)
	v.AltScreen = true
	v.MouseMode = tea.MouseModeAllMotion
	v.ReportFocus = true
	v.KeyboardEnhancements = tea.KeyboardEnhancements{
		ReportEventTypes:           true,
		ReportAlternateKeys:        true,
		ReportAllKeysAsEscapeCodes: true,
		ReportAssociatedText:       true,
	}
	v.WindowTitle = "Tillit"
	v.ProgramStatus = statusProgramStatus(m.branch.Outcomes, m.daemon.Rebasing, m.quitting)
	if !m.quitting {
		v.ProgramResume = m.resume
	}
	return v
}

func (m model) detailWidth() int {
	if m.compact {
		return max(1, m.tableWidth()-m.theme.DetailBorder.GetHorizontalFrameSize())
	}
	if m.width <= 0 {
		return 70
	}
	return max(40, m.width-10)
}

// exitHint asks the user for the second exit key press.
func (m model) exitHint() string {
	if m.exitKey == "" {
		return ""
	}
	return m.theme.Alert.Render(fmt.Sprintf("Press %s again to quit", m.exitKey))
}

// followMerge fetches and rebases the worktree once the pull request merges so
// that the branch follows the upstream it merged into. It runs once per pull
// request, including across restarts.
func (m *model) followMerge() tea.Cmd {
	if m.repo == "" {
		return nil
	}
	if m.pullRequest.State != pullrequest.StateMerged {
		return nil
	}
	number := m.pullRequest.Number
	if number <= 0 {
		return nil
	}
	if m.daemon.Rebasing {
		return nil
	}
	if m.mergedRebased == number {
		return nil
	}
	if pullrequest.MergeRebased(m.repo, number) {
		m.mergedRebased = number
		return nil
	}
	if err := pullrequest.RecordMergeRebase(m.repo, number); err != nil {
		m.mergeErr = fmt.Errorf("record merged pull request #%d: %w", number, err)
		return nil
	}
	m.mergedRebased = number
	m.mergeErr = nil
	m.mergeNote = fmt.Sprintf("PR #%d merged: fetching and rebasing", number)
	return tea.ExecProcess(pullrequest.FetchCmd(m.repo), func(err error) tea.Msg {
		return mergedFetchMsg{number: number, err: err}
	})
}

func (m model) formatMainBlock(content string) string {
	if m.compact {
		return lipgloss.NewStyle().MaxWidth(m.tableWidth()).Render(content)
	}
	if m.usesDocumentPadding() {
		return m.theme.Document.PaddingTop(0).PaddingBottom(0).Render(content)
	}
	return content
}

func (m model) overlayContainerWidth() int {
	if m.compact {
		return m.tableWidth()
	}
	return m.width
}

func (m model) overlayViewportHeight(footerHeight int) int {
	if m.height <= 0 {
		return max(4, 16-max(0, footerHeight-1))
	}
	var frame int
	if m.theme.ColorEnabled {
		frame = m.theme.DetailBorder.GetVerticalFrameSize()
	}
	const (
		titleLines = 1
		margin     = 2
	)
	return max(3, m.height-frame-margin-titleLines-footerHeight)
}

func (m *model) rebuildTableLocked() {
	triggers := visibleTriggers(m.triggerList, m.triggers)
	if m.compact {
		cols, rows := compactTableData(m.branch, m.verification, m.theme, triggers, m.table.Cursor(), m.tableWidth(), m.showHashes)
		m.table.SetColumns(cols)
		m.table.SetRows(rows)
		return
	}
	cols, rows := buildTableData(m.branch, m.verification, m.theme, triggers, m.table.Cursor(), m.tableWidth(), m.showHashes)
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
	body, _ := m.renderDetailBox()
	return body
}

func (m model) renderDetailBox() (string, int) {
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
	if m.detailLive {
		title += liveDetailBadge(m.detailFollow)
	} else if m.detailLoading {
		title += "  (loading…)"
	}

	footer := renderOverlayFooter(m.detailButtons, m.help, detailHelpKeyMap(), m.detailShowHelp, m.compact, m.detailWidth())
	return renderOverlayBox(title, m.detailViewport.View(), footer, m.theme, m.detailWidth(), m.compact)
}

func (m model) renderFullHelp() string {
	if !m.help.ShowAll {
		return ""
	}
	return renderExpandedHelp(m)
}

func (m model) renderMainBody() string {
	var b strings.Builder
	b.WriteString(m.renderStatusHeader())
	b.WriteByte('\n')
	b.WriteString(m.table.View())
	if footer := m.renderMainFooter(); footer != "" {
		b.WriteByte('\n')
		b.WriteString(footer)
	}
	return b.String()
}

func (m model) renderMainFooter() string {
	var parts []string
	if !m.compact {
		if warn := strings.TrimPrefix(identityWarning(m.branch), "\n"); warn != "" {
			parts = append(parts, warn)
		}
		if note := strings.TrimPrefix(fixupNotice(m.branch), "\n"); note != "" {
			parts = append(parts, note)
		}
	}
	if helpView := m.renderFullHelp(); helpView != "" {
		parts = append(parts, helpView)
	}
	if m.fetchErr != nil {
		parts = append(parts, m.theme.Help.Render(fmt.Sprintf("refresh error: %v", m.fetchErr)))
	}
	if m.squashErr != nil {
		parts = append(parts, m.theme.ValidationError.Render(fmt.Sprintf("squash error: %v", m.squashErr)))
	}
	if m.mergeErr != nil {
		parts = append(parts, m.theme.ValidationError.Render(fmt.Sprintf("merge error: %v", m.mergeErr)))
	}
	if m.mergeNote != "" {
		parts = append(parts, m.theme.Help.Render(m.mergeNote))
	}
	if hint := m.exitHint(); hint != "" {
		parts = append(parts, hint)
	}
	return strings.Join(parts, "\n")
}

func (m model) renderMainView() (string, int, int) {
	body := m.formatMainBlock(m.renderMainBody())
	bar := m.formatMainBlock(m.mainButtons.Render(m.tableWidth()))

	var originX int
	if m.usesDocumentPadding() {
		originX = m.theme.Document.GetPaddingLeft()
	}

	bodyHeight := lipgloss.Height(body)
	barHeight := lipgloss.Height(bar)

	var gap int
	if !m.compact {
		gap = 1
	}
	if m.height > 0 {
		gap = max(0, m.height-bodyHeight-barHeight)
	}

	content := body + strings.Repeat("\n", gap+1) + bar
	originY := bodyHeight + gap
	return content, originX, originY
}

func (m model) renderOverlay() string {
	if m.showDetail {
		return m.renderDetail()
	}
	if m.showProcesses {
		return m.renderProcesses()
	}
	return ""
}

func (m model) renderOverlayView(overlay string) string {
	hint := m.exitHint()
	height := m.height
	if hint != "" {
		if height > 1 {
			height--
		}
	}
	content := overlayWith("", overlay, m.overlayContainerWidth(), height)
	if hint != "" {
		content += "\n" + hint
	}
	return content
}

func (m model) renderProcessBox() (string, int) {
	title := fmt.Sprintf("Processes — pid %d", m.processPID)
	if m.processPID <= 0 {
		title = "Processes"
	} else if m.processLoading {
		title += "  (loading…)"
	}

	footer := renderOverlayFooter(m.processButtons, m.help, processHelpKeyMap(), m.processShowHelp, m.compact, m.detailWidth())
	return renderOverlayBox(title, m.processViewport.View(), footer, m.theme, m.detailWidth(), m.compact)
}

func (m model) renderProcesses() string {
	body, _ := m.renderProcessBox()
	return body
}

func (m model) renderStatusHeader() string {
	var b strings.Builder
	title := statusTitle(m.daemon, m.paused, m.theme)
	if m.compact {
		b.WriteString(title)
		b.WriteByte('\n')
		if branch := m.branch.Snapshot.Branch; branch != "" {
			b.WriteString(m.theme.BranchInfo.Render(branch))
			b.WriteByte('\n')
		}
		if line := compactPullRequestLine(m.pullRequest, m.theme); line != "" {
			b.WriteString(line)
			b.WriteByte('\n')
		}
		b.WriteString(compactSummary(m.gortex, m.branch, m.verification, m.theme))
		return b.String()
	}

	b.WriteString(title)
	b.WriteByte('\n')
	b.WriteString(styledStatusMetadata(m.triggers, m.branch.Snapshot, m.theme))
	if line := formatPullRequestLine(m.pullRequest, m.theme); line != "" {
		b.WriteByte('\n')
		b.WriteString(line)
	}
	b.WriteString("\n\n")
	b.WriteString(buildSummary(m.gortex, m.branch, m.verification, m.theme))
	b.WriteByte('\n')
	return b.String()
}

func (m *model) resizeDetailViewport() {
	w := m.detailWidth()
	footer := renderOverlayFooter(m.detailButtons, m.help, detailHelpKeyMap(), m.detailShowHelp, m.compact, w)
	m.detailViewport.SetWidth(w)
	m.detailViewport.SetHeight(m.overlayViewportHeight(lipgloss.Height(footer)))
	if isFollowingLiveDetail(m) {
		m.detailViewport.GotoBottom()
	}
}

func (m *model) resizeProcessViewport() {
	w := m.detailWidth()
	footer := renderOverlayFooter(m.processButtons, m.help, processHelpKeyMap(), m.processShowHelp, m.compact, w)
	m.processViewport.SetWidth(w)
	m.processViewport.SetHeight(m.overlayViewportHeight(lipgloss.Height(footer)))
}

func (m *model) resizeStatusTable() {
	width := m.tableWidth()
	m.table.SetWidth(width)
	m.help.SetWidth(width)
	m.resizeTableHeight()
	m.rebuildTableLocked()
}

func (m *model) resizeTableHeight() {
	if m.height <= 0 {
		return
	}
	headerHeight := lipgloss.Height(m.formatMainBlock(m.renderStatusHeader()))
	var footerHeight int
	if footer := m.renderMainFooter(); footer != "" {
		footerHeight = lipgloss.Height(m.formatMainBlock(footer))
	}
	barHeight := lipgloss.Height(m.formatMainBlock(m.mainButtons.Render(m.tableWidth())))
	var spacer int
	if !m.compact {
		spacer = 1
	}
	m.table.SetHeight(max(2, m.height-headerHeight-footerHeight-barHeight-spacer))
}

func (m *model) setCompact(compact bool) {
	if m.compact != compact {
		m.compact = compact
		m.table.SetStyles(tableStyles(m.theme, compact))
	}
}

func (m *model) setController(ctrl daemonController) {
	m.controller = ctrl
	if ctrl == nil {
		return
	}
	m.paused = ctrl.Paused()
	m.keys.QuitAndStop.SetEnabled(false)
}

func (m *model) setShowHashes(show bool) {
	if m.showHashes != show {
		m.showHashes = show
		m.rebuildTableLocked()
	}
}

func (m *model) syncMainButtons() {
	canSquash := canSquashFixups(m.branch, m.daemon)
	canMerge := m.pullRequest.Ready()
	m.keys.Squash.SetEnabled(canSquash)
	m.keys.Merge.SetEnabled(canMerge)
	m.mainButtons.SetItems(mainButtonItems(hasFailedOutcome(m.branch.Outcomes), canSquash, canMerge)...)
	m.resizeTableHeight()
}

func (m *model) syncProcessKey() {
	m.keys.Processes.SetEnabled(runningDaemonPID(m.daemon) > 0)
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

func (m *model) syncShowHashes() {
	m.setShowHashes(m.hashesToggled != m.hashesHeld)
}

func (m model) tableWidth() int {
	if m.compact {
		if m.width <= 0 {
			return compactFallbackWidth
		}
		return m.width
	}
	if m.width <= 0 {
		return defaultTableWidth
	}
	return max(40, m.width-fullViewPadding)
}

func (m *model) toggleHashesButton() {
	m.hashesHeld = false
	m.hashesToggled = !m.hashesToggled
	m.syncShowHashes()
}

func (m model) usesDocumentPadding() bool {
	if m.compact {
		return false
	}
	return m.theme.ColorEnabled
}

type refreshMsg struct {
	gen          uint64
	branch       validator.BranchResult
	verification verifier.BranchResult
	daemon       daemon.State
	triggers     string
	triggerList  []config.Trigger
	gortex       gortex.Status
	pullRequest  pullrequest.Status
	fetchErr     error
}

const liveLogRefreshInterval = 200 * time.Millisecond

// followDelay is how long the selection stays where the user left it
// before the table follows the change that is running validation.
const followDelay = 15 * time.Second

type feedbackMsg struct {
	hash    string
	outcome validator.BranchOutcome
	err     error
}

type liveLogMsg struct {
	gen  uint64
	hash string
	log  validator.LiveLog
	err  error
}

type retryMsg struct {
	hash              string
	resetValidation   bool
	resetVerification bool
	err               error
}

type retryBatchMsg struct {
	results []retryMsg
}

type retryTarget struct {
	hash     string
	stack    commitstack.Stack
	hasStack bool
}

type skipMsg struct {
	hash   string
	status refreshMsg
	err    error
}

type squashMsg struct {
	status refreshMsg
	err    error
}

type mergeMsg struct {
	number int
	err    error
}

type mergedFetchMsg struct {
	number int
	err    error
}

type mergedRebaseMsg struct {
	number int
	err    error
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
		theme:          theme,
		branch:         branch,
		verification:   verification,
		daemon:         daemonState,
		repo:           repo,
		interval:       interval,
		keys:           defaultKeyMap(),
		mainButtons:    xdesignet.NewButtonBar(theme.Buttons),
		detailButtons:  xdesignet.NewButtonBar(theme.Buttons, detailButtonItems()...),
		processButtons: xdesignet.NewButtonBar(theme.Buttons, processButtonItems()...),
	}
	m.syncProcessKey()
	m.syncMainButtons()

	// Build table columns/rows.
	cols, rows := buildTableData(branch, verification, theme, canonicalTriggers(), 0, defaultTableWidth, false)
	tableKeys := table.DefaultKeyMap()
	tableKeys.GotoBottom = m.keys.Bottom
	m.table = table.New(
		table.WithColumns(cols),
		table.WithRows(rows),
		table.WithWidth(80),
		table.WithHeight(20),
		table.WithFocused(true),
		table.WithStyles(tableStyles(theme, false)),
		table.WithKeyMap(tableKeys),
	)
	// Apply our keymap to help.
	m.help = help.New()
	m.help.SetWidth(80)
	m.detailViewport = viewport.New(viewport.WithWidth(70), viewport.WithHeight(16))
	m.detailViewport.SoftWrap = true
	m.detailViewport.KeyMap = detailViewportKeyMap()
	m.processViewport = viewport.New(viewport.WithWidth(70), viewport.WithHeight(16))
	m.processViewport.KeyMap = detailViewportKeyMap()
	return m
}

func fetchStatusMsg(ctx context.Context, repo string) refreshMsg {
	snap, err := statusdata.Collect(ctx, repo)
	if err != nil {
		return refreshMsg{fetchErr: err}
	}
	return refreshMsg{
		branch:       snap.Branch,
		verification: snap.Verification,
		daemon:       snap.Daemon,
		triggers:     snap.Triggers,
		triggerList:  snap.TriggerList,
		gortex:       snap.Gortex,
		pullRequest:  snap.PullRequest,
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

func fetchFeedbackCmd(repo, hash string) tea.Cmd {
	return func() tea.Msg {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		return fetchFeedbackMsg(ctx, repo, hash)
	}
}

func fetchLiveLogCmd(repo, hash string, gen uint64) tea.Cmd {
	return func() tea.Msg {
		live, err := validator.ReadLiveLog(repo, hash)
		return liveLogMsg{gen: gen, hash: hash, log: live, err: err}
	}
}

func liveLogTickCmd(repo, hash string, gen uint64) tea.Cmd {
	return tea.Tick(liveLogRefreshInterval, func(_ time.Time) tea.Msg {
		live, err := validator.ReadLiveLog(repo, hash)
		return liveLogMsg{gen: gen, hash: hash, log: live, err: err}
	})
}

// holdSelection records that the user acted on the selected change.
func holdSelection(m *model) {
	m.selectionTouchedAt = time.Now()
}

// followValidationChange moves the selection to the failed change when the
// daemon paused on failure, or to the change running validation, once the user
// has left the selection alone for followDelay.
func followValidationChange(m *model) {
	if m.showDetail {
		return
	}
	if m.showProcesses {
		return
	}
	if time.Since(m.selectionTouchedAt) < followDelay {
		return
	}
	index := followTargetIndex(m)
	if index < 0 {
		return
	}
	revealOutcome(m, index)
}

func revealOutcome(m *model, index int) {
	count := len(m.table.Rows())
	if !isCursorValid(index, count) {
		return
	}
	// The table only scrolls a row into view at the bottom. Start from the
	// bottom and move up so the followed row becomes the first visible row
	// while the rows after it fill the viewport. Near the end the table clamps
	// to the last row, keeping the last change visible.
	m.table.GotoBottom()
	m.table.MoveUp(count - 1 - index)
	m.syncSelectionIndicator()
}

func followTargetIndex(m *model) int {
	if isPausedOnFailure(m.daemon) {
		if index := slices.IndexFunc(m.branch.Outcomes, isFailedOutcome); index >= 0 {
			return index
		}
	}
	return slices.IndexFunc(m.branch.Outcomes, isRunningOutcome)
}

func updateRefreshMsg(m *model, msg refreshMsg) (tea.Model, tea.Cmd) {
	if msg.gen < m.refreshGen {
		return *m, m.refreshCmd()
	}
	m.fetchErr = msg.fetchErr
	if msg.fetchErr != nil {
		m.resizeTableHeight()
		return *m, m.refreshCmd()
	}
	if shouldClearTransientErrors(m.branch, m.daemon, msg.branch, msg.daemon) {
		m.squashErr = nil
		m.mergeErr = nil
	}
	m.branch = msg.branch
	m.verification = msg.verification
	m.daemon = msg.daemon
	m.triggers = msg.triggers
	m.triggerList = msg.triggerList
	m.gortex = msg.gortex
	m.pullRequest = msg.pullRequest
	m.syncProcessKey()
	m.syncMainButtons()
	m.rebuildTableLocked()
	followValidationChange(m)
	if cmd := m.followMerge(); cmd != nil {
		return *m, tea.Batch(m.refreshCmd(), cmd)
	}
	if isShowingDetail(m) {
		if cmd := syncDetailOnRefresh(m); cmd != nil {
			return *m, tea.Batch(m.refreshCmd(), cmd)
		}
		return *m, m.refreshCmd()
	}
	if m.showProcesses {
		if cmd := syncProcessesOnRefresh(m); cmd != nil {
			return *m, tea.Batch(m.refreshCmd(), cmd)
		}
		return *m, m.refreshCmd()
	}
	return *m, m.refreshCmd()
}

func syncDetailOnRefresh(m *model) tea.Cmd {
	outcome, ok := outcomeForHash(m.branch.Outcomes, m.detailHash)
	if !ok {
		return nil
	}
	running := isRunningOutcome(outcome)
	if m.detailLive {
		m.detailOutcome = outcome
		if !running {
			m.detailLive = false
			m.detailGen++
			m.detailLoading = true
			return fetchFeedbackCmd(m.repo, m.detailHash)
		}
		return nil
	}
	if running {
		m.detailLive = true
		m.detailFollow = true
		m.detailGen++
		m.detailLoading = false
		m.detailOutcome = outcome
		m.detailLiveLog = validator.LiveLog{}
		m.detailViewport.SetContent(formatLiveLog(outcome, validator.LiveLog{}, m.theme))
		m.detailViewport.GotoBottom()
		return fetchLiveLogCmd(m.repo, m.detailHash, m.detailGen)
	}
	return nil
}

func outcomeForHash(outcomes []validator.BranchOutcome, hash string) (validator.BranchOutcome, bool) {
	for _, o := range outcomes {
		if o.Hash == hash {
			return o, true
		}
	}
	return validator.BranchOutcome{}, false
}

func updateDetailDataMsg(m *model, msg tea.Msg) (tea.Model, tea.Cmd) {
	switch msg := msg.(type) {
	case feedbackMsg:
		return updateFeedbackMsg(m, msg)
	case liveLogMsg:
		return updateLiveLogMsg(m, msg)
	default:
		return *m, nil
	}
}

func updateLiveLogMsg(m *model, msg liveLogMsg) (tea.Model, tea.Cmd) {
	if !isActiveLiveDetail(m, msg.gen, msg.hash) {
		return *m, nil
	}
	if msg.err != nil {
		m.detailViewport.SetContent(fmt.Sprintf("Error loading live log: %v", msg.err))
		return *m, liveLogTickCmd(m.repo, m.detailHash, m.detailGen)
	}
	m.detailLiveLog = msg.log
	m.detailViewport.SetContent(formatLiveLog(m.detailOutcome, msg.log, m.theme))
	if m.detailFollow {
		m.detailViewport.GotoBottom()
	}
	return *m, liveLogTickCmd(m.repo, m.detailHash, m.detailGen)
}

func isActiveLiveDetail(m *model, gen uint64, hash string) bool {
	if !isShowingDetail(m) {
		return false
	}
	if !m.detailLive {
		return false
	}
	if m.detailGen != gen {
		return false
	}
	return m.detailHash == hash
}

func updateFeedbackMsg(m *model, msg feedbackMsg) (tea.Model, tea.Cmd) {
	if !isShowingDetail(m) {
		return *m, nil
	}
	if m.detailHash != msg.hash {
		return *m, nil
	}
	if m.detailLive {
		return *m, nil
	}
	m.detailLoading = false
	m.detailOutcome = msg.outcome
	if msg.err != nil {
		m.detailViewport.SetContent(fmt.Sprintf("Error loading feedback: %v", msg.err))
	} else {
		m.detailViewport.SetContent(formatFeedback(msg.outcome, m.theme))
		if m.detailFollow {
			m.detailViewport.GotoBottom()
		} else {
			m.detailViewport.GotoTop()
		}
	}
	m.detailFollow = false
	return *m, nil
}

func updateActionMsg(m *model, msg tea.Msg) (tea.Model, tea.Cmd) {
	switch msg := msg.(type) {
	case retryMsg:
		return updateRetryMsg(m, msg)
	case retryBatchMsg:
		return updateRetryBatchMsg(m, msg)
	case skipMsg:
		return updateSkipMsg(m, msg)
	case squashMsg:
		return updateSquashMsg(m, msg)
	case mergeMsg:
		return updateMergeMsg(m, msg)
	case mergedFetchMsg:
		return updateMergedFetchMsg(m, msg)
	case mergedRebaseMsg:
		return updateMergedRebaseMsg(m, msg)
	default:
		return *m, nil
	}
}

func updateRetryMsg(m *model, msg retryMsg) (tea.Model, tea.Cmd) {
	if msg.err != nil {
		m.fetchErr = fmt.Errorf("retry validation: %w", msg.err)
		m.resizeTableHeight()
		return *m, nil
	}
	if !applyRetryResult(m, msg) {
		return *m, nil
	}
	m.refreshGen++
	m.syncMainButtons()
	m.rebuildTableLocked()
	return *m, nil
}

func updateRetryBatchMsg(m *model, msg retryBatchMsg) (tea.Model, tea.Cmd) {
	var changed, errChanged bool
	for _, res := range msg.results {
		if res.err != nil {
			m.fetchErr = fmt.Errorf("retry validation: %w", res.err)
			errChanged = true
			continue
		}
		if applyRetryResult(m, res) {
			changed = true
		}
	}
	if changed {
		m.refreshGen++
		m.syncMainButtons()
		m.rebuildTableLocked()
	} else if errChanged {
		m.resizeTableHeight()
	}
	return *m, nil
}

func updateSkipMsg(m *model, msg skipMsg) (tea.Model, tea.Cmd) {
	if msg.err != nil {
		m.fetchErr = fmt.Errorf("skip checks: %w", msg.err)
		m.resizeTableHeight()
		return *m, nil
	}
	if m.detailHash == msg.hash {
		closeDetail(m)
	}
	m.refreshGen++
	msg.status.gen = m.refreshGen
	next, _ := updateRefreshMsg(m, msg.status)
	// The periodic refresh already has a tick scheduled.
	return next, nil
}

func updateSquashMsg(m *model, msg squashMsg) (tea.Model, tea.Cmd) {
	m.refreshGen++
	msg.status.gen = m.refreshGen
	next, _ := updateRefreshMsg(m, msg.status)
	updated := next.(model)
	if msg.err != nil {
		updated.squashErr = fmt.Errorf("squash fixups: %w", msg.err)
	} else {
		updated.squashErr = nil
	}
	updated.resizeTableHeight()
	// The periodic refresh already has a tick scheduled.
	return updated, nil
}

func applyRetryResult(m *model, msg retryMsg) bool {
	if !msg.anyReset() {
		return false
	}
	if msg.resetValidation {
		clearValidationOutcome(m, msg.hash)
	}
	if msg.resetVerification {
		clearVerificationOutcome(m, msg.hash)
	}
	if m.showDetail {
		if m.detailHash == msg.hash {
			closeDetail(m)
		}
	}
	return true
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
			m.branch.Outcomes[i].State = validator.StatePending{}
			m.branch.Outcomes[i].Error = ""
			m.branch.Outcomes[i].Evidence = nil
			m.branch.Outcomes[i].TestedTip = ""
			clearTierOutcomes(m.branch.Outcomes[i].Tiers)
			return
		}
	}
}

func clearTierOutcomes(tiers []validator.TierOutcome) {
	for i := range tiers {
		tiers[i].State = validator.StatePending{}
		tiers[i].Error = ""
		tiers[i].Evidence = nil
		tiers[i].TestedTip = ""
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
	if msg.Width > 0 {
		compact := prefersCompact(msg.Width)
		if compact != prefersCompact(m.width) {
			m.setCompact(compact)
		}
		m.width = msg.Width
	}
	m.height = msg.Height
	m.resizeStatusTable()
	m.resizeDetailViewport()
	m.resizeProcessViewport()
	var cmd tea.Cmd
	m.table, cmd = m.table.Update(msg)
	return *m, cmd
}

func prefersCompact(width int) bool {
	if width <= 0 {
		return false
	}
	return width < defaultTableWidth+fullViewPadding
}

func updateBackgroundMsg(m *model, msg tea.BackgroundColorMsg) (tea.Model, tea.Cmd) {
	m.theme = ui.New(m.theme.ColorEnabled, msg.IsDark())
	m.mainButtons.SetStyles(m.theme.Buttons)
	m.detailButtons.SetStyles(m.theme.Buttons)
	m.processButtons.SetStyles(m.theme.Buttons)
	m.table.SetStyles(tableStyles(m.theme, m.compact))
	if m.compact {
		m.rebuildTableLocked()
	}
	m.help.Styles = help.DefaultStyles(msg.IsDark())
	if m.showDetail {
		if m.detailLive {
			m.detailViewport.SetContent(formatLiveLog(m.detailOutcome, m.detailLiveLog, m.theme))
			if m.detailFollow {
				m.detailViewport.GotoBottom()
			}
		} else {
			m.detailViewport.SetContent(formatFeedback(m.detailOutcome, m.theme))
			m.detailViewport.GotoTop()
		}
	}
	return *m, nil
}

func updateOtherMsg(m *model, msg tea.Msg) (tea.Model, tea.Cmd) {
	var cmd tea.Cmd
	if m.showDetail {
		m.detailViewport, cmd = m.detailViewport.Update(msg)
		syncDetailFollow(m)
	} else if m.showProcesses {
		m.processViewport, cmd = m.processViewport.Update(msg)
	} else {
		cmd = updateTable(m, msg)
	}
	return *m, cmd
}

// tableMouseWheelRows is how many changes one mouse wheel notch scrolls.
const tableMouseWheelRows = 3

// updateTable forwards msg to the main table and syncs the selection
// indicator. It is the one place that observes a user moving the selection.
func updateTable(m *model, msg tea.Msg) tea.Cmd {
	before := m.table.Cursor()
	var cmd tea.Cmd
	switch msg := msg.(type) {
	case tea.MouseWheelMsg:
		switch msg.Button {
		case tea.MouseWheelUp:
			m.table.MoveUp(tableMouseWheelRows)
		case tea.MouseWheelDown:
			m.table.MoveDown(tableMouseWheelRows)
		}
	default:
		m.table, cmd = m.table.Update(msg)
	}
	if m.table.Cursor() != before {
		holdSelection(m)
	}
	m.syncSelectionIndicator()
	return cmd
}

func updateInputMsg(m *model, msg tea.Msg) (tea.Model, tea.Cmd) {
	switch msg := msg.(type) {
	case tea.KeyPressMsg:
		return updateKeyMsg(m, msg)
	case tea.KeyReleaseMsg:
		if matchesShowHashesRelease(msg, m.keys.ShowHashes) {
			m.hashesHeld = false
			m.syncShowHashes()
		}
	case tea.MouseClickMsg, tea.MouseMotionMsg:
		return updateMouseMsg(m, msg)
	case tea.BlurMsg:
		m.hashesHeld = false
		m.syncShowHashes()
		m.mainButtons.SetHoveredID("")
		m.detailButtons.SetHoveredID("")
		m.processButtons.SetHoveredID("")
	case tea.KeyboardEnhancementsMsg:
		m.keyReleases = msg.SupportsEventTypes() && msg.SupportsAllKeysAsEscapeCodes()
		label := "h"
		if m.keyReleases {
			label = "hold h"
		}
		m.keys.ShowHashes.SetHelp(label, "hashes")
		m.resizeTableHeight()
	}
	return *m, nil
}

func matchesShowHashesRelease(msg tea.KeyReleaseMsg, binding key.Binding) bool {
	// A modifier can be pressed after h and still be down when h comes up,
	// or CapsLock/layout can report an uppercase or alternate code.
	for _, code := range []rune{msg.Code, unicode.ToLower(msg.Code), msg.BaseCode} {
		if code == 0 {
			continue
		}
		if key.Matches(tea.KeyReleaseMsg{Code: code}, binding) {
			return true
		}
	}
	return false
}

func updateKeyMsg(m *model, msg tea.KeyPressMsg) (tea.Model, tea.Cmd) {
	if key.Matches(msg, m.keys.ForceQuit) {
		return confirmExit(m, msg)
	}
	if key.Matches(msg, m.keys.QuitAndStop) {
		m.stopDaemon = true
		m.quitting = true
		return *m, tea.Quit
	}
	if m.showDetail {
		return updateDetailKey(m, msg)
	}
	if m.showProcesses {
		return updateProcessKey(m, msg)
	}
	if key.Matches(msg, m.keys.ShowHashes) {
		if !msg.IsRepeat {
			if m.keyReleases {
				m.hashesHeld = !m.hashesHeld
			} else {
				m.hashesToggled = !m.hashesToggled
			}
			m.syncShowHashes()
		}
		return *m, nil
	}
	if key.Matches(msg, m.keys.ToggleView) {
		return toggleMainView(m)
	}
	return updateTableKey(m, msg)
}

func updateTableKey(m *model, msg tea.KeyPressMsg) (tea.Model, tea.Cmd) {
	if next, cmd, ok := updateMainFocusKey(m, msg); ok {
		return next, cmd
	}
	switch {
	case key.Matches(msg, m.keys.Quit):
		m.quitting = true
		return *m, tea.Quit
	case key.Matches(msg, m.keys.Help):
		return toggleMainHelp(m)
	case key.Matches(msg, m.keys.Detail):
		return openDetail(m)
	}
	if next, cmd, ok := updateChangeActionKey(m, msg); ok {
		return next, cmd
	}
	if next, cmd, ok := updateDaemonKey(m, msg); ok {
		return next, cmd
	}
	return *m, updateTable(m, msg)
}

// updateChangeActionKey handles the keys that act on the selected change.
func updateChangeActionKey(m *model, msg tea.KeyPressMsg) (tea.Model, tea.Cmd, bool) {
	switch {
	case key.Matches(msg, m.keys.Retry):
		next, cmd := retrySelected(m)
		return next, cmd, true
	case key.Matches(msg, m.keys.RetryFailed):
		next, cmd := retryFailed(m)
		return next, cmd, true
	case key.Matches(msg, m.keys.RetryAll):
		next, cmd := retryAll(m)
		return next, cmd, true
	case key.Matches(msg, m.keys.Skip):
		next, cmd := skipSelected(m)
		return next, cmd, true
	case key.Matches(msg, m.keys.Merge):
		next, cmd := mergePullRequest(m)
		return next, cmd, true
	case key.Matches(msg, m.keys.Squash):
		next, cmd := squashFixups(m)
		return next, cmd, true
	}
	return *m, nil, false
}

func updateDaemonKey(m *model, msg tea.KeyPressMsg) (tea.Model, tea.Cmd, bool) {
	switch {
	case key.Matches(msg, m.keys.Processes):
		next, cmd := openProcesses(m)
		return next, cmd, true
	case key.Matches(msg, m.keys.Pause):
		next, cmd := togglePause(m)
		return next, cmd, true
	case key.Matches(msg, m.keys.Stop):
		next, cmd := stopValidation(m)
		return next, cmd, true
	}
	return *m, nil, false
}

func updateDetailKey(m *model, msg tea.KeyPressMsg) (tea.Model, tea.Cmd) {
	if next, cmd, ok := updateDetailFocusKey(m, msg); ok {
		return next, cmd
	}
	switch {
	case key.Matches(msg, m.keys.Quit):
		closeDetail(m)
		return *m, nil
	case key.Matches(msg, m.keys.Detail):
		closeDetail(m)
		return *m, nil
	case key.Matches(msg, m.keys.Help):
		return toggleDetailHelp(m)
	case key.Matches(msg, m.keys.Retry), key.Matches(msg, m.keys.RetryAll):
		return detailRetryOrAll(m, msg)
	case key.Matches(msg, m.keys.Skip):
		return skipOutcome(m, m.detailHash)
	}
	// gg goes to the top.
	if msg.String() == "g" {
		if m.pendingG {
			m.pendingG = false
			m.detailViewport.GotoTop()
			syncDetailFollow(m)
			return *m, nil
		}
		m.pendingG = true
		return *m, nil
	}
	if key.Matches(msg, m.keys.Bottom) {
		m.pendingG = false
		m.detailViewport.GotoBottom()
		resumeDetailFollow(m)
		return *m, nil
	}
	// Reset pendingG on any other key (vim-style cancels gg).
	m.pendingG = false
	var cmd tea.Cmd
	m.detailViewport, cmd = m.detailViewport.Update(msg)
	syncDetailFollow(m)
	return *m, cmd
}

func syncDetailFollow(m *model) {
	if m.detailLive {
		m.detailFollow = m.detailViewport.AtBottom()
	}
}

func resumeDetailFollow(m *model) {
	if m.detailLive {
		m.detailFollow = true
	}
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

func closeDetail(m *model) {
	holdSelection(m)
	m.showDetail = false
	m.detailHash = ""
	m.detailShowHelp = false
	m.detailButtons.Blur()
	m.detailButtons.SetHoveredID("")
	m.detailLive = false
	m.detailFollow = false
	m.detailLiveLog = validator.LiveLog{}
	m.detailGen++
	m.pendingG = false
}

func liveDetailBadge(following bool) string {
	if following {
		return "  (live · following)"
	}
	return "  (live · paused)"
}

func isFollowingLiveDetail(m *model) bool {
	if !m.detailLive {
		return false
	}
	return m.detailFollow
}

func openDetail(m *model) (tea.Model, tea.Cmd) {
	if m.repo == "" {
		return *m, nil
	}
	cursor := m.table.Cursor()
	if !isCursorValid(cursor, len(m.branch.Outcomes)) {
		return *m, nil
	}
	outcome := m.branch.Outcomes[cursor]
	holdSelection(m)
	m.showDetail = true
	m.detailHash = outcome.Hash
	m.detailOutcome = outcome
	m.detailShowHelp = false
	m.detailButtons.Blur()
	m.detailButtons.SetHoveredID("")
	m.detailGen++
	m.pendingG = false
	m.resizeDetailViewport()
	if isRunningOutcome(outcome) {
		m.detailLive = true
		m.detailFollow = true
		m.detailLoading = false
		m.detailLiveLog = validator.LiveLog{}
		m.detailViewport.SetContent(formatLiveLog(outcome, validator.LiveLog{}, m.theme))
		m.detailViewport.GotoBottom()
		return *m, fetchLiveLogCmd(m.repo, m.detailHash, m.detailGen)
	}
	m.detailLive = false
	m.detailFollow = false
	m.detailLoading = true
	m.detailViewport.SetContent("Loading feedback…")
	m.detailViewport.GotoTop()
	return *m, fetchFeedbackCmd(m.repo, m.detailHash)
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

func retryFailed(m *model) (tea.Model, tea.Cmd) {
	var targets []retryTarget
	for _, outcome := range m.branch.Outcomes {
		if _, ok := outcome.State.(validator.StateFailed); !ok {
			continue
		}
		targets = append(targets, retryTargetFor(m, outcome.Hash))
	}
	return scheduleRetryTargets(m, targets)
}

func retryAll(m *model) (tea.Model, tea.Cmd) {
	targets := make([]retryTarget, 0, len(m.branch.Outcomes))
	for _, outcome := range m.branch.Outcomes {
		targets = append(targets, retryTargetFor(m, outcome.Hash))
	}
	return scheduleRetryTargets(m, targets)
}

func retryTargetFor(m *model, hash string) retryTarget {
	stack, hasStack := stackForHash(m.branch.Snapshot.Stacks, hash)
	return retryTarget{hash: hash, stack: stack, hasStack: hasStack}
}

func scheduleRetryTargets(m *model, targets []retryTarget) (tea.Model, tea.Cmd) {
	if m.repo == "" {
		return *m, nil
	}
	if len(targets) == 0 {
		return *m, nil
	}
	m.refreshGen++
	repo := m.repo
	return *m, func() tea.Msg {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		results := make([]retryMsg, 0, len(targets))
		for _, target := range targets {
			results = append(results, resetStackMsg(ctx, repo, target.hash, target.stack, target.hasStack))
		}
		return retryBatchMsg{results: results}
	}
}

func detailRetryOrAll(m *model, msg tea.KeyPressMsg) (tea.Model, tea.Cmd) {
	if key.Matches(msg, m.keys.RetryAll) {
		return retryAll(m)
	}
	return retryDetail(m)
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
	if _, ok := outcome.State.(validator.StateRunning); ok {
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

func skipSelected(m *model) (tea.Model, tea.Cmd) {
	cursor := m.table.Cursor()
	if !isCursorValid(cursor, len(m.branch.Outcomes)) {
		return *m, nil
	}
	return skipOutcome(m, m.branch.Outcomes[cursor].Hash)
}

func skipOutcome(m *model, hash string) (tea.Model, tea.Cmd) {
	if m.repo == "" {
		return *m, nil
	}
	stack, ok := stackForHash(m.branch.Snapshot.Stacks, hash)
	if !ok {
		return *m, nil
	}
	repo := m.repo
	return *m, func() tea.Msg {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		if err := validator.SkipStackValidation(ctx, repo, stack); err != nil {
			return skipMsg{hash: hash, err: err}
		}
		return skipMsg{hash: hash, status: fetchStatusMsg(ctx, repo)}
	}
}

func updateMergedFetchMsg(m *model, msg mergedFetchMsg) (tea.Model, tea.Cmd) {
	if msg.err != nil {
		m.mergeErr = fmt.Errorf("fetch after the merge of #%d: %w", msg.number, msg.err)
		m.mergeNote = ""
		m.resizeTableHeight()
		return *m, nil
	}
	return *m, tea.ExecProcess(pullrequest.RebaseCmd(m.repo), func(err error) tea.Msg {
		return mergedRebaseMsg{number: msg.number, err: err}
	})
}

func updateMergedRebaseMsg(m *model, msg mergedRebaseMsg) (tea.Model, tea.Cmd) {
	m.mergeNote = ""
	m.refreshGen++
	if msg.err != nil {
		m.mergeErr = fmt.Errorf("rebase after the merge of #%d: %w", msg.number, msg.err)
		m.resizeTableHeight()
		return *m, m.refreshCmd()
	}
	m.mergeErr = nil
	return *m, m.refreshCmd()
}

// mergePullRequest merges the pull request when GitHub reports it ready.
func mergePullRequest(m *model) (tea.Model, tea.Cmd) {
	if m.repo == "" {
		return *m, nil
	}
	if !m.pullRequest.Ready() {
		return *m, nil
	}
	repo := m.repo
	number := m.pullRequest.Number
	m.mergeErr = nil
	return *m, func() tea.Msg {
		ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
		defer cancel()
		return mergeMsg{number: number, err: pullrequest.Merge(ctx, repo, number)}
	}
}

func updateMergeMsg(m *model, msg mergeMsg) (tea.Model, tea.Cmd) {
	if msg.err != nil {
		m.mergeErr = fmt.Errorf("pull request #%d: %w", msg.number, msg.err)
		m.resizeTableHeight()
		return *m, nil
	}
	m.mergeErr = nil
	m.mergeNote = fmt.Sprintf("PR #%d merge requested", msg.number)
	m.refreshGen++
	return *m, m.refreshCmd()
}

const squashRefreshTimeout = 30 * time.Second

func squashFixups(m *model) (tea.Model, tea.Cmd) {
	if m.repo == "" {
		return *m, nil
	}
	if !canSquashFixups(m.branch, m.daemon) {
		return *m, nil
	}
	m.squashErr = nil
	repo := m.repo
	cmd := exec.Command("git", "rebase", "--interactive", "--fork-point", "--autostash", "--autosquash")
	cmd.Dir = repo
	cmd.Env = append(os.Environ(), "GIT_EDITOR=/usr/bin/true")
	return *m, tea.ExecProcess(cmd, func(err error) tea.Msg {
		ctx, cancel := context.WithTimeout(context.Background(), squashRefreshTimeout)
		defer cancel()
		return squashMsg{status: fetchStatusMsg(ctx, repo), err: err}
	})
}

func canSquashFixups(branch validator.BranchResult, daemonState daemon.State) bool {
	if daemonState.Rebasing {
		return false
	}
	if len(branch.Outcomes) == 0 {
		return false
	}
	if !hasFixups(branch.Snapshot.Stacks) {
		return false
	}
	for _, outcome := range branch.Outcomes {
		switch outcome.State.(type) {
		case validator.StatePassed, validator.StateSkipped:
		case validator.StateFailed, validator.StateRunning, validator.StatePending, validator.StateRetry, validator.StateError, nil:
			return false
		}
	}
	return true
}

func hasFailedOutcome(outcomes []validator.BranchOutcome) bool {
	return slices.ContainsFunc(outcomes, isFailedOutcome)
}

func isFailedOutcome(outcome validator.BranchOutcome) bool {
	_, failed := outcome.State.(validator.StateFailed)
	return failed
}

func hasFixups(stacks []commitstack.Stack) bool {
	return slices.ContainsFunc(stacks, func(stack commitstack.Stack) bool {
		return len(stack.Commits) > 1
	})
}

func shouldClearTransientErrors(prevBranch validator.BranchResult, prevDaemon daemon.State, nextBranch validator.BranchResult, nextDaemon daemon.State) bool {
	if prevBranch.Snapshot.Head != nextBranch.Snapshot.Head {
		return true
	}
	if !prevDaemon.Rebasing {
		return false
	}
	return !nextDaemon.Rebasing
}

func isDetailHashNonEmpty(m *model) bool {
	if m == nil {
		return false
	}
	return m.detailHash != ""
}

func isShowingDetail(m *model) bool {
	return m.showDetail && isDetailHashNonEmpty(m)
}

func isCursorValid(cursor, length int) bool {
	if cursor < 0 {
		return false
	}
	return cursor < length
}

package status

import (
	"math"
	"slices"
	"strings"

	"charm.land/bubbles/v2/help"
	"charm.land/bubbles/v2/key"
	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"

	"github.com/nnutter/tillit/internal/ui"
	"github.com/nnutter/tillit/internal/xdesignet"
)

const (
	btnDetail      = "detail"
	btnRetry       = "retry"
	btnRetryFailed = "retry_failed"
	btnSkip        = "skip"
	btnSquash      = "squash"
	btnView        = "view"
	btnHashes      = "hashes"
	btnRefresh     = "refresh"
	btnClose       = "close"
)

func mainButtonItems(canSquash bool) []xdesignet.ButtonItem {
	items := []xdesignet.ButtonItem{
		xdesignet.Button(btnDetail, "Feedback"),
		xdesignet.Button(btnRetry, "Retry"),
		xdesignet.Button(btnSkip, "Skip"),
		xdesignet.ButtonSeparator(),
		xdesignet.Button(btnRetryFailed, "Retry Failed"),
	}
	if canSquash {
		items = append(items, xdesignet.Button(btnSquash, "Squash"))
	}
	return append(items,
		xdesignet.Button(btnView, "View"),
		xdesignet.Button(btnHashes, "Hashes"),
	)
}

func mainButtonOrigin(m *model) (int, int) {
	var prefix strings.Builder
	m.writeStatus(&prefix)
	text := prefix.String()
	if m.compact {
		wrapped := lipgloss.NewStyle().MaxWidth(m.tableWidth()).Render(text)
		return 0, strings.Count(wrapped, "\n")
	}
	var originX int
	if m.theme.ColorEnabled {
		originX = m.theme.Document.GetPaddingLeft()
	}
	return originX, strings.Count(text, "\n")
}

func mainButtonHitID(m *model, x, y int) string {
	originX, originY := mainButtonOrigin(m)
	_, comp := m.mainButtons.Layout(m.tableWidth(), originX, originY)
	return xdesignet.HitButtonID(comp, x, y)
}

func activateMainButton(m *model, id string) (tea.Model, tea.Cmd) {
	switch id {
	case btnDetail:
		return openDetail(m)
	case btnRetry:
		return retrySelected(m)
	case btnRetryFailed:
		return retryFailed(m)
	case btnSkip:
		return skipSelected(m)
	case btnSquash:
		return squashFixups(m)
	}
	return activateMainChromeButton(m, id)
}

func activateMainChromeButton(m *model, id string) (tea.Model, tea.Cmd) {
	switch id {
	case btnView:
		return toggleMainView(m)
	case btnHashes:
		m.toggleHashesButton()
		return *m, nil
	}
	return *m, nil
}

func toggleMainView(m *model) (tea.Model, tea.Cmd) {
	m.setCompact(!m.compact)
	m.resizeStatusTable()
	return *m, nil
}

func toggleMainHelp(m *model) (tea.Model, tea.Cmd) {
	m.help.ShowAll = !m.help.ShowAll
	m.resizeTableHeight()
	return *m, nil
}

func toggleDetailHelp(m *model) (tea.Model, tea.Cmd) {
	m.detailShowHelp = !m.detailShowHelp
	m.resizeDetailViewport()
	return *m, nil
}

func toggleProcessHelp(m *model) (tea.Model, tea.Cmd) {
	m.processShowHelp = !m.processShowHelp
	m.resizeProcessViewport()
	return *m, nil
}

func activateDetailButton(m *model, id string) (tea.Model, tea.Cmd) {
	switch id {
	case btnRetry:
		return retryDetail(m)
	case btnSkip:
		return skipOutcome(m, m.detailHash)
	case btnClose:
		closeDetail(m)
		return *m, nil
	}
	return *m, nil
}

func activateProcessButton(m *model, id string) (tea.Model, tea.Cmd) {
	switch id {
	case btnRefresh:
		return refreshProcesses(m)
	case btnClose:
		closeProcesses(m)
		return *m, nil
	}
	return *m, nil
}

func updateMouseMsg(m *model, msg tea.Msg) (tea.Model, tea.Cmd) {
	if m.showDetail {
		return updateDetailMouseMsg(m, msg)
	}
	if m.showProcesses {
		return updateProcessMouseMsg(m, msg)
	}
	return updateMainMouseMsg(m, msg)
}

func updateMainFocusKey(m *model, msg tea.KeyPressMsg) (tea.Model, tea.Cmd, bool) {
	if key.Matches(msg, m.keys.ForceQuit) {
		m.quitting = true
		return *m, tea.Quit, true
	}
	handled, id := handleButtonBarFocusKey(&m.mainButtons, msg)
	if !handled {
		return *m, nil, false
	}
	if id != "" {
		next, cmd := activateMainButton(m, id)
		return next, cmd, true
	}
	return *m, nil, true
}

func updateDetailFocusKey(m *model, msg tea.KeyPressMsg) (tea.Model, tea.Cmd, bool) {
	if key.Matches(msg, m.keys.ForceQuit) {
		m.quitting = true
		return *m, tea.Quit, true
	}
	handled, id := handleButtonBarFocusKey(&m.detailButtons, msg)
	if !handled {
		return *m, nil, false
	}
	m.pendingG = false
	if id != "" {
		next, cmd := activateDetailButton(m, id)
		return next, cmd, true
	}
	return *m, nil, true
}

func updateProcessFocusKey(m *model, msg tea.KeyPressMsg) (tea.Model, tea.Cmd, bool) {
	if key.Matches(msg, m.keys.ForceQuit) {
		m.quitting = true
		return *m, tea.Quit, true
	}
	handled, id := handleButtonBarFocusKey(&m.processButtons, msg)
	if !handled {
		return *m, nil, false
	}
	m.pendingG = false
	if id != "" {
		next, cmd := activateProcessButton(m, id)
		return next, cmd, true
	}
	return *m, nil, true
}

func updateMainMouseMsg(m *model, msg tea.Msg) (tea.Model, tea.Cmd) {
	switch msg := msg.(type) {
	case tea.MouseMotionMsg:
		m.mainButtons.SetHoveredID(mainButtonHitID(m, msg.X, msg.Y))
		return *m, nil
	case tea.MouseClickMsg:
		if msg.Button != tea.MouseLeft {
			return *m, nil
		}
		if id := mainButtonHitID(m, msg.X, msg.Y); id != "" {
			return activateMainButton(m, id)
		}
	}
	return *m, nil
}

func updateDetailMouseMsg(m *model, msg tea.Msg) (tea.Model, tea.Cmd) {
	switch msg := msg.(type) {
	case tea.MouseMotionMsg:
		m.detailButtons.SetHoveredID(detailButtonHitID(m, msg.X, msg.Y))
		return *m, nil
	case tea.MouseClickMsg:
		if msg.Button != tea.MouseLeft {
			return *m, nil
		}
		if id := detailButtonHitID(m, msg.X, msg.Y); id != "" {
			return activateDetailButton(m, id)
		}
	}
	return *m, nil
}

func updateProcessMouseMsg(m *model, msg tea.Msg) (tea.Model, tea.Cmd) {
	switch msg := msg.(type) {
	case tea.MouseMotionMsg:
		m.processButtons.SetHoveredID(processButtonHitID(m, msg.X, msg.Y))
		return *m, nil
	case tea.MouseClickMsg:
		if msg.Button != tea.MouseLeft {
			return *m, nil
		}
		if id := processButtonHitID(m, msg.X, msg.Y); id != "" {
			return activateProcessButton(m, id)
		}
	}
	return *m, nil
}

func handleButtonBarFocusKey(bar *xdesignet.ButtonBar, msg tea.KeyPressMsg) (handled bool, activateID string) {
	switch msg.String() {
	case "tab":
		bar.FocusNext()
		return true, ""
	case "shift+tab":
		bar.FocusPrev()
		return true, ""
	}
	if !bar.Focused() {
		return false, ""
	}
	switch msg.String() {
	case "left":
		bar.MoveLeft()
		return true, ""
	case "right":
		bar.MoveRight()
		return true, ""
	case "esc":
		bar.Blur()
		return true, ""
	case "enter", "space", " ":
		return true, bar.FocusedID()
	}
	return false, ""
}

func renderOverlayFooter(bar xdesignet.ButtonBar, h help.Model, km overlayHelpKeyMap, showHelp, compact bool, width int) string {
	renderedBar := bar.Render(width)
	if !showHelp {
		return renderedBar
	}
	h.SetWidth(width)
	cols := km.FullHelp()
	if compact {
		cols = [][]key.Binding{slices.Concat(cols...)}
	}
	return renderedBar + "\n" + h.FullHelpView(cols)
}

func renderOverlayBox(title, viewportView, footer string, theme ui.Theme, width int, compact bool) (string, int) {
	titleStyle := theme.DetailTitle
	if compact {
		titleStyle = titleStyle.MaxWidth(width)
	}
	prefix := titleStyle.Render(title) + "\n" + viewportView + "\n"
	barRelY := strings.Count(prefix, "\n")
	body := prefix + footer
	if theme.ColorEnabled {
		body = theme.DetailBorder.Render(body)
	}
	return body, barRelY
}

func overlayButtonHitID(m *model, bar xdesignet.ButtonBar, body string, barRelY, x, y int) string {
	containerW := m.overlayContainerWidth()
	topFrame, leftFrame := overlayFrameOrigin(m.theme)

	originY := topFrame + barRelY
	rowOriginX := func(int) int { return leftFrame }

	if shouldOverlay(containerW, m.height) {
		originY += centeredOffset(m.height, lipgloss.Height(body))
		bodyW := lipgloss.Width(body)
		if m.theme.ColorEnabled {
			left := centeredOffset(containerW, bodyW) + leftFrame
			rowOriginX = func(int) int { return left }
		} else if containerW > bodyW {
			rowOriginX = func(lineWidth int) int {
				return centeredOffset(containerW, lineWidth)
			}
		}
	}

	_, comp := bar.LayoutAligned(m.detailWidth(), originY, rowOriginX)
	return xdesignet.HitButtonID(comp, x, y)
}

func overlayFrameOrigin(theme ui.Theme) (int, int) {
	if !theme.ColorEnabled {
		return 0, 0
	}
	top := theme.DetailBorder.GetBorderTopSize() + theme.DetailBorder.GetPaddingTop()
	left := theme.DetailBorder.GetBorderLeftSize() + theme.DetailBorder.GetPaddingLeft()
	return top, left
}

func centeredOffset(container, inner int) int {
	gap := container - inner
	if gap <= 0 {
		return 0
	}
	return gap - int(math.Round(float64(gap)*0.5))
}

func detailButtonHitID(m *model, x, y int) string {
	body, barRelY := m.renderDetailBox()
	return overlayButtonHitID(m, m.detailButtons, body, barRelY, x, y)
}

func processButtonHitID(m *model, x, y int) string {
	body, barRelY := m.renderProcessBox()
	return overlayButtonHitID(m, m.processButtons, body, barRelY, x, y)
}

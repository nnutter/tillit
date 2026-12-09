package status

import (
	"strings"

	"charm.land/bubbles/v2/key"
	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"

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

func updateMouseMsg(m *model, msg tea.Msg) (tea.Model, tea.Cmd) {
	if m.showDetail {
		return *m, nil
	}
	if m.showProcesses {
		return *m, nil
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

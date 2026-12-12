package status

import (
	"time"

	tea "charm.land/bubbletea/v2"
)

// exitConfirmWindow is how long after a first exit key press a second
// press quits. A stray ctrl+c or ctrl+d must not end a session that is
// showing validation progress, so the first press only asks for a
// second one.
const exitConfirmWindow = 3 * time.Second

// exitConfirmExpiredMsg clears an exit confirmation whose window elapsed
// without a second press.
type exitConfirmExpiredMsg struct {
	gen uint64
}

// confirmExit quits on the second exit key press inside exitConfirmWindow
// and shows a hint on the first. A held key repeats without confirming.
func confirmExit(m *model, msg tea.KeyPressMsg) (tea.Model, tea.Cmd) {
	if msg.IsRepeat {
		return *m, nil
	}
	if time.Since(m.exitPressedAt) < exitConfirmWindow {
		m.quitting = true
		m.exitKey = ""
		m.exitPressedAt = time.Time{}
		return *m, tea.Quit
	}
	m.exitKey = msg.String()
	m.exitPressedAt = time.Now()
	m.exitPressGen++
	m.resizeTableHeight()
	gen := m.exitPressGen
	return *m, tea.Tick(exitConfirmWindow, func(time.Time) tea.Msg {
		return exitConfirmExpiredMsg{gen: gen}
	})
}

// updateExitConfirmExpired hides the hint unless a newer press replaced
// the confirmation that scheduled it.
func updateExitConfirmExpired(m *model, msg exitConfirmExpiredMsg) (tea.Model, tea.Cmd) {
	if msg.gen != m.exitPressGen {
		return *m, nil
	}
	m.exitKey = ""
	m.exitPressedAt = time.Time{}
	m.resizeTableHeight()
	return *m, nil
}

package status

import (
	"os"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/nnutter/tillit/internal/daemon"
	"github.com/nnutter/tillit/internal/ui"
)

func newExitTestModel() model {
	branch, verification := sampleStatusData()
	return NewModelWithRepo(branch, verification, daemon.State{Running: true, PID: os.Getpid()}, ui.New(false, true), "/tmp/repo", defaultRefreshInterval)
}

func TestExitKeysQuitOnSecondPress(t *testing.T) {
	cases := []struct {
		name string
		key  tea.KeyPressMsg
	}{
		{name: "ctrl+c", key: tea.KeyPressMsg{Code: 'c', Mod: tea.ModCtrl}},
		{name: "ctrl+d", key: tea.KeyPressMsg{Code: 'd', Mod: tea.ModCtrl}},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			m := newExitTestModel()

			next, cmd := m.Update(tc.key)
			m = next.(model)
			require.NotNil(t, cmd, "the first press schedules the confirmation to expire")
			assert.False(t, m.quitting)
			assert.Contains(t, stripANSI(m.View().Content), "Press "+tc.name+" again to quit")

			next, cmd = m.Update(tc.key)
			m = next.(model)
			require.NotNil(t, cmd)
			assert.True(t, m.quitting)
			assert.NotContains(t, stripANSI(m.View().Content), "again to quit")
			assert.Equal(t, tea.QuitMsg{}, cmd())
		})
	}
}

func TestExitKeysQuitFromPopOvers(t *testing.T) {
	ctrlC := tea.KeyPressMsg{Code: 'c', Mod: tea.ModCtrl}
	cases := []struct {
		name string
		open tea.KeyPressMsg
		// ready reports whether the pop-over is showing.
		ready func(model) bool
	}{
		{
			name:  "feedback",
			open:  tea.KeyPressMsg{Code: tea.KeyEnter},
			ready: func(m model) bool { return m.showDetail },
		},
		{
			name:  "processes",
			open:  tea.KeyPressMsg{Code: 'P', Text: "P"},
			ready: func(m model) bool { return m.showProcesses },
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			m := newExitTestModel()
			next, _ := m.Update(tc.open)
			m = next.(model)
			require.True(t, tc.ready(m), "the pop-over must be open")

			next, _ = m.Update(ctrlC)
			m = next.(model)
			assert.False(t, m.quitting)
			assert.Contains(t, stripANSI(m.View().Content), "Press ctrl+c again to quit")

			next, cmd := m.Update(ctrlC)
			m = next.(model)
			assert.True(t, m.quitting)
			require.NotNil(t, cmd)
			assert.Equal(t, tea.QuitMsg{}, cmd())
		})
	}
}

func TestExitConfirmationExpiresAfterWindow(t *testing.T) {
	ctrlC := tea.KeyPressMsg{Code: 'c', Mod: tea.ModCtrl}
	m := newExitTestModel()

	// A press after the window elapses starts a new confirmation instead
	// of quitting, even before the expiry message arrives.
	next, _ := m.Update(ctrlC)
	m = next.(model)
	m.exitPressedAt = time.Now().Add(-exitConfirmWindow - time.Second)
	next, cmd := m.Update(ctrlC)
	m = next.(model)
	require.NotNil(t, cmd)
	assert.False(t, m.quitting)
	assert.Contains(t, stripANSI(m.View().Content), "Press ctrl+c again to quit")

	// The hint clears on its own once the window elapses.
	staleGen := m.exitPressGen
	next, cmd = m.Update(exitConfirmExpiredMsg{gen: staleGen})
	m = next.(model)
	assert.Nil(t, cmd)
	assert.Empty(t, m.exitKey)
	assert.NotContains(t, stripANSI(m.View().Content), "again to quit")

	// An expiry from an earlier press must not clear a newer
	// confirmation.
	next, _ = m.Update(ctrlC)
	m = next.(model)
	next, _ = m.Update(exitConfirmExpiredMsg{gen: staleGen})
	m = next.(model)
	assert.NotEmpty(t, m.exitKey)
}

func TestHeldExitKeyDoesNotConfirm(t *testing.T) {
	m := newExitTestModel()

	next, cmd := m.Update(tea.KeyPressMsg{Code: 'c', Mod: tea.ModCtrl, IsRepeat: true})
	m = next.(model)
	assert.Nil(t, cmd)
	assert.False(t, m.quitting)
	assert.Empty(t, m.exitKey)
}

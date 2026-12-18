package status

import (
	"errors"
	"os"
	"os/exec"
	"strconv"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/nnutter/tillit/internal/daemon"
	"github.com/nnutter/tillit/internal/ui"
)

func TestPstreeArgs(t *testing.T) {
	for _, tc := range []struct {
		name string
		goos string
		want []string
	}{
		{
			name: "linux keeps psmisc hide-threads flag",
			goos: "linux",
			want: []string{"-p", "4242", "-T"},
		},
		{
			name: "darwin omits hide-threads flag and widens output",
			goos: "darwin",
			want: []string{"-p", "4242", "-w"},
		},
		{
			name: "freebsd matches darwin",
			goos: "freebsd",
			want: []string{"-p", "4242", "-w"},
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			assert.Equal(t, tc.want, pstreeArgs(tc.goos, 4242))
			if tc.goos != "linux" {
				// Only the psmisc pstree on Linux knows -T; others reject it.
				assert.NotContains(t, pstreeArgs(tc.goos, 4242), "-T")
			}
		})
	}
}

func TestFetchProcessTree(t *testing.T) {
	if _, err := exec.LookPath("pstree"); err != nil {
		t.Skip("pstree not installed")
	}
	pid := os.Getpid()
	out, err := fetchProcessTree(t.Context(), pid)
	require.NoError(t, err)
	assert.Contains(t, out, strconv.Itoa(pid))
}

func TestFormatProcessTree(t *testing.T) {
	assert.Equal(t, "Tillit daemon is not running.", formatProcessTree(0, "", nil))
	assert.Equal(t, "Error loading process tree: boom", formatProcessTree(123, "", errors.New("boom")))
	assert.Equal(t, "No process found for pid 123.", formatProcessTree(123, "", nil))
	assert.Equal(t, "tillit(123)───go(456)", formatProcessTree(123, "tillit(123)───go(456)", nil))
}

func TestProcessTreeKeymapAndOverlay(t *testing.T) {
	branch, verification := sampleStatusData()

	stopped := NewModelWithRepo(branch, verification, daemon.State{}, ui.New(false, false), "/tmp/repo", time.Hour)
	assert.False(t, stopped.keys.Processes.Enabled())
	next, cmd := stopped.Update(tea.KeyPressMsg{Code: 'P', Text: "P"})
	assert.False(t, next.(model).showProcesses)
	assert.Nil(t, cmd)

	m := NewModelWithRepo(branch, verification, daemon.State{Running: true, PID: 4242}, ui.New(false, false), "/tmp/repo", time.Hour)
	assert.True(t, m.keys.Processes.Enabled())
	sized, _ := m.Update(tea.WindowSizeMsg{Width: 100, Height: 30})
	m = sized.(model)

	// Open with P.
	opened, cmd := m.Update(tea.KeyPressMsg{Code: 'P', Text: "P"})
	m = opened.(model)
	require.True(t, m.showProcesses)
	require.Equal(t, 4242, m.processPID)
	require.NotNil(t, cmd)
	assert.Contains(t, m.View().Content, "Processes — pid 4242  (loading…)")

	// Stale generation message is ignored.
	ignored, cmd := m.Update(processTreeMsg{gen: m.processGen - 1, pid: 4242, output: "stale"})
	assert.Nil(t, cmd)
	assert.NotContains(t, ignored.(model).View().Content, "stale")

	// Matching generation populates viewport and schedules periodic refresh.
	loaded, cmd := m.Update(processTreeMsg{gen: m.processGen, pid: 4242, output: "tillit(4242)───go(9999)"})
	m = loaded.(model)
	require.NotNil(t, cmd)
	view := m.View().Content
	assert.Contains(t, view, "Processes — pid 4242")
	assert.NotContains(t, view, "(loading…)")
	assert.Contains(t, view, "tillit(4242)───go(9999)")
	assert.Contains(t, view, "[Refresh]")
	assert.Contains(t, view, "[Close]")
	assert.NotContains(t, view, "[?]")
	assert.NotContains(t, view, "r refresh")

	// Manual refresh with r increments generation and returns a fetch command.
	prevGen := m.processGen
	refreshed, cmd := m.Update(tea.KeyPressMsg{Code: 'r', Text: "r"})
	m = refreshed.(model)
	assert.Equal(t, prevGen+1, m.processGen)
	assert.True(t, m.processLoading)
	assert.NotNil(t, cmd)

	// Daemon stopping while overlay is open updates viewport to stopped message.
	updated, _ := m.Update(refreshMsg{branch: branch, verification: verification, daemon: daemon.State{}})
	m = updated.(model)
	assert.False(t, m.keys.Processes.Enabled())
	assert.Contains(t, m.View().Content, "Tillit daemon is not running.")

	// Close with esc.
	closed, cmd := m.Update(tea.KeyPressMsg{Code: tea.KeyEscape})
	assert.False(t, closed.(model).showProcesses)
	assert.Nil(t, cmd)
}

func TestProcessTreeButtonsTabClickAndHelpToggle(t *testing.T) {
	for _, tc := range []struct {
		name         string
		colorEnabled bool
		width        int
		height       int
	}{
		{name: "full color", colorEnabled: true, width: 100, height: 26},
		{name: "full plain", colorEnabled: false, width: 100, height: 26},
		{name: "compact color", colorEnabled: true, width: 42, height: 34},
	} {
		t.Run(tc.name, func(t *testing.T) {
			branch, verification := sampleStatusData()
			m := NewModelWithRepo(branch, verification, daemon.State{Running: true, PID: 4242}, ui.New(tc.colorEnabled, true), "/tmp/repo", time.Hour)
			sized, _ := m.Update(tea.WindowSizeMsg{Width: tc.width, Height: tc.height})
			m = sized.(model)

			opened, _ := m.Update(tea.KeyPressMsg{Code: 'P', Text: "P"})
			m = opened.(model)
			require.True(t, m.showProcesses)
			assert.NotContains(t, stripANSI(m.View().Content), "scroll up")

			// Tab to Refresh and activate with Enter.
			next, _ := m.Update(tea.KeyPressMsg{Code: tea.KeyTab})
			m = next.(model)
			assert.Equal(t, btnRefresh, m.processButtons.FocusedID())
			prevGen := m.processGen
			next, cmd := m.Update(tea.KeyPressMsg{Code: tea.KeyEnter})
			m = next.(model)
			assert.Equal(t, prevGen+1, m.processGen)
			assert.NotNil(t, cmd)

			// Press '?' to reveal process tree key maps.
			next, _ = m.Update(tea.KeyPressMsg{Code: '?', Text: "?"})
			m = next.(model)
			expanded := stripANSI(m.View().Content)
			assert.Contains(t, expanded, "scroll up")
			assert.Contains(t, expanded, "tab/shift+tab")
			assert.LessOrEqual(t, lipgloss.Height(expanded), tc.height)

			// Click 'Close' at rendered coordinates to dismiss the pop-over.
			x, y := findLastRenderedCoords(t, m.View().Content, "Close")
			next, _ = m.Update(tea.MouseClickMsg{X: x, Y: y, Button: tea.MouseLeft})
			m = next.(model)
			assert.False(t, m.showProcesses)
		})
	}
}

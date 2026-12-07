package status

import (
	"errors"
	"os"
	"os/exec"
	"strconv"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/nnutter/tillit/internal/daemon"
	"github.com/nnutter/tillit/internal/ui"
)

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
	assert.Contains(t, view, "r refresh")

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

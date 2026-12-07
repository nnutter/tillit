package status

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os/exec"
	"strconv"
	"strings"
	"time"

	"charm.land/bubbles/v2/key"
	tea "charm.land/bubbletea/v2"
)

const (
	processTreeRefreshInterval = 500 * time.Millisecond
	processTreeTimeout         = 5 * time.Second
)

type processTreeMsg struct {
	gen    uint64
	pid    int
	output string
	err    error
}

func fetchProcessTree(ctx context.Context, pid int) (string, error) {
	if pid <= 0 {
		return "", errors.New("daemon PID is unavailable")
	}
	// #nosec G204 -- pid is a validated positive integer converted with strconv.Itoa.
	cmd := exec.CommandContext(ctx, "pstree", "-p", strconv.Itoa(pid), "-T")
	var stdout, stderr bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr
	err := cmd.Run()
	if err != nil {
		if errors.Is(err, exec.ErrNotFound) {
			return "", errors.New("pstree is not installed or not in PATH")
		}
		if detail := strings.TrimSpace(stderr.String()); detail != "" {
			return "", fmt.Errorf("pstree: %s: %w", detail, err)
		}
		return "", fmt.Errorf("pstree: %w", err)
	}
	return strings.TrimRight(stdout.String(), "\n"), nil
}

func fetchProcessTreeCmd(pid int, gen uint64) tea.Cmd {
	return func() tea.Msg {
		ctx, cancel := context.WithTimeout(context.Background(), processTreeTimeout)
		defer cancel()
		out, err := fetchProcessTree(ctx, pid)
		return processTreeMsg{gen: gen, pid: pid, output: out, err: err}
	}
}

func processTreeTickCmd(pid int, gen uint64) tea.Cmd {
	return tea.Tick(processTreeRefreshInterval, func(_ time.Time) tea.Msg {
		ctx, cancel := context.WithTimeout(context.Background(), processTreeTimeout)
		defer cancel()
		out, err := fetchProcessTree(ctx, pid)
		return processTreeMsg{gen: gen, pid: pid, output: out, err: err}
	})
}

func formatProcessTree(pid int, output string, err error) string {
	if pid <= 0 {
		return "Tillit daemon is not running."
	}
	if err != nil {
		return fmt.Sprintf("Error loading process tree: %v", err)
	}
	if strings.TrimSpace(output) == "" {
		return fmt.Sprintf("No process found for pid %d.", pid)
	}
	return output
}

func processTreeFooter(colorEnabled bool) string {
	sep := "  "
	footer := "gg top  G/end bottom  ^b/^f page  up/down scroll  esc to close"
	if colorEnabled {
		sep = "  •  "
		footer = "gg top  •  G/end bottom  •  ^b/^f page  •  ↑/↓ scroll  •  esc to close"
	}
	return "r refresh" + sep + footer
}

func openProcesses(m *model) (tea.Model, tea.Cmd) {
	pid := runningDaemonPID(m.daemon)
	if pid <= 0 {
		return *m, nil
	}
	m.showProcesses = true
	m.processPID = pid
	m.processGen++
	m.processLoading = true
	m.pendingG = false
	if m.width > 0 {
		m.processViewport.SetWidth(m.detailWidth())
		m.processViewport.SetHeight(max(8, m.height-8))
	}
	m.processViewport.SetContent("Loading process tree…")
	m.processViewport.GotoTop()
	return *m, fetchProcessTreeCmd(pid, m.processGen)
}

func closeProcesses(m *model) {
	m.showProcesses = false
	m.processPID = 0
	m.processLoading = false
	m.processGen++
	m.pendingG = false
}

func syncProcessesOnRefresh(m *model) tea.Cmd {
	pid := runningDaemonPID(m.daemon)
	if pid == m.processPID {
		return nil
	}
	m.processPID = pid
	m.processGen++
	if pid <= 0 {
		m.processLoading = false
		m.processViewport.SetContent(formatProcessTree(0, "", nil))
		m.processViewport.GotoTop()
		return nil
	}
	m.processLoading = true
	m.processViewport.SetContent("Loading process tree…")
	m.processViewport.GotoTop()
	return fetchProcessTreeCmd(pid, m.processGen)
}

func updateProcessTreeMsg(m *model, msg processTreeMsg) (tea.Model, tea.Cmd) {
	if !isActiveProcessTree(m, msg.gen, msg.pid) {
		return *m, nil
	}
	wasLoading := m.processLoading
	m.processLoading = false
	yOffset := m.processViewport.YOffset()
	m.processViewport.SetContent(formatProcessTree(msg.pid, msg.output, msg.err))
	if wasLoading {
		m.processViewport.GotoTop()
	} else {
		m.processViewport.SetYOffset(yOffset)
	}
	return *m, processTreeTickCmd(msg.pid, m.processGen)
}

func isActiveProcessTree(m *model, gen uint64, pid int) bool {
	if !m.showProcesses {
		return false
	}
	if m.processGen != gen {
		return false
	}
	return m.processPID == pid
}

func updateProcessKey(m *model, msg tea.KeyPressMsg) (tea.Model, tea.Cmd) {
	switch {
	case key.Matches(msg, m.keys.ForceQuit):
		m.quitting = true
		return *m, tea.Quit
	case key.Matches(msg, m.keys.Quit), key.Matches(msg, m.keys.Processes):
		closeProcesses(m)
		return *m, nil
	case key.Matches(msg, m.keys.Retry):
		if m.processPID <= 0 {
			return *m, nil
		}
		m.processGen++
		m.processLoading = true
		return *m, fetchProcessTreeCmd(m.processPID, m.processGen)
	}
	if msg.String() == "g" {
		if m.pendingG {
			m.pendingG = false
			m.processViewport.GotoTop()
			return *m, nil
		}
		m.pendingG = true
		return *m, nil
	}
	if key.Matches(msg, m.keys.Bottom) {
		m.pendingG = false
		m.processViewport.GotoBottom()
		return *m, nil
	}
	m.pendingG = false
	var cmd tea.Cmd
	m.processViewport, cmd = m.processViewport.Update(msg)
	return *m, cmd
}

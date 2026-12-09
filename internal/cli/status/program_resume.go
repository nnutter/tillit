package status

import (
	"path/filepath"
	"time"

	tea "charm.land/bubbletea/v2"
)

const defaultRefreshInterval = 250 * time.Millisecond

func buildProgramResume(repo string, interactive bool, interval time.Duration, noStart, eager bool) *tea.ProgramResume {
	args := []string{"tillit"}
	if interactive {
		args = append(args, "--interactive")
	}
	if isCustomInterval(interval) {
		args = append(args, "--interval", interval.String())
	}
	if noStart {
		args = append(args, "--no-start")
	}
	if eager {
		args = append(args, "--eager")
	}
	var dir string
	if repo != "" {
		if abs, err := filepath.Abs(repo); err == nil {
			dir = abs
		}
	}
	return &tea.ProgramResume{
		Args: args,
		Dir:  dir,
	}
}

func isCustomInterval(interval time.Duration) bool {
	if interval <= 0 {
		return false
	}
	return interval != defaultRefreshInterval
}

// Package subprocess starts cancellable commands in their own process groups.
package subprocess

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"sync/atomic"
	"syscall"
	"time"
)

const defaultGracePeriod = 2 * time.Second

var supervised atomic.Bool

// UseInheritedProcessGroup delegates process-group shutdown to a supervisor.
func UseInheritedProcessGroup() {
	supervised.Store(true)
}

// CommandContext stops the command and its process group when ctx is canceled.
// It sends SIGINT, then SIGTERM, and escalates to SIGKILL after the grace period.
func CommandContext(ctx context.Context, name string, args ...string) *exec.Cmd {
	return CommandContextWithGrace(ctx, defaultGracePeriod, name, args...)
}

// CommandContextWithGrace stops the command and its process group on cancellation
// using the given grace period across SIGINT and SIGTERM before SIGKILL.
func CommandContextWithGrace(ctx context.Context, grace time.Duration, name string, args ...string) *exec.Cmd {
	cmd := exec.CommandContext(ctx, name, args...)
	// The supervisor owns the worker's group and signals it as a unit.
	if supervised.Load() {
		cmd.Cancel = func() error {
			return signalTarget(cmd.Process.Pid, syscall.SIGTERM)
		}
		return cmd
	}
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	cmd.WaitDelay = grace + time.Second
	cmd.Cancel = func() error {
		return stopProcessGroup(cmd.Process.Pid, grace)
	}
	return cmd
}

func stopProcessGroup(pid int, grace time.Duration) error {
	intGrace := grace / 4
	termGrace := grace - intGrace
	for _, step := range []struct {
		sig  syscall.Signal
		wait time.Duration
	}{
		{sig: syscall.SIGINT, wait: intGrace},
		{sig: syscall.SIGTERM, wait: termGrace},
	} {
		if err := signalTarget(-pid, step.sig); err != nil {
			return err
		}
		if waitForProcessGroupExit(pid, step.wait) {
			return nil
		}
	}
	return signalTarget(-pid, syscall.SIGKILL)
}

func waitForProcessGroupExit(pid int, grace time.Duration) bool {
	if grace <= 0 {
		return !processGroupAlive(pid)
	}
	deadline := time.NewTimer(grace)
	defer deadline.Stop()
	ticker := time.NewTicker(20 * time.Millisecond)
	defer ticker.Stop()
	for {
		if !processGroupAlive(pid) {
			return true
		}
		select {
		case <-deadline.C:
			return !processGroupAlive(pid)
		case <-ticker.C:
		}
	}
}

func processGroupAlive(pid int) bool {
	err := syscall.Kill(-pid, 0)
	return !errors.Is(err, syscall.ESRCH)
}

func signalTarget(target int, sig syscall.Signal) error {
	err := syscall.Kill(target, sig)
	if errors.Is(err, syscall.ESRCH) {
		return os.ErrProcessDone
	}
	return err
}

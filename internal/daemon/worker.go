package daemon

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"syscall"

	"github.com/nnutter/tillit/internal/subprocess"
)

// Worker runs the daemon in a supervised process, reporting startup errors.
func Worker(ctx context.Context, repoPath string, ready, supervisor *os.File, opts Options) error {
	subprocess.UseInheritedProcessGroup()
	go func() {
		_, _ = io.Copy(io.Discard, supervisor)
		_ = syscall.Kill(-os.Getpid(), syscall.SIGKILL)
	}()
	signaled := false
	err := runReady(ctx, repoPath, opts, func() {
		_, _ = fmt.Fprintln(ready, "ready")
		signaled = true
	})
	if !signaled {
		if err == nil {
			err = errors.New("daemon stopped before readiness")
		}
		_, _ = fmt.Fprintln(ready, err)
	}
	_ = ready.Close()
	return err
}

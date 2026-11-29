package subprocess_test

import (
	"context"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/nnutter/tillit/internal/subprocess"
)

func TestCommandContextEscalatesSIGINTToSIGTERM(t *testing.T) {
	dir := t.TempDir()
	ready := filepath.Join(dir, "ready")
	trapped := filepath.Join(dir, "trapped")

	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()

	cmd := subprocess.CommandContextWithGrace(ctx, 200*time.Millisecond, "sh", "-c",
		`trap '' INT; trap 'touch "$2"; exit 0' TERM; touch "$1"; while true; do sleep 0.05; done`,
		"sh", ready, trapped,
	)
	done := make(chan error, 1)
	go func() { done <- cmd.Run() }()

	require.Eventually(t, func() bool {
		_, err := os.Stat(ready)
		return err == nil
	}, 5*time.Second, 10*time.Millisecond)

	cancel()

	select {
	case err := <-done:
		require.ErrorIs(t, err, context.Canceled)
	case <-time.After(5 * time.Second):
		require.FailNow(t, "command did not exit after SIGTERM")
	}
	require.FileExists(t, trapped)
}

func TestCommandContextEscalatesToSIGKILLForStubbornDescendants(t *testing.T) {
	dir := t.TempDir()
	ready := filepath.Join(dir, "ready")
	descendantOut := filepath.Join(dir, "descendant")

	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()

	cmd := subprocess.CommandContextWithGrace(ctx, 150*time.Millisecond, "sh", "-c",
		`trap '' INT TERM; (trap '' INT TERM; sleep 1; touch "$2") & touch "$1"; wait`,
		"sh", ready, descendantOut,
	)
	done := make(chan error, 1)
	go func() { done <- cmd.Run() }()

	require.Eventually(t, func() bool {
		_, err := os.Stat(ready)
		return err == nil
	}, 5*time.Second, 10*time.Millisecond)

	cancel()

	select {
	case err := <-done:
		require.Error(t, err)
	case <-time.After(5 * time.Second):
		require.FailNow(t, "command did not stop after SIGKILL escalation")
	}

	time.Sleep(1200 * time.Millisecond)
	require.NoFileExists(t, descendantOut)
}

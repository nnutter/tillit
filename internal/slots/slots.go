// Package slots coordinates concurrent validation commands for one user.
package slots

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"syscall"
	"time"
)

const waitInterval = 50 * time.Millisecond

// Lease holds one validation slot until released.
type Lease struct {
	file *os.File
}

// Release releases the slot. Calling Release more than once is safe.
func (l *Lease) Release() {
	if l == nil {
		return
	}
	if l.file == nil {
		return
	}
	_ = syscall.Flock(int(l.file.Fd()), syscall.LOCK_UN)
	_ = l.file.Close()
	l.file = nil
}

// Acquire waits until one of count validation slots is free and locks it.
func Acquire(ctx context.Context, count int) (*Lease, error) {
	if count < 1 {
		return nil, fmt.Errorf("validation slot count must be at least 1, got %d", count)
	}
	dir, err := prepareSlotDir()
	if err != nil {
		return nil, err
	}
	ticker := time.NewTicker(waitInterval)
	defer ticker.Stop()
	for {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		lease, err := acquireAvailable(dir, count)
		if err != nil {
			return nil, err
		}
		if lease != nil {
			return lease, nil
		}
		if !waitForTick(ctx, ticker) {
			return nil, ctx.Err()
		}
	}
}

func prepareSlotDir() (string, error) {
	dir, err := slotDir()
	if err != nil {
		return "", err
	}
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return "", fmt.Errorf("create validation slot directory: %w", err)
	}
	return dir, nil
}

func acquireAvailable(dir string, count int) (*Lease, error) {
	for i := range count {
		lease, ok, err := tryAcquire(dir, i)
		if err != nil {
			return nil, err
		}
		if ok {
			return lease, nil
		}
	}
	return nil, nil
}

func waitForTick(ctx context.Context, ticker *time.Ticker) bool {
	select {
	case <-ctx.Done():
		return false
	case <-ticker.C:
		return true
	}
}

func tryAcquire(dir string, index int) (*Lease, bool, error) {
	path := filepath.Join(dir, fmt.Sprintf("slot-%d", index))
	file, err := os.OpenFile(path, os.O_CREATE|os.O_RDWR, 0o600)
	if err != nil {
		return nil, false, fmt.Errorf("open validation slot %d: %w", index, err)
	}
	err = syscall.Flock(int(file.Fd()), syscall.LOCK_EX|syscall.LOCK_NB)
	if err == nil {
		return &Lease{file: file}, true, nil
	}
	_ = file.Close()
	if errors.Is(err, syscall.EWOULDBLOCK) || errors.Is(err, syscall.EAGAIN) {
		return nil, false, nil
	}
	return nil, false, fmt.Errorf("lock validation slot %d: %w", index, err)
}

func slotDir() (string, error) {
	home, err := os.UserHomeDir()
	if err != nil {
		return "", fmt.Errorf("locate user home for validation slots: %w", err)
	}
	if runtime.GOOS == "darwin" {
		return filepath.Join(home, "Library", "Caches", "tillit", "slots"), nil
	}
	return filepath.Join(home, ".cache", "tillit", "slots"), nil
}

package validator

import (
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"sync"

	"github.com/nnutter/tillit/internal/repository"
)

// LiveLog holds the streamed output of an in-progress validation run.
type LiveLog struct {
	Output    string
	Truncated bool
	Active    bool
}

// ReadLiveLog reads the streamed output for a currently running commit validation.
// When no live log exists for hash, Active is false and err is nil.
func ReadLiveLog(repoPath, hash string) (LiveLog, error) {
	if !isLiveLogHash(hash) {
		return LiveLog{}, nil
	}
	repo, gitDir, err := repository.Open(repoPath)
	if err != nil {
		return LiveLog{}, err
	}
	defer func() { _ = repo.Close() }()
	return readLiveLogAt(gitDir, hash)
}

func readLiveLogAt(gitDir, hash string) (LiveLog, error) {
	path := liveLogPath(gitDir, hash)
	file, err := os.Open(path) //nolint:gosec // path is validated to gitDir/tillit/live/<hex>.log
	if errors.Is(err, os.ErrNotExist) {
		return LiveLog{}, nil
	}
	if err != nil {
		return LiveLog{}, fmt.Errorf("open live validation log: %w", err)
	}
	defer func() { _ = file.Close() }()

	data, err := io.ReadAll(io.LimitReader(file, outputLimit+1))
	if err != nil {
		return LiveLog{}, fmt.Errorf("read live validation log: %w", err)
	}
	truncated := len(data) > outputLimit
	if truncated {
		data = data[:outputLimit]
	}
	return LiveLog{
		Output:    strings.ToValidUTF8(string(data), "\uFFFD"),
		Truncated: truncated,
		Active:    true,
	}, nil
}

func liveLogPath(gitDir, hash string) string {
	return filepath.Join(gitDir, "tillit", "live", hash+".log")
}

//constable:pure
func isLiveLogHash(hash string) bool {
	if hash == "" {
		return false
	}
	for i := range len(hash) {
		if !isHexChar(hash[i]) {
			return false
		}
	}
	return true
}

//constable:pure
func isHexChar(c byte) bool {
	return strings.IndexByte("0123456789abcdefABCDEF", c) >= 0
}

func openLiveLog(gitDir, hash string) *liveLogWriter {
	if !isLiveLogHash(hash) {
		return nil
	}
	path := liveLogPath(gitDir, hash)
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return nil
	}
	file, err := os.OpenFile(path, os.O_CREATE|os.O_TRUNC|os.O_WRONLY, 0o600) //nolint:gosec // path is validated to gitDir/tillit/live/<hex>.log
	if err != nil {
		return nil
	}
	return new(liveLogWriter{file: file, path: path})
}

type liveLogWriter struct {
	mu      sync.Mutex
	file    *os.File
	path    string
	written int
}

func (w *liveLogWriter) Close() {
	if w == nil {
		return
	}
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.file != nil {
		_ = w.file.Close()
		w.file = nil
	}
}

func (w *liveLogWriter) Remove() {
	if w == nil {
		return
	}
	w.Close()
	_ = os.Remove(w.path)
}

func (w *liveLogWriter) Write(p []byte) (int, error) {
	if w == nil {
		return len(p), nil
	}
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.file == nil {
		return len(p), nil
	}
	remaining := (outputLimit + 1) - w.written
	if remaining <= 0 {
		return len(p), nil
	}
	size := min(len(p), remaining)
	n, _ := w.file.Write(p[:size])
	w.written += n
	return len(p), nil
}

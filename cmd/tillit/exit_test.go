package main

import (
	"bytes"
	"os"
	"os/exec"
	"regexp"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/creack/pty"
	"github.com/nnutter/gittest"
	"github.com/stretchr/testify/require"
)

// The status view asks the terminal for these values before its first
// frame. A pseudo-terminal does not answer them, so the test plays the
// terminal: without the answers the view waits and can read a key press
// as part of a reply.
var (
	backgroundColorQuery  = []byte("\x1b]11;?\x07")
	backgroundColorReply  = []byte("\x1b]11;rgb:0000/0000/0000\x07")
	deviceAttributesQuery = []byte("\x1b[c")
	deviceAttributesReply = []byte("\x1b[?62;22c")
)

var ansiPattern = regexp.MustCompile(`\x1b\[[0-9;?]*[a-zA-Z]|\x1b\][^\x07]*\x07|\x1b[=>]|\r`)

func stripANSI(s string) string {
	return ansiPattern.ReplaceAllString(s, " ")
}

// ptySession runs tillit attached to a pseudo-terminal and answers the
// terminal queries that the view sends.
type ptySession struct {
	t       *testing.T
	file    *os.File
	done    chan struct{}
	waitErr error

	mu  sync.Mutex
	out bytes.Buffer
}

func startTillitPTY(t *testing.T, repo string, env []string, bin string) *ptySession {
	t.Helper()
	cmd := exec.CommandContext(t.Context(), bin, "--interactive", "--no-start")
	cmd.Dir = repo
	cmd.Env = env
	file, err := pty.StartWithSize(cmd, &pty.Winsize{Rows: 40, Cols: 120})
	require.NoError(t, err)

	s := &ptySession{t: t, file: file, done: make(chan struct{})}
	go func() {
		buf := make([]byte, 32*1024)
		for {
			n, err := file.Read(buf)
			if n > 0 {
				s.record(buf[:n])
				s.answerQueries(buf[:n])
			}
			if err != nil {
				break
			}
		}
		s.waitErr = cmd.Wait()
		close(s.done)
	}()
	t.Cleanup(func() {
		_ = file.Close()
		_ = cmd.Process.Kill()
	})
	return s
}

func (s *ptySession) answerQueries(chunk []byte) {
	var replies []byte
	if bytes.Contains(chunk, backgroundColorQuery) {
		replies = append(replies, backgroundColorReply...)
	}
	if bytes.Contains(chunk, deviceAttributesQuery) {
		replies = append(replies, deviceAttributesReply...)
	}
	if len(replies) > 0 {
		_, _ = s.file.Write(replies)
	}
}

// exited reports whether the process has exited.
func (s *ptySession) exited() bool {
	select {
	case <-s.done:
		return true
	default:
		return false
	}
}

func (s *ptySession) output() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.out.String()
}

func (s *ptySession) record(chunk []byte) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.out.Write(chunk)
}

// sendKeys writes keys as the terminal would.
func (s *ptySession) sendKeys(keys []byte) {
	s.t.Helper()
	_, err := s.file.Write(keys)
	require.NoError(s.t, err)
}

// waitExit waits for the process to exit and reports its status.
func (s *ptySession) waitExit() error {
	s.t.Helper()
	select {
	case <-s.done:
		return s.waitErr
	case <-time.After(10 * time.Second):
		require.FailNowf(s.t, "tillit did not exit", "view:\n%s", stripANSI(s.output()))
	}
	return nil
}

// waitFor blocks until the view writes text, such as the help bar that
// appears with the first frame.
func (s *ptySession) waitFor(text string) {
	s.t.Helper()
	require.Eventually(s.t, func() bool {
		return strings.Contains(s.output(), text)
	}, 10*time.Second, 10*time.Millisecond, "waiting for %q in:\n%s", text, stripANSI(s.output()))
}

func TestTUIExitKeysQuitOnSecondPress(t *testing.T) {
	gittest.WithSetenvEnviron(t)
	bin := buildTillit(t)
	env := cleanTestEnv(t.TempDir())
	repo := newLifecycleRepo(t, env)

	cases := []struct {
		name string
		key  byte
	}{
		{name: "ctrl+c", key: 0x03},
		{name: "ctrl+d", key: 0x04},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			s := startTillitPTY(t, repo, env, bin)
			s.waitFor("Feedback")

			s.sendKeys([]byte{tc.key})
			s.waitFor("Press " + tc.name + " again to quit")
			require.False(t, s.exited(), "one press must not exit")

			s.sendKeys([]byte{tc.key})
			require.NoError(t, s.waitExit())
		})
	}
}

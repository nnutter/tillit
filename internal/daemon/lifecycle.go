package daemon

import (
	"bufio"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/nnutter/tillit/internal/repository"
)

const (
	lifecycleTimeout = 10 * time.Second
	gracefulTimeout  = 2 * time.Second
	maxSocketPath    = 103
)

// ErrNotSupervised reports that the running daemon has no supervisor control socket.
var ErrNotSupervised = errors.New("daemon is not supervised; quit the terminal running tillit or start with tillit --daemon")

func lifecyclePaths(repoPath string) (string, string, string, error) {
	gitDir, err := repository.GitDir(repoPath)
	if err != nil {
		return "", "", "", err
	}
	gitDir, err = filepath.Abs(gitDir)
	if err != nil {
		return "", "", "", err
	}
	root, err := repository.WorktreeRoot(gitDir)
	if err != nil {
		return "", "", "", err
	}
	socket := daemonSocketPath(gitDir)
	return root, gitDir, socket, nil
}

// daemonSocketPath returns the daemon control socket path for a worktree.
// The primary location is gitDir/tillit/daemon.sock, but Linux (and macOS)
// limit sockaddr_un.sun_path to 108/104 bytes, so a very long worktree path
// would exceed it. When the primary path would be too long, a short
// deterministic hashed path under the system temp directory is used instead,
// e.g. /tmp/tillit-<16hex>/daemon.sock, which Start/Stop both compute the
// same way so they find each other without hitting the kernel limit.
func daemonSocketPath(gitDir string) string {
	primary := filepath.Join(gitDir, "tillit", "daemon.sock")
	if len(primary) <= maxSocketPath {
		return primary
	}
	sum := sha256.Sum256([]byte(gitDir))
	short := hex.EncodeToString(sum[:8])
	fallback := filepath.Join(os.TempDir(), "tillit-"+short, "daemon.sock")
	_ = os.MkdirAll(filepath.Dir(fallback), 0o700)
	return fallback
}

// Start launches a detached, supervised daemon and waits for readiness.
func Start(ctx context.Context, repoPath string, opts Options) (string, error) {
	root, gitDir, _, err := lifecyclePaths(repoPath)
	if err != nil {
		return "", err
	}
	exe, err := os.Executable()
	if err != nil {
		return "", err
	}
	read, write, err := os.Pipe()
	if err != nil {
		return "", err
	}
	defer func() { _ = read.Close() }()
	cmd := exec.Command(exe, supervisorArgs(root, opts)...)
	cmd.Stdin = zeroReader()
	cmd.Stdout, cmd.Stderr = zeroReader(), zeroReader()
	cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
	cmd.ExtraFiles = []*os.File{write}
	if err := cmd.Start(); err != nil {
		_ = write.Close()
		return "", fmt.Errorf("start daemon supervisor: %w", err)
	}
	_ = write.Close()
	waited := make(chan error, 1)
	go func() { waited <- cmd.Wait() }()
	result := make(chan string, 1)
	go func() {
		line, _ := bufio.NewReader(read).ReadString('\n')
		result <- strings.TrimSpace(line)
	}()
	if err := waitForReady(ctx, result, cmd, waited); err != nil {
		return "", err
	}
	return filepath.Join(gitDir, "tillit", "daemon.log"), nil
}

func supervisorArgs(root string, opts Options) []string {
	if opts.Eager {
		return []string{"__tillit_supervisor", "--eager", root}
	}
	return []string{"__tillit_supervisor", root}
}

func waitForReady(ctx context.Context, result <-chan string, cmd *exec.Cmd, waited <-chan error) error {
	timer := time.NewTimer(lifecycleTimeout)
	defer timer.Stop()
	select {
	case message := <-result:
		return acceptReady(message, cmd, waited)
	case <-ctx.Done():
		stopOwned(cmd, waited)
		return ctx.Err()
	case <-timer.C:
		stopOwned(cmd, waited)
		return errors.New("daemon startup timed out")
	}
}

func acceptReady(message string, cmd *exec.Cmd, waited <-chan error) error {
	if message == "ready" {
		return nil
	}
	stopOwned(cmd, waited)
	if isAlreadyRunningMessage(message) {
		return fmt.Errorf("start daemon: %w", ErrAlreadyRunning)
	}
	if message == "" {
		message = "supervisor exited before readiness"
	}
	return fmt.Errorf("start daemon: %s", message)
}

func isAlreadyRunningMessage(message string) bool {
	if message == "daemon already running" {
		return true
	}
	return strings.Contains(message, ErrAlreadyRunning.Error())
}

func zeroReader() *os.File {
	file, err := os.Open(os.DevNull)
	if err != nil {
		return nil
	}
	return file
}

func stopOwned(cmd *exec.Cmd, waited <-chan error) {
	signalOwned(cmd.Process, syscall.SIGTERM)
	select {
	case err := <-waited:
		ignoreExit(err)
	case <-time.After(time.Second):
		signalOwned(cmd.Process, syscall.SIGKILL)
		ignoreExit(<-waited)
	}
}

func ignoreExit(err error) {
	if err == nil || errors.Is(err, os.ErrProcessDone) {
		return
	}
}

func signalOwned(process *os.Process, signal syscall.Signal) {
	if process == nil {
		return
	}
	err := process.Signal(signal)
	if err == nil || errors.Is(err, os.ErrProcessDone) {
		return
	}
}

// Stop asks the live supervisor to stop its owned daemon.
func Stop(ctx context.Context, repoPath string, kill bool) error {
	_, _, socket, err := lifecyclePaths(repoPath)
	if err != nil {
		return err
	}
	var dialer net.Dialer
	conn, err := dialer.DialContext(ctx, "unix", socket)
	if err != nil {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		return stopOrphan(repoPath, kill)
	}
	defer func() { _ = conn.Close() }()
	if err := conn.SetDeadline(time.Now().Add(lifecycleTimeout)); err != nil {
		return err
	}
	request := "stop\n"
	if kill {
		request = "kill\n"
	}
	if _, err := io.WriteString(conn, request); err != nil {
		return fmt.Errorf("request daemon stop: %w", err)
	}
	line, err := bufio.NewReader(conn).ReadString('\n')
	if err != nil {
		return fmt.Errorf("daemon did not stop: %w", err)
	}
	if message := strings.TrimSpace(line); message != "stopped" {
		return fmt.Errorf("stop daemon: %s", message)
	}
	return nil
}

func stopOrphan(repoPath string, kill bool) error {
	root, gitDir, _, err := lifecyclePaths(repoPath)
	if err != nil {
		return err
	}
	if !workerVerified(root, gitDir) {
		return ErrNotSupervised
	}
	if !kill {
		return errors.New("daemon supervisor is unavailable")
	}
	pid, ok := verifiedWorker(root, gitDir)
	if !ok {
		return errors.New("refusing to signal an unrelated process")
	}
	_ = syscall.Kill(-pid, syscall.SIGKILL)
	deadline := time.Now().Add(lifecycleTimeout)
	for time.Now().Before(deadline) {
		if err := syscall.Kill(pid, 0); errors.Is(err, syscall.ESRCH) {
			return nil
		}
		time.Sleep(20 * time.Millisecond)
	}
	return errors.New("daemon did not exit after forced stop")
}

func verifiedWorker(root, gitDir string) (int, bool) {
	lockPath, err := worktreeLockPath(gitDir)
	if err != nil {
		return 0, false
	}
	data, err := os.ReadFile(lockPath)
	if err != nil {
		return 0, false
	}
	pid, err := strconv.Atoi(strings.TrimSpace(string(data)))
	if err != nil || invalidPID(pid) {
		return 0, false
	}
	out, err := exec.Command("ps", "-p", strconv.Itoa(pid), "-o", "command=").Output()
	if err != nil {
		return 0, false
	}
	command := string(out)
	if strings.Contains(command, "__tillit_worker") && strings.Contains(command, root) {
		return pid, true
	}
	return 0, false
}

func workerVerified(root, gitDir string) bool {
	_, ok := verifiedWorker(root, gitDir)
	return ok
}

func invalidPID(pid int) bool {
	return pid <= 0
}

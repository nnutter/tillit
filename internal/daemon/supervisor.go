package daemon

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/nnutter/tillit/internal/daemonlog"
)

type stopRequest struct {
	kill   bool
	result chan string
	done   chan struct{}
}

func (r stopRequest) respond(message string) {
	if r.result == nil {
		return
	}
	select {
	case r.result <- message:
		<-r.done
	default:
	}
}

// Supervise owns the worker process and provides responsive stop control.
func Supervise(ctx context.Context, repoPath string, startup *os.File, opts Options) error {
	defer func() { _ = startup.Close() }()
	return supervise(ctx, repoPath, startup, nil, opts)
}

// Foreground runs the same supervised daemon attached to the caller.
func Foreground(ctx context.Context, repoPath string, output io.Writer, opts Options) error {
	return supervise(ctx, repoPath, io.Discard, output, opts)
}

func supervise(ctx context.Context, repoPath string, startup, output io.Writer, opts Options) (result error) {
	sent := false
	defer func() {
		if !sent {
			message := "supervisor exited before readiness"
			if result != nil {
				message = result.Error()
			}
			_, _ = fmt.Fprintln(startup, message)
		}
	}()
	root, gitDir, socket, err := lifecyclePaths(repoPath)
	if err != nil {
		return err
	}
	lock, err := lockSupervisor(gitDir)
	if err != nil {
		return err
	}
	defer func() { _ = lock.Close() }()
	listener, err := listenControl(socket)
	if err != nil {
		return err
	}
	var cleanupOnce sync.Once
	cleanup := func() {
		cleanupOnce.Do(func() {
			_ = listener.Close()
			_ = os.Remove(socket)
			_ = lock.Close()
		})
	}
	defer cleanup()
	log, err := daemonlog.Open(gitDir)
	if err != nil {
		return err
	}
	defer func() { _ = log.Close() }()
	var logs io.Writer = log
	if output != nil {
		logs = io.MultiWriter(log, output)
	}
	return superviseWorker(ctx, root, startup, listener, logs, &sent, cleanup, opts)
}

func lockSupervisor(gitDir string) (*os.File, error) {
	if err := os.MkdirAll(filepath.Join(gitDir, "tillit"), 0o700); err != nil {
		return nil, err
	}
	lock, err := os.OpenFile(filepath.Join(gitDir, "tillit", "supervisor.lock"), os.O_CREATE|os.O_RDWR, 0o600)
	if err != nil {
		return nil, err
	}
	if err := syscall.Flock(int(lock.Fd()), syscall.LOCK_EX|syscall.LOCK_NB); err != nil {
		_ = lock.Close()
		if supervisorBusy(err) {
			return nil, errors.New("daemon already running")
		}
		return nil, err
	}
	return lock, nil
}

func supervisorBusy(err error) bool {
	return errors.Is(err, syscall.EWOULDBLOCK) || errors.Is(err, syscall.EAGAIN)
}

func listenControl(socket string) (net.Listener, error) {
	_ = os.Remove(socket)
	oldMask := syscall.Umask(0o177)
	listener, err := net.Listen("unix", socket)
	syscall.Umask(oldMask)
	if err != nil {
		return nil, err
	}
	return listener, nil
}

func superviseWorker(ctx context.Context, root string, startup io.Writer, listener net.Listener, log io.Writer, sent *bool, cleanup func(), opts Options) error {
	exe, err := os.Executable()
	if err != nil {
		return err
	}
	readyRead, readyWrite, err := os.Pipe()
	if err != nil {
		return err
	}
	defer func() { _ = readyRead.Close(); _ = readyWrite.Close() }()
	liveRead, liveWrite, err := os.Pipe()
	if err != nil {
		return err
	}
	defer func() { _ = liveRead.Close(); _ = liveWrite.Close() }()
	parentRead, parentWrite, err := os.Pipe()
	if err != nil {
		return err
	}
	defer func() { _ = parentRead.Close(); _ = parentWrite.Close() }()
	outputRead, outputWrite, err := os.Pipe()
	if err != nil {
		return err
	}
	defer func() { _ = outputRead.Close(); _ = outputWrite.Close() }()
	cmd := exec.Command(exe, workerArgs(root, opts)...)
	cmd.Stdin = zeroReader()
	cmd.Stdout, cmd.Stderr = outputWrite, outputWrite
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	cmd.ExtraFiles = []*os.File{readyWrite, liveWrite, parentRead}
	if err := cmd.Start(); err != nil {
		return err
	}
	_ = readyWrite.Close()
	_ = liveWrite.Close()
	_ = parentRead.Close()
	_ = outputWrite.Close()
	outputDone := make(chan struct{})
	go func() { _, _ = io.Copy(log, outputRead); close(outputDone) }()
	workerReady := make(chan string, 1)
	go func() {
		line, _ := bufio.NewReader(readyRead).ReadString('\n')
		workerReady <- strings.TrimSpace(line)
	}()
	workerDead := make(chan struct{})
	go func() { _, _ = io.Copy(io.Discard, liveRead); close(workerDead) }()
	requests := make(chan stopRequest)
	go acceptStops(listener, requests)

	session := &supervisorSession{
		cmd: cmd, startup: startup, sent: sent, cleanup: cleanup,
		outputDone: outputDone, workerReady: workerReady, workerDead: workerDead,
		cancelled: ctx.Done(), requests: requests, readyC: workerReady,
	}
	defer session.finish()
	return session.run()
}

func workerArgs(root string, opts Options) []string {
	if opts.Eager {
		return []string{"__tillit_worker", "--eager", root}
	}
	return []string{"__tillit_worker", root}
}

type supervisorSession struct {
	cmd           *exec.Cmd
	startup       io.Writer
	sent          *bool
	cleanup       func()
	outputDone    <-chan struct{}
	workerReady   <-chan string
	workerDead    <-chan struct{}
	cancelled     <-chan struct{}
	requests      <-chan stopRequest
	readyC        <-chan string
	reaped        bool
	readyReported bool
	graceful      *time.Timer
	gracefulReq   *stopRequest
	killWaiters   []stopRequest
}

func (s *supervisorSession) expireGraceful() {
	if s.gracefulReq != nil {
		if s.gracefulReq.result == nil {
			s.killGroup(syscall.SIGKILL)
		} else {
			s.gracefulReq.respond("daemon did not stop; retry with tillit stop --kill")
		}
	}
	s.gracefulReq = nil
	s.graceful = nil
}

func (s *supervisorSession) failStartup(message string) {
	_, _ = fmt.Fprintln(s.startup, message)
	*s.sent = true
}

func (s *supervisorSession) finish() {
	if s.reaped {
		return
	}
	s.killGroup(syscall.SIGKILL)
	ignoreExit(s.cmd.Wait())
	<-s.outputDone
	s.cleanup()
	s.reaped = true
	if s.graceful != nil {
		s.graceful.Stop()
	}
	if s.gracefulReq != nil {
		s.gracefulReq.respond("stopped")
	}
	for _, request := range s.killWaiters {
		request.respond("stopped")
	}
}

func (s *supervisorSession) gracefulChannel() <-chan time.Time {
	if s.graceful == nil {
		return nil
	}
	return s.graceful.C
}

func (s *supervisorSession) handleRequest(request stopRequest) {
	if request.kill {
		s.killGroup(syscall.SIGKILL)
		s.killWaiters = append(s.killWaiters, request)
		return
	}
	s.killGroup(syscall.SIGTERM)
	if s.graceful != nil {
		s.graceful.Stop()
	}
	s.graceful = time.NewTimer(gracefulTimeout)
	copied := request
	s.gracefulReq = &copied
}

func (s *supervisorSession) killGroup(signal syscall.Signal) {
	if s.cmd.Process == nil {
		return
	}
	err := syscall.Kill(-s.cmd.Process.Pid, signal)
	if err == nil || errors.Is(err, syscall.ESRCH) {
		return
	}
}

func (s *supervisorSession) reportReady(message string) error {
	s.readyC = nil
	if message != "ready" {
		s.failStartup(blankReady(message))
		s.killGroup(syscall.SIGKILL)
		return fmt.Errorf("start daemon: %s", blankReady(message))
	}
	_, _ = fmt.Fprintln(s.startup, "ready")
	*s.sent = true
	s.readyReported = true
	return nil
}

func (s *supervisorSession) run() error {
	for {
		err := s.step()
		if err != nil || sessionStopped(s) {
			return err
		}
	}
}

func (s *supervisorSession) step() error {
	select {
	case message := <-s.readyC:
		return s.reportReady(message)
	case request := <-s.requests:
		s.handleRequest(request)
	case <-s.gracefulChannel():
		s.expireGraceful()
	case <-s.cancelled:
		s.cancelled = nil
		if s.gracefulReq == nil {
			s.handleRequest(stopRequest{})
		}
	case <-s.workerDead:
		return s.workerExited()
	}
	return nil
}

func (s *supervisorSession) workerExited() error {
	if !s.readyReported && readyPending(s.readyC) {
		if err := s.reportReady(<-s.workerReady); err != nil {
			return err
		}
	}
	s.finish()
	return nil
}

func sessionStopped(s *supervisorSession) bool {
	return s.reaped
}

func blankReady(message string) string {
	if message == "" {
		return "daemon exited before readiness"
	}
	return message
}

func readyPending(ch <-chan string) bool {
	return ch != nil
}

func rejectsStop(line string) bool {
	return notStop(line) && notKill(line)
}

func notStop(line string) bool {
	return line != "stop\n"
}

func notKill(line string) bool {
	return line != "kill\n"
}

func forcesStop(line string) bool {
	return line == "kill\n"
}

func acceptStops(listener net.Listener, requests chan<- stopRequest) {
	for {
		conn, err := listener.Accept()
		if err != nil {
			return
		}
		go func() {
			_ = conn.SetDeadline(time.Now().Add(2 * lifecycleTimeout))
			line, err := bufio.NewReader(conn).ReadString('\n')
			if err != nil || rejectsStop(line) {
				_ = conn.Close()
				return
			}
			result := make(chan string, 1)
			done := make(chan struct{})
			requests <- stopRequest{kill: forcesStop(line), result: result, done: done}
			message := <-result
			_, _ = io.WriteString(conn, message+"\n")
			_ = conn.Close()
			close(done)
		}()
	}
}

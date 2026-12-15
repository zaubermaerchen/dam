//go:build aix || darwin || dragonfly || freebsd || illumos || linux || netbsd || openbsd || solaris

package main

// This file runs dam with --pidfile as a real process (the test binary
// re-executed) and observes it only through its pipes, files, signals and
// exit status. Ordering comes from observable state: tests wait for the PID
// file to appear before they send a signal, because the file means the signals
// are subscribed (SPEC §7). Waits are failure deadlines only. The unexported
// hooks of pidfile_unix.go are installed in the child from environment
// variables read only here.

import (
	"bytes"
	"fmt"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"
)

const pfDeadline = 15 * time.Second

const (
	envPfHelper = "DAM_PIDFILE_HELPER"
	envPfArgs   = "DAM_PIDFILE_ARGS"   // newline-separated arguments
	envPfHook   = "DAM_PIDFILE_HOOK"   // hook scenario, see installPidfileHooks
	envPfGate   = "DAM_PIDFILE_GATE"   // inherited pipe fd; a held hook reads one byte from it
	envPfReport = "DAM_PIDFILE_REPORT" // inherited pipe fd; hooks write report lines to it
	envPfReady  = "DAM_PIDFILE_READY"  // "1": print DAM_READY to stderr when reading starts
)

func TestPidfileHelperProcess(t *testing.T) {
	if os.Getenv(envPfHelper) != "1" {
		return
	}
	installPidfileHooks(os.Getenv(envPfHook))
	os.Args = append([]string{"dam"}, strings.Split(os.Getenv(envPfArgs), "\n")...)
	if os.Getenv(envPfReady) == "1" {
		status, _ := executeWithReady(os.Args[1:], os.Stdin, os.Stdout, os.Stderr, func() { fmt.Fprintln(os.Stderr, "DAM_READY") })
		os.Exit(status)
	}
	main()
}

// pfInheritedPipe returns the pipe end that the parent passed through
// cmd.ExtraFiles; the environment variable holds its descriptor number. Pipes
// instead of FIFOs keep this file buildable on every target of its build tag
// (syscall.Mkfifo does not exist on solaris, illumos and aix).
func pfInheritedPipe(env string) *os.File {
	fd, err := strconv.Atoi(os.Getenv(env))
	if err != nil || fd < 3 {
		fmt.Fprintln(os.Stderr, "test child: bad descriptor in", env)
		os.Exit(70)
	}
	return os.NewFile(uintptr(fd), env)
}

// pfPublishBlockedOnLock reports whether some goroutine is inside the PID file
// publish step, waiting for the lifecycle lock. The lock exposes no waiter
// state, so it reads goroutine stacks.
func pfPublishBlockedOnLock() bool {
	buf := make([]byte, 1<<20)
	buf = buf[:runtime.Stack(buf, true)]
	for _, g := range strings.Split(string(buf), "\n\n") {
		if strings.Contains(g, "(*pidLifecycle).publish") && strings.Contains(g, "sync.(*Mutex).lockSlow") {
			return true
		}
	}
	return false
}

func installPidfileHooks(point string) {
	if point == "" {
		return
	}
	var gate, report *os.File
	if os.Getenv(envPfGate) != "" {
		gate = pfInheritedPipe(envPfGate)
	}
	if os.Getenv(envPfReport) != "" {
		report = pfInheritedPipe(envPfReport)
	}
	waitGate := func() {
		var b [1]byte
		if _, err := gate.Read(b[:]); err != nil {
			os.Exit(70)
		}
	}
	say := func(line string) {
		if report != nil {
			fmt.Fprintln(report, line)
		}
	}
	die := func(msg string) {
		fmt.Fprintln(os.Stderr, "test child:", msg)
		os.Exit(70)
	}
	// The termination watcher reports through hookTerminated once it has
	// processed the signal, whether or not that signal decided the exit.
	handled := make(chan struct{}, 1)
	hookTerminated = func() {
		select {
		case handled <- struct{}{}:
		default:
		}
	}
	kill := func() {
		if err := syscall.Kill(os.Getpid(), syscall.SIGTERM); err != nil {
			die(err.Error())
		}
	}
	termSelf := func() {
		kill()
		select {
		case <-handled:
		case <-time.After(10 * time.Second):
			die("injected SIGTERM was not handled")
		}
	}
	switch point {
	case "output-write":
		// Reports once, right before the first write that forwards data to
		// stdout. The report does not depend on pipe capacity or page size.
		var once sync.Once
		hookBeforeOutputWrite = func() { once.Do(func() { say("writing") }) }
	case "startup":
		hookStartup = termSelf
	case "pidfile-failure":
		hookPidfileFailed = termSelf
	case "pidfile-create-failure":
		hookPidfileCreateFailed = termSelf
	case "pidfile-failure-cleaned":
		hookPidfileFailureCleaned = termSelf
	case "hold-finish":
		// The exit path is held right where it begins and startup carries on:
		// the publish step runs in that window and must create nothing.
		began := make(chan struct{}, 1)
		hookFinishBegan = func() {
			began <- struct{}{}
			waitGate()
		}
		hookStartup = func() {
			kill()
			select {
			case <-began:
			case <-time.After(10 * time.Second):
				die("termination did not begin")
			}
		}
		hookPublishReturned = func() { say("publish-returned") }
	case "hold-ending":
		// The exit path is held right after it recorded that termination
		// began, inside the lifecycle's critical section. The hold waits until
		// the publish step either returned or is blocked on the lock, reports
		// which, and only then waits for the gate. It polls observable state.
		began := make(chan struct{}, 1)
		var returned bool
		var mu sync.Mutex
		hookPublishEntered = func() { say("publish-entered") }
		hookPublishReturned = func() {
			mu.Lock()
			returned = true
			mu.Unlock()
			say("publish-returned")
		}
		hookTerminationBegan = func() {
			began <- struct{}{}
			until := time.Now().Add(10 * time.Second)
			for {
				mu.Lock()
				done := returned
				mu.Unlock()
				if done || pfPublishBlockedOnLock() {
					if !done {
						say("publish-blocked")
					}
					break
				}
				if time.Now().After(until) {
					die("publish neither returned nor blocked")
				}
				runtime.Gosched()
			}
			waitGate()
		}
		hookStartup = func() {
			kill()
			select {
			case <-began:
			case <-time.After(10 * time.Second):
				die("termination did not begin")
			}
		}
	default:
		die("unknown hook " + point)
	}
}

type pfBuffer struct {
	mu  sync.Mutex
	buf bytes.Buffer
}

func (b *pfBuffer) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.Write(p)
}

func (b *pfBuffer) String() string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.String()
}

type pfOpts struct {
	args         []string
	hook         string
	gate         bool
	report       bool
	ready        bool
	ignoreSignal syscall.Signal
	stdout       *os.File // replaces the stdout pipe
	stderr       *os.File // replaces the stderr buffer
}

type pfProc struct {
	t       *testing.T
	cmd     *exec.Cmd
	stdinW  int
	stdout  *pfBuffer
	stderr  *pfBuffer
	outCh   chan struct{} // poked after every stdout read
	outDone chan struct{} // closed when the stdout reader reached EOF; nil if stdout was replaced
	report  chan string
	gate    *os.File
	done    chan struct{}
	status  syscall.WaitStatus
}

func pfStart(t *testing.T, o pfOpts) *pfProc {
	t.Helper()
	p := &pfProc{t: t, stdout: &pfBuffer{}, stderr: &pfBuffer{}, outCh: make(chan struct{}, 1), done: make(chan struct{})}
	env := append(os.Environ(), envPfHelper+"=1", envPfArgs+"="+strings.Join(o.args, "\n"), envPfHook+"="+o.hook, "GORACE=atexit_sleep_ms=0")
	if o.ready {
		env = append(env, envPfReady+"=1")
	}
	// The gate and report pipes reach the child as extra files: descriptors 3
	// and up, in the order they are appended here.
	var extra []*os.File
	if o.gate {
		r, w, err := os.Pipe()
		if err != nil {
			t.Fatal(err)
		}
		p.gate = w
		t.Cleanup(func() { w.Close() })
		env = append(env, envPfGate+"="+strconv.Itoa(3+len(extra)))
		extra = append(extra, r)
	}
	var reportR *os.File
	if o.report {
		r, w, err := os.Pipe()
		if err != nil {
			t.Fatal(err)
		}
		reportR = r
		t.Cleanup(func() { r.Close() })
		env = append(env, envPfReport+"="+strconv.Itoa(3+len(extra)))
		extra = append(extra, w)
	}

	if o.ignoreSignal != 0 {
		// An ignored disposition is inherited across exec.
		p.cmd = exec.Command("sh", "-c", fmt.Sprintf(`trap '' %d; exec "$0" "$@"`, o.ignoreSignal), os.Args[0], "-test.run=^TestPidfileHelperProcess$")
	} else {
		p.cmd = exec.Command(os.Args[0], "-test.run=^TestPidfileHelperProcess$")
	}
	p.cmd.Env = env
	p.cmd.ExtraFiles = extra

	// stdin is a raw pipe so a test can drive its write end directly.
	var fds [2]int
	syscall.ForkLock.RLock()
	err := syscall.Pipe(fds[:])
	if err == nil {
		syscall.CloseOnExec(fds[0])
		syscall.CloseOnExec(fds[1])
	}
	syscall.ForkLock.RUnlock()
	if err != nil {
		t.Fatal(err)
	}
	stdinR := os.NewFile(uintptr(fds[0]), "stdin-r")
	p.stdinW = fds[1]
	p.cmd.Stdin = stdinR

	var outR, outW *os.File
	if o.stdout != nil {
		p.cmd.Stdout = o.stdout
	} else {
		if outR, outW, err = os.Pipe(); err != nil {
			t.Fatal(err)
		}
		p.cmd.Stdout = outW
	}
	if o.stderr != nil {
		p.cmd.Stderr = o.stderr
	} else {
		p.cmd.Stderr = p.stderr
	}
	if err := p.cmd.Start(); err != nil {
		t.Fatal(err)
	}
	stdinR.Close()
	// The child holds its own copies; closing ours lets the report reader see
	// EOF when the child is gone.
	for _, f := range extra {
		f.Close()
	}
	if reportR != nil {
		p.report = make(chan string, 64)
		go func() {
			var pending []byte
			buf := make([]byte, 256)
			for {
				n, err := reportR.Read(buf)
				pending = append(pending, buf[:n]...)
				for {
					i := bytes.IndexByte(pending, '\n')
					if i < 0 {
						break
					}
					p.report <- string(pending[:i])
					pending = pending[i+1:]
				}
				if err != nil {
					return
				}
			}
		}()
	}
	if outW != nil {
		outW.Close()
		p.outDone = make(chan struct{})
		go func() {
			defer close(p.outDone)
			buf := make([]byte, 4096)
			for {
				n, err := outR.Read(buf)
				if n > 0 {
					p.stdout.Write(buf[:n])
					select {
					case p.outCh <- struct{}{}:
					default:
					}
				}
				if err != nil {
					return
				}
			}
		}()
	}
	go func() {
		err := p.cmd.Wait()
		if ee, ok := err.(*exec.ExitError); ok {
			p.status = ee.Sys().(syscall.WaitStatus)
		} else if err == nil {
			p.status = p.cmd.ProcessState.Sys().(syscall.WaitStatus)
		}
		close(p.done)
	}()
	t.Cleanup(func() {
		select {
		case <-p.done:
		default:
			_ = p.cmd.Process.Kill()
			<-p.done
		}
		if p.stdinW >= 0 {
			syscall.Close(p.stdinW)
		}
		if outR != nil {
			outR.Close()
		}
	})
	return p
}

func (p *pfProc) pid() int { return p.cmd.Process.Pid }

func (p *pfProc) running() bool {
	select {
	case <-p.done:
		return false
	default:
		return true
	}
}

func (p *pfProc) kill(sig syscall.Signal) {
	p.t.Helper()
	if err := p.cmd.Process.Signal(sig); err != nil {
		p.t.Fatalf("signal %v: %v", sig, err)
	}
}

func (p *pfProc) writeStdin(data string) {
	p.t.Helper()
	b := []byte(data)
	for len(b) > 0 {
		n, err := syscall.Write(p.stdinW, b)
		if err == syscall.EINTR {
			continue
		}
		if err != nil {
			p.t.Fatalf("write stdin: %v", err)
		}
		b = b[n:]
	}
}

func (p *pfProc) closeStdin() {
	p.t.Helper()
	if err := syscall.Close(p.stdinW); err != nil {
		p.t.Fatal(err)
	}
	p.stdinW = -1
}

func (p *pfProc) wait() syscall.WaitStatus {
	p.t.Helper()
	select {
	case <-p.done:
		return p.status
	case <-time.After(pfDeadline):
		p.t.Fatalf("process did not exit within %v; stderr: %q", pfDeadline, p.stderr.String())
	}
	return 0
}

func (p *pfProc) expectExited(code int) {
	p.t.Helper()
	st := p.wait()
	if !st.Exited() || st.ExitStatus() != code {
		p.t.Fatalf("wait status = %v, want exit status %d; stderr: %q", st, code, p.stderr.String())
	}
}

func (p *pfProc) expectSignaled(sig syscall.Signal) {
	p.t.Helper()
	st := p.wait()
	if !st.Signaled() || st.Signal() != sig {
		p.t.Fatalf("wait status = %v, want terminated by %v; stderr: %q", st, sig, p.stderr.String())
	}
}

func (p *pfProc) waitStdout(want string) {
	p.t.Helper()
	until := time.After(pfDeadline)
	for {
		if got := p.stdout.String(); len(got) >= len(want) {
			if got != want {
				p.t.Fatalf("stdout = %q, want %q", got, want)
			}
			return
		}
		select {
		case <-p.outCh:
		case <-until:
			p.t.Fatalf("stdout = %q after %v, want %q", p.stdout.String(), pfDeadline, want)
		}
	}
}

// expectNoStdout waits for the process to exit and for the stdout reader to
// reach EOF (the child's exit closed the pipe), so no byte is still in flight
// when the buffer is checked.
func (p *pfProc) expectNoStdout() {
	p.t.Helper()
	p.wait()
	if p.outDone != nil {
		select {
		case <-p.outDone:
		case <-time.After(pfDeadline):
			p.t.Fatal("stdout was not closed after the process exited")
		}
	}
	if got := p.stdout.String(); got != "" {
		p.t.Fatalf("stdout = %q, want empty", got)
	}
}

func (p *pfProc) nextReport() string {
	p.t.Helper()
	select {
	case line := <-p.report:
		return line
	case <-time.After(pfDeadline):
		p.t.Fatal("no report line")
	}
	return ""
}

func (p *pfProc) openGate() {
	p.t.Helper()
	if _, err := p.gate.Write([]byte{'.'}); err != nil {
		p.t.Fatal(err)
	}
}

// waitPidfile waits until the PID file exists and checks that it names the
// child. Existence is the readiness signal (SPEC §7).
func waitPidfile(t *testing.T, p *pfProc, path string) {
	t.Helper()
	until := time.Now().Add(pfDeadline)
	for {
		if data, err := os.ReadFile(path); err == nil {
			if want := strconv.Itoa(p.pid()) + "\n"; string(data) != want {
				t.Fatalf("PID file content = %q, want %q", data, want)
			}
			return
		}
		if !p.running() {
			t.Fatalf("process exited before the PID file appeared (status %v); stderr: %q", p.status, p.stderr.String())
		}
		if time.Now().After(until) {
			t.Fatalf("PID file did not appear within %v; stderr: %q", pfDeadline, p.stderr.String())
		}
		time.Sleep(time.Millisecond)
	}
}

func pfPidfile(t *testing.T) string { return filepath.Join(t.TempDir(), "dam.pid") }

func TestPidfileProcessReleaseBySignalAfterReadinessAndRemovalAtEOF(t *testing.T) {
	path := pfPidfile(t)
	p := pfStart(t, pfOpts{args: []string{"signal:USR1", "--pidfile", path}})
	waitPidfile(t, p, path)

	// The file means the release signal is already subscribed.
	p.writeStdin("held")
	p.kill(syscall.SIGUSR1)
	p.waitStdout("held")
	p.writeStdin(" more")
	p.waitStdout("held more")
	p.closeStdin()
	p.expectExited(0)
	if pathExists(path) {
		t.Fatal("PID file was not removed at EOF")
	}
}

func TestPidfileProcessRemovedOnEmptyStdinEOF(t *testing.T) {
	path := pfPidfile(t)
	p := pfStart(t, pfOpts{args: []string{"signal:USR1", "--pidfile", path}})
	waitPidfile(t, p, path)
	p.closeStdin()
	p.expectExited(0)
	p.expectNoStdout()
	if pathExists(path) {
		t.Fatal("PID file was not removed on empty stdin")
	}
}

func TestPidfileProcessRemovedOnDownstreamDisconnect(t *testing.T) {
	path := pfPidfile(t)
	p := pfStart(t, pfOpts{args: []string{"duration:0s", "--pidfile", path}, stdout: closedPipeWriter(t)})
	waitPidfile(t, p, path)
	p.writeStdin("payload")
	p.expectExited(0)
	if pathExists(path) {
		t.Fatal("PID file was not removed on downstream disconnect")
	}
}

func TestPidfileProcessRemovedOnRuntimeWriteError(t *testing.T) {
	full, err := os.OpenFile("/dev/full", os.O_WRONLY, 0)
	if err != nil {
		t.Skipf("/dev/full is unavailable: %v", err)
	}
	t.Cleanup(func() { full.Close() })
	path := pfPidfile(t)
	p := pfStart(t, pfOpts{args: []string{"duration:0s", "--pidfile", path}, stdout: full})
	waitPidfile(t, p, path)
	p.writeStdin("payload")
	p.expectExited(1)
	if pathExists(path) {
		t.Fatal("PID file was not removed after a write error")
	}
	if p.stderr.String() == "" {
		t.Fatal("write error was not reported")
	}
}

// A runtime failure must remove the PID file and exit 1 even when its
// diagnostic cannot be written: the PID file goes first and the diagnostic
// waits for at most a bound (SPEC §7, §10.2; shared spec C6).
func TestPidfileProcessRuntimeFailureWithBlockedStderrStillExits(t *testing.T) {
	full, err := os.OpenFile("/dev/full", os.O_WRONLY, 0)
	if err != nil {
		t.Skipf("/dev/full is unavailable: %v", err)
	}
	t.Cleanup(func() { full.Close() })
	for _, withPidfile := range []bool{true, false} {
		name := "without pidfile"
		if withPidfile {
			name = "with pidfile"
		}
		t.Run(name, func(t *testing.T) {
			args := []string{"duration:0s"}
			path := pfPidfile(t)
			if withPidfile {
				args = append(args, "--pidfile", path)
			}
			p := pfStart(t, pfOpts{args: args, stdout: full, stderr: fullPipeWriter(t)})
			if withPidfile {
				waitPidfile(t, p, path)
			}
			p.writeStdin("payload")
			p.expectExited(1)
			if pathExists(path) {
				t.Fatal("PID file was not removed")
			}
		})
	}
}

func TestPidfileProcessExistingFileExitsTwoUntouched(t *testing.T) {
	path := pfPidfile(t)
	if err := os.WriteFile(path, []byte("existing\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	p := pfStart(t, pfOpts{args: []string{"duration:0s", "--pidfile", path}})
	p.writeStdin("payload")
	p.expectExited(2)
	p.expectNoStdout()
	if data, _ := os.ReadFile(path); string(data) != "existing\n" {
		t.Fatalf("existing file changed: %q", data)
	}
	if !strings.Contains(p.stderr.String(), path) {
		t.Fatalf("stderr = %q, want the PID file path", p.stderr.String())
	}
}

func TestPidfileProcessExistingFileExitsTwoWhateverStderrIs(t *testing.T) {
	path := pfPidfile(t)
	if err := os.WriteFile(path, []byte("existing\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	for name, open := range map[string]func(*testing.T) *os.File{
		"closed reader": closedPipeWriter,
		"full pipe":     fullPipeWriter,
	} {
		t.Run(name, func(t *testing.T) {
			p := pfStart(t, pfOpts{args: []string{"duration:0s", "--pidfile", path}, stderr: open(t)})
			p.expectExited(2)
			p.expectNoStdout()
		})
	}
}

func pfSkipInheritedIgnoredSignal(t *testing.T, sig syscall.Signal) {
	t.Helper()
	if (sig == syscall.SIGHUP || sig == syscall.SIGINT) && signal.Ignored(sig) {
		t.Skipf("%v was inherited as ignored; dam preserves the ignored disposition as required by C4.1", sig)
	}
}

func TestPidfileProcessTerminationSignals(t *testing.T) {
	for _, sig := range []struct {
		sig  syscall.Signal
		name string
	}{
		{syscall.SIGTERM, "TERM"},
		{syscall.SIGINT, "INT"},
		{syscall.SIGHUP, "HUP"},
	} {
		t.Run(sig.name+"/stdout write blocked", func(t *testing.T) {
			pfSkipInheritedIgnoredSignal(t, sig.sig)
			// stdout is a full pipe nobody reads and the gate is open, so dam
			// is about to write (and then stuck writing) the data it read. The
			// termination must not wait for that I/O. The hook reports right
			// before the write, so the test does not infer progress from pipe
			// capacity or page size. It cannot prove that write(2) is already
			// blocked; the assertions hold whether the signal arrives just
			// before or during the write.
			path := pfPidfile(t)
			p := pfStart(t, pfOpts{args: []string{"duration:0s", "--pidfile", path}, stdout: fullPipeWriter(t), hook: "output-write", report: true})
			waitPidfile(t, p, path)
			p.writeStdin("payload")
			if got := p.nextReport(); got != "writing" {
				t.Fatalf("report = %q, want writing", got)
			}

			p.kill(sig.sig)
			p.expectSignaled(sig.sig)
			if pathExists(path) {
				t.Fatal("PID file was not removed")
			}
		})
		t.Run(sig.name+"/gate closed with held data", func(t *testing.T) {
			pfSkipInheritedIgnoredSignal(t, sig.sig)
			path := pfPidfile(t)
			p := pfStart(t, pfOpts{args: []string{"signal:USR1", "--pidfile", path}})
			waitPidfile(t, p, path)
			p.writeStdin("held")

			p.kill(sig.sig)
			p.expectSignaled(sig.sig)
			if pathExists(path) {
				t.Fatal("PID file was not removed")
			}
			p.expectNoStdout() // held data is discarded
		})
	}
}

func TestPidfileProcessIgnoredSIGHUPStaysIgnored(t *testing.T) {
	pfTestIgnoredSignalStaysIgnored(t, syscall.SIGHUP)
}

func TestPidfileProcessIgnoredSIGINTStaysIgnored(t *testing.T) {
	pfTestIgnoredSignalStaysIgnored(t, syscall.SIGINT)
}

func pfTestIgnoredSignalStaysIgnored(t *testing.T, sig syscall.Signal) {
	t.Helper()
	path := pfPidfile(t)
	p := pfStart(t, pfOpts{args: []string{"signal:USR1", "--pidfile", path}, ignoreSignal: sig})
	waitPidfile(t, p, path)

	// C4.1: a signal ignored at startup stays ignored, so it must not end
	// the process; the later release and the echoed data prove it is alive.
	p.kill(sig)
	p.writeStdin("alive")
	p.kill(syscall.SIGUSR1)
	p.waitStdout("alive")
	if !p.running() {
		t.Fatalf("process exited after an ignored %v", sig)
	}
	p.kill(syscall.SIGTERM)
	p.expectSignaled(syscall.SIGTERM)
	if pathExists(path) {
		t.Fatal("PID file was not removed")
	}
}

func TestProcessWithoutPidfileDoesNotCatchTerminationSignals(t *testing.T) {
	// Behavior is unchanged from v0.5.x: the Go default ends the process by
	// the signal itself. The in-process subscription test pins that nothing
	// is subscribed (TestTerminationSignalsAreSubscribedOnlyWithPidfile).
	for _, sig := range []syscall.Signal{syscall.SIGTERM, syscall.SIGINT, syscall.SIGHUP} {
		t.Run(sig.String(), func(t *testing.T) {
			pfSkipInheritedIgnoredSignal(t, sig)
			p := pfStart(t, pfOpts{args: []string{"signal:USR1"}, ready: true})
			until := time.Now().Add(pfDeadline)
			for !strings.Contains(p.stderr.String(), "DAM_READY") {
				if time.Now().After(until) || !p.running() {
					t.Fatalf("not ready; stderr: %q", p.stderr.String())
				}
				time.Sleep(time.Millisecond)
			}
			p.kill(sig)
			p.expectSignaled(sig)
		})
	}
}

func TestPidfileProcessTerminationDuringStartupCreatesNoPidfile(t *testing.T) {
	path := pfPidfile(t)
	// SIGTERM arrives after the release monitoring started and before the PID
	// file is created; the hook returns once the termination cleanup ran.
	p := pfStart(t, pfOpts{args: []string{"duration:0s", "--pidfile", path}, hook: "startup"})
	p.writeStdin("payload")
	p.expectSignaled(syscall.SIGTERM)
	if pathExists(path) {
		t.Fatal("PID file exists after termination during startup")
	}
	p.expectNoStdout()
}

func TestPidfileProcessFailureIgnoresLateTermination(t *testing.T) {
	path := pfPidfile(t)
	if err := os.WriteFile(path, []byte("existing\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	// SIGTERM is delivered after Create failed and the failure claimed the
	// exit; the watcher handles it but must not change status 2.
	p := pfStart(t, pfOpts{args: []string{"duration:0s", "--pidfile", path}, hook: "pidfile-failure"})
	p.expectExited(2)
	p.expectNoStdout()
	if data, _ := os.ReadFile(path); string(data) != "existing\n" {
		t.Fatalf("existing file was modified or removed: %q", data)
	}
}

func TestPidfileProcessFailureIgnoresTerminationAfterCleanup(t *testing.T) {
	path := pfPidfile(t)
	if err := os.WriteFile(path, []byte("existing\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	// SIGTERM is delivered and handled after the failure claimed the exit and
	// its cleanup ran, while the diagnostic is still to be written. The
	// subscription must still be in place, so the first cause (2) wins.
	p := pfStart(t, pfOpts{args: []string{"duration:0s", "--pidfile", path}, hook: "pidfile-failure-cleaned"})
	p.expectExited(2)
	p.expectNoStdout()
	if data, _ := os.ReadFile(path); string(data) != "existing\n" {
		t.Fatalf("existing file was modified or removed: %q", data)
	}
}

func TestPidfileProcessFailureLosesToEarlierTermination(t *testing.T) {
	path := pfPidfile(t)
	if err := os.WriteFile(path, []byte("existing\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	// SIGTERM is delivered after Create failed and fully handled before the
	// failure path claims the exit, so the signal decides: re-raised, not 2.
	p := pfStart(t, pfOpts{args: []string{"duration:0s", "--pidfile", path}, hook: "pidfile-create-failure"})
	p.expectSignaled(syscall.SIGTERM)
	p.expectNoStdout()
	if data, _ := os.ReadFile(path); string(data) != "existing\n" {
		t.Fatalf("existing file was modified or removed: %q", data)
	}
}

func TestPidfileProcessIsNotCreatedOnceTerminationBegan(t *testing.T) {
	path := pfPidfile(t)
	// SIGTERM arrives during startup and the exit path is held right after it
	// decided that termination began. Startup carries on and reaches the
	// publish step in that window.
	p := pfStart(t, pfOpts{args: []string{"duration:0s", "--pidfile", path}, hook: "hold-finish", gate: true, report: true})
	if got := p.nextReport(); got != "publish-returned" {
		t.Fatalf("report = %q, want publish-returned", got)
	}
	if pathExists(path) {
		t.Fatal("PID file exists although termination began before it was created")
	}
	p.openGate()
	p.expectSignaled(syscall.SIGTERM)
	if pathExists(path) {
		t.Fatal("PID file exists after termination")
	}
	p.expectNoStdout()
}

func TestPidfileProcessIsNotPublishedAfterTerminationBeganUnderLock(t *testing.T) {
	path := pfPidfile(t)
	// The exit path is held right after it recorded that termination began,
	// inside the lifecycle's critical section. The publish step must wait for
	// that section (and then create nothing) instead of running in it.
	p := pfStart(t, pfOpts{args: []string{"duration:0s", "--pidfile", path}, hook: "hold-ending", gate: true, report: true})
	if got := p.nextReport(); got != "publish-entered" {
		t.Fatalf("report = %q, want publish-entered", got)
	}
	got := p.nextReport()
	if pathExists(path) {
		t.Fatal("PID file exists although termination began before it was created")
	}
	if got != "publish-blocked" {
		t.Fatalf("report = %q, want publish-blocked (publish must not run once termination began)", got)
	}
	p.openGate()
	p.expectSignaled(syscall.SIGTERM)
	if pathExists(path) {
		t.Fatal("PID file exists after termination")
	}
	p.expectNoStdout()
}

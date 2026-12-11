//go:build aix || darwin || dragonfly || freebsd || illumos || linux || netbsd || openbsd || solaris

package main

// This file exercises the production main boundary when the readers of stdout
// or stderr are already closed (SPEC §10.2, shared spec C5/G3). It re-executes
// the test binary so SIGPIPE behavior is observed from the parent.

import (
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"
)

func TestDownstreamHelperProcess(t *testing.T) {
	args := os.Getenv("DAM_DOWNSTREAM_HELPER_ARGS")
	if args == "" {
		return
	}
	os.Args = append([]string{"dam"}, strings.Fields(args)...)
	main()
}

// closedPipeWriter returns a pipe write end whose read end is already closed,
// so any write to it fails with EPIPE.
func closedPipeWriter(t *testing.T) *os.File {
	t.Helper()
	reader, writer, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	if err := reader.Close(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = writer.Close() })
	return writer
}

func runDownstreamHelper(t *testing.T, args, stdin string, stdout, stderr *os.File) syscall.WaitStatus {
	t.Helper()
	return runDownstreamHelperWithFiles(t, args, stdin, stdout, stderr, nil)
}

// runDownstreamHelperWithFiles also passes extra as inherited descriptors
// starting at 3 (exec.Cmd.ExtraFiles).
func runDownstreamHelperWithFiles(t *testing.T, args, stdin string, stdout, stderr *os.File, extra []*os.File) syscall.WaitStatus {
	t.Helper()
	cmd := exec.Command(os.Args[0], "-test.run=^TestDownstreamHelperProcess$")
	// GORACE avoids the ~1s sleep a race-enabled binary adds at exit.
	cmd.Env = append(os.Environ(), "DAM_DOWNSTREAM_HELPER_ARGS="+args, "GORACE=atexit_sleep_ms=0")
	cmd.Stdin = strings.NewReader(stdin)
	cmd.Stdout = stdout
	cmd.Stderr = stderr
	cmd.ExtraFiles = extra
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	done := make(chan error, 1)
	go func() { done <- cmd.Wait() }()
	var err error
	select {
	case err = <-done:
	case <-time.After(10 * time.Second):
		_ = cmd.Process.Kill()
		<-done
		t.Fatal("helper did not exit")
	}
	var exitErr *exec.ExitError
	if err != nil && !errors.As(err, &exitErr) {
		t.Fatal(err)
	}
	return cmd.ProcessState.Sys().(syscall.WaitStatus)
}

func nullFile(t *testing.T) *os.File {
	t.Helper()
	f, err := os.OpenFile(os.DevNull, os.O_WRONLY, 0)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = f.Close() })
	return f
}

// stderrFile returns a file under t.TempDir() to capture the child's stderr.
func stderrFile(t *testing.T) *os.File {
	t.Helper()
	f, err := os.Create(filepath.Join(t.TempDir(), "stderr"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = f.Close() })
	return f
}

func assertEmptyFile(t *testing.T, f *os.File) {
	t.Helper()
	info, err := os.Stat(f.Name())
	if err != nil {
		t.Fatal(err)
	}
	if info.Size() != 0 {
		data, _ := os.ReadFile(f.Name())
		t.Fatalf("stderr = %q, want empty", data)
	}
}

func TestDownstreamDisconnectExitsZero(t *testing.T) {
	tests := []struct {
		name  string
		args  string
		stdin string
	}{
		// Released at startup: stdin is copied straight through.
		{"passthrough", "duration:0s", "payload\n"},
		// The duration starts after the first non-empty read, so the data is
		// held before the release; every release branch writes the held data
		// through held.writeTo, where the EPIPE surfaces. Whether stdin has
		// reached EOF by then is not guaranteed and not relied on.
		{"held-drain", "duration:50ms", "payload\n"},
		{"help", "--help", ""},
		{"version", "--version", ""},
		{"describe", "--describe", ""},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			stderr := stderrFile(t)
			status := runDownstreamHelper(t, tt.args, tt.stdin, closedPipeWriter(t), stderr)
			if status.Signaled() {
				t.Fatalf("killed by signal %v, want exit 0", status.Signal())
			}
			if !status.Exited() || status.ExitStatus() != 0 {
				t.Fatalf("status = %v, want exit 0", status)
			}
			assertEmptyFile(t, stderr)
		})
	}
}

func TestClosedStderrDoesNotKillOnArgumentError(t *testing.T) {
	status := runDownstreamHelper(t, "no-such-condition", "", nullFile(t), closedPipeWriter(t))
	if status.Signaled() {
		t.Fatalf("killed by signal %v, want normal exit", status.Signal())
	}
	if !status.Exited() || status.ExitStatus() != 2 {
		t.Fatalf("status = %v, want exit 2", status)
	}
}

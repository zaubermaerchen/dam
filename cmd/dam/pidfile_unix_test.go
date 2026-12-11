//go:build aix || darwin || dragonfly || freebsd || illumos || linux || netbsd || openbsd || solaris

package main

// This file verifies the --pidfile runtime in-process: the startup order, PID
// file removal on every exit path that returns a status, and the pre-start
// failure when the file already exists (SPEC §7, §10). Termination signals
// are covered by real processes in pidfile_process_unix_test.go.

import (
	"errors"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"
)

func pidfileTestPath(t *testing.T) string {
	t.Helper()
	return filepath.Join(t.TempDir(), "dam.pid")
}

func pathExists(path string) bool {
	_, err := os.Lstat(path)
	return err == nil
}

// funcReader lets a test observe when stdin is first read.
type funcReader func(p []byte) (int, error)

func (f funcReader) Read(p []byte) (int, error) { return f(p) }

// dataThenReader returns data in one read and then err.
func dataThenReader(data string, err error) io.Reader {
	done := false
	return funcReader(func(p []byte) (int, error) {
		if done {
			return 0, err
		}
		done = true
		return copy(p, data), nil
	})
}

type failingWriter struct{ err error }

func (w failingWriter) Write([]byte) (int, error) { return 0, w.err }

// syncStringBuilder is a strings.Builder that can be read while a run writes.
type syncStringBuilder struct {
	mu sync.Mutex
	b  strings.Builder
}

func (s *syncStringBuilder) Write(p []byte) (int, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.b.Write(p)
}

func (s *syncStringBuilder) String() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.b.String()
}

func TestPidfileContainsPidAndIsRemovedOnEveryStatusReturningExit(t *testing.T) {
	boom := errors.New("boom")
	for name, tc := range map[string]struct {
		args       []string
		input      func() io.Reader
		output     func(io.Writer) io.Writer
		wantStatus int
		wantOutput string
		wantDiag   string
	}{
		"eof after release": {
			args:       []string{"duration:0s"},
			input:      func() io.Reader { return dataThenReader("payload", io.EOF) },
			wantStatus: 0,
			wantOutput: "payload",
		},
		"empty stdin eof": {
			args:       []string{"duration:1h"},
			input:      func() io.Reader { return strings.NewReader("") },
			wantStatus: 0,
		},
		"downstream disconnect": {
			args:       []string{"duration:0s"},
			input:      func() io.Reader { return strings.NewReader("payload") },
			output:     func(io.Writer) io.Writer { return failingWriter{syscall.EPIPE} },
			wantStatus: 0,
		},
		"stdout write error": {
			args:       []string{"duration:0s"},
			input:      func() io.Reader { return strings.NewReader("payload") },
			output:     func(io.Writer) io.Writer { return failingWriter{boom} },
			wantStatus: 1,
			wantDiag:   "boom",
		},
		"stdin read error": {
			args:       []string{"duration:0s"},
			input:      func() io.Reader { return errorReader{err: boom} },
			wantStatus: 1,
			wantDiag:   "boom",
		},
		"buffered error completion": {
			// The error arrives with held data; the later release completes it.
			args:       []string{"duration:20ms"},
			input:      func() io.Reader { return dataThenReader("held", boom) },
			wantStatus: 1,
			wantOutput: "held",
			wantDiag:   "boom",
		},
	} {
		t.Run(name, func(t *testing.T) {
			path := pidfileTestPath(t)
			var published bool
			reader := tc.input()
			var stdout strings.Builder
			var out io.Writer = &stdout
			if tc.output != nil {
				out = tc.output(&stdout)
			}
			var diagnostics strings.Builder
			status, cleanup := executeWithReady(append(slices.Clone(tc.args), "--pidfile", path), reader, out, &diagnostics, func() {
				published = true
				data, err := os.ReadFile(path)
				if err != nil {
					t.Errorf("PID file is not there when stdin reading starts: %v", err)
					return
				}
				if want := strconv.Itoa(os.Getpid()) + "\n"; string(data) != want {
					t.Errorf("PID file = %q, want %q", data, want)
				}
			})
			if cleanup != nil {
				defer cleanup()
			}
			if !published {
				t.Fatal("run never reached stdin reading")
			}
			if status != tc.wantStatus {
				t.Fatalf("status = %d, want %d; diagnostics = %q", status, tc.wantStatus, diagnostics.String())
			}
			if stdout.String() != tc.wantOutput {
				t.Fatalf("stdout = %q, want %q", stdout.String(), tc.wantOutput)
			}
			if tc.wantDiag != "" && !strings.Contains(diagnostics.String(), tc.wantDiag) {
				t.Fatalf("diagnostics = %q, want %q", diagnostics.String(), tc.wantDiag)
			}
			if tc.wantDiag == "" && diagnostics.Len() != 0 {
				t.Fatalf("unexpected diagnostics: %q", diagnostics.String())
			}
			if pathExists(path) {
				t.Fatal("PID file was not removed before the status was returned")
			}
		})
	}
}

func TestPidfileRemovalFailureWarnsWithoutChangingStatus(t *testing.T) {
	for name, replace := range map[string]func(path string) error{
		"missing": os.Remove,
		"replaced": func(path string) error {
			if err := os.Remove(path); err != nil {
				return err
			}
			return os.WriteFile(path, []byte("someone else\n"), 0o600)
		},
	} {
		t.Run(name, func(t *testing.T) {
			path := pidfileTestPath(t)
			var stdout, diagnostics strings.Builder
			status, cleanup := executeWithReady([]string{"duration:0s", "--pidfile", path}, strings.NewReader("payload"), &stdout, &diagnostics, func() {
				if err := replace(path); err != nil {
					t.Error(err)
				}
			})
			if cleanup != nil {
				defer cleanup()
			}
			if status != 0 || stdout.String() != "payload" {
				t.Fatalf("status = %d, stdout = %q; want 0 and payload", status, stdout.String())
			}
			if !strings.Contains(diagnostics.String(), "pidfile") {
				t.Fatalf("diagnostics = %q, want a PID file removal warning", diagnostics.String())
			}
			if name == "replaced" {
				if data, _ := os.ReadFile(path); string(data) != "someone else\n" {
					t.Fatalf("a file that is not ours was removed or changed: %q", data)
				}
			}
		})
	}
}

func TestExistingPidfileIsPreStartErrorAndLeftUntouched(t *testing.T) {
	path := pidfileTestPath(t)
	if err := os.WriteFile(path, []byte("existing\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	input := &trackingReader{}
	var stdout, diagnostics strings.Builder
	if status := run([]string{"duration:0s", "--pidfile", path}, input, &stdout, &diagnostics); status != 2 {
		t.Fatalf("status = %d, want 2; diagnostics = %q", status, diagnostics.String())
	}
	if stdout.Len() != 0 {
		t.Fatalf("stdout = %q, want empty", stdout.String())
	}
	if input.reads != 0 {
		t.Fatalf("stdin was read %d times", input.reads)
	}
	if !strings.Contains(diagnostics.String(), path) {
		t.Fatalf("diagnostics = %q, want the PID file path", diagnostics.String())
	}
	if data, _ := os.ReadFile(path); string(data) != "existing\n" {
		t.Fatalf("existing file changed: %q", data)
	}
}

func TestExistingPidfileDoesNotEmitEventsOrOpenGate(t *testing.T) {
	// duration:0s selects the root during startup; creating the PID file comes
	// first, so its failure must leave no lifecycle event behind (SPEC §9: a
	// pre-start error has no side effects).
	path := pidfileTestPath(t)
	if err := os.WriteFile(path, []byte("existing\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if !eventFDSupported() {
		t.Skip("event FD transport is unsupported on this target")
	}
	eventsFile := openEventFile(t)
	defer eventsFile.Close()
	var stdout, diagnostics strings.Builder
	args := []string{"duration:0s", "--events-fd", strconv.Itoa(int(eventsFile.Fd())), "--pidfile", path}
	if status := run(args, &trackingReader{}, &stdout, &diagnostics); status != 2 {
		t.Fatalf("status = %d, want 2; diagnostics = %q", status, diagnostics.String())
	}
	if got := readEventFile(t, eventsFile); got != "" {
		t.Fatalf("events = %q, want none", got)
	}
}

func TestPidfileStartupOrder(t *testing.T) {
	// SPEC §10.1: termination signals are subscribed first, then the release
	// monitoring starts and the initial file probes run, the PID file is
	// created, and only then stdin is read.
	var (
		mu    sync.Mutex
		order []string
	)
	record := func(step string) {
		mu.Lock()
		defer mu.Unlock()
		order = append(order, step)
	}
	oldSubscribe := subscribeTermination
	oldPublished := hookPublishReturned
	oldEntered := hookPublishEntered
	oldProbe := testFileProbe
	t.Cleanup(func() {
		subscribeTermination, hookPublishReturned, hookPublishEntered, testFileProbe = oldSubscribe, oldPublished, oldEntered, oldProbe
	})
	subscribeTermination = func(c chan<- os.Signal, sigs ...os.Signal) {
		record("subscribe")
		oldSubscribe(c, sigs...)
	}
	probed := filepath.Join(t.TempDir(), "release")
	if err := os.WriteFile(probed, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	testFileProbe = func(path string) (bool, error) {
		record("probe")
		info, err := os.Stat(path)
		return err == nil && info.Mode().IsRegular(), nil
	}
	// The release timer is armed during Start, before the file probes.
	now := time.Date(2026, time.January, 2, 3, 4, 0, 0, time.UTC)
	clock := runtimeClock{
		now:      func() time.Time { return now },
		location: time.UTC,
		newTimer: func(time.Duration) (<-chan time.Time, func()) {
			record("monitor")
			return make(chan time.Time), func() {}
		},
	}
	path := pidfileTestPath(t)
	hookPublishEntered = func() { record("publish") }
	hookPublishReturned = func() {
		record("created")
		if !pathExists(path) {
			t.Error("PID file missing right after creation")
		}
	}
	reader := funcReader(func([]byte) (int, error) {
		record("read")
		if !pathExists(path) {
			t.Error("stdin read before the PID file exists")
		}
		return 0, io.EOF
	})
	var stdout, diagnostics strings.Builder
	args := []string{"datetime:" + now.Add(time.Hour).Format("2006-01-02T15:04:05"), "--or", "file:" + probed, "--pidfile", path}
	if status := runWithClock(args, reader, &stdout, &diagnostics, clock); status != 0 {
		t.Fatalf("status = %d; diagnostics = %q", status, diagnostics.String())
	}
	mu.Lock()
	defer mu.Unlock()
	want := []string{"subscribe", "monitor", "probe", "publish", "created", "read"}
	if !slices.Equal(order, want) {
		t.Fatalf("order = %v, want %v", order, want)
	}
}

func TestTerminationSignalsAreSubscribedOnlyWithPidfile(t *testing.T) {
	old := subscribeTermination
	t.Cleanup(func() { subscribeTermination = old })
	var calls [][]os.Signal
	subscribeTermination = func(c chan<- os.Signal, sigs ...os.Signal) {
		calls = append(calls, slices.Clone(sigs))
		old(c, sigs...)
	}

	var stdout, diagnostics strings.Builder
	if status := run([]string{"duration:0s"}, strings.NewReader("x"), &stdout, &diagnostics); status != 0 {
		t.Fatalf("status = %d", status)
	}
	if len(calls) != 0 {
		t.Fatalf("termination signals subscribed without --pidfile: %v", calls)
	}

	if status := run([]string{"duration:0s", "--pidfile", pidfileTestPath(t)}, strings.NewReader("x"), &stdout, &diagnostics); status != 0 {
		t.Fatalf("status = %d", status)
	}
	if len(calls) != 1 || len(calls[0]) == 0 || !slices.Contains(calls[0], os.Signal(syscall.SIGTERM)) {
		t.Fatalf("subscriptions with --pidfile = %v, want one non-empty list with SIGTERM", calls)
	}
}

func TestTerminationSignalsSkipSignalsIgnoredAtStartup(t *testing.T) {
	for name, tc := range map[string]struct {
		ignored []os.Signal
		want    []os.Signal
	}{
		"none ignored": {nil, []os.Signal{syscall.SIGTERM, syscall.SIGINT, syscall.SIGHUP}},
		"int ignored":  {[]os.Signal{syscall.SIGINT}, []os.Signal{syscall.SIGTERM, syscall.SIGHUP}},
		"hup ignored":  {[]os.Signal{syscall.SIGHUP}, []os.Signal{syscall.SIGTERM, syscall.SIGINT}},
		"both ignored": {[]os.Signal{syscall.SIGINT, syscall.SIGHUP}, []os.Signal{syscall.SIGTERM}},
	} {
		t.Run(name, func(t *testing.T) {
			got := terminationSignals(func(s os.Signal) bool { return slices.Contains(tc.ignored, s) })
			if !slices.Equal(got, tc.want) {
				t.Fatalf("terminationSignals = %v, want %v", got, tc.want)
			}
		})
	}
}

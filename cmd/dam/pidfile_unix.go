//go:build aix || darwin || dragonfly || freebsd || illumos || linux || netbsd || openbsd || solaris

package main

// This file creates and removes the --pidfile PID file with lapid and
// synchronizes that with termination signals (SPEC §7, §10; shared spec O1
// and G6). Without --pidfile nothing here is active: termination signals are
// not subscribed and the Go default ends the process (SPEC D-1).
//
// Goroutines: the termination watcher waits for SIGTERM, SIGINT or SIGHUP and
// cleans up without waiting for any stdin or stdout I/O (shared spec C4.3),
// then re-raises the signal. The main goroutine runs the stream; whichever
// exit cause (watcher, PID file creation failure, normal end) claims the exit
// first decides how the process ends.

import (
	"fmt"
	"io"
	"os"
	"os/signal"
	"sync"
	"sync/atomic"
	"syscall"
	"time"

	"github.com/zaubermaerchen/lapid"
)

const pidfileSupported = true

// reraiseGrace is how long to wait for the re-raised signal to end the process
// before falling back to exit(128+n) (shared spec C4.1).
const reraiseGrace = 100 * time.Millisecond

// Test-only injection points (AGENTS.md). They are set from _test.go files
// only and are not part of any interface.
var (
	// subscribeTermination and signalIgnored are the process-wide signal calls,
	// replaceable to observe them without signalling the test process.
	subscribeTermination = signal.Notify
	signalIgnored        = signal.Ignored

	// hookStartup runs right before the PID file publish step, after the
	// release monitoring started, so a test can make a signal arrive there.
	hookStartup func()
	// hookPublishEntered runs when the publish step starts, before it takes the
	// lifecycle lock.
	hookPublishEntered func()
	// hookPublishReturned runs after the publish step returned (created,
	// refused because termination began, or failed).
	hookPublishReturned func()
	// hookPidfileCreateFailed runs after creation failed and before the failure
	// path claims the exit, so a termination can claim it first.
	hookPidfileCreateFailed func()
	// hookPidfileFailed runs after the failure path claimed the exit and before
	// its diagnostic is written, so a signal can arrive in that window.
	hookPidfileFailed func()
	// hookPidfileFailureCleaned runs on the creation failure path after the
	// stream cleanup, before the diagnostic is written, so a signal can arrive
	// once cleanup is done.
	hookPidfileFailureCleaned func()
	// hookTerminationBegan runs inside the lifecycle's critical section right
	// after it recorded that termination began, so a concurrent publish waits
	// for it.
	hookTerminationBegan func()
	// hookFinishBegan runs at the start of the exit path, after termination
	// was recorded and before the PID file is removed.
	hookFinishBegan func()
	// hookTerminated runs in the watcher after it handled a termination signal,
	// whether or not that signal decided the exit.
	hookTerminated func()
)

// terminationSignals returns the signals to catch. SIGINT and SIGHUP stay as
// they are if they were ignored at startup (shared spec C4.1). The list is
// never empty: signal.Notify with no signals subscribes to every signal (G2).
func terminationSignals(ignored func(os.Signal) bool) []os.Signal {
	signals := []os.Signal{syscall.SIGTERM}
	for _, s := range []os.Signal{syscall.SIGINT, syscall.SIGHUP} {
		if !ignored(s) {
			signals = append(signals, s)
		}
	}
	return signals
}

// pidLifecycle makes PID file creation and the removal on termination
// mutually exclusive. Only file operations run under the lock, never stream
// I/O, so termination does not wait on a blocked write (C4.3).
type pidLifecycle struct {
	mu          sync.Mutex
	terminating bool

	// pf is kept until end so lapid keeps the file open: the descriptor is
	// what lets Remove tell our file from a replacement (lapid docs/SPEC.md §6).
	pf *lapid.File
}

// publish creates the PID file unless termination has already begun, in which
// case it creates nothing and returns false.
func (l *pidLifecycle) publish(path string) (bool, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.terminating {
		return false, nil
	}
	pf, err := lapid.Create(path)
	if err != nil {
		return false, err
	}
	l.pf = pf
	return true, nil
}

// stop marks termination as begun and then runs mark, if any, while still
// holding the lock, so the caller's own record of "termination began" changes
// at the same point as the decision that forbids publishing. mark must not
// call back into the lifecycle. publish takes the same lock, so it waits for a
// publish that is under way and every later publish sees the mark: "may
// create" and "termination began" are decided at one point and a PID file is
// never created after termination began (O1, G6). The file itself is removed
// later by end.
func (l *pidLifecycle) stop(mark func()) {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.terminating = true
	if mark != nil {
		mark()
	}
}

// end removes the registered PID file, if any. lapid returns the first result
// again on repeated calls.
func (l *pidLifecycle) end() error {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.terminating = true
	if l.pf == nil {
		return nil
	}
	return l.pf.Remove()
}

// pidfileRuntime ties the PID file to the process's exit. A nil
// *pidfileRuntime means --pidfile was not given and every method is a no-op.
type pidfileRuntime struct {
	path        string
	diagnostics io.Writer
	lc          pidLifecycle

	termCh   chan os.Signal
	stopCh   chan struct{}
	stopOnce sync.Once

	// finished makes the first exit cause win; endingFlag lets startup see that
	// an exit has already been claimed.
	finished   sync.Once
	endingFlag atomic.Bool
}

// newPidfileRuntime subscribes the termination signals and starts the
// watcher. It returns nil if path is empty (SPEC D-1).
func newPidfileRuntime(path string, diagnostics io.Writer) *pidfileRuntime {
	if path == "" {
		return nil
	}
	rt := &pidfileRuntime{
		path:        path,
		diagnostics: diagnostics,
		termCh:      make(chan os.Signal, 1),
		stopCh:      make(chan struct{}),
	}
	subscribeTermination(rt.termCh, terminationSignals(signalIgnored)...)
	go rt.watch()
	return rt
}

// stopWatching unsubscribes the termination signals. Only the cleanup returned
// to in-process runs calls it, so they leave no subscription behind. The
// process path never does: until the process exits, a termination signal must
// reach the watcher, because with the subscription gone the default action
// would end the process regardless of which exit cause was claimed first.
func (rt *pidfileRuntime) stopWatching() {
	if rt == nil {
		return
	}
	rt.stopOnce.Do(func() {
		signal.Stop(rt.termCh)
		close(rt.stopCh)
	})
}

// publish creates the PID file. created is false, with a nil error, when a
// termination began first and nothing was created.
func (rt *pidfileRuntime) publish() (created bool, err error) {
	if rt == nil {
		return true, nil
	}
	if hookStartup != nil {
		hookStartup()
	}
	if hookPublishEntered != nil {
		hookPublishEntered()
	}
	created, err = rt.lc.publish(rt.path)
	if hookPublishReturned != nil {
		hookPublishReturned()
	}
	if err != nil {
		err = fmt.Errorf("cannot create pidfile: %w", err)
	}
	return created, err
}

// ending reports whether an exit cause has been claimed.
func (rt *pidfileRuntime) ending() bool {
	return rt != nil && rt.endingFlag.Load()
}

// claimCreateFailure claims the exit for a failed PID file creation. It
// returns false if a termination claimed the exit first; the signal then
// decides the outcome and the caller must wait.
func (rt *pidfileRuntime) claimCreateFailure() bool {
	if hookPidfileCreateFailed != nil {
		hookPidfileCreateFailed()
	}
	claimed := false
	rt.finished.Do(func() {
		rt.endingFlag.Store(true)
		claimed = true
	})
	if claimed && hookPidfileFailed != nil {
		hookPidfileFailed()
	}
	return claimed
}

// failureCleanedUp is the test point after the failure path's cleanup.
func (rt *pidfileRuntime) failureCleanedUp() {
	if hookPidfileFailureCleaned != nil {
		hookPidfileFailureCleaned()
	}
}

// begin claims the exit, marks termination as begun under the lifecycle lock
// and removes the PID file. claimed is false if another cause was first.
func (rt *pidfileRuntime) begin() (claimed bool, removeErr error) {
	rt.finished.Do(func() {
		claimed = true
		// Before anything else, so a PID file cannot be published while the
		// removal runs. endingFlag changes inside the critical section so that
		// "termination began" and "publication forbidden" change together.
		rt.lc.stop(func() {
			rt.endingFlag.Store(true)
			if hookTerminationBegan != nil {
				hookTerminationBegan()
			}
		})
		if hookFinishBegan != nil {
			hookFinishBegan()
		}
		removeErr = rt.lc.end()
	})
	return claimed, removeErr
}

// finishNormal is the exit path for every cause that returns a status (end of
// input, downstream disconnect, runtime error): it removes the PID file before
// the caller returns. A removal failure is reported but never changes the
// status. If a termination signal claimed the exit first, the signal decides
// and this does not return.
func (rt *pidfileRuntime) finishNormal(diagnostics io.Writer) {
	if rt == nil {
		return
	}
	claimed, err := rt.begin()
	if !claimed {
		rt.wait()
	}
	if err != nil {
		writePreStartDiagnostic(diagnostics, fmt.Errorf("pidfile: %w", err))
	}
}

// wait blocks until the watcher ends the process by re-raising the signal. It
// is only called after the watcher claimed the exit, and the watcher always
// ends the process.
func (rt *pidfileRuntime) wait() {
	select {}
}

// watch handles the first termination signal. It never waits for stream I/O.
func (rt *pidfileRuntime) watch() {
	select {
	case sig := <-rt.termCh:
		s := sig.(syscall.Signal)
		claimed, err := rt.begin()
		if claimed && err != nil {
			// The process ends right after, so this report may be lost
			// (shared spec C6); it must not delay the exit.
			go func() { _, _ = fmt.Fprintf(rt.diagnostics, "pidfile: %v\n", err) }()
		}
		if hookTerminated != nil {
			hookTerminated()
		}
		if claimed {
			reraise(s)
		}
	case <-rt.stopCh:
	}
}

// reraise ends the process with sig itself, so the parent sees a termination
// by that signal (shared spec C4.1). exit(128+n) is the last resort when the
// signal did not end the process.
func reraise(sig syscall.Signal) {
	signal.Reset(sig)
	_ = syscall.Kill(os.Getpid(), sig)
	time.Sleep(reraiseGrace)
	os.Exit(128 + int(sig))
}

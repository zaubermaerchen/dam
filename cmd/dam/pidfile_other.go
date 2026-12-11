//go:build !(aix || darwin || dragonfly || freebsd || illumos || linux || netbsd || openbsd || solaris)

package main

// This file is the non-Unix counterpart of pidfile_unix.go: lapid cannot
// create PID files on these platforms, so --pidfile is a pre-start error
// (SPEC §7) and the runtime hooks below are never reached with a PID file.

import "io"

const pidfileSupported = false

// pidfileRuntime has no state here; a nil *pidfileRuntime is "no --pidfile".
type pidfileRuntime struct{}

func newPidfileRuntime(path string, diagnostics io.Writer) *pidfileRuntime { return nil }
func (rt *pidfileRuntime) publish() (bool, error)                          { return true, nil }
func (rt *pidfileRuntime) claimCreateFailure() bool                        { return true }
func (rt *pidfileRuntime) finishNormal(diagnostics io.Writer)              {}
func (rt *pidfileRuntime) wait()                                           {}
func (rt *pidfileRuntime) ending() bool                                    { return false }
func (rt *pidfileRuntime) stopWatching()                                   {}
func (rt *pidfileRuntime) failureCleanedUp()                               {}

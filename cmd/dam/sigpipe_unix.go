//go:build aix || darwin || dragonfly || freebsd || illumos || linux || netbsd || openbsd || solaris

package main

// This file subscribes SIGPIPE on Unix and detects downstream disconnects, so
// writes to a closed stdout or stderr surface as EPIPE errors instead of
// terminating the process.

import (
	"errors"
	"os"
	"os/signal"
	"syscall"
)

// subscribeSIGPIPE must run before anything is written to stdout or stderr.
// Go raises SIGPIPE for an EPIPE on fd 1 and fd 2 unless it is subscribed, so
// a closed reader would otherwise kill the process (interface spec C5, G3).
// The subscription itself is what matters: once Notify has been called, the
// runtime no longer terminates the process on SIGPIPE. Notify never blocks and
// drops signals when the channel is full, so nothing needs to read the channel.
// signal.Ignore is deliberately not used: SIG_IGN is inherited by exec'd
// children, while a Notify subscription reverts to the default after exec.
func subscribeSIGPIPE() {
	signal.Notify(make(chan os.Signal, 1), syscall.SIGPIPE)
}

// isDownstreamDisconnect reports whether err is an EPIPE, meaning the reader
// of stdout went away.
func isDownstreamDisconnect(err error) bool {
	return errors.Is(err, syscall.EPIPE)
}

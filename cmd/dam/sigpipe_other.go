//go:build !(aix || darwin || dragonfly || freebsd || illumos || linux || netbsd || openbsd || solaris)

package main

// This file is the non-Unix counterpart of sigpipe_unix.go: these platforms
// have no SIGPIPE and keep the earlier behavior of exiting 1 with a diagnostic.

// subscribeSIGPIPE does nothing: these platforms have no SIGPIPE to subscribe.
func subscribeSIGPIPE() {}

// isDownstreamDisconnect always reports false on non-Unix platforms.
func isDownstreamDisconnect(error) bool { return false }

package main

// This file maps pre-start validation errors to exit status 2 and writes their
// diagnostics so that a closed or stalled stderr cannot change the status or
// keep the process from exiting (SPEC §9; shared spec C3, C6, G3).

import (
	"bytes"
	"fmt"
	"io"
	"strings"
	"time"
)

const (
	// exitFailure is a failure while running (SPEC §9).
	exitFailure = 1
	// exitUsage is a pre-start validation error: the caller's arguments or
	// environment are wrong. Nothing has been read from stdin or written to
	// stdout.
	exitUsage = 2
)

// diagFlushTimeout bounds how long a pre-start diagnostic may delay the exit.
const diagFlushTimeout = 200 * time.Millisecond

// failPreStart reports a pre-start validation error and returns its exit
// status. Every such error goes through here so the status is decided in one
// place.
func failPreStart(diagnostics io.Writer, err error) int {
	writePreStartDiagnostic(diagnostics, err)
	return exitUsage
}

// writePreStartDiagnostic writes err with a single write and waits for it for
// at most diagFlushTimeout. Dam exits right after, so a write still blocked at
// the bound (a full stderr pipe) is abandoned instead of holding the process.
// A closed reader surfaces as an EPIPE error that is ignored; SIGPIPE is
// already subscribed by main (SPEC §10.1 step 1).
//
// Only writers known never to block are written synchronously. Any other
// writer, including ones that merely wrap a pipe, can block, so it gets the
// bounded path.
func writePreStartDiagnostic(w io.Writer, err error) {
	message := fmt.Sprintln(err)
	if neverBlocks(w) {
		_, _ = io.WriteString(w, message)
		return
	}
	done := make(chan struct{})
	go func() {
		defer close(done)
		_, _ = io.WriteString(w, message)
	}()
	timer := time.NewTimer(diagFlushTimeout)
	defer timer.Stop()
	select {
	case <-done:
	case <-timer.C:
	}
}

func neverBlocks(w io.Writer) bool {
	switch w.(type) {
	case *bytes.Buffer, *strings.Builder:
		return true
	}
	return w == io.Discard
}

//go:build !(darwin || dragonfly || freebsd || illumos || linux || netbsd || solaris || windows)

package main

// This file verifies that targets without an event-FD transport (OpenBSD,
// AIX, others) fail --events-fd before reading stdin, with exit 2.

import (
	"bytes"
	"strings"
	"testing"
)

func TestRunRejectsEventsFDOnUnsupportedTargets(t *testing.T) {
	var output, diagnostics bytes.Buffer
	input := &trackingReader{}
	if status := run([]string{"--events-fd=3", "duration:0s"}, input, &output, &diagnostics); status != 2 {
		t.Fatalf("status = %d, want 2; diagnostics = %q", status, diagnostics.String())
	}
	if input.reads != 0 || output.Len() != 0 {
		t.Fatalf("reads = %d, stdout = %q; want none", input.reads, output.String())
	}
	if !strings.Contains(diagnostics.String(), "--events-fd is not supported on this platform") {
		t.Fatalf("diagnostics = %q, want unsupported diagnostic", diagnostics.String())
	}
}

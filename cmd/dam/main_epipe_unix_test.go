//go:build aix || darwin || dragonfly || freebsd || illumos || linux || netbsd || openbsd || solaris

package main

// This file checks the Unix-only EPIPE mapping: an EPIPE on stdout writes is a
// downstream disconnect (0), while an EPIPE on stdin reads is an input error
// (1 with a diagnostic) (SPEC §4.1, §9, §10.2, D-3).

import (
	"fmt"
	"os"
	"strings"
	"syscall"
	"testing"
)

func TestOutputWriteEPIPEExitsZero(t *testing.T) {
	epipe := &os.PathError{Op: "write", Path: "/dev/stdout", Err: syscall.EPIPE}
	tests := []struct {
		name  string
		args  []string
		stdin string
	}{
		{"help", []string{"--help"}, ""},
		{"version", []string{"--version"}, ""},
		{"describe", []string{"--describe"}, ""},
		{"passthrough", []string{"duration:0s"}, "payload"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var diagnostics strings.Builder
			if got := run(tt.args, strings.NewReader(tt.stdin), errorWriter{err: fmt.Errorf("write: %w", epipe)}, &diagnostics); got != 0 {
				t.Fatalf("EPIPE status = %d, want 0", got)
			}
			if diagnostics.Len() != 0 {
				t.Fatalf("EPIPE diagnostics = %q, want none", diagnostics.String())
			}
		})
	}
}

func TestInputReadEPIPEIsNotDownstreamDisconnect(t *testing.T) {
	readErr := &os.PathError{Op: "read", Path: "/dev/stdin", Err: syscall.EPIPE}
	var out, diagnostics strings.Builder
	if got := run([]string{"duration:0s"}, errorReader{err: readErr}, &out, &diagnostics); got != 1 {
		t.Fatalf("stdin EPIPE status = %d, want 1", got)
	}
	if !strings.Contains(diagnostics.String(), "broken pipe") {
		t.Fatalf("diagnostics = %q, want a broken pipe diagnostic", diagnostics.String())
	}
}

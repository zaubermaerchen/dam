package main

// This file checks that a non-EPIPE stdout write failure keeps exit status 1
// with a diagnostic on every platform (SPEC §10.2, D-3).

import (
	"errors"
	"strings"
	"testing"
)

func TestOutputWriteFailureOtherErrorExitsOne(t *testing.T) {
	other := errors.New("disk on fire")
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
			if got := run(tt.args, strings.NewReader(tt.stdin), errorWriter{err: other}, &diagnostics); got != 1 {
				t.Fatalf("other error status = %d, want 1", got)
			}
			if !strings.Contains(diagnostics.String(), other.Error()) {
				t.Fatalf("diagnostics = %q, want %q", diagnostics.String(), other)
			}
		})
	}
}

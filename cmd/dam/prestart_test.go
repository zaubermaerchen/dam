package main

// This file verifies in-process that pre-start diagnostics cannot keep run
// from returning 2 (SPEC §9; shared spec C3).

import (
	"io"
	"testing"
	"time"
)

// A writer that is not an *os.File can block too (for example a wrapper
// around a pipe), so only known non-blocking writers may be written
// synchronously.
func TestPreStartDiagnosticDoesNotWaitForStalledWriter(t *testing.T) {
	reader, writer := io.Pipe()
	t.Cleanup(func() { _ = reader.Close(); _ = writer.Close() })

	for name, args := range map[string][]string{
		"argument error":  {"no-such-condition"},
		"events-fd error": {"--events-fd=999999", "duration:0s"},
	} {
		t.Run(name, func(t *testing.T) {
			done := make(chan int, 1)
			input := &trackingReader{}
			go func() { done <- run(args, input, io.Discard, writer) }()
			select {
			case status := <-done:
				if status != 2 {
					t.Fatalf("status = %d, want 2", status)
				}
			case <-time.After(testTimeout):
				t.Fatal("run blocked on a stalled diagnostic writer")
			}
			if input.reads != 0 {
				t.Fatalf("read stdin %d times", input.reads)
			}
		})
	}
}

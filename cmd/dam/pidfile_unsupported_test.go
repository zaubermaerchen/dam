//go:build !(aix || darwin || dragonfly || freebsd || illumos || linux || netbsd || openbsd || solaris)

package main

// This file verifies that platforms where lapid cannot create PID files reject
// --pidfile before start and report no pidfile capability (SPEC §2, §7, §8).

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestPidfileIsRejectedWhereUnsupported(t *testing.T) {
	path := filepath.Join(t.TempDir(), "dam.pid")
	for _, args := range [][]string{
		{"--pidfile", path, "duration:0s"},
		{"duration:0s", "--pidfile=" + path},
	} {
		input := &trackingReader{}
		var output, diagnostics bytes.Buffer
		if status := run(args, input, &output, &diagnostics); status != 2 {
			t.Fatalf("run(%q) status = %d, want 2", args, status)
		}
		if output.Len() != 0 || input.reads != 0 {
			t.Fatalf("run(%q) wrote %q or read stdin %d times", args, output.String(), input.reads)
		}
		if !strings.Contains(diagnostics.String(), "--pidfile is not supported on this platform") {
			t.Fatalf("diagnostics = %q, want an unsupported-platform message", diagnostics.String())
		}
		if _, err := os.Lstat(path); err == nil {
			t.Fatal("PID file was created on an unsupported platform")
		}
	}
}

func TestPidfileCapabilityIsAbsentWhereUnsupported(t *testing.T) {
	if pidfileSupported || newDescription().Capabilities.Pidfile {
		t.Fatal("pidfile is reported as supported on an unsupported platform")
	}
}

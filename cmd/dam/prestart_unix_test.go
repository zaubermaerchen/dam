//go:build aix || darwin || dragonfly || freebsd || illumos || linux || netbsd || openbsd || solaris

package main

// This file verifies, with real processes, that pre-start validation errors
// exit with 2 whatever the state of stderr (SPEC §9; shared spec C3, G3).

import (
	"errors"
	"os"
	"path/filepath"
	"syscall"
	"testing"
)

// fullPipeWriter returns the write end of a pipe whose buffer is full and
// whose read end stays open and unread, so a blocking write to it never
// completes. The write end is left in blocking mode for the child.
func fullPipeWriter(t *testing.T) *os.File {
	t.Helper()
	reader, writer, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = reader.Close(); _ = writer.Close() })
	// Fd() switches the file to blocking mode; the descriptor is then driven
	// directly with syscall so no poller is involved.
	fd := int(writer.Fd())
	if err := syscall.SetNonblock(fd, true); err != nil {
		t.Fatal(err)
	}
	chunk := make([]byte, 4096)
	for {
		if _, err := syscall.Write(fd, chunk); err != nil {
			if errors.Is(err, syscall.EAGAIN) {
				break
			}
			if errors.Is(err, syscall.EINTR) {
				continue
			}
			t.Fatal(err)
		}
	}
	// The open file description is shared with the child, so this makes the
	// child's stderr writes block.
	if err := syscall.SetNonblock(fd, false); err != nil {
		t.Fatal(err)
	}
	return writer
}

// regularFile returns an open regular file under t.TempDir(), which is not a
// valid --events-fd target.
func regularFile(t *testing.T) *os.File {
	t.Helper()
	f, err := os.Create(filepath.Join(t.TempDir(), "events"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = f.Close() })
	return f
}

func TestPreStartErrorsExitTwoWhateverStderrIs(t *testing.T) {
	stderrs := []struct {
		name string
		open func(*testing.T) *os.File
	}{
		{"closed reader", closedPipeWriter},
		{"full pipe", fullPipeWriter},
	}
	cases := []struct {
		name   string
		args   string
		extras func(*testing.T) []*os.File
	}{
		{"unknown condition", "no-such-condition", nil},
		{"unknown option", "--no-such-option duration:1s", nil},
		{"events-fd above int32", "--events-fd 4294967299 duration:1s", nil},
		{"describe with extra argument", "--describe duration:1s", nil},
		{"events-fd rejected descriptor", "--events-fd 3 duration:0s", func(t *testing.T) []*os.File { return []*os.File{regularFile(t)} }},
	}
	for _, stderr := range stderrs {
		for _, tt := range cases {
			t.Run(stderr.name+"/"+tt.name, func(t *testing.T) {
				var extra []*os.File
				if tt.extras != nil {
					extra = tt.extras(t)
				}
				stdout := stderrFile(t)
				status := runDownstreamHelperWithFiles(t, tt.args, "input", stdout, stderr.open(t), extra)
				if status.Signaled() {
					t.Fatalf("killed by signal %v, want exit 2", status.Signal())
				}
				if !status.Exited() || status.ExitStatus() != 2 {
					t.Fatalf("status = %v, want exit 2", status)
				}
				assertEmptyFile(t, stdout)
			})
		}
	}
}

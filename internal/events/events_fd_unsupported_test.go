//go:build !(darwin || dragonfly || freebsd || illumos || linux || netbsd || solaris || windows)

package events

// This file locks that targets without an event-FD transport (OpenBSD, AIX,
// others) reject --events-fd with a clear error (SPEC §6.3).

import (
	"errors"
	"strings"
	"testing"
)

func TestNewRejectsEventsFDOnUnsupportedTargets(t *testing.T) {
	if Supported() {
		t.Fatal("Supported() = true on a target without an event-FD transport")
	}
	fd := 3
	sink, err := New(&fd, nil)
	if sink != nil || !errors.Is(err, ErrUnsupported) {
		t.Fatalf("New = %v, %v; want nil, ErrUnsupported", sink, err)
	}
	if !strings.Contains(err.Error(), "--events-fd is not supported on this platform") {
		t.Fatalf("error = %q, want unsupported diagnostic", err)
	}
	if sink, err := New(nil, nil); sink != nil || err != nil {
		t.Fatalf("New(nil) = %v, %v; want nil, nil", sink, err)
	}
}

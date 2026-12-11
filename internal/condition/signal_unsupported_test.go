//go:build windows || (!aix && !darwin && !dragonfly && !freebsd && !illumos && !linux && !netbsd && !openbsd && !solaris)

package condition

// This file locks that an unsupported signal condition surfaces as
// ErrSignalUnsupported, which the runtime maps to a pre-start error (SPEC §9).

import (
	"errors"
	"testing"
)

func TestStartReportsUnsupportedSignal(t *testing.T) {
	engine, err := New([]Group{{Members: []Condition{{Kind: "signal", Source: "SIGUSR1"}}}}, Options{})
	if err != nil {
		t.Fatal(err)
	}
	if err := engine.Start(); !errors.Is(err, ErrSignalUnsupported) {
		t.Fatalf("Start error = %v, want ErrSignalUnsupported", err)
	}
}

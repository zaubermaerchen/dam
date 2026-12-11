//go:build windows

package condition

// This file keeps the duration and version paths buildable on Windows while
// rejecting the Unix-only signal release option explicitly.

type releaseMonitor struct{}

func signalReleaseSupported() bool { return false }

func newReleaseMonitor(configured []string, _ *Engine) (*releaseMonitor, error) {
	if len(configured) != 0 {
		return nil, ErrSignalUnsupported
	}
	return &releaseMonitor{}, nil
}

func (*releaseMonitor) Close() {}

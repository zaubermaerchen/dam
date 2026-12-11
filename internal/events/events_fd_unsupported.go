//go:build !(darwin || dragonfly || freebsd || illumos || linux || netbsd || solaris || windows)

package events

// This file covers targets without an event-FD transport: OpenBSD and AIX,
// where syscall cannot call fcntl(2) (SPEC §6.3), and targets that are neither
// Unix-like nor Windows. --events-fd is a pre-start validation error there.

// Supported reports whether this target has an event-FD transport.
func Supported() bool { return false }

func openEventFD(fd int) (eventFD, error) {
	return nil, ErrUnsupported
}

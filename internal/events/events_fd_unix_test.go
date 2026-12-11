//go:build darwin || dragonfly || freebsd || illumos || linux || netbsd || solaris

package events

// This file locks Unix descriptor ownership and flag restoration at the
// transport boundary.

import (
	"os"
	"syscall"
	"testing"
)

func TestUnixEventFDRequiresAlreadyNonblockingPipe(t *testing.T) {
	for _, test := range []struct {
		name        string
		nonblocking bool
	}{
		{name: "blocking"},
		{name: "nonblocking", nonblocking: true},
	} {
		t.Run(test.name, func(t *testing.T) {
			readEnd, file, err := os.Pipe()
			if err != nil {
				t.Fatalf("create event pipe: %v", err)
			}
			defer readEnd.Close()
			defer file.Close()
			callerFD := int(file.Fd())
			if test.nonblocking {
				if err := syscall.SetNonblock(callerFD, true); err != nil {
					t.Fatalf("make event fd nonblocking: %v", err)
				}
			}
			before, err := eventFDFlags(callerFD)
			if err != nil {
				t.Fatalf("read original event fd flags: %v", err)
			}
			writer, err := openEventFD(callerFD)
			if !test.nonblocking {
				if err == nil {
					writer.Close()
					t.Fatal("blocking event pipe unexpectedly accepted")
				}
				return
			}
			if err != nil {
				t.Fatalf("open event fd: %v", err)
			}
			if _, err := writer.Write([]byte("event")); err != nil {
				t.Fatalf("write event: %v", err)
			}
			if err := writer.Close(); err != nil {
				t.Fatalf("close event fd: %v", err)
			}
			after, err := eventFDFlags(callerFD)
			if err != nil {
				t.Fatalf("read restored event fd flags: %v", err)
			}
			if after&syscall.O_NONBLOCK != before&syscall.O_NONBLOCK {
				t.Fatalf("event fd blocking mode after write = %#x, want original %#x", after&syscall.O_NONBLOCK, before&syscall.O_NONBLOCK)
			}
		})
	}
}

func TestUnixEventFDRejectsRegularFile(t *testing.T) {
	file, err := os.CreateTemp(t.TempDir(), "dam-events-")
	if err != nil {
		t.Fatal(err)
	}
	defer file.Close()
	if err := syscall.SetNonblock(int(file.Fd()), true); err != nil {
		t.Fatal(err)
	}
	if writer, err := openEventFD(int(file.Fd())); err == nil {
		writer.Close()
		t.Fatal("regular event file unexpectedly accepted")
	}
}

func TestUnixEventFDWriteRejectsChangedBlockingMode(t *testing.T) {
	readEnd, writeEnd, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	defer readEnd.Close()
	defer writeEnd.Close()
	callerFD := int(writeEnd.Fd())
	if err := syscall.SetNonblock(callerFD, true); err != nil {
		t.Fatal(err)
	}
	writer, err := openEventFD(callerFD)
	if err != nil {
		t.Fatal(err)
	}
	defer writer.Close()
	if err := syscall.SetNonblock(callerFD, false); err != nil {
		t.Fatal(err)
	}
	if _, err := writer.Write([]byte("event")); err == nil {
		t.Fatal("write accepted pipe changed to blocking mode")
	}
	flags, err := eventFDFlags(callerFD)
	if err != nil {
		t.Fatal(err)
	}
	if flags&syscall.O_NONBLOCK != 0 {
		t.Fatal("event writer changed caller's blocking mode")
	}
}

func eventFDDescriptorFlags(t *testing.T, fd int) int {
	t.Helper()
	flags, _, errno := syscall.Syscall(syscall.SYS_FCNTL, uintptr(fd), uintptr(syscall.F_GETFD), 0)
	if errno != 0 {
		t.Fatalf("F_GETFD(%d): %v", fd, errno)
	}
	return int(flags)
}

func TestUnixEventFDSetsCloseOnExecOnCallerAndDuplicate(t *testing.T) {
	readEnd, file, err := os.Pipe()
	if err != nil {
		t.Fatalf("create event pipe: %v", err)
	}
	defer readEnd.Close()
	defer file.Close()
	callerFD := int(file.Fd())
	if err := syscall.SetNonblock(callerFD, true); err != nil {
		t.Fatalf("make event fd nonblocking: %v", err)
	}
	// os.Pipe already sets FD_CLOEXEC; clear it so the effect of
	// openEventFD is observable. A caller may well pass an inheritable fd.
	if _, _, errno := syscall.Syscall(syscall.SYS_FCNTL, uintptr(callerFD), uintptr(syscall.F_SETFD), 0); errno != 0 {
		t.Fatalf("clear FD_CLOEXEC: %v", errno)
	}
	statusBefore, err := eventFDFlags(callerFD)
	if err != nil {
		t.Fatalf("read status flags: %v", err)
	}
	t.Cleanup(func() { _ = syscall.SetNonblock(callerFD, statusBefore&syscall.O_NONBLOCK != 0) })

	writer, err := openEventFD(callerFD)
	if err != nil {
		t.Fatalf("openEventFD: %v", err)
	}
	defer writer.Close()

	if eventFDDescriptorFlags(t, callerFD)&syscall.FD_CLOEXEC == 0 {
		t.Fatal("caller descriptor lacks FD_CLOEXEC")
	}
	if eventFDDescriptorFlags(t, writer.(*unixEventFD).fd)&syscall.FD_CLOEXEC == 0 {
		t.Fatal("duplicate descriptor lacks FD_CLOEXEC")
	}
	statusAfter, err := eventFDFlags(callerFD)
	if err != nil {
		t.Fatalf("read status flags: %v", err)
	}
	if statusAfter != statusBefore {
		t.Fatalf("status flags changed from %#x to %#x", statusBefore, statusAfter)
	}
}

func TestUnixEventFDLeavesRejectedDescriptorUntouched(t *testing.T) {
	readEnd, file, err := os.Pipe()
	if err != nil {
		t.Fatalf("create event pipe: %v", err)
	}
	defer readEnd.Close()
	defer file.Close()
	callerFD := int(file.Fd()) // blocking, so rejected
	if _, _, errno := syscall.Syscall(syscall.SYS_FCNTL, uintptr(callerFD), uintptr(syscall.F_SETFD), 0); errno != 0 {
		t.Fatalf("clear FD_CLOEXEC: %v", errno)
	}
	if _, err := openEventFD(callerFD); err == nil {
		t.Fatal("blocking descriptor unexpectedly accepted")
	}
	if eventFDDescriptorFlags(t, callerFD)&syscall.FD_CLOEXEC != 0 {
		t.Fatal("rejected descriptor was modified")
	}
}

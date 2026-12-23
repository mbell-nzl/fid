package journal

import (
	"os"
	"testing"

	"golang.org/x/sys/unix"
)

func TestProjectionIdentityClosePreservesRecordLocks(t *testing.T) {
	t.Parallel()
	file, err := os.CreateTemp(t.TempDir(), "projection-")
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = file.Close() }()
	lock := unix.Flock_t{Type: unix.F_RDLCK, Len: 1}
	if err := unix.FcntlFlock(file.Fd(), unix.F_SETLK, &lock); err != nil {
		t.Fatal(err)
	}
	reference, err := openProjectionIdentity(file.Name())
	if err != nil {
		t.Fatal(err)
	}
	if err := reference.Close(); err != nil {
		t.Fatal(err)
	}
	// An open-file-description lock request conflicts with a process lock
	// even when this test owns both, so the probe needs no other process.
	probe := unix.Flock_t{Type: unix.F_WRLCK, Len: 1}
	if err := unix.FcntlFlock(file.Fd(), unix.F_OFD_GETLK, &probe); err != nil {
		t.Fatal(err)
	}
	if probe.Type != unix.F_RDLCK {
		t.Fatal("closing the projection reference released the process's record lock")
	}
}

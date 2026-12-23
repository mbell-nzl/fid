//go:build !linux

package journal

import (
	"os"

	"golang.org/x/sys/unix"
)

func openProjectionIdentity(path string) (*os.File, error) {
	return os.OpenFile(path, os.O_RDONLY|unix.O_NONBLOCK, 0)
}

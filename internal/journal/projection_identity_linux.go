package journal

import (
	"os"

	"golang.org/x/sys/unix"
)

func openProjectionIdentity(path string) (*os.File, error) {
	// A path-only descriptor pins the inode without interfering with SQLite's
	// process-scoped POSIX record locks when the descriptor closes.
	return os.OpenFile(path, unix.O_PATH, 0)
}

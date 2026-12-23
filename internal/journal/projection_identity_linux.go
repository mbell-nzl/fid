package journal

import (
	"os"

	"golang.org/x/sys/unix"
)

func projectionIdentity(path string) (os.FileInfo, *os.File, error) {
	file, err := openProjectionIdentity(path)
	if err != nil {
		return nil, nil, err
	}
	info, err := file.Stat()
	return info, file, err
}

func openProjectionIdentity(path string) (*os.File, error) {
	// A path-only descriptor pins the inode without interfering with SQLite's
	// process-scoped POSIX record locks when the descriptor closes.
	return os.OpenFile(path, unix.O_PATH, 0)
}

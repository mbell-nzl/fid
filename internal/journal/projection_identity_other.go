//go:build !linux

package journal

import "os"

func projectionIdentity(path string) (os.FileInfo, *os.File, error) {
	// Closing an ordinary descriptor could release SQLite's record locks on
	// the same inode. Let SQLite reopen the file for the second read instead.
	info, err := os.Stat(path)
	return info, nil, err
}

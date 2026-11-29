// Package operationlock serializes external work without holding the journal's
// write lock. Files remain in place: unlinking a flock file would let another
// process lock a different inode. The kernel releases ownership on process exit.
package operationlock

import (
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"time"

	"github.com/mbell-nzl/fid/internal/config"
	"golang.org/x/sys/unix"
)

func Acquire(ctx context.Context, root, key string) (func(), error) {
	// Coordination is beside the canonical ledger, so backup/restore compares
	// the same ledger contents without copying transient lock inodes.
	dir := filepath.Join(filepath.Dir(config.LedgerDir(root)), "fid-operations")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return nil, fmt.Errorf("create operation lock directory: %w", err)
	}
	path := filepath.Join(dir, fmt.Sprintf("%x.lock", sha256.Sum256([]byte(key))))
	file, err := os.OpenFile(path, os.O_CREATE|os.O_RDWR, 0o600)
	if err != nil {
		return nil, fmt.Errorf("open operation lock: %w", err)
	}
	for {
		if err := ctx.Err(); err != nil {
			_ = file.Close()
			return nil, err
		}
		err = unix.Flock(int(file.Fd()), unix.LOCK_EX|unix.LOCK_NB)
		if err == nil {
			return func() { _ = file.Close() }, nil
		}
		if !errors.Is(err, unix.EWOULDBLOCK) && !errors.Is(err, unix.EINTR) {
			_ = file.Close()
			return nil, fmt.Errorf("acquire operation lock: %w", err)
		}
		timer := time.NewTimer(10 * time.Millisecond)
		select {
		case <-ctx.Done():
			timer.Stop()
			_ = file.Close()
			return nil, ctx.Err()
		case <-timer.C:
		}
	}
}

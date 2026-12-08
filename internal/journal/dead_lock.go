package journal

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"golang.org/x/sys/unix"
)

// Diagnose only a positively absent local process. A reused PID, a foreign
// host, unreadable metadata or a denied probe is not proof of an abandoned
// lock. Never remove the directory here: another writer could replace it
// between our observation and removal.
func deadOwnerRecovery(lockPath string) string {
	metadata, err := readLockMetadata(lockPath)
	if err != nil || metadata.PID <= 0 || metadata.Hostname == "" {
		return ""
	}
	hostname, err := os.Hostname()
	if err != nil || hostname != metadata.Hostname {
		return ""
	}
	if err := unix.Kill(metadata.PID, 0); !errors.Is(err, unix.ESRCH) {
		return ""
	}
	// Remove only the known metadata and then the empty directory. Shell
	// quoting keeps spaces, quotes and metacharacters in paths literal.
	recovery := "rm -- " + quoteLockPath(filepath.Join(lockPath, lockMetadataFileName)) + " && rmdir -- " + quoteLockPath(lockPath)
	return fmt.Sprintf("recorded owner PID %d on %q (command %q, started %s) no longer exists. "+
		"Stop all fid processes using this ledger and inspect the journal tail before running: %s. "+
		"Then run fid maintenance check from the project's worktree before retrying; if it fails, keep writers stopped and repair or restore the journal",
		metadata.PID, metadata.Hostname, metadata.Command, metadata.StartedAt.UTC().Format(time.RFC3339), recovery)
}

func quoteLockPath(path string) string {
	if utf8.ValidString(path) && !strings.ContainsFunc(path, unicode.IsControl) {
		return "'" + strings.ReplaceAll(path, "'", "'\"'\"'") + "'"
	}
	// Encode unsafe paths before Human/JSON rendering can change their bytes.
	// POSIX printf decodes these octal escapes inside a quoted shell word.
	// Both callers append owner.json or write.lock, so command substitution
	// cannot strip trailing newlines from the resulting path.
	var encoded strings.Builder
	for i := range len(path) {
		_, _ = fmt.Fprintf(&encoded, `\0%03o`, path[i])
	}
	return `"$(printf '%b' '` + encoded.String() + `')"`
}

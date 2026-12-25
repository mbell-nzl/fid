package config

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"syscall"
)

// CheckLedgerAccess checks the ledger and its members before the caller
// opens any of them or acquires a write lock. A copy can have a separate
// root but still share files with a protected ledger through links.
func CheckLedgerAccess(getenv func(string) string, ledger string) error {
	stamp := currentBuildStamp()
	record, err := unacceptedProtection(getenv, stamp)
	if err != nil || len(record.Ledgers) == 0 || ledger == "" {
		return err
	}
	canonical, err := record.checkPathAccess(stamp, ledger)
	if err != nil {
		return err
	}
	return record.checkLedgerMembers(stamp, canonical, make(map[string]bool))
}

func (record AcceptedBuilds) checkLedgerMembers(stamp buildStamp, root string, visited map[string]bool) error {
	return filepath.WalkDir(root, func(path string, entry fs.DirEntry, err error) error {
		if errors.Is(err, os.ErrNotExist) {
			// An absent ledger or a transient SQLite/lock member is fine.
			return nil
		}
		if err != nil {
			return unavailableAcceptance(err)
		}
		if protected := record.ledgerContaining(path); protected != "" {
			return record.refusal(stamp, "protected ledger "+protected)
		}
		if entry.IsDir() {
			if visited[path] {
				return filepath.SkipDir
			}
			visited[path] = true
		}
		if entry.Type()&os.ModeSymlink == 0 {
			return record.checkHardLink(stamp, path)
		}
		resolved, err := record.checkPathAccess(stamp, path)
		if err != nil {
			return err
		}
		// Follow a directory alias only after checking its target, and
		// inspect its members too. The visited set handles directory loops.
		return record.checkLedgerMembers(stamp, resolved, visited)
	})
}

// Resolved paths alone cannot identify a hard link. Only files with more
// than one directory entry need an identity comparison with protected files.
// Inspect metadata only, without opening journal or projection files.
func (record AcceptedBuilds) checkHardLink(stamp buildStamp, path string) error {
	info, err := os.Stat(path)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return unavailableAcceptance(err)
	}
	if !info.Mode().IsRegular() {
		return nil
	}
	if stat, ok := info.Sys().(*syscall.Stat_t); ok && stat.Nlink < 2 {
		return nil
	}
	for _, ledger := range record.Ledgers {
		err := filepath.WalkDir(ledger, func(_ string, entry fs.DirEntry, err error) error {
			if errors.Is(err, os.ErrNotExist) {
				return nil
			}
			if err != nil {
				return unavailableAcceptance(err)
			}
			if !entry.Type().IsRegular() {
				return nil
			}
			member, err := entry.Info()
			if errors.Is(err, os.ErrNotExist) {
				return nil
			}
			if err != nil {
				return unavailableAcceptance(err)
			}
			if os.SameFile(info, member) {
				return record.refusal(stamp, "hard link to protected ledger "+ledger)
			}
			return nil
		})
		if err != nil {
			return err
		}
	}
	return nil
}

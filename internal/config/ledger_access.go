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
	canonical, err := record.checkPathWithLinkedProtection(stamp, ledger)
	if err != nil {
		return err
	}
	return record.checkLedgerMembers(stamp, canonical, make(map[string]bool))
}

// Inspect protected-side links as well as candidate-side links. A copy that
// preserves a link to an external journal still shares the live journal.
// Keep the recorded roots and add resolved targets for this guard only.
func (record *AcceptedBuilds) checkPathWithLinkedProtection(stamp buildStamp, path string) (string, error) {
	canonical, err := record.checkPathAccess(stamp, path)
	if err != nil {
		return "", err
	}
	locations := append([]string(nil), record.Ledgers...)
	visited := make(map[string]bool)
	for _, ledger := range record.Ledgers {
		if err := collectLinkedLocations(ledger, &locations, visited); err != nil {
			return "", unavailableAcceptance(err)
		}
		if err := collectProjectionSidecars(ledger, &locations, visited); err != nil {
			return "", unavailableAcceptance(err)
		}
	}
	if len(locations) == len(record.Ledgers) {
		return canonical, nil
	}
	record.Ledgers = locations
	return record.checkPathAccess(stamp, path)
}

// Walk directory metadata, following links to discover their targets, even
// when the target does not yet exist. Visit each directory at most once so
// links back to an ancestor do not cause unbounded recursion.
func collectLinkedLocations(root string, locations *[]string, visited map[string]bool) error {
	canonical, err := canonicalLedgerPath(root)
	if err != nil {
		return err
	}
	if canonical != root {
		*locations = append(*locations, canonical)
	}
	return filepath.WalkDir(canonical, func(path string, entry fs.DirEntry, err error) error {
		if errors.Is(err, os.ErrNotExist) {
			return nil
		}
		if err != nil {
			return err
		}
		if entry.IsDir() {
			if visited[path] {
				return filepath.SkipDir
			}
			visited[path] = true
		}
		if entry.Type()&os.ModeSymlink != 0 {
			return collectLinkedLocations(path, locations, visited)
		}
		return nil
	})
}

// SQLite resolves the database path before placing its rollback journal,
// WAL and shared memory files beside it. For a linked projection those
// locations may be outside the ledger, and may not exist between commands.
func collectProjectionSidecars(ledger string, locations *[]string, visited map[string]bool) error {
	projection := filepath.Join(ledger, DatabaseFileName)
	canonical, err := canonicalLedgerPath(projection)
	if err != nil || canonical == projection {
		return err
	}
	for _, suffix := range []string{"-journal", "-wal", "-shm"} {
		path := canonical + suffix
		*locations = append(*locations, path)
		if err := collectLinkedLocations(path, locations, visited); err != nil {
			return err
		}
	}
	return nil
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
		if protected := record.overlappingLedger(path); protected != "" {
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

package config

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"syscall"
)

// CheckLedgerAccess checks the ledger and its members before the caller
// opens any of them or acquires a write lock. A copy can have a separate
// root but still share files with a protected ledger through links.
func CheckLedgerAccess(getenv func(string) string, ledger string) error {
	stamp := currentBuildStamp()
	record, err := unacceptedProtection(getenv, &stamp)
	if err != nil || len(record.Ledgers) == 0 || ledger == "" {
		return err
	}
	canonical, err := record.checkPathWithLinkedProtection(stamp, ledger)
	if err != nil {
		return err
	}
	sidecars, err := linkedProjectionSidecars(canonical)
	if err != nil {
		return unavailableAcceptance(err)
	}
	for _, path := range sidecars {
		if _, err := record.checkPathAccess(stamp, path); err != nil {
			return err
		}
	}
	return record.checkLedgerMembers(stamp, canonical, make(map[string]bool))
}

// Keep the registered locations even if a protected root cannot currently
// be inspected. Discover additional aliases wherever metadata is accessible.
// Ordinary independent files need no identity comparison with these roots.
func (record *AcceptedBuilds) checkPathWithLinkedProtection(stamp buildStamp, path string) (string, error) {
	ledgers := record.Ledgers
	record.Ledgers = append(slices.Clone(ledgers), record.LinkedLocations...)
	if _, err := record.checkPathLocation(stamp, path); err != nil {
		return "", err
	}
	locations := collectProtectedLocations(ledgers, record.LinkedLocations)
	record.Ledgers = append(record.Ledgers, locations.paths...)
	record.inaccessible = locations.inaccessible
	return record.checkPathAccess(stamp, path)
}

type linkedLocations struct {
	paths        []string
	visited      map[string]bool
	inaccessible error
}

func collectProtectedLocations(ledgers, known []string) linkedLocations {
	locations := linkedLocations{visited: make(map[string]bool)}
	for _, ledger := range ledgers {
		locations.collect(ledger)
		locations.collectProjectionSidecars(ledger)
	}
	// Recorded external directories can still be available when the
	// original ledger directory is inaccessible.
	for _, path := range known {
		locations.collect(path)
	}
	return locations
}

// Remember unreadable locations without preventing inspection of the rest.
// Installation of a new protected ledger requires a complete collection.
// At access time, the recorded paths still apply, and uncertain file aliases
// can be refused without blocking ordinary independent files.
func (locations *linkedLocations) noteInspectionError(err error) {
	if err != nil && !errors.Is(err, os.ErrNotExist) && locations.inaccessible == nil {
		locations.inaccessible = err
	}
}

// Walk directory metadata, following links to discover their targets, even
// when the target does not yet exist. Visit each directory at most once so
// links back to an ancestor do not cause unbounded recursion.
func (locations *linkedLocations) collect(root string) {
	canonical, err := canonicalLedgerPath(root)
	if err != nil {
		locations.noteInspectionError(err)
		return
	}
	if canonical != root {
		locations.paths = append(locations.paths, canonical)
	}
	err = filepath.WalkDir(canonical, func(path string, entry fs.DirEntry, err error) error {
		if err != nil {
			locations.noteInspectionError(err)
			return nil
		}
		if entry.IsDir() {
			if locations.visited[path] {
				return filepath.SkipDir
			}
			locations.visited[path] = true
		}
		if entry.Type()&os.ModeSymlink != 0 {
			locations.collect(path)
		}
		return nil
	})
	locations.noteInspectionError(err)
}

// SQLite resolves the database path before placing its rollback journal,
// WAL and shared memory files beside it. For a linked projection those
// locations may be outside the ledger, and may not exist between commands.
func (locations *linkedLocations) collectProjectionSidecars(ledger string) {
	sidecars, err := linkedProjectionSidecars(ledger)
	if err != nil {
		locations.noteInspectionError(err)
		return
	}
	for _, path := range sidecars {
		locations.paths = append(locations.paths, path)
		locations.collect(path)
	}
}

func linkedProjectionSidecars(ledger string) ([]string, error) {
	projection := filepath.Join(ledger, DatabaseFileName)
	canonical, err := canonicalLedgerPath(projection)
	if err != nil || canonical == projection {
		return nil, err
	}
	return []string{canonical + "-journal", canonical + "-wal", canonical + "-shm"}, nil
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
	if record.inaccessible != nil {
		return unavailableAcceptance(record.inaccessible)
	}
	return nil
}

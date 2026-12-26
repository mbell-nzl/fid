package config

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"unicode/utf8"

	"golang.org/x/sys/unix"
)

// ProtectedLedger binds a ledger directory to the project ID naming its
// backup folder. The ID is obtained from the project's working-tree identity.
type ProtectedLedger struct {
	Path         string
	BackupFolder string
}

// AcceptBuild records the running, clean, VCS-stamped build. Installing
// another executable keeps the previous accepted build and all protected projects.
// Repeating an install of the same executable preserves the rollback build.
func AcceptBuild(protected []ProtectedLedger) (AcceptedBuilds, error) {
	return acceptBuild(os.Getenv, currentBuildStamp(), protected)
}

func acceptBuild(getenv func(string) string, stamp buildStamp, protected []ProtectedLedger) (AcceptedBuilds, error) {
	if !stamp.clean() {
		return AcceptedBuilds{}, &BuildAccessError{
			Reason:  "unaccepted-build",
			Message: fmt.Sprintf("fid build %s cannot be accepted", stamp.description()),
			Detail:  "install a build with a clean VCS commit stamp",
		}
	}
	if err := stamp.identify(); err != nil {
		return AcceptedBuilds{}, err
	}
	path, err := acceptedBuildPath(getenv)
	if err != nil {
		return AcceptedBuilds{}, err
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return AcceptedBuilds{}, fmt.Errorf("create fid settings directory: %w", err)
	}
	// Serialize installers while reading and replacing the record. Readers
	// need no lock because publication of the complete record is atomic.
	lock, err := os.OpenFile(path+".lock", os.O_CREATE|os.O_RDWR, 0o600)
	if err != nil {
		return AcceptedBuilds{}, fmt.Errorf("open acceptance lock: %w", err)
	}
	if err := unix.Flock(int(lock.Fd()), unix.LOCK_EX|unix.LOCK_NB); err != nil {
		closeConfigFile(lock)
		return AcceptedBuilds{}, fmt.Errorf("lock acceptance for installation: %w", err)
	}
	defer releaseAcceptanceLock(lock)
	record, err := readAcceptedBuilds(path)
	if err != nil {
		return AcceptedBuilds{}, err
	}
	if err := record.addProtection(protected); err != nil {
		return AcceptedBuilds{}, err
	}
	if stamp.digest != record.CurrentDigest {
		record.Previous, record.PreviousDigest = record.Current, record.CurrentDigest
		record.Current, record.CurrentDigest = stamp.revision, stamp.digest
	}
	if err := record.validate(); err != nil {
		return AcceptedBuilds{}, err
	}
	payload, err := json.MarshalIndent(record, "", "  ")
	if err != nil {
		return AcceptedBuilds{}, fmt.Errorf("encode accepted build: %w", err)
	}
	if err := writeStringConfig(path, string(payload)+"\n", 0o600, true); err != nil {
		return AcceptedBuilds{}, err
	}
	directory, err := os.Open(filepath.Dir(path))
	if err != nil {
		return AcceptedBuilds{}, fmt.Errorf("open acceptance directory: %w", err)
	}
	defer closeConfigFile(directory)
	if err := directory.Sync(); err != nil {
		return AcceptedBuilds{}, fmt.Errorf("sync acceptance directory: %w", err)
	}
	return record, nil
}

// Explicitly unlock before closing. A concurrently forked subprocess may
// briefly share the open file description until it execs, even with CLOEXEC.
func releaseAcceptanceLock(lock *os.File) {
	_ = unix.Flock(int(lock.Fd()), unix.LOCK_UN)
	closeConfigFile(lock)
}

func (record *AcceptedBuilds) addProtection(protected []ProtectedLedger) error {
	requested := make([]string, 0, len(protected))
	for _, ledger := range protected {
		if !filepath.IsAbs(ledger.Path) || !utf8.ValidString(ledger.Path) {
			return fmt.Errorf("protected ledger path must be absolute, valid UTF-8: %q", ledger.Path)
		}
		if !validBackupProjectID(ledger.BackupFolder) {
			return fmt.Errorf("invalid protected backup folder %q", ledger.BackupFolder)
		}
		canonical, err := canonicalLedgerPath(ledger.Path)
		if err != nil {
			return err
		}
		if !utf8.ValidString(canonical) {
			return fmt.Errorf("resolved protected ledger path must be valid UTF-8: %q", canonical)
		}
		if err := verifyProtectedLedgerIdentity(canonical, ledger.BackupFolder); err != nil {
			return err
		}
		record.Ledgers = append(record.Ledgers, canonical)
		record.BackupFolders = append(record.BackupFolders, ledger.BackupFolder)
		requested = append(requested, canonical)
	}
	slices.Sort(record.Ledgers)
	record.Ledgers = slices.Compact(record.Ledgers)
	slices.Sort(record.BackupFolders)
	record.BackupFolders = slices.Compact(record.BackupFolders)
	return record.recordLinkedLocations(requested)
}

// Preserve resolved member locations in the installation record so a copy
// cannot reach them when the registered ledger itself is offline. Refresh
// available locations on later installations while retaining earlier ones.
func (record *AcceptedBuilds) recordLinkedLocations(requested []string) error {
	added := collectProtectedLocations(requested, nil)
	if added.inaccessible != nil {
		return added.inaccessible
	}
	current := collectProtectedLocations(record.Ledgers, record.LinkedLocations)
	for _, path := range append(added.paths, current.paths...) {
		if !utf8.ValidString(path) {
			return fmt.Errorf("linked protected location must be valid UTF-8: %q", path)
		}
		// The root already protects paths within its directory.
		if slices.ContainsFunc(record.Ledgers, func(ledger string) bool { return containsPath(ledger, path) }) {
			continue
		}
		record.LinkedLocations = append(record.LinkedLocations, path)
	}
	slices.Sort(record.LinkedLocations)
	record.LinkedLocations = slices.Compact(record.LinkedLocations)
	return nil
}

// The worktree's identity names the backup folder, but a linked worktree
// may carry stale settings. For an existing ledger, require its identity
// to agree before publishing protection. An absent ledger can be registered
// in advance of a restore.
func verifyProtectedLedgerIdentity(ledger, id string) error {
	if _, err := os.Stat(ledger); errors.Is(err, os.ErrNotExist) {
		return nil
	} else if err != nil {
		return fmt.Errorf("inspect protected ledger %q: %w", ledger, err)
	}
	cfg, err := ReadProjectConfig(filepath.Join(ledger, ConfigFileName))
	if err != nil {
		return fmt.Errorf("read protected ledger identity: %w", err)
	}
	if cfg.ProjectID != id {
		return fmt.Errorf("worktree project ID %s does not match ledger project ID %s in %q", id, cfg.ProjectID, ledger)
	}
	return nil
}

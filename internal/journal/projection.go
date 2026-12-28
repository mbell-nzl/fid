package journal

import (
	"database/sql"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"

	"github.com/mbell-nzl/fid/internal/config"
	fiddb "github.com/mbell-nzl/fid/internal/db"
)

type EnsureProjectionResult struct {
	Decision     fiddb.ProjectionFreshness
	ReplayStats  ReplayStats
	ChangedFiles []string
}

func EnsureProjectionFresh(workspaceRoot string, migrationsFS fs.FS) (EnsureProjectionResult, error) {
	return ensureProjectionFresh(workspaceLedgerDir(workspaceRoot), migrationsFS, nil)
}

func EnsureProjectionFreshWithLock(lock *WriteLock, migrationsFS fs.FS) (EnsureProjectionResult, error) {
	if lock == nil {
		return EnsureProjectionResult{}, fmt.Errorf("ensure projection fresh with lock: lock is nil")
	}
	return ensureProjectionFresh(lock.ledgerDir, migrationsFS, lock)
}

func ensureProjectionFresh(ledgerDir string, migrationsFS fs.FS, heldLock *WriteLock) (EnsureProjectionResult, error) {
	if err := config.CheckLedgerAccess(os.Getenv, ledgerDir); err != nil {
		return EnsureProjectionResult{}, err
	}
	return ensureProjectionFreshForBuild(ledgerDir, migrationsFS, heldLock, currentValidationBuild())
}

func ensureProjectionFreshForBuild(ledgerDir string, migrationsFS fs.FS, heldLock *WriteLock, build validationBuild) (EnsureProjectionResult, error) {
	return ensureProjectionFreshWithOpen(ledgerDir, migrationsFS, heldLock, build, fiddb.Open)
}

func ensureProjectionFreshWithOpen(ledgerDir string, migrationsFS fs.FS, heldLock *WriteLock, build validationBuild, open func(string) (*sql.DB, error)) (EnsureProjectionResult, error) {
	state, err := inspectProjectionFreshness(ledgerDir, build, heldLock, open)
	if err != nil {
		return EnsureProjectionResult{}, err
	}
	if heldLock == nil && (state.replaced || state.decision != fiddb.ProjectionFresh || state.validation) {
		var result EnsureProjectionResult
		err := WithLedgerLock(ledgerDir, LockOwner{Command: "fid catch-up"}, func(lock *WriteLock) error {
			// Open the installed projection again after waiting for a writer.
			var err error
			result, err = ensureProjectionFreshForBuild(ledgerDir, migrationsFS, lock, build)
			return err
		})
		return result, err
	}
	decision, files := state.decision, state.files
	if decision != fiddb.ProjectionRebuild && state.validation {
		if err := validateJournalForBuild(ledgerDir, migrationsFS); err != nil {
			return EnsureProjectionResult{}, err
		}
		conn, err := fiddb.Open(filepath.Join(ledgerDir, "fid.sqlite"))
		if err != nil {
			return EnsureProjectionResult{}, err
		}
		defer closeReplayDB(conn)
		if err := recordJournalValidation(conn, build); err != nil {
			return EnsureProjectionResult{}, err
		}
	}
	if decision == fiddb.ProjectionFresh && len(files.refreshed) > 0 {
		if heldLock == nil {
			var result EnsureProjectionResult
			err := tryWithLedgerLock(ledgerDir, LockOwner{Command: "fid refresh journal stats"}, func(lock *WriteLock) error {
				var err error
				result, err = ensureProjectionFreshForBuild(ledgerDir, migrationsFS, lock, build)
				return err
			})
			var unavailable *LockUnavailableError
			if errors.As(err, &unavailable) {
				// Hashing established freshness already. A busy writer owns stat
				// updates; the next uncontended command can refresh them safely.
				return EnsureProjectionResult{Decision: fiddb.ProjectionFresh}, nil
			}
			return result, err
		}
		conn, err := fiddb.Open(filepath.Join(ledgerDir, "fid.sqlite"))
		if err != nil {
			return EnsureProjectionResult{}, err
		}
		defer closeReplayDB(conn)
		if err := refreshAppliedFileStats(conn, files.refreshed); err != nil {
			return EnsureProjectionResult{}, err
		}
	}
	result, err := refreshProjection(ledgerDir, migrationsFS, decision, state.meta, heldLock)
	result.ChangedFiles = files.changed
	return result, err
}

type projectionFreshnessRead struct {
	decision   fiddb.ProjectionFreshness
	meta       fiddb.ProjectionMeta
	files      appliedFilesCheck
	validation bool
	replaced   bool
}

// Share one connection when the ledger lock or an inode pin protects the
// inspection. Close all connections before waiting for the ledger lock.
func inspectProjectionFreshness(ledgerDir string, build validationBuild, heldLock *WriteLock, open func(string) (*sql.DB, error)) (projectionFreshnessRead, error) {
	dbPath := filepath.Join(ledgerDir, "fid.sqlite")
	var original os.FileInfo
	var pin *os.File
	var err error
	if heldLock != nil {
		original, err = os.Stat(dbPath)
	} else {
		// Pin the original inode where the platform allows it. A rebuild
		// before SQLite opens and a second during the reads could otherwise
		// recycle the original inode while SQLite still reads the middle one.
		original, pin, err = projectionIdentity(dbPath)
		if pin != nil {
			defer func() { _ = pin.Close() }()
		}
	}
	if err != nil {
		if os.IsNotExist(err) {
			return projectionFreshnessRead{decision: fiddb.ProjectionRebuild}, nil
		}
		return projectionFreshnessRead{}, fmt.Errorf("inspect sqlite database %q: %w", dbPath, err)
	}

	var unpinned os.FileInfo
	if heldLock == nil && pin == nil {
		unpinned = original
	}
	state, readErr := readProjectionState(ledgerDir, dbPath, build, open, unpinned)
	if heldLock != nil || state.replaced {
		return state, readErr
	}
	return checkInstalledProjection(dbPath, original, state, readErr)
}

func checkInstalledProjection(dbPath string, original os.FileInfo, state projectionFreshnessRead, readErr error) (projectionFreshnessRead, error) {
	// A rebuild can replace the path while SQLite still reads the old file.
	// Discard that inspection and have the caller reopen under the ledger lock.
	installed, err := os.Stat(dbPath)
	if os.IsNotExist(err) || (err == nil && !os.SameFile(original, installed)) {
		return projectionFreshnessRead{replaced: true}, nil
	}
	if err != nil {
		return projectionFreshnessRead{}, fmt.Errorf("restat sqlite database %q: %w", dbPath, err)
	}
	return state, readErr
}

func readProjectionState(ledgerDir, dbPath string, build validationBuild, open func(string) (*sql.DB, error), unpinned os.FileInfo) (projectionFreshnessRead, error) {
	conn, err := open(dbPath)
	if err != nil {
		return projectionFreshnessRead{}, err
	}
	defer closeReplayDB(conn)
	decision, meta, err := decideProjectionFreshness(conn, filepath.Join(ledgerDir, "journal"))
	if err != nil {
		return projectionFreshnessRead{}, err
	}
	if unpinned != nil && meta.ProjectionSchemaVersion == fiddb.ProjectionSchemaVersion {
		return readProjectionHistoryAtPath(ledgerDir, dbPath, meta, decision, build, unpinned, open)
	}
	return readProjectionHistory(conn, ledgerDir, meta, decision, build)
}

// Without a lock-safe pin, open the applied history by path after reading the
// checkpoint. Check that path again to detect a replacement during this read.
func readProjectionHistoryAtPath(ledgerDir, dbPath string, meta fiddb.ProjectionMeta, decision fiddb.ProjectionFreshness, build validationBuild, original os.FileInfo, open func(string) (*sql.DB, error)) (projectionFreshnessRead, error) {
	before, err := os.Stat(dbPath)
	if os.IsNotExist(err) {
		return projectionFreshnessRead{replaced: true}, nil
	}
	if err != nil {
		return projectionFreshnessRead{}, fmt.Errorf("stat sqlite database %q: %w", dbPath, err)
	}
	var state projectionFreshnessRead
	conn, readErr := open(dbPath)
	if readErr == nil {
		defer closeReplayDB(conn)
		state, readErr = readProjectionHistory(conn, ledgerDir, meta, decision, build)
	}
	// Returning to the original inode number cannot hide a change seen
	// between the two opens.
	if !os.SameFile(original, before) {
		return projectionFreshnessRead{replaced: true}, nil
	}
	return checkInstalledProjection(dbPath, before, state, readErr)
}

func readProjectionHistory(conn *sql.DB, ledgerDir string, meta fiddb.ProjectionMeta, decision fiddb.ProjectionFreshness, build validationBuild) (projectionFreshnessRead, error) {
	files, validation, err := readAppliedHistory(conn, ledgerDir, meta, decision, build)
	if err != nil {
		return projectionFreshnessRead{}, err
	}
	if len(files.changed) > 0 || files.inserted {
		decision = fiddb.ProjectionRebuild
	}
	return projectionFreshnessRead{decision: decision, meta: meta, files: files, validation: validation}, nil
}

func decideProjectionFreshness(conn *sql.DB, journalDir string) (fiddb.ProjectionFreshness, fiddb.ProjectionMeta, error) {
	meta, metaExists, err := fiddb.ReadProjectionMeta(conn)
	if err != nil {
		return "", fiddb.ProjectionMeta{}, err
	}

	if !metaExists || meta.ProjectionSchemaVersion != fiddb.ProjectionSchemaVersion {
		return fiddb.ProjectionRebuild, meta, nil
	}
	files, err := checkAppliedFiles(conn, journalDir, meta.JournalFile)
	if err != nil {
		return "", meta, err
	}
	if len(files.changed) > 0 || files.inserted {
		return fiddb.ProjectionRebuild, meta, nil
	}

	matches, err := checkpointMatches(conn, journalDir, meta)
	if err != nil {
		return "", meta, err
	}
	if !matches {
		return fiddb.ProjectionRebuild, meta, nil
	}
	newer, err := journalHasPendingBytes(journalDir, meta)
	if err != nil {
		return "", meta, err
	}
	decision := fiddb.DecideProjectionFreshness(fiddb.ProjectionFreshnessInput{
		MetaExists: metaExists, ReplayStatus: meta.ReplayStatus,
		StoredProjectionSchemaVersion: meta.ProjectionSchemaVersion,
		CurrentProjectionSchema:       fiddb.ProjectionSchemaVersion,
		CheckpointExists:              matches, CheckpointMatches: matches, JournalHasNewerEvents: newer,
	})
	return decision, meta, nil
}

func refreshProjection(ledgerDir string, migrationsFS fs.FS, decision fiddb.ProjectionFreshness, meta fiddb.ProjectionMeta, heldLock *WriteLock) (EnsureProjectionResult, error) {
	if decision == fiddb.ProjectionFresh {
		return EnsureProjectionResult{Decision: decision}, nil
	}
	if heldLock == nil {
		var result EnsureProjectionResult
		err := WithLedgerLock(ledgerDir, LockOwner{Command: "fid catch-up"}, func(lock *WriteLock) error {
			// A writer or another reader may have refreshed the projection while
			// we waited. Read its state again before replaying or replacing it.
			var err error
			result, err = ensureProjectionFresh(ledgerDir, migrationsFS, lock)
			return err
		})
		return result, err
	}

	switch decision {
	case fiddb.ProjectionCatchUp:
		stats, err := catchUpWorkspaceLocked(heldLock, migrationsFS, meta)
		if err != nil {
			return EnsureProjectionResult{}, err
		}
		return EnsureProjectionResult{Decision: decision, ReplayStats: stats}, nil
	case fiddb.ProjectionRebuild:
		stats, err := rebuildWorkspaceLocked(heldLock, migrationsFS)
		if err != nil {
			return EnsureProjectionResult{}, err
		}
		return EnsureProjectionResult{Decision: decision, ReplayStats: stats}, nil
	default:
		return EnsureProjectionResult{}, fmt.Errorf("ensure projection fresh: unsupported decision %q", decision)
	}
}

func RebuildWorkspace(workspaceRoot string, migrationsFS fs.FS) (ReplayStats, error) {
	return RebuildLedger(workspaceLedgerDir(workspaceRoot), migrationsFS)
}

// RebuildLedger is RebuildWorkspace for the ledger at ledgerDir rather than
// the project at a root, for a ledger being staged, which has no .git to find
// it by.
func RebuildLedger(ledgerDir string, migrationsFS fs.FS) (ReplayStats, error) {
	return rebuildWorkspaceWithOwner(ledgerDir, migrationsFS, LockOwner{
		Command: "fid rebuild",
	})
}

func rebuildWorkspaceWithOwner(ledgerDir string, migrationsFS fs.FS, owner LockOwner) (ReplayStats, error) {
	var stats ReplayStats
	err := tryWithLedgerLock(ledgerDir, owner, func(lock *WriteLock) error {
		replayed, err := rebuildWorkspaceLocked(lock, migrationsFS)
		stats = replayed
		return err
	})
	if err != nil {
		return ReplayStats{}, err
	}

	return stats, nil
}

func rebuildWorkspaceLocked(lock *WriteLock, migrationsFS fs.FS) (ReplayStats, error) {
	dbPath := filepath.Join(lock.ledgerDir, "fid.sqlite")
	temporaryPath, replayed, err := buildProjection(lock.ledgerDir, migrationsFS)
	if err != nil {
		return ReplayStats{}, err
	}
	defer func() { _ = os.Remove(temporaryPath) }()
	if err := os.Rename(temporaryPath, dbPath); err != nil {
		return ReplayStats{}, fmt.Errorf("install rebuilt projection: %w", err)
	}
	if currentValidationBuild().Revision == "" {
		rememberUnversionedValidation(dbPath)
	}
	return replayed, nil
}

// Full build validation uses replay's stateful admission rules in a disposable
// database. The installed projection remains intact when only the build differs.
func validateJournalForBuild(ledgerDir string, migrationsFS fs.FS) error {
	path, _, err := buildProjection(ledgerDir, migrationsFS)
	if err != nil {
		return err
	}
	if err := os.Remove(path); err != nil {
		return fmt.Errorf("remove validation projection: %w", err)
	}
	return nil
}

func buildProjection(ledgerDir string, migrationsFS fs.FS) (string, ReplayStats, error) {
	dbPath := filepath.Join(ledgerDir, "fid.sqlite")
	temporary, err := os.CreateTemp(filepath.Dir(dbPath), ".fid-rebuild-*.sqlite")
	if err != nil {
		return "", ReplayStats{}, fmt.Errorf("create rebuild projection: %w", err)
	}
	temporaryPath := temporary.Name()
	if err := temporary.Close(); err != nil {
		return "", ReplayStats{}, fmt.Errorf("close rebuild projection: %w", err)
	}
	if err := os.Remove(temporaryPath); err != nil {
		return "", ReplayStats{}, fmt.Errorf("prepare rebuild projection: %w", err)
	}
	keep := false
	defer func() {
		if !keep {
			_ = os.Remove(temporaryPath)
		}
	}()
	if err := fiddb.MigrateUp(temporaryPath, migrationsFS); err != nil {
		return "", ReplayStats{}, err
	}

	conn, err := fiddb.OpenForRebuild(temporaryPath)
	if err != nil {
		return "", ReplayStats{}, err
	}

	replayed, err := replayRebuild(conn, filepath.Join(ledgerDir, "journal"))
	if err == nil {
		err = recordJournalValidation(conn, currentValidationBuild())
	}
	closeReplayDB(conn)
	if err != nil {
		return "", ReplayStats{}, err
	}
	keep = true
	return temporaryPath, replayed, nil
}

func catchUpWorkspaceLocked(lock *WriteLock, migrationsFS fs.FS, meta fiddb.ProjectionMeta) (ReplayStats, error) {
	dbPath := filepath.Join(lock.ledgerDir, "fid.sqlite")
	if err := fiddb.MigrateUp(dbPath, migrationsFS); err != nil {
		return ReplayStats{}, err
	}

	conn, err := fiddb.Open(dbPath)
	if err != nil {
		return ReplayStats{}, err
	}
	defer closeReplayDB(conn)

	replayed, err := ReplayJournal(conn, filepath.Join(lock.ledgerDir, "journal"), &ReplayOptions{
		StartFile:   meta.JournalFile,
		StartOffset: meta.JournalOffset,
	})
	if err != nil {
		return ReplayStats{}, err
	}

	return replayed, nil
}

func readAppliedHistory(conn *sql.DB, ledgerDir string, meta fiddb.ProjectionMeta, decision fiddb.ProjectionFreshness, build validationBuild) (appliedFilesCheck, bool, error) {
	if meta.ProjectionSchemaVersion != fiddb.ProjectionSchemaVersion {
		return appliedFilesCheck{}, false, nil
	}
	files, err := checkAppliedFiles(conn, filepath.Join(ledgerDir, "journal"), meta.JournalFile)
	if err != nil || decision == fiddb.ProjectionRebuild {
		return files, false, err
	}
	validation, err := needsJournalValidation(conn, build)
	if validation && build.Revision == "" && unversionedValidationKnown(filepath.Join(ledgerDir, "fid.sqlite")) {
		validation = false
	}
	return files, validation, err
}

// AppliedHistoryChanges is a read-only warning preview for command adapters.
// EnsureProjectionFresh rechecks under the ledger lock before rebuilding.
func AppliedHistoryChanges(root string) ([]string, error) {
	return appliedHistoryChanges(root, fiddb.Open)
}

// AppliedHistoryChangesReadOnly previews the same warning without opening
// the installed database for possible recovery or creation.
func AppliedHistoryChangesReadOnly(root string) ([]string, error) {
	return appliedHistoryChanges(root, fiddb.OpenReadOnly)
}

func appliedHistoryChanges(root string, open func(string) (*sql.DB, error)) ([]string, error) {
	ledger := workspaceLedgerDir(root)
	if err := config.CheckLedgerAccess(os.Getenv, ledger); err != nil {
		return nil, err
	}
	path := filepath.Join(ledger, "fid.sqlite")
	if _, err := os.Stat(path); os.IsNotExist(err) {
		return nil, nil
	}
	conn, err := open(path)
	if err != nil {
		return nil, err
	}
	defer closeReplayDB(conn)
	meta, exists, err := fiddb.ReadProjectionMeta(conn)
	if err != nil || !exists || meta.ProjectionSchemaVersion != fiddb.ProjectionSchemaVersion {
		return nil, err
	}
	files, err := checkAppliedFiles(conn, filepath.Join(ledger, "journal"), meta.JournalFile)
	return files.changed, err
}

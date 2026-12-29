package export

import (
	"crypto/sha256"
	"database/sql"
	"encoding/json"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"time"

	fiddb "github.com/mbell-nzl/fid/internal/db"
)

const backupFullInterval = 24 * time.Hour

// BackupOptions stages and validates a portable archive for a backup.
// CachePath names disposable local validation state; callers serialize its
// use and supply its digest from the backup record. An absent digest, path
// or build identity disables reuse.
type BackupOptions struct {
	CreateOptions
	MigrationsFS fs.FS
	CachePath    string
	CacheDigest  string
	BuildDigest  string
	Now          time.Time
	AncestorHash string
}

type BackupValidation struct {
	Mode             string
	CheckpointDigest string
	GenesisHash      string
	ContainsAncestor bool
}

// CreateBackup always validates the archive before returning it to the
// backup transport. Only its private semantic replay uses a checkpoint;
// standalone export, validate, import and restore never consult this cache.
func CreateBackup(options BackupOptions) (Summary, BackupValidation, error) {
	summary, err := create(options.CreateOptions, false)
	if err != nil {
		return Summary{}, BackupValidation{}, err
	}
	scratch, err := os.MkdirTemp(filepath.Dir(options.ArchivePath), ".fid-backup-validation-")
	if err != nil {
		return Summary{}, BackupValidation{}, err
	}
	defer func() { _ = os.RemoveAll(scratch) }()
	backup := &backupValidation{options: options, scratch: scratch}
	validation, err := validate(ValidateOptions{ArchivePath: options.ArchivePath, MigrationsFS: options.MigrationsFS}, backup)
	if err != nil {
		return Summary{}, backup.result, err
	}
	if validation.ArchiveDigest != summary.ArchiveDigest {
		return Summary{}, backup.result, fmt.Errorf("backup archive changed during validation")
	}
	backup.publish()
	return summary, backup.result, nil
}

type backupValidation struct {
	options         BackupOptions
	scratch         string
	fullAt          time.Time
	candidateDigest string
	result          BackupValidation
}

type backupCheckpoint struct {
	BuildDigest string
	FullAt      time.Time
	Count       int
	Terminal    string
	PrefixHash  string
	BootstrapID string
	ProjectIDs  map[string]struct{}
	Profile     int
}

func (backup *backupValidation) resume(eventCount int) *journalValidationState {
	if backup.options.CachePath == "" || backup.options.CacheDigest == "" || backup.options.BuildDigest == "" {
		return nil
	}
	path := filepath.Join(backup.scratch, "resume.sqlite")
	if err := copyCheckpoint(backup.options.CachePath, path, backup.options.CacheDigest); err != nil {
		return nil
	}
	conn, err := sql.Open("sqlite", path)
	if err != nil {
		return nil
	}
	conn.SetMaxOpenConns(1)
	checkpoint, err := backup.readCheckpoint(conn, eventCount)
	if err != nil {
		_ = conn.Close()
		return nil
	}
	state, err := resumeJournalValidation(conn, checkpoint)
	if err != nil {
		_ = conn.Close()
		return nil
	}
	backup.fullAt = checkpoint.FullAt
	return state
}

func (backup *backupValidation) readCheckpoint(conn *sql.DB, eventCount int) (backupCheckpoint, error) {
	var checkpoint backupCheckpoint
	var encoded []byte
	if err := conn.QueryRow("SELECT receipt FROM backup_validation_checkpoint").Scan(&encoded); err != nil {
		return checkpoint, err
	}
	if err := json.Unmarshal(encoded, &checkpoint); err != nil {
		return checkpoint, err
	}
	age := backup.options.Now.Sub(checkpoint.FullAt)
	if checkpoint.BuildDigest != backup.options.BuildDigest || checkpoint.Profile != fiddb.ActiveMigrationVersion ||
		checkpoint.FullAt.IsZero() || age < 0 || age > backupFullInterval || checkpoint.Count < 1 || checkpoint.Count > eventCount {
		return checkpoint, fmt.Errorf("backup validation checkpoint is stale")
	}
	// The receipt is local bookkeeping, never a table an Event can use.
	if _, err := conn.Exec("DROP TABLE backup_validation_checkpoint"); err != nil {
		return checkpoint, err
	}
	for _, pragma := range []string{"foreign_keys = ON", "recursive_triggers = ON", "journal_mode = MEMORY"} {
		if _, err := conn.Exec("PRAGMA " + pragma); err != nil {
			return checkpoint, err
		}
	}
	return checkpoint, nil
}

// Copy and hash the exact bytes that will be opened. Never read the live
// projection or mutate the last validated snapshot. Missing or torn cache
// files cause a complete replay.
func copyCheckpoint(source, destination, expected string) error {
	input, err := os.Open(source)
	if err != nil {
		return err
	}
	defer func() { _ = input.Close() }()
	output, err := os.OpenFile(destination, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600)
	if err != nil {
		return err
	}
	hash := sha256.New()
	_, err = io.Copy(io.MultiWriter(output, hash), input)
	closeErr := output.Close()
	if err != nil {
		return err
	}
	if closeErr != nil {
		return closeErr
	}
	if expected != fmt.Sprintf("sha256:%x", hash.Sum(nil)) {
		return fmt.Errorf("backup validation checkpoint digest differs")
	}
	return nil
}

// Recreate the in-memory admission indexes from the private replay's
// derived indexes, keeping the same duplicate, date and aggregate rules
// across the boundary between old and new Events.
func resumeJournalValidation(conn *sql.DB, checkpoint backupCheckpoint) (*journalValidationState, error) {
	state := newJournalValidationState()
	tables, err := loadSemanticTables(conn)
	if err != nil {
		return nil, err
	}
	semantic := &semanticValidator{
		conn: conn, profile: checkpoint.Profile, tables: tables,
		eventIDs: make(map[string]struct{}), projectIDs: checkpoint.ProjectIDs, bootstrapID: checkpoint.BootstrapID,
		eventCount: checkpoint.Count, terminalHash: checkpoint.Terminal, journalLine: checkpoint.Count,
	}
	if err := seedEventIDs(conn, state.tracker, semantic.eventIDs, checkpoint.Count); err != nil {
		return nil, err
	}
	if err := seedAggregates(conn, state.tracker); err != nil {
		return nil, err
	}
	state.semantic, state.prefixCount, state.prefixHash, state.terminal = semantic, checkpoint.Count, checkpoint.PrefixHash, checkpoint.Terminal
	return state, nil
}

func seedEventIDs(conn *sql.DB, tracker *journalTracker, semanticIDs map[string]struct{}, count int) error {
	rows, err := conn.Query("SELECT event_id FROM projection_event_ids ORDER BY line")
	if err != nil {
		return err
	}
	defer func() { _ = rows.Close() }()
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			return err
		}
		if err := tracker.dated.Admit(id); err != nil {
			return err
		}
		tracker.eventIDs[id] = struct{}{}
		semanticIDs[id] = struct{}{}
	}
	if len(tracker.eventIDs) != count {
		return fmt.Errorf("backup validation checkpoint Event count differs")
	}
	return rows.Err()
}

func seedAggregates(conn *sql.DB, tracker *journalTracker) error {
	rows, err := conn.Query("SELECT type,id,sequence FROM projection_aggregates")
	if err != nil {
		return err
	}
	defer func() { _ = rows.Close() }()
	for rows.Next() {
		var kind, id string
		var sequence int
		if err := rows.Scan(&kind, &id, &sequence); err != nil {
			return err
		}
		tracker.aggregates[kind+"\x00"+id] = sequence
	}
	return rows.Err()
}

func (backup *backupValidation) checked(state *journalValidationState) error {
	backup.result.GenesisHash = state.genesis
	if state.prefixCount == 0 {
		backup.fullAt = backup.options.Now
	}
	if backup.options.AncestorHash != "" {
		err := state.semantic.conn.QueryRow("SELECT EXISTS(SELECT 1 FROM projection_event_ids WHERE event_hash=?)", backup.options.AncestorHash).
			Scan(&backup.result.ContainsAncestor)
		if err != nil {
			return err
		}
	}
	if backup.options.CachePath != "" && backup.options.BuildDigest != "" {
		// Saving the cache is optional. A failed save cannot turn an
		// otherwise valid backup into a refusal, or authorize future reuse.
		_ = backup.save(state)
	}
	return nil
}

func (backup *backupValidation) save(state *journalValidationState) error {
	checkpoint := backupCheckpoint{
		BuildDigest: backup.options.BuildDigest, FullAt: backup.fullAt, Count: state.count,
		Terminal: state.terminal, PrefixHash: state.digest(), BootstrapID: state.semantic.bootstrapID,
		ProjectIDs: state.semantic.projectIDs, Profile: state.semantic.profile,
	}
	payload, err := json.Marshal(checkpoint)
	if err != nil {
		return err
	}
	conn := state.semantic.conn
	if _, err := conn.Exec("CREATE TABLE backup_validation_checkpoint (receipt TEXT NOT NULL)"); err != nil {
		return err
	}
	if _, err := conn.Exec("INSERT INTO backup_validation_checkpoint VALUES (?)", payload); err != nil {
		return err
	}
	candidate := filepath.Join(backup.scratch, "validated.sqlite")
	if _, err := conn.Exec("VACUUM INTO ?", candidate); err != nil {
		return err
	}
	backup.candidateDigest, err = fileDigest(candidate)
	return err
}

func (backup *backupValidation) publish() {
	if backup.candidateDigest == "" {
		return
	}
	candidate := filepath.Join(backup.scratch, "validated.sqlite")
	// The caller records the new digest only after publication. If
	// interrupted, the file cannot match the previous recorded digest.
	if err := os.Rename(candidate, backup.options.CachePath); err == nil {
		backup.result.CheckpointDigest = backup.candidateDigest
	}
}

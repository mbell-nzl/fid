package journal

import (
	"crypto/sha256"
	"database/sql"
	"fmt"
	"os"
	"path/filepath"

	fiddb "github.com/mbell-nzl/fid/internal/db"
)

func rawLineHash(raw []byte) string { return fmt.Sprintf("sha256:%x", sha256.Sum256(raw)) }

func recordProjectionAdmission(executor fiddb.ProjectionMetaExecutor, input ProjectionInput) error {
	if input.skipAdmission {
		return nil
	}
	lineHash := input.LineHash
	if lineHash == "" {
		raw, err := MarshalCanonicalJSON(input.Event)
		if err != nil {
			return err
		}
		lineHash = rawLineHash(append(raw, '\n'))
	}
	_, err := executor.Exec(`INSERT INTO projection_event_ids (event_id,event_hash,line_hash,line,file,occurred_date) VALUES (?,?,?,?,?,?)
        ON CONFLICT(event_id) DO UPDATE SET event_hash=excluded.event_hash,line_hash=excluded.line_hash,line=excluded.line,file=excluded.file,occurred_date=excluded.occurred_date`,
		input.Event.EventID, input.EventHash, lineHash, input.Line, input.File, input.Event.OccurredAt.UTC().Format("2006-01-02"))
	if err != nil {
		return fmt.Errorf("record admission Event ID: %w", err)
	}
	if input.Event.IsV2() {
		agg := input.Event.Aggregate
		if _, err := executor.Exec(`INSERT INTO projection_aggregates (type,id,sequence) VALUES (?,?,?)
            ON CONFLICT(type,id) DO UPDATE SET sequence=excluded.sequence`, agg.Type, agg.ID, agg.Sequence); err != nil {
			return fmt.Errorf("record admission aggregate: %w", err)
		}
	}
	date, sequence, dated, err := datedEventSequence(input.Event.EventID)
	if err != nil {
		return err
	}
	if dated {
		if _, err := executor.Exec(`INSERT INTO projection_dates (date,sequence) VALUES (?,?)
            ON CONFLICT(date) DO UPDATE SET sequence=excluded.sequence`, date, sequence); err != nil {
			return fmt.Errorf("record admission date: %w", err)
		}
	}
	return nil
}

// Seed only keys the pending Events use. Loading all IDs or all aggregates
// would make every command proportional to already applied history again.
func (tracker *aggregateSequenceTracker) seed(event Event) error {
	if tracker.projection == nil {
		return nil
	}
	var exists int
	err := tracker.projection.QueryRow(`SELECT 1 FROM projection_event_ids WHERE event_id=?`, event.EventID).Scan(&exists)
	if err != nil && err != sql.ErrNoRows {
		return fmt.Errorf("read admission Event ID: %w", err)
	}
	if exists == 1 {
		tracker.eventIDs[event.EventID] = struct{}{}
	}
	if event.IsV2() {
		key := event.Aggregate.Type + "/" + event.Aggregate.ID
		if _, loaded := tracker.sequences[key]; !loaded {
			var sequence int
			err := tracker.projection.QueryRow(`SELECT sequence FROM projection_aggregates WHERE type=? AND id=?`, event.Aggregate.Type, event.Aggregate.ID).Scan(&sequence)
			if err != nil && err != sql.ErrNoRows {
				return fmt.Errorf("read admission aggregate: %w", err)
			}
			tracker.sequences[key] = sequence
		}
	}
	date, _, dated, err := datedEventSequence(event.EventID)
	if err != nil {
		return err
	}
	if dated {
		if _, loaded := tracker.dated.highest[date]; !loaded {
			var sequence int
			err := tracker.projection.QueryRow(`SELECT sequence FROM projection_dates WHERE date=?`, date).Scan(&sequence)
			if err != nil && err != sql.ErrNoRows {
				return fmt.Errorf("read admission date: %w", err)
			}
			tracker.dated.highest[date] = sequence
		}
	}
	return nil
}

// Standalone raw writers can operate before there is a projection. Normal
// command writers have already refreshed it under their write lock. Any raw
// unprojected appends are admitted into an overlay, without reading history.
func projectionTracker(journalDir string) (*aggregateSequenceTracker, *sql.DB, error) {
	path := filepath.Join(filepath.Dir(journalDir), "fid.sqlite")
	if _, err := os.Stat(path); os.IsNotExist(err) {
		return nil, nil, nil
	}
	conn, err := fiddb.Open(path)
	if err != nil {
		return nil, nil, err
	}
	meta, exists, err := fiddb.ReadProjectionMeta(conn)
	if err != nil {
		closeReplayDB(conn)
		return nil, nil, err
	}
	if !exists || meta.ProjectionSchemaVersion != fiddb.ProjectionSchemaVersion || !journalFileName(meta.JournalFile) || meta.JournalOffset <= 0 {
		closeReplayDB(conn)
		return nil, nil, nil
	}
	info, err := os.Stat(filepath.Join(journalDir, meta.JournalFile))
	if os.IsNotExist(err) || err == nil && info.Size() < meta.JournalOffset {
		// Raw API callers can relocate a journal without refreshing the
		// projection first. There is no usable applied prefix in that case.
		closeReplayDB(conn)
		return nil, nil, nil
	}
	if err != nil {
		closeReplayDB(conn)
		return nil, nil, fmt.Errorf("stat allocation checkpoint: %w", err)
	}
	tracker := newReplayTracker()
	tracker.projection = conn
	if _, err := inspectPendingJournal(conn, journalDir, meta, tracker); err != nil {
		closeReplayDB(conn)
		return nil, nil, err
	}
	return tracker, conn, nil
}

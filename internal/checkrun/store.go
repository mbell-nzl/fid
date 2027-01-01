package checkrun

import (
	"database/sql"
	"encoding/json"
	"errors"
	"path/filepath"
	"strings"
	"time"

	"github.com/mbell-nzl/fid/internal/checkrecord"
	"github.com/mbell-nzl/fid/internal/config"
	fiddb "github.com/mbell-nzl/fid/internal/db"
	"github.com/mbell-nzl/fid/internal/epicmerge"
	"github.com/mbell-nzl/fid/internal/epicrun"
	"github.com/mbell-nzl/fid/internal/holdwork"
	"github.com/mbell-nzl/fid/internal/journal"
	"github.com/mbell-nzl/fid/internal/project"
)

type store struct {
	options Options
	lock    *journal.WriteLock
	conn    *sql.DB
	now     time.Time
}

// Observations may invoke configured Git helpers. Capture them before acquiring
// the write lock, then check only their raw inputs when the action needs them.
// Deferred errors let a completed keyed retry keep returning its original result.
func (options Options) writeObserved(initial bool, action func(store, func() (project.Observation, error)) error) error {
	var preview project.Preview
	var observedErr error
	found := false
	if initial {
		request, err := (store{options: options}).request()
		observedErr = err
		if err == nil {
			_, found, observedErr = journal.ReadIdempotent(options.WorkspaceRoot, options.MigrationsFS, request)
		}
	}
	if initial && !found && observedErr == nil && len(options.Names) == 0 && epicrun.RequireEnabled() == nil {
		observedErr = options.prepareRepairTree()
	}
	if !found && observedErr == nil {
		preview, observedErr = project.PrepareObservation(options.WorkspaceRoot, false)
	}
	return options.write(func(db store) error {
		return action(db, func() (project.Observation, error) {
			if observedErr != nil {
				return project.Observation{}, captureRefusal(observedErr)
			}
			observation, err := preview.Recheck(options.WorkspaceRoot)
			return observation, captureRefusal(err)
		})
	})
}

// The projection was refreshed by ReadIdempotent. Recreate any repair tree
// before acquiring the journal lock; the writer rechecks the hold and reads
// the immutable repair record again when selecting checks.
func (options Options) prepareRepairTree() error {
	conn, err := fiddb.Open(filepath.Join(config.LedgerDir(options.WorkspaceRoot), config.DatabaseFileName))
	if err != nil {
		return err
	}
	defer func() { _ = conn.Close() }()
	now := time.Now()
	if options.Clock != nil {
		now = options.Clock()
	}
	hold, err := holdwork.Current(conn, holdwork.Options{WorkspaceRoot: options.WorkspaceRoot, HoldID: options.HoldID, Actor: options.Actor}, now)
	if err != nil {
		return nil // The writer owns the current-hold refusal.
	}
	repair, err := epicrun.ReadRepair(conn, hold.TaskID)
	if err != nil || repair == nil {
		return err
	}
	if _, err := epicrun.CurrentForTask(conn, options.WorkspaceRoot, hold.TaskID); err != nil {
		return nil // The writer owns the run permission refusal.
	}
	return epicmerge.RecreateRepairTree(options.WorkspaceRoot, repair)
}

func captureRefusal(err error) error {
	var unavailable *project.RepositoryUnavailableError
	if errors.As(err, &unavailable) && unavailable.Reason == "changed-during-capture" {
		return checkrecord.RepositoryChanged(unavailable.Detail)
	}
	return err
}

func (options Options) write(action func(store) error) error {
	if options.beforeWrite != nil {
		options.beforeWrite()
	}
	return journal.WithLock(options.WorkspaceRoot, journal.LockOwner{Command: "fid check"}, func(lock *journal.WriteLock) error {
		if _, err := journal.EnsureProjectionFreshWithLock(lock, options.MigrationsFS); err != nil {
			return err
		}
		conn, err := fiddb.Open(filepath.Join(config.LedgerDir(options.WorkspaceRoot), config.DatabaseFileName))
		if err != nil {
			return err
		}
		defer func() { _ = conn.Close() }()
		now := time.Now()
		if options.Clock != nil {
			now = options.Clock()
		}
		return action(store{options, lock, conn, now.UTC()})
	})
}

func (db store) event(family, id string, effects []journal.Effect) (journal.Event, error) {
	kind, actor, _ := strings.Cut(db.options.Actor, ":")
	sequence, err := journal.NextAggregateSequence(filepath.Join(config.LedgerDir(db.options.WorkspaceRoot), "journal"), journal.Aggregate{ID: id, Type: "check"})
	if err != nil {
		return journal.Event{}, err
	}
	return journal.Event{EventSchema: journal.EventSchemaV2, EventType: family, OccurredAt: db.now, ActorV2: journal.EventActor{ActorID: actor, ActorType: kind, Producer: "fid-standalone", ProvenanceRef: "project-local-attribution"}, Aggregate: journal.Aggregate{ID: id, Type: "check", Sequence: sequence}, CommandName: "check.execute", Effects: effects}, nil
}

func (db store) current() error {
	_, err := holdwork.Current(db.conn, holdwork.Options{WorkspaceRoot: db.options.WorkspaceRoot, HoldID: db.options.HoldID, Actor: db.options.Actor}, db.now)
	return err
}

func (db store) request() (journal.IdempotencyRequest, error) {
	cfg, err := config.ReadProjectConfig(filepath.Join(config.LedgerDir(db.options.WorkspaceRoot), config.ConfigFileName))
	if err != nil {
		return journal.IdempotencyRequest{}, err
	}
	digest, fields, err := journal.ComputeRequestDigest(map[string]any{"actor": db.options.Actor, "operation": "check.execute", "project_id": cfg.ProjectID, "request": map[string]any{"hold": db.options.HoldID, "names": db.options.Names}}, db.options.Actor, map[string]string{"hold": "--hold", "names": "names"})
	return journal.IdempotencyRequest{OperationScope: "check.execute:" + cfg.ProjectID, IdempotencyKey: db.options.IdempotencyKey, RequestDigest: digest, RequestFieldDigests: fields}, err
}

func encoded(value any) string { raw, _ := json.Marshal(value); return string(raw) }

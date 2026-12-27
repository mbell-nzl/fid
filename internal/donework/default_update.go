package donework

import (
	"database/sql"
	"path/filepath"
	"strings"
	"time"

	"github.com/mbell-nzl/fid/internal/config"
	"github.com/mbell-nzl/fid/internal/journal"
)

func restoreDefaultUpdate(lock *journal.WriteLock, conn *sql.DB, o Options, now time.Time) error {
	effects, err := journal.RestoreMergedDefaultUpdateEffects(conn, o.TaskID, now)
	if err != nil {
		return err
	}
	aggregate := journal.Aggregate{Type: "task", ID: o.TaskID}
	aggregate.Sequence, err = journal.NextAggregateSequence(filepath.Join(config.LedgerDir(o.WorkspaceRoot), config.JournalDirName), aggregate)
	if err != nil {
		return err
	}
	actorType, actorID, _ := strings.Cut(o.Actor, ":")
	event := journal.Event{EventSchema: journal.EventSchemaV2, EventType: "task.default-update-restored", CommandName: "task.done", OccurredAt: now, Aggregate: aggregate, ActorV2: journal.EventActor{ActorType: actorType, ActorID: actorID, Producer: "fid-standalone", ProvenanceRef: "project-local-attribution"}, Effects: effects}
	_, err = journal.CommitEvent(lock, conn, event)
	return err
}

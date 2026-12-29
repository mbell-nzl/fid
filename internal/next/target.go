package next

import (
	"database/sql"
	"fmt"
	"path/filepath"
	"strings"
	"time"

	"github.com/mbell-nzl/fid/internal/config"
	"github.com/mbell-nzl/fid/internal/epicrun"
	"github.com/mbell-nzl/fid/internal/journal"
)

// bindClaimTarget records the target before handing run work to a builder.
// A new claim can be withdrawn before start, and rework can go directly to
// check. The caller holds the journal lock through the binding receipt.
func bindClaimTarget(lock *journal.WriteLock, conn *sql.DB, options Options, result *Result) error {
	if result.Target == nil {
		return nil
	}
	run, err := epicrun.CurrentForTask(conn, options.WorkspaceRoot, result.Task.ID)
	if err != nil {
		return err
	}
	if run == nil || !run.Target().Equal(result.Target) {
		return fmt.Errorf("claim target changed for %s", result.Task.ID)
	}
	bound, err := run.HasTaskReceipt(conn, result.Task.ID)
	if err != nil || bound {
		return err
	}
	if result.Hold.Actor != options.Actor {
		return fmt.Errorf("%s targets %s: claim must use the current hold's actor %s", result.Task.ID, run.Branch, result.Hold.Actor)
	}
	return recordClaimTarget(lock, conn, options, result)
}

func recordClaimTarget(lock *journal.WriteLock, conn *sql.DB, options Options, result *Result) error {
	ledger := config.LedgerDir(options.WorkspaceRoot)
	cfg, err := config.ReadProjectConfig(filepath.Join(ledger, config.ConfigFileName))
	if err != nil {
		return err
	}
	// A claim can precede setting a lane; start still requires one.
	var lane *string
	if err := conn.QueryRow(`SELECT lane FROM issues WHERE id=?`, result.Task.ID).Scan(&lane); err != nil {
		return err
	}
	const command = "next.claim"
	hold := result.Hold
	now := result.Now.UTC().Truncate(time.Second)
	actorType, actorID, _ := strings.Cut(options.Actor, ":")
	event := journal.Event{EventSchema: journal.EventSchemaV2, EventType: "task.run-bound", CommandName: command, OccurredAt: now,
		Aggregate: journal.Aggregate{Type: "task", ID: hold.TaskID}, ActorV2: journal.EventActor{ActorID: actorID, ActorType: actorType, Producer: "fid-standalone", ProvenanceRef: "project-local-attribution"}, Effects: []journal.Effect{}}
	event.Aggregate.Sequence, err = journal.NextAggregateSequence(filepath.Join(ledger, "journal"), event.Aggregate)
	if err != nil {
		return err
	}
	digest, fieldDigests, err := journal.ComputeRequestDigest(map[string]any{"actor": options.Actor, "operation": command, "project_id": cfg.ProjectID, "request": map[string]any{"hold": hold.ID, "target": result.Target}}, options.Actor, map[string]string{"hold": "--hold"})
	if err != nil {
		return err
	}
	request := journal.IdempotencyRequest{OperationScope: command + ":" + cfg.ProjectID, IdempotencyKey: hold.ID + ":" + result.Target.RunID, RequestDigest: digest, RequestFieldDigests: fieldDigests}
	fields := map[string]any{"task_id": hold.TaskID, "status": result.Task.Status, "hold_id": hold.ID, "lane": lane, "target": result.Target}
	raw, err := journal.MarshalCanonicalJSON(map[string]any{"fields": fields, "occurred_at": now.Format(time.RFC3339), "replayed": false, "worktree": ""})
	if err != nil {
		return err
	}
	outcome, err := journal.CommitIdempotent(lock, conn, request, event, func(journal.Event) (journal.IdempotencyMutation, error) {
		return journal.IdempotencyMutation{EntityID: hold.TaskID, ResultJSON: string(raw)}, nil
	})
	if err != nil {
		return fmt.Errorf("bind claimed task to epic run: %w", err)
	}
	if result.Event == nil {
		result.Event = &Event{ID: outcome.EventID, OccurredAt: now}
	}
	return nil
}

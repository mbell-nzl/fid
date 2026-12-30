package main

import (
	"database/sql"
	"path/filepath"
	"reflect"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/mbell-nzl/fid/internal/config"
	"github.com/mbell-nzl/fid/internal/epicplan"
	"github.com/mbell-nzl/fid/internal/journal"
	"github.com/mbell-nzl/fid/internal/persondecision"
	"github.com/mbell-nzl/fid/internal/reviewwork"
)

// All legal orderings: filing precedes the task operations, takeover precedes
// start, and link precedes unlink. Re-approval can even precede filing.
func historicalBlockerOrders() [][]string {
	steps := []string{"file", "takeover", "start", "link", "unlink", "move", "reapprove"}
	requires := map[string]string{"takeover": "file", "start": "takeover", "link": "file", "unlink": "link", "move": "file"}
	var orders [][]string
	var visit func([]string)
	visit = func(order []string) {
		if len(order) == len(steps) {
			orders = append(orders, slices.Clone(order))
			return
		}
		for _, step := range steps {
			if slices.Contains(order, step) || requires[step] != "" && !slices.Contains(order, requires[step]) {
				continue
			}
			visit(append(order, step))
		}
	}
	visit(nil)
	return orders
}

func TestEpicHistoricalBlockerEventOrders(t *testing.T) {
	t.Parallel()
	type history struct {
		name                string
		order               []string
		targetInDestination bool
		moveTarget          bool
		destinationApproval string
		wantResume          bool
	}
	var histories []history
	orders := historicalBlockerOrders()
	if len(orders) != 210 {
		t.Fatalf("got %d legal orders, want 210", len(orders))
	}
	for _, order := range orders {
		// Moving the blocker away or unlinking can end the original live
		// relationship. It qualified if both start and link preceded both
		// of those actions. Re-approval while it was a member accepts it
		// outright, independently of the exception.
		start, link := slices.Index(order, "start"), slices.Index(order, "link")
		move, unlink := slices.Index(order, "move"), slices.Index(order, "unlink")
		file, approve := slices.Index(order, "file"), slices.Index(order, "reapprove")
		histories = append(histories, history{
			name: strings.Join(order, "-"), order: order,
			wantResume: max(start, link) < min(move, unlink) || file < approve && approve < move,
		})
	}
	histories = append(histories,
		history{name: "late link", order: []string{"file", "takeover", "start", "link"}, wantResume: true},
		history{name: "late link under stale historical approval", order: []string{"file", "takeover", "start", "stale", "link"}, wantResume: true},
		history{name: "late link then move and full reapproval", order: []string{"file", "takeover", "start", "link", "move", "reapprove full", "unlink"}, wantResume: true},
		history{name: "no link", order: []string{"file", "takeover", "start"}},
		history{name: "closed target", order: []string{"file", "takeover", "start", "cancel target", "link"}},
		history{name: "target closed before start", order: []string{"file", "link", "cancel target", "takeover", "start", "unlink"}},
		history{name: "unstarted", order: []string{"file", "takeover", "link"}},
		history{name: "unstarted then unlinked and moved", order: []string{"file", "link", "takeover", "unlink", "move"}},
		history{name: "move blocker into same epic after start and link", order: []string{"file", "takeover", "start", "link", "move", "unlink"}, targetInDestination: true, wantResume: true},
		history{name: "move target into same epic after start and link", order: []string{"file", "takeover", "start", "link", "move", "unlink"}, targetInDestination: true, moveTarget: true, wantResume: true},
		history{name: "move into same epic after unlink", order: []string{"file", "takeover", "start", "link", "unlink", "move"}, targetInDestination: true},
		history{name: "move into same epic with closed target", order: []string{"file", "takeover", "start", "link", "cancel target", "move", "unlink"}, targetInDestination: true},
		history{name: "move into same epic before start", order: []string{"file", "link", "move", "takeover", "start", "unlink"}, targetInDestination: true, wantResume: true},
		history{name: "move into same epic before link", order: []string{"file", "takeover", "start", "move", "link", "unlink"}, targetInDestination: true, wantResume: true},
		history{name: "move into full approval", order: []string{"file", "takeover", "start", "link", "move", "unlink"}, targetInDestination: true, destinationApproval: "full"},
		history{name: "move into unapproved epic", order: []string{"file", "takeover", "start", "link", "move", "unlink"}, targetInDestination: true, destinationApproval: "missing"},
	)
	if len(histories) != 226 {
		t.Fatalf("got %d histories, want 226", len(histories))
	}
	for _, tc := range histories {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			f, source, destination, target := historicalBlockerFixture(t, tc.targetInDestination, tc.destinationApproval)
			var task, hold string
			for _, step := range tc.order {
				switch step {
				case "file":
					created, _ := lifecycleResult(t, f.run("--json", "issue", "create", "--kind", "task", "--title", "Blocker", "--lane", "standard", "--epic", source, "--actor", "agent:builder", "--idempotency-key", "blocker"), "issue.create")
					task = created["issue"].(map[string]any)["id"].(string)
				case "takeover":
					taken, _ := lifecycleResult(t, f.run("--json", "takeover", task, "--actor", "human:mark", "--reason", "Take the historical task", "--idempotency-key", "takeover"), "task.takeover")
					hold = taken["hold_id"].(string)
				case "start":
					recordHistoricalTaskStart(t, f, task, hold, nil)
				case "link", "unlink":
					action := "add"
					if step == "unlink" {
						action = "remove"
					}
					lifecycleResult(t, f.run("--json", "link", action, task, "blocks", target, "--from-type", "issue", "--to-type", "issue", "--actor", "agent:builder", "--idempotency-key", step), "link."+action)
				case "move":
					moving, into := task, destination
					if tc.moveTarget {
						moving, into = target, source
					}
					lifecycleResult(t, f.run("--json", "issue", "move", moving, "--epic", into, "--actor", "human:mark", "--reason", "Move work", "--idempotency-key", "move"), "issue.move")
				case "reapprove":
					recordHistoricalEpicApproval(t, f, source)
				case "reapprove full":
					approveTestEpic(t, f, source)
				case "stale":
					staleBlockerApproval(t, f, source, "add")
				case "cancel target":
					lifecycleResult(t, f.run("--json", "issue", "transition", target, "--to", "cancelled", "--actor", "human:mark", "--reason", "Target closed", "--idempotency-key", "cancel"), "issue.transition")
				}
			}
			started := slices.Contains(tc.order, "start")
			assertHistoricalBlockerResume(t, f, task, hold, started, tc.wantResume)
			if rebuilt := f.run("rebuild"); rebuilt.err != nil {
				t.Fatalf("rebuild: %#v", rebuilt)
			}
			assertHistoricalBlockerResume(t, f, task, hold, started, tc.wantResume)
		})
	}
}

// The shared start ends before filing the blocker or taking its worktree hold.
func historicalBlockerFixture(t *testing.T, targetInDestination bool, destinationApproval string) (*statusFixture, string, string, string) {
	t.Helper()
	key := "historical-blocker:" + strconv.FormatBool(targetInDestination) + ":" + destinationApproval
	workspace, ids := cloneReusableWorkspaceFixture(t, key, func() (string, []string) {
		f, source := newEpicCancellationFixture(t)
		f.clock = time.Now
		created, _ := lifecycleResult(t, f.run("--json", "issue", "create", "--kind", "epic", "--title", "Destination", "--scheduling", "prioritised", "--actor", "human:mark", "--idempotency-key", "destination"), "issue.create")
		destination := created["issue"].(map[string]any)["id"].(string)
		targetEpic := source
		if targetInDestination {
			targetEpic = destination
		}
		target := epicDoneChild(t, f, targetEpic, "target")
		recordHistoricalEpicApproval(t, f, source)
		switch destinationApproval {
		case "full":
			approveTestEpic(t, f, destination)
		case "missing":
		default:
			recordHistoricalEpicApproval(t, f, destination)
		}
		return f.workspace, []string{source, destination, target}
	})
	identityGit(t, workspace, "remote", "set-url", "origin", privateFixtureOrigin(workspace))
	f := journalStatusFixtureAt(t, workspace)
	f.clock = time.Now
	return f, ids[0], ids[1], ids[2]
}

func TestHistoricalBlockerFixtureCopiesPreparedStart(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name                string
		targetInDestination bool
		destinationApproval string
		wantDecision        bool
		wantSnapshot        bool
	}{
		{name: "target in source", wantDecision: true},
		{name: "target in destination", targetInDestination: true, wantDecision: true},
		{name: "full approval", targetInDestination: true, destinationApproval: "full", wantDecision: true, wantSnapshot: true},
		{name: "missing approval", targetInDestination: true, destinationApproval: "missing"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			first, source, destination, target := historicalBlockerFixture(t, tc.targetInDestination, tc.destinationApproval)
			before := snapshotStatusWorkspace(t, first.workspace)
			epicDoneChild(t, first, source, "private task")
			second, secondSource, secondDestination, secondTarget := historicalBlockerFixture(t, tc.targetInDestination, tc.destinationApproval)
			if source != secondSource || destination != secondDestination || target != secondTarget {
				t.Fatal("historical blocker fixtures came from different preparations")
			}
			if first.workspace == second.workspace || first.configHome == second.configHome || first.home == second.home {
				t.Fatal("historical blocker fixtures share writable paths")
			}
			if got := strings.TrimSpace(identityGit(t, second.workspace, "remote", "get-url", "origin")); got != privateFixtureOrigin(second.workspace) {
				t.Fatalf("second fixture origin = %q, want private origin", got)
			}
			if got := snapshotStatusWorkspace(t, second.workspace); !reflect.DeepEqual(got, before) {
				t.Fatal("later historical blocker fixture differs from prepared start")
			}

			conn, err := reviewwork.OpenProjection(second.workspace)
			if err != nil {
				t.Fatal(err)
			}
			defer func() { _ = conn.Close() }()
			approval, err := epicplan.LatestApproval(conn, destination)
			if err != nil {
				t.Fatal(err)
			}
			if (approval.ID != "") != tc.wantDecision || (approval.Binding.Snapshot != nil) != tc.wantSnapshot {
				t.Fatalf("destination approval = %+v, want decision=%t, full snapshot=%t", approval, tc.wantDecision, tc.wantSnapshot)
			}
			wantParent := source
			if tc.targetInDestination {
				wantParent = destination
			}
			var parent string
			if err := conn.QueryRow(`SELECT parent_id FROM issues WHERE id=?`, target).Scan(&parent); err != nil {
				t.Fatal(err)
			}
			if parent != wantParent {
				t.Fatalf("target parent = %s, want %s", parent, wantParent)
			}
		})
	}
}

func assertHistoricalBlockerResume(t *testing.T, f *statusFixture, task, hold string, started, wantResume bool) {
	t.Helper()
	got := selectionNext(t, f, "human:mark")
	if wantResume {
		resumed, _ := got["task"].(map[string]any)
		working, _ := got["hold"].(map[string]any)
		if got["kind"] != "resume" || resumed["id"] != task || resumed["status"] != "in_progress" || working["id"] != hold {
			t.Fatalf("historical blocker lost its continuation: %v", got)
		}
		return
	}
	if got["kind"] != "none" || got["task"] != nil {
		t.Fatalf("historical task received an unearned continuation: %v", got)
	}
	wantStatus := "todo"
	if started {
		wantStatus = "in_progress"
	}
	for _, raw := range got["queue"].([]any) {
		entry := raw.(map[string]any)
		working, _ := entry["working"].(map[string]any)
		if entry["id"] == task && entry["status"] == wantStatus && entry["reason"] == "not-accepted" && working["hold_id"] == hold {
			return
		}
	}
	t.Fatalf("historical task's unaccepted hold was lost: %v", got)
}

// These two writers produce the historical Event formats directly, using the
// journal's normal admission path. Today's command-level start guard would
// refuse the history that fid could write before full-plan approvals existed.
func recordHistoricalEpicApproval(t *testing.T, f *statusFixture, epic string) {
	t.Helper()
	writeHistoricalBlockerEvent(t, f, "epic.approve", "epic.approve", "epic", epic, func(conn *sql.DB, lock *journal.WriteLock, e journal.Event) error {
		p, err := epicplan.LegacyPreview(conn, epic)
		if err != nil {
			return err
		}
		id, decision, err := persondecision.Effect(conn, "approve-epic", "human:mark", "epic", epic, "Approve historical plan", e.OccurredAt)
		if err != nil {
			return err
		}
		raw, err := journal.MarshalCanonicalJSON(p.Binding)
		if err != nil {
			return err
		}
		decision.Values["binding_id"], decision.Values["binding_json"] = p.Binding.Digest, string(raw)
		e.Effects = []journal.Effect{decision}
		for _, task := range p.Tasks {
			if task.Accept {
				e.Effects = append(e.Effects, journal.Effect{Op: "insert", Table: "epic_plan_acceptances", PK: map[string]any{"issue_id": task.ID}, Values: map[string]any{"decision_id": id}})
			}
		}
		_, err = journal.CommitEvent(lock, conn, e)
		return err
	})
}

func recordHistoricalTaskStart(t *testing.T, f *statusFixture, task, hold string, brief *epicplan.ApprovedBrief) {
	t.Helper()
	writeHistoricalBlockerEvent(t, f, "task.started", "task.start", "task", task, func(conn *sql.DB, lock *journal.WriteLock, e journal.Event) error {
		var epic, status string
		if err := conn.QueryRow(`SELECT i.parent_id,p.status FROM issues i JOIN issues p ON p.id=i.parent_id WHERE i.id=?`, task).Scan(&epic, &status); err != nil {
			return err
		}
		ids := []string{task}
		if status == "todo" {
			ids = append(ids, epic)
		}
		stamp := e.OccurredAt.Format(time.RFC3339)
		for _, id := range ids {
			var revision int
			if err := conn.QueryRow(`SELECT revision FROM issues WHERE id=?`, id).Scan(&revision); err != nil {
				return err
			}
			e.Effects = append(e.Effects, journal.Effect{Op: "update", Table: "issues", PK: map[string]any{"id": id}, Values: map[string]any{"status": "in_progress", "revision": revision + 1, "updated_at": stamp}, Preconditions: map[string]any{"status": "todo", "revision": revision}})
		}
		cfg, err := config.ReadProjectConfig(filepath.Join(config.LedgerDir(f.workspace), config.ConfigFileName))
		if err != nil {
			return err
		}
		digest, fields, err := journal.ComputeRequestDigest(map[string]any{"actor": "human:mark", "operation": "task.start", "project_id": cfg.ProjectID, "request": map[string]any{"hold": hold}}, "human:mark", map[string]string{"hold": "--hold"})
		if err != nil {
			return err
		}
		request := journal.IdempotencyRequest{OperationScope: "task.start:" + cfg.ProjectID, IdempotencyKey: "historical-start", RequestDigest: digest, RequestFieldDigests: fields}
		receipt := map[string]any{"task_id": task, "status": "in_progress", "hold_id": hold, "lane": "standard"}
		if brief != nil {
			receipt["approved_brief"] = brief
		}
		raw, err := journal.MarshalCanonicalJSON(map[string]any{"fields": receipt, "occurred_at": stamp, "replayed": false, "worktree": ""})
		if err != nil {
			return err
		}
		_, err = journal.CommitIdempotent(lock, conn, request, e, func(journal.Event) (journal.IdempotencyMutation, error) {
			return journal.IdempotencyMutation{EntityID: task, ResultJSON: string(raw)}, nil
		})
		return err
	})
}

func writeHistoricalBlockerEvent(t *testing.T, f *statusFixture, family, command, kind, id string, commit func(*sql.DB, *journal.WriteLock, journal.Event) error) {
	t.Helper()
	err := journal.WithLock(f.workspace, journal.LockOwner{Command: command}, func(lock *journal.WriteLock) error {
		conn, err := reviewwork.OpenProjection(f.workspace)
		if err != nil {
			return err
		}
		defer func() { _ = conn.Close() }()
		aggregate := journal.Aggregate{Type: kind, ID: id}
		aggregate.Sequence, err = journal.NextAggregateSequence(filepath.Join(config.LedgerDir(f.workspace), config.JournalDirName), aggregate)
		if err != nil {
			return err
		}
		e := journal.Event{EventSchema: journal.EventSchemaV2, EventType: family, CommandName: command, Aggregate: aggregate, OccurredAt: f.clock().UTC().Truncate(time.Second), ActorV2: journal.EventActor{ActorType: "human", ActorID: "mark", Producer: "fid-standalone", ProvenanceRef: "project-local-attribution"}}
		return commit(conn, lock, e)
	})
	if err != nil {
		t.Fatalf("record historical %s: %v", family, err)
	}
}

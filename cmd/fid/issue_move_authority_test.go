package main

import (
	"encoding/json"
	"fmt"
	"strings"
	"testing"

	"github.com/mbell-nzl/fid/internal/epicplan"
	"github.com/mbell-nzl/fid/internal/epicwork"
	"github.com/mbell-nzl/fid/internal/reviewwork"
	"github.com/mbell-nzl/fid/internal/workrecord"
	fidmigrations "github.com/mbell-nzl/fid/migrations"
)

func moveApprove(t *testing.T, f *statusFixture, epic string) {
	t.Helper()
	_, err := epicwork.Approve(epicwork.Options{WorkspaceRoot: f.workspace, MigrationsFS: fidmigrations.FS, EpicID: epic, Actor: "human:mark", Reason: "Approve plan", Confirm: func(epicplan.Plan) (bool, error) { return true, nil }})
	if err != nil {
		t.Fatal(err)
	}
}

func TestIssueMoveAuthority(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name, actor, creator, rule string
		policy                     bool
		setup                      string
	}{
		{"orchestrator", "agent:orchestrator", "agent:builder", "", true, ""},
		{"builder", "agent:builder", "agent:builder", "actors.orchestrators", true, ""},
		{"service", "service:ci", "agent:builder", "only people", true, ""},
		{"empty policy", "agent:orchestrator", "agent:builder", "actors.orchestrators", false, ""},
		{"person created", "agent:orchestrator", "human:mark", "accepted", true, ""},
		{"accept decision", "agent:orchestrator", "agent:builder", "accepted", true, "accept"},
		{"epic acceptance", "agent:orchestrator", "agent:builder", "accepted", true, "accept-plan"},
		{"held", "agent:orchestrator", "agent:builder", "hold", true, "hold"},
		{"started", "agent:orchestrator", "agent:builder", "started", true, "started"},
		{"started without hold", "agent:orchestrator", "agent:builder", "started", true, "started-no-hold"},
		{"ended hold", "agent:orchestrator", "agent:builder", "hold", true, "ended-hold"},
		{"approved source", "agent:orchestrator", "agent:builder", "source epic", true, "source"},
		{"stale source", "agent:orchestrator", "agent:builder", "source epic", true, "stale-source"},
		{"approved target", "agent:orchestrator", "agent:builder", "target epic", true, "target"},
		{"stale target", "agent:orchestrator", "agent:builder", "target epic", true, "stale-target"},
		{"person accepted started approved", "human:mark", "human:mark", "", true, "person"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			f := newMoveFixture(t, tc.policy)
			from := moveCreate(t, f, "epic", "", "prioritised", "human:mark", 0)
			to := moveCreate(t, f, "epic", "", "prioritised", "human:mark", 0)
			var target string
			// A discovered blocker can start with current epic approval while
			// retaining the distinct hold/start authority check for moves.
			if tc.setup == "source" || tc.setup == "stale-source" || tc.setup == "started" {
				target = moveCreate(t, f, "task", from, "", "human:mark", 0)
				moveApprove(t, f, from)
			}
			task := moveCreate(t, f, "task", from, "", tc.creator, 0)
			if target != "" {
				linkPlanBlocker(t, f, task, target)
				if a := readPlanApproval(t, f, from); a.State != "current" {
					t.Fatalf("source fixture lacks current approval: %+v", a)
				}
			}
			switch tc.setup {
			case "accept":
				lifecycleResult(t, f.run("--json", "accept", task, "--actor", "human:mark"), "task.accept")
			case "accept-plan":
				moveApprove(t, f, from)
				lifecycleResult(t, f.run("--json", "issue", "move", task, "--epic", to, "--actor", "human:mark", "--reason", "Keep acceptance"), "issue.move")
				from, to = to, from
			case "hold", "started", "person", "ended-hold":
				if tc.setup == "person" {
					moveApprove(t, f, from)
				}
				r, _ := lifecycleResult(t, f.run("--json", "takeover", task, "--actor", "human:mark", "--reason", "Start"), "task.takeover")
				if tc.setup == "ended-hold" {
					lifecycleResult(t, f.run("--json", "park", "--hold", r["hold_id"].(string), "--actor", "human:mark", "--interrupted", "--reason", "Interrupted fixture", "--idempotency-key", "park"), "hold.park")
				}
				if tc.setup == "started" || tc.setup == "person" {
					lifecycleResult(t, f.run("--json", "start", "--hold", r["hold_id"].(string), "--actor", "human:mark", "--idempotency-key", "start"), "task.start")
				}
				if tc.setup == "person" {
					moveApprove(t, f, to)
				}
			case "started-no-hold":
				q, err := reviewwork.OpenProjection(f.workspace)
				if err != nil {
					t.Fatal(err)
				}
				_, err = q.Exec(`UPDATE issues SET status='in_progress' WHERE id=?`, task)
				_ = q.Close()
				if err != nil {
					t.Fatal(err)
				}
			case "target", "stale-target":
				moveApprove(t, f, to)
			}
			if strings.HasPrefix(tc.setup, "stale-") {
				epic := from
				if tc.setup == "stale-target" {
					epic = to
				}
				_, err := epicwork.Change(epicwork.Options{WorkspaceRoot: f.workspace, MigrationsFS: fidmigrations.FS, EpicID: epic, Actor: "human:mark", IdempotencyKey: "stale", Validation: epicplan.Validation{Claim: "New claim", Verifier: "review:code"}}, "add")
				if err != nil {
					t.Fatal(err)
				}
			}
			before := snapshotEpicCancellationPersistence(t, f.workspace)
			got := f.run("--json", "issue", "move", task, "--epic", to, "--reason", "Regroup", "--actor", tc.actor)
			if tc.rule != "" {
				assertJSONFailureCode(t, got.stderr, "issue.move", "authority-denied")
				if !strings.Contains(got.stderr, tc.rule) {
					t.Fatalf("missing rule %q: %#v", tc.rule, got)
				}
				if !before.equal(snapshotEpicCancellationPersistence(t, f.workspace)) {
					t.Fatal("refusal changed persistence")
				}
				return
			}
			lifecycleResult(t, got, "issue.move")
			for _, rebuild := range []bool{false, true} {
				if rebuild {
					if rebuilt := f.run("rebuild"); rebuilt.err != nil {
						t.Fatal(rebuilt)
					}
				}
				q, err := reviewwork.OpenProjection(f.workspace)
				if err != nil {
					t.Fatal(err)
				}
				unaccepted, err := workrecord.Unaccepted(q)
				_ = q.Close()
				if err != nil {
					t.Fatal(err)
				}
				if tc.actor == "agent:orchestrator" && unaccepted[task] == "" {
					t.Fatal("move accepted the task")
				}
				if tc.setup == "person" {
					for _, epic := range []string{from, to} {
						shown, _ := lifecycleResult(t, f.run("--json", "show", epic), "issue.show")
						a := shown["epic_approval"].(map[string]any)
						if a["state"] != "stale" || !strings.Contains(fmt.Sprint(a["changes"]), task) {
							t.Fatalf("move did not stale %s and name %s: %v", epic, task, a)
						}
					}
				}
			}
		})
	}
}

func TestIssueMoveRefusals(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct{ name, setup, rule string }{
		{"taken sequence", "taken", "already held by"},
		{"zero sequence", "zero", "sequence"},
		{"same epic", "same", "current epic"},
		{"done task", "done-task", "done or cancelled tasks"},
		{"cancelled task", "cancelled-task", "done or cancelled tasks"},
		{"done source", "done-source", "open epics"},
		{"cancelled source", "cancelled-source", "open epics"},
		{"done target", "done-target", "open epics"},
		{"cancelled target", "cancelled-target", "open epics"},
		{"subtask", "subtask", "only a task"},
		{"blank reason", "blank", "reason"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			f := newMoveFixture(t, true)
			from := moveCreate(t, f, "epic", "", "sequential", "human:mark", 0)
			to := moveCreate(t, f, "epic", "", "sequential", "human:mark", 0)
			task := moveCreate(t, f, "task", from, "", "human:mark", 1)
			extra := []string{}
			reason := "Regroup"
			holder := ""
			switch tc.setup {
			case "taken":
				holder = moveCreate(t, f, "task", to, "", "human:mark", 2)
				extra = []string{"--sequence", "2"}
			case "zero":
				extra = []string{"--sequence", "0"}
			case "same":
				to = from
			case "subtask":
				task = moveCreate(t, f, "subtask", task, "", "human:mark", 0)
			case "blank":
				reason = "  "
			default:
				id := task
				if strings.HasSuffix(tc.setup, "source") {
					id = from
				}
				if strings.HasSuffix(tc.setup, "target") {
					id = to
				}
				state, _, _ := strings.Cut(tc.setup, "-")
				// Terminal subjects use a projection fixture: completion itself is covered
				// by done's receipt journeys, without calling GitHub here.
				q, err := reviewwork.OpenProjection(f.workspace)
				if err != nil {
					t.Fatal(err)
				}
				_, err = q.Exec(`UPDATE issues SET status=? WHERE id=?`, state, id)
				_ = q.Close()
				if err != nil {
					t.Fatal(err)
				}
			}
			before := snapshotEpicCancellationPersistence(t, f.workspace)
			args := append([]string{"--json", "issue", "move", task, "--epic", to, "--actor", "human:mark", "--reason", reason}, extra...)
			got := f.run(args...)
			assertJSONFailureCode(t, got.stderr, "issue.move", "invalid-argument")
			if !strings.Contains(got.stderr, tc.rule) || holder != "" && !strings.Contains(got.stderr, holder) {
				t.Fatalf("refusal=%#v", got)
			}
			if !before.equal(snapshotEpicCancellationPersistence(t, f.workspace)) {
				t.Fatal("refusal changed persistence")
			}
		})
	}
}

func TestIssueMoveExplicitSequenceAndHistoryJSON(t *testing.T) {
	t.Parallel()
	f := newMoveFixture(t, true)
	from := moveCreate(t, f, "epic", "", "prioritised", "human:mark", 0)
	to := moveCreate(t, f, "epic", "", "sequential", "human:mark", 0)
	task := moveCreate(t, f, "task", from, "", "agent:builder", 0)
	got, _ := lifecycleResult(t, f.run("--json", "issue", "move", task, "--epic", to, "--sequence", "7", "--reason", "Order backlog", "--actor", "agent:orchestrator"), "issue.move")
	if got["sequence"] != float64(7) {
		t.Fatal(got)
	}
	shown, _ := lifecycleResult(t, f.run("--json", "show", task), "issue.show")
	raw, _ := json.Marshal(shown["moves"])
	for _, want := range []string{task, from, to, "agent:orchestrator", "Order backlog"} {
		if !strings.Contains(string(raw), want) {
			t.Fatalf("moves=%s", raw)
		}
	}
}

package export

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/mbell-nzl/fid/internal/config"
	fiddb "github.com/mbell-nzl/fid/internal/db"
	"github.com/mbell-nzl/fid/internal/epicplan"
	"github.com/mbell-nzl/fid/internal/epicwork"
	"github.com/mbell-nzl/fid/internal/holdwork"
	"github.com/mbell-nzl/fid/internal/issues"
	"github.com/mbell-nzl/fid/internal/journal"
	"github.com/mbell-nzl/fid/internal/links"
)

func TestIssueMoveAuthorityAdmission(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct{ setup, rule string }{
		{"control", ""}, {"person-created", "accepted"}, {"accept", "accepted"}, {"plan-accept", "accepted"}, {"hold", "hold"}, {"started", "started"}, {"source", "source epic"}, {"target", "target epic"}, {"stale-source", "source epic"}, {"stale-target", "target epic"},
	} {
		t.Run(tc.setup, func(t *testing.T) {
			t.Parallel()
			fixture := moveAuthorityExportFixture(t, tc.setup)
			lines := leanJournalLines(t, fixture.workspace)
			for _, mode := range []string{"live", "replay", "import"} {
				t.Run(mode, func(t *testing.T) {
					t.Parallel()
					v, err := newSemanticValidator(testMigrationsFS(t), fiddb.ActiveMigrationVersion)
					if err != nil {
						t.Fatal(err)
					}
					defer func() {
						if err := v.close(); err != nil {
							t.Error(err)
						}
					}()
					for _, raw := range lines[:len(lines)-1] {
						var e journal.Event
						if err := json.Unmarshal(raw, &e); err != nil {
							t.Fatal(err)
						}
						if err := applyLeanEmptyEvent(v, mode, e); err != nil {
							t.Fatal(err)
						}
					}
					var e journal.Event
					if err := json.Unmarshal(lines[len(lines)-1], &e); err != nil {
						t.Fatal(err)
					}
					e.ActorV2.ActorType, e.ActorV2.ActorID = "agent", "orchestrator"
					e.Effects = e.Effects[:3]
					e.Idempotency = nil
					e.Effects[2].Values["actor"] = "agent:orchestrator"
					moveDetails(t, &e)["actor"] = "agent:orchestrator"
					before := handoffProjectionSnapshot(t, v)
					if mode == "live" {
						err = journal.DryRunProjectEvent(v.conn, e)
					} else {
						err = applyLeanEmptyEvent(v, mode, e)
					}
					if tc.rule == "" {
						if err != nil {
							t.Fatal(err)
						}
						return
					}
					if err == nil || !strings.Contains(err.Error(), tc.rule) {
						t.Fatalf("move=%v,want %q", err, tc.rule)
					}
					if before != handoffProjectionSnapshot(t, v) {
						t.Fatal("refusal changed projection")
					}
				})
			}
		})
	}
}

func moveAuthorityExportFixture(t *testing.T, setup string) exportSourceFixture {
	t.Helper()
	return newExportSourceFixture(t, func(t *testing.T, root string) string {
		t.Helper()
		file := filepath.Join(root, config.ProjectIdentityFileName)
		raw, err := os.ReadFile(file)
		if err != nil {
			t.Fatal(err)
		}
		raw = append(raw, []byte("\n[actors]\norchestrators=['agent:orchestrator']\n")...)
		if err := os.WriteFile(file, raw, 0600); err != nil {
			t.Fatal(err)
		}
		fixtureGit(t, root, "add", ".fid.toml")
		fixtureGit(t, root, "-c", "user.name=fid test", "-c", "user.email=fid@example.test", "-c", "commit.gpgsign=false", "commit", "-q", "--no-verify", "-m", "Policy")
		fixtureGit(t, root, "remote", "add", "origin", root)
		fixtureGit(t, root, "update-ref", "refs/remotes/origin/main", "HEAD")
		fixtureGit(t, root, "symbolic-ref", "refs/remotes/origin/HEAD", "refs/remotes/origin/main")
		create := func(kind, parent, actor, key string) string {
			t.Helper()
			o := issues.CreateOptions{WorkspaceRoot: root, MigrationsFS: testMigrationsFS(t), Kind: kind, Title: key, Actor: actor, IdempotencyKey: key}
			if kind == "epic" {
				o.Scheduling = "prioritised"
			} else {
				o.ParentID = &parent
				lane := "standard"
				o.Lane = &lane
			}
			r, err := issues.Create(o)
			if err != nil {
				t.Fatal(err)
			}
			return r.ID
		}
		source := create("epic", "", "human:mark", "source")
		target := create("epic", "", "human:mark", "target")
		approve := func(epic string) {
			t.Helper()
			_, err := epicwork.Approve(epicwork.Options{WorkspaceRoot: root, MigrationsFS: testMigrationsFS(t), EpicID: epic, Actor: "human:mark", Reason: "Approve", Confirm: func(epicplan.Plan) (bool, error) { return true, nil }})
			if err != nil {
				t.Fatal(err)
			}
		}
		// Start a discovered blocker under an approved plan so the move tests
		// the started/held rule independently of explicit task acceptance.
		var blocked string
		if setup == "started" {
			blocked = create("task", source, "human:mark", "blocked")
		}
		if setup == "source" || setup == "stale-source" || setup == "started" {
			approve(source)
		}
		if setup == "target" || setup == "stale-target" {
			approve(target)
		}
		actor := "agent:builder"
		if setup == "person-created" {
			actor = "human:mark"
		}
		task := create("task", source, actor, "task")
		if blocked != "" {
			if _, err := links.Add(links.AddOptions{WorkspaceRoot: root, MigrationsFS: testMigrationsFS(t), FromID: task, ToID: blocked, Relation: "blocks", Actor: "agent:builder", IdempotencyKey: "blocker"}); err != nil {
				t.Fatal(err)
			}
		}
		o := holdwork.Options{WorkspaceRoot: root, MigrationsFS: testMigrationsFS(t), TaskID: task, Actor: "human:mark", Reason: "Plan", IdempotencyKey: "setup"}
		switch setup {
		case "accept":
			o.IdempotencyKey = ""
			if _, err := holdwork.Accept(o); err != nil {
				t.Fatal(err)
			}
		case "plan-accept":
			approve(source)
		case "hold", "started":
			r, err := holdwork.Takeover(o)
			if err != nil {
				t.Fatal(err)
			}
			if setup == "started" {
				o.HoldID = r.Fields["hold_id"].(string)
				o.IdempotencyKey = "start"
				if _, err := holdwork.Start(o); err != nil {
					t.Fatal(err)
				}
			}
		}
		if strings.HasPrefix(setup, "stale-") {
			epic := source
			if setup == "stale-target" {
				epic = target
			}
			_, err := epicwork.Change(epicwork.Options{WorkspaceRoot: root, MigrationsFS: testMigrationsFS(t), EpicID: epic, Actor: "human:mark", IdempotencyKey: "change", Validation: epicplan.Validation{Claim: "Changed", Verifier: "review:code"}}, "add")
			if err != nil {
				t.Fatal(err)
			}
		}
		if _, err := issues.Move(issues.MoveOptions{WorkspaceRoot: root, MigrationsFS: testMigrationsFS(t), TaskID: task, EpicID: target, Actor: "human:mark", Reason: "Regroup"}); err != nil {
			t.Fatal(err)
		}
		return task
	})
}

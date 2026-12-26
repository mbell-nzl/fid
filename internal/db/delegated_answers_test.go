package db

import (
	"path/filepath"
	"reflect"
	"testing"
)

func TestDelegatedAnswerMigrationPreservesDecisionReferences(t *testing.T) {
	t.Parallel()
	m, conn := newTestMigrator(t, filepath.Join(t.TempDir(), "fid.sqlite"), testMigrationsFS(t))
	defer closeMigrator(t, m, conn)
	if err := m.Migrate(51); err != nil {
		t.Fatal(err)
	}
	for _, statement := range []string{
		`INSERT INTO issues(id,kind,title,workflow_id,status,created_at,updated_at) VALUES('FID-a','task','Work','task-default','todo','2026-12-24T00:00:00Z','2026-12-24T00:00:00Z'),('FID-e','epic','Epic','epic-default','todo','2026-12-24T00:00:00Z','2026-12-24T00:00:00Z')`,
		`INSERT INTO holds(id,task_id,worktree_id,worktree_root,actor,since,expires_at) VALUES('HLD-1','FID-a','one','/w/one','agent:builder','2026-12-24T00:00:00Z','2026-12-24T01:00:00Z')`,
		`INSERT INTO policy_snapshots VALUES(1,'built-in defaults',NULL,'digest','{}')`,
		`INSERT INTO handoffs VALUES('HOF-1','FID-a','HLD-1',1,'{}')`,
		`INSERT INTO review_rounds VALUES('RND-1','FID-a','HOF-1','{}')`,
		`INSERT INTO round_findings VALUES('RND-1-1','RND-1','{}')`,
		`INSERT INTO person_decisions VALUES('PDN-answer','answer','human:mark','task','FID-a','Yes','QST-1','2026-12-24T00:05:00Z',NULL),('PDN-epic','approve-epic','human:mark','epic','FID-e','Approve','digest','2026-12-24T00:05:00Z','{}'),('PDN-close','close-finding','human:mark','task','FID-a','Close','RND-1-1','2026-12-24T00:05:00Z',NULL)`,
		`INSERT INTO questions VALUES('QST-1','FID-a','HLD-1','Include retries?','agent:builder','2026-12-24T00:04:00Z','2026-12-24T00:05:00Z','answered','PDN-answer'),('QST-2','FID-a','HLD-1','Include timeouts?','agent:builder','2026-12-24T00:06:00Z',NULL,NULL,NULL)`,
		`INSERT INTO epic_plan_acceptances VALUES('FID-a','PDN-epic')`,
		`INSERT INTO finding_closures VALUES('RND-1-1',NULL,'PDN-close','closed','Close')`,
	} {
		if _, err := conn.Exec(statement); err != nil {
			t.Fatal(err)
		}
	}
	before := snapshotBaseline(t, conn).Rows
	if err := m.Migrate(52); err != nil {
		t.Fatal(err)
	}
	assertForeignKeyCheckClean(t, conn)
	assertIntegrityCheckClean(t, conn)
	if after := snapshotBaseline(t, conn).Rows; !reflect.DeepEqual(after, before) {
		t.Fatal("up migration changed historical rows")
	}
	if err := m.Migrate(51); err != nil {
		t.Fatal(err)
	}
	if after := snapshotBaseline(t, conn).Rows; !reflect.DeepEqual(after, before) {
		t.Fatal("down migration changed historical rows")
	}
	assertForeignKeyCheckClean(t, conn)
	if err := m.Migrate(52); err != nil {
		t.Fatal(err)
	}
	const insert = `INSERT INTO person_decisions VALUES(? ,?,'agent:orchestrator','task','FID-a','Yes',?,'2026-12-24T00:07:00Z',?)`
	for _, test := range []struct {
		id, kind, binding string
		policy            any
		allowed           bool
	}{
		{"PDN-unbound", "answer", "QST-2", nil, false},
		{"PDN-agent-accept", "accept", "FID-a", nil, false},
		{"PDN-agent-answer", "answer", "QST-2", `{"policy_snapshot":1}`, true},
	} {
		if _, err := conn.Exec(insert, test.id, test.kind, test.binding, test.policy); (err == nil) != test.allowed {
			t.Fatalf("%s: error=%v, allowed=%v", test.id, err, test.allowed)
		}
	}
	if err := m.Migrate(51); err == nil {
		t.Fatal("downgrade silently discarded a delegated answer")
	}
	assertForeignKeyCheckClean(t, conn)
	var actor string
	if err := conn.QueryRow(`SELECT actor FROM person_decisions WHERE id='PDN-agent-answer'`).Scan(&actor); err != nil || actor != "agent:orchestrator" {
		t.Fatalf("failed downgrade changed answer: %s/%v", actor, err)
	}
}

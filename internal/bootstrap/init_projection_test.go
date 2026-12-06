package bootstrap

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/mbell-nzl/fid/internal/config"
	fiddb "github.com/mbell-nzl/fid/internal/db"
	"github.com/mbell-nzl/fid/internal/gittest"
)

func TestInitComparesWholeProjection(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct{ name, sql, want string }{
		{"unchanged", "", ""},
		{"canonical row", `UPDATE workflows SET name='changed' WHERE id='task-default'`, "workflows"},
		{"canonical storage class", `UPDATE workflows SET applies_to=x'b5ab24' WHERE id='task-default'`, "workflows"},
		{"deleted row", `DELETE FROM workflow_states WHERE workflow_id='task-default' AND state='todo'`, "workflow_states"},
		{"digest", `UPDATE projection_files SET digest='sha256:changed'`, "projection_files"},
		{"size", `UPDATE projection_files SET size=size+1`, "projection_files"},
		{"mtime", `UPDATE projection_files SET mtime_ns=mtime_ns+1`, "projection_files"},
		{"offset", `UPDATE projection_files SET applied_bytes=applied_bytes+1`, "projection_files"},
		{"extra table", `CREATE TABLE future_projection (id TEXT PRIMARY KEY)`, "tables"},
		{"missing table", `DROP TABLE agent_runs`, "tables"},
		{"invalid recording time", `UPDATE projection_files SET recorded_at_ns=0`, "recording time"},
		{"wrong modified flag", `UPDATE projection_validation SET vcs_modified=1-vcs_modified`, "validation build"},
		{"canonical timestamp", `UPDATE projection_meta SET updated_at='2000-01-01T00:00:00Z'`, "projection_meta"},
		{"future recording time", `UPDATE projection_files SET recorded_at_ns=9223372036854775807`, "recording time"},
		{"wrong build", `UPDATE projection_validation SET vcs_revision='other'`, "validation build"},
		{"missing build", `DELETE FROM projection_validation`, "validation build"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			root := gittest.NewWorkspace(t)
			_, err := initializeWorkspaceWithHooks(InitOptions{WorkspaceRoot: root, MigrationsFS: migrationFixtureFS(t)}, initHooks{before: func(stage initStage) error {
				if stage != initStageRebuilt || tc.sql == "" {
					return nil
				}
				paths, err := filepath.Glob(filepath.Join(filepath.Dir(config.LedgerDir(root)), config.LedgerStagingPrefix+"*", "fid", "fid.sqlite"))
				if err != nil || len(paths) != 1 {
					t.Fatalf("staged projection = %v/%v", paths, err)
				}
				conn, err := fiddb.Open(paths[0])
				if err != nil {
					return err
				}
				defer closeBootstrapDB(conn)
				_, err = conn.Exec(tc.sql)
				return err
			}})
			if tc.want == "" {
				if err != nil {
					t.Fatalf("unchanged staged rebuild refused: %v", err)
				}
				return
			}
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("init = %v, want refusal naming %q", err, tc.want)
			}
			if _, err := os.Stat(config.LedgerDir(root)); !os.IsNotExist(err) {
				t.Fatalf("refused init activated ledger: %v", err)
			}
		})
	}
}

func TestInitComparesFutureTableRowsByPrimaryKey(t *testing.T) {
	t.Parallel()
	for _, field := range []string{"unchanged", "recorded_at_ns", "vcs_revision", "storage class", "schema"} {
		t.Run(field, func(t *testing.T) {
			t.Parallel()
			root := gittest.NewWorkspace(t)
			_, err := initializeWorkspaceWithHooks(InitOptions{WorkspaceRoot: root, MigrationsFS: migrationFixtureFS(t)}, initHooks{before: func(stage initStage) error {
				if stage != initStageGenesisAppended && stage != initStageRebuilt {
					return nil
				}
				paths, err := filepath.Glob(filepath.Join(filepath.Dir(config.LedgerDir(root)), config.LedgerStagingPrefix+"*", "fid", "fid.sqlite"))
				if err != nil || len(paths) != 1 {
					t.Fatalf("staged projection=%v/%v", paths, err)
				}
				conn, err := fiddb.Open(paths[0])
				if err != nil {
					return err
				}
				defer closeBootstrapDB(conn)
				if _, err := conn.Exec(`CREATE TABLE "future table" (id TEXT, part INTEGER, recorded_at_ns INTEGER, vcs_revision BLOB, PRIMARY KEY (id,part))`); err != nil {
					return err
				}
				rows := []string{`('same',1,123,x'0102')`, `('same',2,456,NULL)`}
				if stage == initStageRebuilt {
					rows[0], rows[1] = rows[1], rows[0]
				}
				if _, err := conn.Exec(`INSERT INTO "future table" VALUES ` + strings.Join(rows, ",")); err != nil {
					return err
				}
				if stage != initStageRebuilt {
					return nil
				}
				switch field {
				case "recorded_at_ns":
					_, err = conn.Exec(`UPDATE "future table" SET recorded_at_ns=999 WHERE part=2`)
				case "vcs_revision":
					_, err = conn.Exec(`UPDATE "future table" SET vcs_revision=x'0304' WHERE part=1`)
				case "storage class":
					_, err = conn.Exec(`UPDATE "future table" SET vcs_revision='AQI=' WHERE part=1`)
				case "schema":
					_, err = conn.Exec(`ALTER TABLE "future table" ADD COLUMN extra TEXT`)
				}
				return err
			}})
			if field == "unchanged" {
				if err != nil {
					t.Fatalf("reordered equal rows refused: %v", err)
				}
				return
			}
			if err == nil || !strings.Contains(err.Error(), "future table") {
				t.Fatalf("changed future %s accepted: %v", field, err)
			}
			if _, err := os.Stat(config.LedgerDir(root)); !os.IsNotExist(err) {
				t.Fatalf("refused init activated ledger: %v", err)
			}
		})
	}
}

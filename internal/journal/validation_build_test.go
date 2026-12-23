package journal

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/mbell-nzl/fid/internal/config"
	fiddb "github.com/mbell-nzl/fid/internal/db"
	"github.com/mbell-nzl/fid/internal/gittest"
)

func TestJournalEditsValidationBuild(t *testing.T) {
	t.Parallel()
	root, _ := journalEditsWorkspace(t, false)
	ledger := config.LedgerDir(root)
	build := validationBuild{Revision: "new-revision", Modified: true}
	result, err := ensureProjectionFreshForBuild(ledger, testProjectMigrationsFS(t), nil, build)
	if err != nil || result.Decision != fiddb.ProjectionFresh || result.ReplayStats.EventsReplayed != 0 {
		t.Fatalf("new build refresh = %+v/%v", result, err)
	}
	conn := openReplayDB(t, filepath.Join(ledger, "fid.sqlite"))
	defer closeProjectDB(t, conn)
	needs, err := needsJournalValidation(conn, build)
	if err != nil || needs {
		t.Fatalf("same build still needs validation: %v/%v", needs, err)
	}
	for _, other := range []validationBuild{{Revision: "other", Modified: true}, {Revision: build.Revision, Modified: false}, {}} {
		if needs, err := needsJournalValidation(conn, other); err != nil || !needs {
			t.Fatalf("build %+v needs validation = %v/%v", other, needs, err)
		}
	}
	// A marker table disappears on replacement, proving that a build change
	// validates without replacing the installed projection.
	if _, err := conn.Exec(`CREATE TABLE preserve_projection (n INTEGER)`); err != nil {
		t.Fatal(err)
	}
	if _, err := ensureProjectionFreshForBuild(ledger, testProjectMigrationsFS(t), nil, build); err != nil {
		t.Fatal(err)
	}
	if _, err := conn.Exec(`INSERT INTO preserve_projection VALUES (1)`); err != nil {
		t.Fatal(err)
	}
}

func TestJournalEditsBuildValidatesStatefulRules(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name    string
		pending bool
	}{
		{name: "fresh"},
		{name: "catch-up", pending: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			ledger := journalWithTrustedInvalidHistory(t)
			if tc.pending {
				writeReplayEvents(t, filepath.Join(ledger, "journal", "2026-06-07.jsonl"), scaleIssueCreatedEvent(1, 9, 1))
			}
			dbPath := filepath.Join(ledger, "fid.sqlite")
			before, err := os.ReadFile(dbPath)
			if err != nil {
				t.Fatal(err)
			}
			result, err := ensureProjectionFreshForBuild(ledger, testProjectMigrationsFS(t), nil, validationBuild{Revision: "stricter-build"})
			if err == nil || !strings.Contains(err.Error(), "FOREIGN KEY") {
				t.Fatalf("new build accepted invalid history: %+v/%v", result, err)
			}
			after, err := os.ReadFile(dbPath)
			if err != nil || !bytes.Equal(before, after) {
				t.Fatalf("refusal changed installed projection: %v", err)
			}
		})
	}
}

func journalWithTrustedInvalidHistory(t *testing.T) string {
	t.Helper()
	root, path := journalEditsWorkspace(t, true)
	ledger := config.LedgerDir(root)
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	// Model history accepted by an older build, which does not satisfy this
	// build's relational rules. Its trusted stats match, while the checkpoint
	// is in a later file. Shape inspection alone cannot refuse it.
	if err := os.WriteFile(path, bytes.ReplaceAll(raw, []byte("task-default"), []byte("lost-default")), 0600); err != nil {
		t.Fatal(err)
	}
	info, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	conn := openReplayDB(t, filepath.Join(ledger, "fid.sqlite"))
	defer closeProjectDB(t, conn)
	if _, err := conn.Exec(`UPDATE projection_files SET mtime_ns=?, recorded_at_ns=? WHERE file=?`, info.ModTime().UnixNano(), info.ModTime().Add(3*time.Second).UnixNano(), filepath.Base(path)); err != nil {
		t.Fatal(err)
	}
	return ledger
}

func TestJournalEditsUnknownBuildValidatesOncePerProcess(t *testing.T) {
	t.Parallel()
	root, _ := journalEditsWorkspace(t, false)
	ledger := config.LedgerDir(root)
	conn := openReplayDB(t, filepath.Join(ledger, "fid.sqlite"))
	defer closeProjectDB(t, conn)
	if _, err := conn.Exec(`CREATE TRIGGER refuse_repeat_validation BEFORE UPDATE ON projection_validation BEGIN SELECT RAISE(FAIL, 'repeat validation'); END`); err != nil {
		t.Fatal(err)
	}
	// Rebuild above already fully validated this installed file in this
	// process. Missing VCS metadata must not force another validation on each
	// domain read within the same command.
	if _, err := ensureProjectionFreshForBuild(ledger, testProjectMigrationsFS(t), nil, validationBuild{}); err != nil {
		t.Fatalf("same process repeated unknown-build validation: %v", err)
	}
}

func TestJournalEditsUnknownBuildRecordNotTrusted(t *testing.T) {
	t.Parallel()
	root, _ := journalEditsWorkspace(t, false)
	root = gittest.ResolvedPath(t, root)
	ledger := config.LedgerDir(root)
	path := filepath.Join(ledger, "fid.sqlite")
	// Model a new process: an empty on-disk revision is not evidence of which
	// admission rules validated this file.
	unversionedValidations.Delete(path)
	conn := openReplayDB(t, path)
	if _, err := conn.Exec(`CREATE TABLE validations (n INTEGER); INSERT INTO validations VALUES (0); CREATE TRIGGER count_validation AFTER UPDATE ON projection_validation BEGIN UPDATE validations SET n=n+1; END`); err != nil {
		t.Fatal(err)
	}
	closeProjectDB(t, conn)
	for i := 0; i < 2; i++ {
		if _, err := ensureProjectionFreshForBuild(ledger, testProjectMigrationsFS(t), nil, validationBuild{}); err != nil {
			t.Fatal(err)
		}
	}
	conn = openReplayDB(t, path)
	var count int
	if err := conn.QueryRow(`SELECT n FROM validations`).Scan(&count); err != nil || count != 1 {
		t.Fatalf("validations=%d/%v, want one", count, err)
	}
	closeProjectDB(t, conn)
	// Installing a different inode must discard the process's remembered pass.
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	replacement := path + ".replacement"
	if err := os.WriteFile(replacement, raw, 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(replacement, path); err != nil {
		t.Fatal(err)
	}
	if _, err := ensureProjectionFreshForBuild(ledger, testProjectMigrationsFS(t), nil, validationBuild{}); err != nil {
		t.Fatal(err)
	}
	conn = openReplayDB(t, path)
	defer closeProjectDB(t, conn)
	if err := conn.QueryRow(`SELECT n FROM validations`).Scan(&count); err != nil || count != 2 {
		t.Fatalf("replacement validations=%d/%v, want two", count, err)
	}
}

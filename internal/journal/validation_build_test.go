package journal

import (
	"path/filepath"
	"testing"

	"github.com/mbell-nzl/fid/internal/config"
	fiddb "github.com/mbell-nzl/fid/internal/db"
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

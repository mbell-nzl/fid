package export

import (
	"bytes"
	"errors"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"github.com/mbell-nzl/fid/internal/checkread"
	"github.com/mbell-nzl/fid/internal/config"
	fiddb "github.com/mbell-nzl/fid/internal/db"
	"github.com/mbell-nzl/fid/internal/gittest"
	"github.com/mbell-nzl/fid/internal/journal"
)

func TestOlderArchiveImportsAndRebuildsWithCurrentProjection(t *testing.T) {
	t.Parallel()
	for _, name := range []string{"schema-44.zip", "schema-45.zip"} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			assertOlderArchiveRebuild(t, filepath.Join("..", "backup", "testdata", name))
		})
	}
}

func assertOlderArchiveRebuild(t *testing.T, archive string) {
	t.Helper()
	m := archiveManifest(t, archive)
	if m["projection_schema"].(float64) >= float64(fiddb.ActiveMigrationVersion) {
		t.Fatal("historical fixture must predate the current migration")
	}
	target := gittest.ResolvedPath(t, gittest.NewWorkspace(t))
	if _, err := Import(ImportOptions{ArchivePath: archive, RepositoryRoot: target, MigrationsFS: testMigrationsFS(t), IdempotencyKey: "older"}); err != nil {
		t.Fatalf("import historical archive: %+v", err)
	}
	conn, err := fiddb.Open(config.WorkspacePathsForRoot(target).DatabasePath)
	if err != nil {
		t.Fatal(err)
	}
	var version int
	if err := conn.QueryRow(`SELECT version FROM schema_migrations`).Scan(&version); err != nil {
		t.Fatal(err)
	}
	if err := conn.Close(); err != nil {
		t.Fatal(err)
	}
	if version != fiddb.ActiveMigrationVersion {
		t.Fatalf("installed projection = %d, want %d", version, fiddb.ActiveMigrationVersion)
	}
	before := filepath.Join(t.TempDir(), "before.zip")
	if _, err := Create(CreateOptions{WorkspaceRoot: target, ArchivePath: before}); err != nil {
		t.Fatal(err)
	}
	stats, err := journal.RebuildWorkspace(target, testMigrationsFS(t))
	if err != nil || stats.EventsReplayed != 3 {
		t.Fatalf("rebuild = %+v, %v, want all 3 historical Events", stats, err)
	}
	after := filepath.Join(t.TempDir(), "after.zip")
	if _, err := Create(CreateOptions{WorkspaceRoot: target, ArchivePath: after}); err != nil {
		t.Fatal(err)
	}
	left, err := os.ReadFile(before)
	if err != nil {
		t.Fatal(err)
	}
	right, err := os.ReadFile(after)
	if err != nil || !bytes.Equal(left, right) {
		t.Fatalf("export after rebuild differs: %v", err)
	}
}

func TestNewerArchiveIsRefusedWithUpgradeGuidance(t *testing.T) {
	t.Parallel()
	fixture := newExportSourceFixture(t, nil)
	for _, row := range []struct{ name, archiveVersion, currentVersion string }{
		{"projection", strconv.Itoa(fiddb.ActiveMigrationVersion + 1), strconv.Itoa(fiddb.ActiveMigrationVersion)},
		{"manifest", "fid.export-manifest.v99", "fid.export-manifest.v2"},
	} {
		t.Run(row.name, func(t *testing.T) {
			t.Parallel()
			entries := archiveContents(t, fixture.archive)
			m := decodeManifestMap(t, entries["manifest.json"])
			if row.name == "projection" {
				m["projection_schema"] = fiddb.ActiveMigrationVersion + 1
			} else {
				m["schema"] = row.archiveVersion
				m["future_field"] = "unknown to this fid"
			}
			entries["manifest.json"] = encodeManifestMap(t, m)
			archive := filepath.Join(t.TempDir(), "newer.zip")
			writeTestArchive(t, archive, entries)
			target := gittest.ResolvedPath(t, gittest.NewWorkspace(t))
			before := workspaceTreeDigest(t, target)
			for _, operation := range []string{"validate", "import"} {
				var err error
				if operation == "validate" {
					_, err = Validate(ValidateOptions{ArchivePath: archive, MigrationsFS: testMigrationsFS(t)})
				} else {
					_, err = Import(ImportOptions{ArchivePath: archive, RepositoryRoot: target, MigrationsFS: testMigrationsFS(t), IdempotencyKey: "newer"})
				}
				var invalid *InvalidArchiveError
				if !errors.As(err, &invalid) || len(invalid.Checks) != 1 || invalid.Checks[0].Code != "archive-from-newer-fid" {
					t.Fatalf("%s = %+v, want archive-from-newer-fid", operation, err)
				}
				for _, text := range []string{row.archiveVersion, row.currentVersion, "upgrade fid"} {
					if !strings.Contains(invalid.Checks[0].Detail, text) {
						t.Fatalf("check = %+v, want %q", invalid.Checks[0], text)
					}
				}
				if workspaceTreeDigest(t, target) != before {
					t.Fatal("refused archive changed target")
				}
			}
		})
	}
}

// This archive was accepted by schema-44 fid when the retention cap was
// 64 MiB. Today's capture policy must not invalidate its canonical history.
func TestOlderArchiveKeepsHistoricallyValidArtifactOverNewRetentionCap(t *testing.T) {
	t.Parallel()
	archive := filepath.Join("..", "backup", "testdata", "schema-44-large-artifact.zip")
	_, err := Validate(ValidateOptions{ArchivePath: archive, MigrationsFS: testMigrationsFS(t)})
	var invalid *InvalidArchiveError
	if errors.As(err, &invalid) {
		t.Fatalf("historically valid archive rejected: %+v", invalid.Checks)
	}
	if err != nil {
		t.Fatal(err)
	}
	target := gittest.ResolvedPath(t, gittest.NewWorkspace(t))
	for _, key := range []string{"older-large", "current-reexport"} {
		if _, err := Import(ImportOptions{ArchivePath: archive, RepositoryRoot: target, MigrationsFS: testMigrationsFS(t), IdempotencyKey: key}); err != nil {
			t.Fatalf("import historically valid Artifact: %v", err)
		}
		stats, err := journal.RebuildWorkspace(target, testMigrationsFS(t))
		if err != nil || stats.EventsReplayed != 11 {
			t.Fatalf("historical rebuild = %+v, %v", stats, err)
		}
		assertHistoricalArtifact(t, target)
		archive = filepath.Join(t.TempDir(), "current.zip")
		if _, err := Create(CreateOptions{WorkspaceRoot: target, ArchivePath: archive}); err != nil {
			t.Fatal(err)
		}
		if archiveManifest(t, archive)["projection_schema"] != float64(fiddb.ActiveMigrationVersion) {
			t.Fatal("re-export must use today's projection schema")
		}
		target = gittest.ResolvedPath(t, gittest.NewWorkspace(t))
	}
}

func assertHistoricalArtifact(t *testing.T, root string) {
	t.Helper()
	conn, err := fiddb.Open(config.WorkspacePathsForRoot(root).DatabasePath)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = conn.Close() }()
	var task string
	if err := conn.QueryRow(`SELECT task_id FROM check_starts`).Scan(&task); err != nil {
		t.Fatal(err)
	}
	records, err := checkread.Read(conn, task)
	if err != nil || len(records) != 1 || records[0].Result == nil || !records[0].Result.Counts || len(records[0].Result.Artifacts) != 1 {
		t.Fatalf("historical records = %+v, %v", records, err)
	}
	artifact := records[0].Result.Artifacts[0]
	body := filepath.Join(config.LedgerDir(root), "artifacts", strings.TrimPrefix(artifact.Digest, "sha256:"))
	info, err := os.Stat(body)
	if err != nil || info.Size() != (50<<20)+1 || artifact.SizeBytes != (50<<20)+1 {
		t.Fatalf("historical body = %+v, %v; metadata = %+v", info, err, artifact)
	}
	if got, err := fileDigest(body); err != nil || got != artifact.Digest {
		t.Fatalf("historical body digest = %q, %v", got, err)
	}
}

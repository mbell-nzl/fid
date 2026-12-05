package main

import (
	"archive/zip"
	"bytes"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/mbell-nzl/fid/internal/config"
	fiddb "github.com/mbell-nzl/fid/internal/db"
	"github.com/mbell-nzl/fid/internal/journal"
)

// The fixture is an unmodified export made by fid at the commit documented
// beside it. Only the backup wrapper and ZIP encoding vary in these tests.
func historicalBackupFolder(t *testing.T) (string, map[string]string, backupFolderManifestForTest) {
	t.Helper()
	return historicalBackupFolderFromArchive(t, "schema-44.zip")
}

func historicalBackupFolderFromArchive(t *testing.T, name string) (string, map[string]string, backupFolderManifestForTest) {
	t.Helper()
	archive := filepath.Join("..", "..", "internal", "backup", "testdata", name)
	payload, err := os.ReadFile(archive)
	if err != nil {
		t.Fatal(err)
	}
	members := exportMembersForBackup(t, payload)
	var m backupFolderManifestForTest
	if err := json.Unmarshal(members["manifest.json"], &m); err != nil {
		t.Fatal(err)
	}
	var genesis journal.Event
	if err := genesis.UnmarshalJSON(bytes.SplitN(members["journal/00000001.jsonl"], []byte{'\n'}, 2)[0]); err != nil {
		t.Fatal(err)
	}
	m.GenesisEventHash, err = journal.HashEvent(genesis)
	if err != nil {
		t.Fatal(err)
	}
	m.ManifestSchema, m.Schema = m.Schema, "fid.backup.v2"
	m.EntryCount = len(members)
	files := map[string]string{}
	for name, contents := range members {
		files[m.ProjectID+"/"+name] = string(contents)
	}
	m.ArchiveDigest = folderArchiveDigestForTest(t, m.ProjectID, files)
	return m.ProjectID, files, m
}

func TestRestoreOlderBackupUsesMembersAndReportsRecordedDigest(t *testing.T) {
	t.Parallel()
	for _, encoding := range []string{"original", "different compression", "changed digest alone"} {
		t.Run(encoding, func(t *testing.T) {
			t.Parallel()
			id, files, m := historicalBackupFolder(t)
			switch encoding {
			case "different compression":
				var archive bytes.Buffer
				writer := zip.NewWriter(&archive)
				for name, content := range files {
					member, err := writer.CreateHeader(&zip.FileHeader{Name: strings.TrimPrefix(name, id+"/"), Method: zip.Store})
					if err != nil {
						t.Fatal(err)
					}
					if _, err := member.Write([]byte(content)); err != nil {
						t.Fatal(err)
					}
				}
				if err := writer.Close(); err != nil {
					t.Fatal(err)
				}
				different := fmt.Sprintf("sha256:%x", sha256.Sum256(archive.Bytes()))
				if different == m.ArchiveDigest {
					t.Fatal("fixture must have a different ZIP encoding")
				}
				m.ArchiveDigest = different
			case "changed digest alone":
				m.ArchiveDigest = "sha256:" + strings.Repeat("a", 64)
			}
			files[id+"/backup.json"] = mustJSON(t, m)
			fixture := newBackupFixture(t)
			fixture.setTarget(fixture.target)
			fixture.commitToTarget(files)
			workspace := fixture.restoreWorkspace(id)
			restored, _ := decodeRestoreSuccess(t, fixture.restore(workspace, "--json"))
			if restored.ArchiveDigest != m.ArchiveDigest || restored.EventCount != 3 || restored.TerminalEventHash != m.TerminalEventHash {
				t.Fatalf("restored = %+v, want recorded digest and historical Events", restored)
			}
			before := executeCommandForTest(workspace, "--json", "issue", "list")
			if before.err != nil || !strings.Contains(before.stdout, "Written before epic validations") {
				t.Fatalf("historical task = %+v", before)
			}
			runFIDCommand(t, workspace, "rebuild")
			after := executeCommandForTest(workspace, "--json", "issue", "list")
			if after.err != nil || after.stdout != before.stdout {
				t.Fatalf("historical state changed after rebuild: %+v", after)
			}
		})
	}
}

func TestRestoreNewerBackupRefusalIsNotRetryable(t *testing.T) {
	t.Parallel()
	for _, version := range []string{"projection", "manifest"} {
		t.Run(version, func(t *testing.T) {
			t.Parallel()
			assertNewerBackupRefused(t, version)
		})
	}
}

func assertNewerBackupRefused(t *testing.T, version string) {
	t.Helper()
	id, files, m := historicalBackupFolder(t)
	var manifest map[string]any
	if err := json.Unmarshal([]byte(files[id+"/manifest.json"]), &manifest); err != nil {
		t.Fatal(err)
	}
	if version == "projection" {
		manifest["projection_schema"] = fiddb.ActiveMigrationVersion + 1
	} else {
		manifest["schema"] = "fid.export-manifest.v99"
		manifest["entries"] = map[string]any{"future": "different inventory format"}
	}
	files[id+"/manifest.json"] = mustJSON(t, manifest)
	files[id+"/backup.json"] = mustJSON(t, m)
	fixture := newBackupFixture(t)
	fixture.setTarget(fixture.target)
	fixture.commitToTarget(files)
	failed := decodeRestoreFailure(t, fixture.restore(fixture.restoreWorkspace(id), "--json"), 6)
	if failed.Retryable || !strings.Contains(mustJSON(t, failed.Details), "archive-from-newer-fid") || !strings.Contains(mustJSON(t, failed.Details), "upgrade fid") {
		t.Fatalf("newer refusal = %+v", failed)
	}
}

func TestRestoreChecksEveryMemberAgainstManifest(t *testing.T) {
	t.Parallel()
	for _, row := range []struct{ name, code string }{
		{"missing", "entry-missing"}, {"extra", "entry-extra"},
		{"changed", "member-digest-mismatch"}, {"resized", "size-mismatch"},
		{"size metadata alone", "size-mismatch"},
	} {
		t.Run(row.name, func(t *testing.T) {
			t.Parallel()
			id, files, m := historicalBackupFolder(t)
			member := "journal/00000001.jsonl"
			switch row.name {
			case "missing":
				delete(files, id+"/"+member)
			case "extra":
				member = "unexpected.txt"
				files[id+"/"+member] = "unexpected"
			case "changed":
				files[id+"/"+member] = strings.Replace(files[id+"/"+member], "Written", "Changed", 1)
			case "resized":
				files[id+"/"+member] += "x"
			case "size metadata alone":
				var manifest map[string]any
				if err := json.Unmarshal([]byte(files[id+"/manifest.json"]), &manifest); err != nil {
					t.Fatal(err)
				}
				item := manifest["entries"].([]any)[0].(map[string]any)
				item["size_bytes"] = item["size_bytes"].(float64) + 1
				files[id+"/manifest.json"] = mustJSON(t, manifest)
			}
			files[id+"/backup.json"] = mustJSON(t, m)
			fixture := newBackupFixture(t)
			fixture.setTarget(fixture.target)
			fixture.commitToTarget(files)
			workspace := fixture.restoreWorkspace(id)
			failed := decodeRestoreFailure(t, fixture.restore(workspace, "--json"), 6)
			detail := mustJSON(t, failed.Details)
			if !strings.Contains(detail, row.code) || !strings.Contains(detail, member) {
				t.Fatalf("member refusal = %s, want %s naming %s", detail, row.code, member)
			}
		})
	}
}

func TestRestoreHistoricalArtifactSurvivesCurrentBackup(t *testing.T) {
	t.Parallel()
	id, files, m := historicalBackupFolderFromArchive(t, "schema-44-large-artifact.zip")
	files[id+"/backup.json"] = mustJSON(t, m)
	fixture := newBackupFixture(t)
	fixture.setTarget(fixture.target)
	fixture.commitToTarget(files)
	workspace := fixture.restoreWorkspace(id)
	for _, generation := range []string{"older", "current"} {
		restored, _ := decodeRestoreSuccess(t, fixture.restore(workspace, "--json"))
		if restored.EventCount != 11 {
			t.Fatalf("%s restore Event count = %d", generation, restored.EventCount)
		}
		runFIDCommand(t, workspace, "rebuild")
		conn, err := fiddb.Open(config.WorkspacePathsForRoot(workspace).DatabasePath)
		if err != nil {
			t.Fatal(err)
		}
		var size int64
		var digest string
		err = conn.QueryRow(`SELECT size_bytes,digest FROM referenced_artifacts`).Scan(&size, &digest)
		_ = conn.Close()
		if err != nil || size != (50<<20)+1 {
			t.Fatalf("%s historical Artifact = %d, %v", generation, size, err)
		}
		body := filepath.Join(config.LedgerDir(workspace), "artifacts", strings.TrimPrefix(digest, "sha256:"))
		data, err := os.ReadFile(body)
		if err != nil || fmt.Sprintf("sha256:%x", sha256.Sum256(data)) != digest {
			t.Fatalf("%s historical Artifact bytes changed: %v", generation, err)
		}
		if generation == "older" {
			// This backup re-exports the old Events with today's schema.
			saved := fixture.backup(workspace, "--json")
			if saved.err != nil {
				t.Fatalf("backup restored history: %+v", saved)
			}
			if err := os.RemoveAll(config.LedgerDir(workspace)); err != nil {
				t.Fatal(err)
			}
		}
	}
}

func TestRestorePreBaseline45BackupRebuildsAtBaseline(t *testing.T) {
	t.Parallel()
	id, files, m := historicalBackupFolderFromArchive(t, "schema-45.zip")
	files[id+"/backup.json"] = mustJSON(t, m)
	fixture := newBackupFixture(t)
	fixture.setTarget(fixture.target)
	fixture.commitToTarget(files)
	root := fixture.restoreWorkspace(id)
	restored, _ := decodeRestoreSuccess(t, fixture.restore(root, "--json"))
	if restored.EventCount != 3 || restored.TerminalEventHash != m.TerminalEventHash {
		t.Fatalf("restored = %+v", restored)
	}
	before := executeCommandForTest(root, "--json", "issue", "list")
	if before.err != nil || !strings.Contains(before.stdout, "Before the migration baseline") {
		t.Fatalf("historical task = %+v", before)
	}
	runFIDCommand(t, root, "rebuild")
	after := executeCommandForTest(root, "--json", "issue", "list")
	if after.err != nil || after.stdout != before.stdout {
		t.Fatalf("historical state changed after rebuild = %+v", after)
	}
	conn, err := fiddb.Open(config.WorkspacePathsForRoot(root).DatabasePath)
	if err != nil {
		t.Fatal(err)
	}
	defer closeCommandDB(t, conn)
	var version int
	if err := conn.QueryRow(`SELECT version FROM schema_migrations`).Scan(&version); err != nil || version != fiddb.ActiveMigrationVersion {
		t.Fatalf("restored migration = %d/%v", version, err)
	}
}

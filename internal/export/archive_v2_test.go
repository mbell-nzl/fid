package export

import (
	"errors"
	"os"
	"path/filepath"
	"testing"

	"github.com/mbell-nzl/fid/internal/bootstrap"
	"github.com/mbell-nzl/fid/internal/gittest"
)

func TestValidateHasNoSourceOrDestinationEffects(t *testing.T) {
	t.Parallel()
	workspace, destination := gittest.NewWorkspace(t), t.TempDir()
	if _, err := bootstrap.InitializeWorkspace(bootstrap.InitOptions{WorkspaceRoot: workspace, MigrationsFS: testMigrationsFS(t), Prefix: "FID"}); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(destination, "sentinel.txt"), []byte("operator files remain intact"), 0o600); err != nil {
		t.Fatal(err)
	}
	archive := filepath.Join(destination, "recovery.zip")
	if _, err := Create(CreateOptions{WorkspaceRoot: workspace, ArchivePath: archive}); err != nil {
		t.Fatal(err)
	}
	for _, invalid := range []bool{false, true} {
		if invalid {
			contents := archiveContents(t, archive)
			m := decodeManifestMap(t, contents["manifest.json"])
			m["project_id"] = "project-foreign"
			contents["manifest.json"] = encodeManifestMap(t, m)
			writeTestArchive(t, archive, contents)
		}
		sourceBefore, destinationBefore := workspaceTreeDigest(t, workspace), workspaceTreeDigest(t, destination)
		_, err := Validate(ValidateOptions{ArchivePath: archive, MigrationsFS: testMigrationsFS(t)})
		if (err != nil) != invalid {
			t.Fatalf("invalid=%v error=%v", invalid, err)
		}
		if workspaceTreeDigest(t, workspace) != sourceBefore || workspaceTreeDigest(t, destination) != destinationBefore {
			t.Fatal("validation changed source or destination")
		}
	}
}

func TestCreateRecoveryManifestV2ConfigAndOrdinalJournal(t *testing.T) {
	t.Parallel()
	workspace := gittest.NewWorkspace(t)
	if _, err := bootstrap.InitializeWorkspace(bootstrap.InitOptions{WorkspaceRoot: workspace, MigrationsFS: testMigrationsFS(t), Prefix: "FID"}); err != nil {
		t.Fatal(err)
	}
	archive := filepath.Join(t.TempDir(), "recovery.zip")
	if _, err := Create(CreateOptions{WorkspaceRoot: workspace, ArchivePath: archive}); err != nil {
		t.Fatal(err)
	}
	contents := archiveContents(t, archive)
	m := decodeManifestMap(t, contents["manifest.json"])
	if m["schema"] != "fid.export-manifest.v2" {
		t.Fatalf("schema = %v, want fid.export-manifest.v2", m["schema"])
	}
	project, ok := m["project_config"].(map[string]any)
	if !ok || project["project"].(map[string]any)["id"] != m["project_id"] {
		t.Fatalf("missing identity-bound project configuration: %v", project)
	}
	if len(contents["journal/00000001.jsonl"]) == 0 {
		t.Fatal("canonical ordinal journal chunk is missing")
	}
	if _, err := Validate(ValidateOptions{ArchivePath: archive, MigrationsFS: testMigrationsFS(t)}); err != nil {
		t.Fatalf("validate full v2 control: %v", err)
	}
}

func TestValidateRefusesPinnedV1Profile(t *testing.T) {
	t.Parallel()
	workspace := gittest.NewWorkspace(t)
	if _, err := bootstrap.InitializeWorkspace(bootstrap.InitOptions{WorkspaceRoot: workspace, MigrationsFS: testMigrationsFS(t), Prefix: "FID"}); err != nil {
		t.Fatal(err)
	}
	archive := filepath.Join(t.TempDir(), "historical.zip")
	if _, err := Create(CreateOptions{WorkspaceRoot: workspace, ArchivePath: archive}); err != nil {
		t.Fatal(err)
	}
	contents := archiveContents(t, archive)
	m := decodeManifestMap(t, contents["manifest.json"])
	m["schema"], m["projection_schema"] = "fid.export-manifest.v1", 14
	m["capabilities"] = retiredV1CapabilityFixture()
	delete(m, "project_config")
	contents["journal/2026-08-30.jsonl"] = contents["journal/00000001.jsonl"]
	delete(contents, "journal/00000001.jsonl")
	renameManifestEntry(t, m, "journal/00000001.jsonl", "journal/2026-08-30.jsonl")
	contents["manifest.json"] = encodeManifestMap(t, m)
	writeTestArchive(t, archive, contents)
	before := workspaceTreeDigest(t, workspace)
	archiveBefore := workspaceTreeDigest(t, filepath.Dir(archive))
	_, err := Validate(ValidateOptions{ArchivePath: archive, MigrationsFS: testMigrationsFS(t)})
	assertArchiveCheck(t, err, "schema-unsupported")
	if workspaceTreeDigest(t, workspace) != before || workspaceTreeDigest(t, filepath.Dir(archive)) != archiveBefore {
		t.Fatal("v1 refusal mutated project or archive")
	}
	target := gittest.ResolvedPath(t, gittest.NewWorkspace(t))
	targetBefore := treeListing(t, target)
	_, err = Import(ImportOptions{ArchivePath: archive, RepositoryRoot: target, MigrationsFS: testMigrationsFS(t), IdempotencyKey: "v1-rejected"})
	var invalid *InvalidArchiveError
	if !errors.As(err, &invalid) || len(invalid.Checks) != 1 || invalid.Checks[0].Code != "schema-unsupported" {
		t.Fatalf("v1 import error = %#v, want schema-unsupported archive check", err)
	}
	if after := treeListing(t, target); after != targetBefore {
		t.Fatalf("rejected v1 import changed target:\n%s\nwant:\n%s", after, targetBefore)
	}
}

func TestValidateRecoveryManifestClosedConfigurationAndInventory(t *testing.T) {
	t.Parallel()
	fixture := newExportSourceFixture(t, nil)
	for _, tc := range []struct {
		name, code string
		change     func(map[string]any, map[string][]byte)
	}{
		{"configuration omitted", "configuration-invalid", func(m map[string]any, _ map[string][]byte) { delete(m, "project_config") }},
		{"configuration identity mismatch", "configuration-invalid", func(m map[string]any, _ map[string][]byte) {
			m["project_config"].(map[string]any)["project"].(map[string]any)["id"] = "project-foreign"
		}},
		{"journal project identity mismatch", "reference-invalid", func(m map[string]any, _ map[string][]byte) {
			m["project_id"] = "project-foreign"
			m["project_config"].(map[string]any)["project"].(map[string]any)["id"] = "project-foreign"
		}},
		{"configuration escaping storage", "configuration-invalid", func(m map[string]any, _ map[string][]byte) {
			m["project_config"].(map[string]any)["storage"].(map[string]any)["artifact_root"] = "../escape"
		}},
		{"configuration invalid prefix", "configuration-invalid", func(m map[string]any, _ map[string][]byte) {
			m["project_config"].(map[string]any)["project"].(map[string]any)["issue_prefix"] = "fid"
		}},
		{"unknown executor limits key", "manifest-invalid", func(m map[string]any, _ map[string][]byte) {
			m["project_config"].(map[string]any)["executor_limits"] = map[string]any{"unknown": 1}
		}},
		{"unknown maintenance key", "manifest-invalid", func(m map[string]any, _ map[string][]byte) {
			m["project_config"].(map[string]any)["maintenance"] = map[string]any{"unknown": 1}
		}},
		{"unsupported projection", "archive-from-newer-fid", func(m map[string]any, _ map[string][]byte) { m["projection_schema"] = 999 }},
		{"journal ordinal gap", "journal-invalid", func(m map[string]any, c map[string][]byte) {
			c["journal/00000002.jsonl"] = c["journal/00000001.jsonl"]
			delete(c, "journal/00000001.jsonl")
			renameManifestEntry(t, m, "journal/00000001.jsonl", "journal/00000002.jsonl")
		}},
		{"unknown entry family", "entry-extra", func(m map[string]any, c map[string][]byte) {
			c["project-prose.md"] = []byte("private prose")
			m["entries"] = append(m["entries"].([]any), map[string]any{"path": "project-prose.md", "digest": digest(c["project-prose.md"]), "size_bytes": len(c["project-prose.md"]), "media_type": "text/markdown"})
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			workspace, archive := fixture.clone(t)
			contents := archiveContents(t, archive)
			m := decodeManifestMap(t, contents["manifest.json"])
			tc.change(m, contents)
			contents["manifest.json"] = encodeManifestMap(t, m)
			writeTestArchive(t, archive, contents)
			before := workspaceTreeDigest(t, workspace)
			_, err := Validate(ValidateOptions{ArchivePath: archive, MigrationsFS: testMigrationsFS(t)})
			assertArchiveCheck(t, err, tc.code)
			if workspaceTreeDigest(t, workspace) != before {
				t.Fatal("invalid archive validation changed project")
			}
		})
	}
}

// Retired profile bytes are input only: even this formerly accepted archive is refused.
func retiredV1CapabilityFixture() []capability {
	return []capability{
		{false, "attention.v1", map[string]any{"state": false}, 1, 1, "phase-22-unavailable"},
		{true, "evidence.freshness.v1", map[string]any{"branch_labels": false, "target": "repository-tree"}, 1, 1, "fid-git-observation"},
		{true, "evidence.gate-definitions.v1", map[string]any{"executor_policy": "standard-library", "network": "allowed", "sandbox": "none", "write": "allowed"}, 1, 1, "active-kit-activation"},
		{true, "evidence.receipts.v1", map[string]any{"attestation": false, "producer": "fid", "terminal_receipts": true}, 1, 1, "fid-executed"},
		{false, "export.portable.v1", map[string]any{"create": true, "import": false, "validate": true}, 1, 1, "phase-22-unavailable"},
		{false, "human.outcomes.v1", map[string]any{"record": false}, 1, 1, "phase-23-unavailable"},
		{false, "kit.activation.v1", map[string]any{"abort_before_commit": true, "automatic_respawn": false, "finalize": true, "recover": false}, 1, 1, "phase-22-unavailable"},
		{false, "reviews.coverage.v1", map[string]any{"record": false}, 1, 1, "phase-23-unavailable"},
		{false, "telemetry.trajectory.v1", map[string]any{"ingest": false}, 1, 1, "phase-25-unavailable"},
		{false, "work.claims.v1", map[string]any{"max_active_per_issue": 1, "parallelism": false, "recover": false}, 1, 1, "phase-22-unavailable"},
		{true, "workflow.state.v1", map[string]any{"max_envelope_revisions": 1, "max_primary_issues": 1, "related_issues": false}, 1, 1, "fid-journal"},
		{true, "workflow.transitions.v1", map[string]any{"execution_bound": true, "terminal_evidence_guard": true}, 1, 1, "fid-journal"},
	}
}

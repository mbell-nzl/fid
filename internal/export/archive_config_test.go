package export

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/mbell-nzl/fid/internal/config"
	"github.com/mbell-nzl/fid/internal/gittest"
)

func TestCreateOmitsWithdrawnProjectConfig(t *testing.T) {
	t.Parallel()
	fixture := newExportSourceFixture(t, nil)
	path := config.WorkspacePathsForRoot(fixture.workspace).ConfigPath
	project, err := config.ReadProjectConfig(path)
	if err != nil {
		t.Fatal(err)
	}
	// An existing ledger can still have the config emitted since v0.2.0.
	legacy := fmt.Sprintf(`config_version = 1
[project]
id = %q
issue_prefix = %q
[storage]
artifact_root = %q
[executor_limits]
max_output_bytes = 10485760
max_excerpt_bytes = 16384
[maintenance]
abandoned_attempt_grace_seconds = 300
`, project.ProjectID, project.IssuePrefix, project.ArtifactRoot)
	if err := os.WriteFile(path, []byte(legacy), 0o600); err != nil {
		t.Fatal(err)
	}
	archive := filepath.Join(t.TempDir(), "export.zip")
	if _, err := Create(CreateOptions{WorkspaceRoot: fixture.workspace, ArchivePath: archive}); err != nil {
		t.Fatal(err)
	}
	assertArchiveConfigHasNoWithdrawnKeys(t, archive)
	if after, err := os.ReadFile(path); err != nil || string(after) != legacy {
		t.Fatalf("export changed existing config: %q, %v", after, err)
	}
}

func TestImportAcceptsAndIgnoresWithdrawnProjectConfig(t *testing.T) {
	t.Parallel()
	fixture := newExportSourceFixture(t, nil)
	for _, test := range []struct {
		name                   string
		output, excerpt, grace any
		omit                   bool
	}{
		{name: "omitted", omit: true},
		{name: "v0.2.0 values", output: 10485760, excerpt: 16384, grace: 300},
		{name: "former invalid ranges", output: 0, excerpt: -1, grace: -300},
		{name: "beyond former integer domain", output: json.Number("9223372036854775808"), excerpt: 1.5, grace: "unused"},
		{name: "ignored types", output: "unused", excerpt: false, grace: []any{1, 2}},
		{name: "null values"},
	} {
		t.Run(test.name, func(t *testing.T) {
			t.Parallel()
			contents := archiveContents(t, fixture.archive)
			m := decodeManifestMap(t, contents["manifest.json"])
			project := m["project_config"].(map[string]any)
			delete(project, "executor_limits")
			delete(project, "maintenance")
			if !test.omit {
				project["executor_limits"] = map[string]any{"max_output_bytes": test.output, "max_excerpt_bytes": test.excerpt}
				project["maintenance"] = map[string]any{"abandoned_attempt_grace_seconds": test.grace}
			}
			contents["manifest.json"] = encodeManifestMap(t, m)
			archive := filepath.Join(t.TempDir(), "input.zip")
			writeTestArchive(t, archive, contents)
			target := gittest.ResolvedPath(t, gittest.NewWorkspace(t))
			if _, err := Import(ImportOptions{ArchivePath: archive, RepositoryRoot: target, MigrationsFS: testMigrationsFS(t), IdempotencyKey: "withdrawn-config"}); err != nil {
				t.Fatal(err)
			}
			path := config.WorkspacePathsForRoot(target).ConfigPath
			got, err := config.ReadProjectConfig(path)
			want := config.ProjectConfig{ProjectID: m["project_id"].(string), IssuePrefix: "FID", ArtifactRoot: "artifacts"}
			if err != nil || got != want {
				t.Fatalf("imported config = %+v, %v; want %+v", got, err, want)
			}
			payload, err := os.ReadFile(path)
			if err != nil || strings.Contains(string(payload), "executor_limits") || strings.Contains(string(payload), "maintenance") {
				t.Fatalf("import wrote withdrawn config: %q, %v", payload, err)
			}
			reexport := filepath.Join(t.TempDir(), "reexport.zip")
			if _, err := Create(CreateOptions{WorkspaceRoot: target, ArchivePath: reexport}); err != nil {
				t.Fatal(err)
			}
			assertArchiveConfigHasNoWithdrawnKeys(t, reexport)
		})
	}
}

func assertArchiveConfigHasNoWithdrawnKeys(t *testing.T, archive string) {
	t.Helper()
	contents := archiveContents(t, archive)
	m := decodeManifestMap(t, contents["manifest.json"])
	project := m["project_config"].(map[string]any)
	for _, key := range []string{"executor_limits", "maintenance"} {
		if _, exists := project[key]; exists {
			t.Fatalf("archive project_config contains withdrawn key %q: %+v", key, project)
		}
	}
}

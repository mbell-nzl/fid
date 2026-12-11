package export

import (
	"bytes"
	"errors"
	"path/filepath"
	"strings"
	"testing"

	"github.com/mbell-nzl/fid/internal/gittest"
	"github.com/mbell-nzl/fid/internal/journal"
)

func TestArchiveRefusesArtifactOverHistoricalAdmissionCeiling(t *testing.T) {
	t.Parallel()
	fixture := newExportSourceFixture(t, addLeanExportFacts)
	entries := archiveContents(t, fixture.archive)
	path := archivePathWithPrefix(t, entries, "journal/")
	lines := bytes.Split(bytes.TrimSuffix(entries[path], []byte{'\n'}), []byte{'\n'})
	changed := false
	for i, line := range lines {
		var event journal.Event
		if err := event.UnmarshalJSON(line); err != nil {
			t.Fatal(err)
		}
		if event.EventType == "check.artifact-kept" {
			event.Effects[0].Values["size_bytes"] = (64 << 20) + 1
			var err error
			lines[i], err = journal.MarshalCanonicalJSON(event)
			if err != nil {
				t.Fatal(err)
			}
			changed = true
		}
	}
	if !changed {
		t.Fatal("fixture has no Artifact")
	}
	entries[path] = append(bytes.Join(lines, []byte{'\n'}), '\n')
	m := decodeManifestMap(t, entries["manifest.json"])
	updateManifestEntry(t, m, path, entries[path])
	entries["manifest.json"] = encodeManifestMap(t, m)
	archive := filepath.Join(t.TempDir(), "oversized-reference.zip")
	writeTestArchive(t, archive, entries)
	target := gittest.ResolvedPath(t, gittest.NewWorkspace(t))
	before := workspaceTreeDigest(t, target)
	for _, mode := range []string{"validate", "import"} {
		var err error
		if mode == "validate" {
			_, err = Validate(ValidateOptions{ArchivePath: archive, MigrationsFS: testMigrationsFS(t)})
		} else {
			_, err = Import(ImportOptions{ArchivePath: archive, RepositoryRoot: target, MigrationsFS: testMigrationsFS(t), IdempotencyKey: "oversized"})
		}
		var invalid *InvalidArchiveError
		if !errors.As(err, &invalid) || len(invalid.Checks) != 1 || !strings.Contains(invalid.Checks[0].Detail, "Artifact exceeds") {
			t.Fatalf("%s = %v, want admission ceiling refusal", mode, err)
		}
		if workspaceTreeDigest(t, target) != before {
			t.Fatal("oversized reference changed target")
		}
	}
}

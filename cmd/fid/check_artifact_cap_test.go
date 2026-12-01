package main

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/mbell-nzl/fid/internal/checkrecord"
)

func TestCheckArtifactFiftyMiBBoundary(t *testing.T) {
	t.Parallel()
	if checkrecord.ArtifactLimit != 50<<20 {
		t.Fatalf("Artifact limit = %d, want 50 MiB", checkrecord.ArtifactLimit)
	}
	for _, delta := range []int64{-1, 0, 1} {
		t.Run(fmt.Sprint(delta), func(t *testing.T) {
			t.Parallel()
			f := leanJourneyFixture(t, leanHelperDefinition(t, "pass", "1m", []string{"large"}))
			writeBackupTestFile(t, filepath.Join(f.workspace, ".gitignore"), "large\n")
			runGitForTest(t, f.workspace, "add", ".gitignore")
			runGitForTest(t, f.workspace, "-c", "user.name=fid test", "-c", "user.email=fid@example.test", "-c", "commit.gpgsign=false", "commit", "-qm", "Ignore generated Artifact")
			file, err := os.Create(filepath.Join(f.workspace, "large"))
			if err != nil {
				t.Fatal(err)
			}
			if err := file.Truncate((50 << 20) + delta); err != nil {
				t.Fatal(err)
			}
			if err := file.Close(); err != nil {
				t.Fatal(err)
			}
			got := f.run("--json", "check", "lean", "--hold", "HLD-aaaaaa", "--actor", "agent:claude-builder", "--idempotency-key", "cap")
			record := latestLeanRecord(t, f)
			if delta > 0 {
				assertJSONFailureCode(t, got.stderr, "check.execute", "check-not-qualified")
				if record.Result == nil || record.Result.Counts || len(record.Result.RefusedArtifacts) != 1 || record.Result.RefusedArtifacts[0].Reason != "oversized" || strings.Join(record.Result.Reasons, ",") != "artifact-not-kept" {
					t.Fatalf("over-cap result = %+v", record.Result)
				}
			} else if got.err != nil || record.Result == nil || !record.Result.Counts || len(record.Result.Artifacts) != 1 || record.Result.Artifacts[0].SizeBytes != (50<<20)+delta {
				t.Fatalf("within-cap result = %+v, command = %+v", record.Result, got)
			}
		})
	}
}

//go:build integration

package integration

import (
	"debug/buildinfo"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/mbell-nzl/fid/internal/config"
	"github.com/mbell-nzl/fid/internal/gittest"
	"github.com/mbell-nzl/fid/internal/projectioncmp"
)

func TestV01ParityGoldenOutputs(t *testing.T) {
	t.Parallel()
	binary := integrationFIDBinary(t)
	workspace := gittest.NewWorkspace(t)
	migrateParityFixture(t, workspace)
	for _, args := range [][]string{{"--json", "issue", "get", "FID-a10001"}, {"--json", "issue", "get", "FID-b20002"}, {"--json", "issue", "get", "FID-c30003"}, {"--json", "issue", "list", "--kind", "epic"}, {"--json", "issue", "list", "--kind", "task"}, {"--json", "issue", "list", "--kind", "subtask"}} {
		got, _ := closureRunFID(t, binary, workspace, args...)
		if !strings.Contains(got, `"contract_version":"fid-cli.v2"`) || !strings.Contains(got, `"event":null`) {
			t.Fatalf("canonical read = %q", got)
		}
	}
}

func TestV01ParityFixtureRebuildPreservesEveryProjectionTable(t *testing.T) {
	t.Parallel()
	binary := integrationFIDBinary(t)
	workspace := gittest.NewWorkspace(t)
	migrateParityFixture(t, workspace)

	// A read materializes the live projection from the regenerated fixture journal.
	closureRunFID(t, binary, workspace, "--json", "issue", "get", "FID-a10001")
	before := parityProjectionDump(t, filepath.Join(config.LedgerDir(workspace), "fid.sqlite"))

	closureRunFID(t, binary, workspace, "rebuild")
	after := parityProjectionDump(t, filepath.Join(config.LedgerDir(workspace), "fid.sqlite"))
	if before != after {
		t.Fatalf("fixture projection after rebuild differs:\n%s", parityDiff([]byte(before), []byte(after)))
	}
}

// TestALedgerLeftInTheWorktreeIsIgnoredUntilMovedByHand covers the
// no-migration decision (D4 / F1): fid ignores a ledger left in .fid, where V1
// kept it, and moving it into the git common directory by hand, as the config
// spec says, keeps it.
func TestALedgerLeftInTheWorktreeIsIgnoredUntilMovedByHand(t *testing.T) {
	t.Parallel()
	binary := integrationFIDBinary(t)
	workspace := gittest.NewWorkspace(t)
	copyParityFixture(t, filepath.Join("..", "testdata", "v01_parity", "fixture"), workspace)
	_, stderr, err := closureRunFIDExpectError(t, binary, workspace, "--json", "issue", "get", "FID-a10001")
	var exited *exec.ExitError
	if !errors.As(err, &exited) || exited.ExitCode() != 3 || !strings.Contains(stderr, `"code":"project-not-found"`) {
		t.Fatalf("issue get with the ledger left in .fid = %v, %q; want project-not-found", err, stderr)
	}
	closureRun(t, workspace, "mv", ".fid", ".git/fid")
	if got, _ := closureRunFID(t, binary, workspace, "--json", "issue", "get", "FID-a10001"); !strings.Contains(got, `"id":"FID-a10001"`) {
		t.Fatalf("issue get after moving the ledger = %q", got)
	}
}

// migrateParityFixture installs the V1 parity fixture, a V1 workspace with
// its ledger in .fid, in workspace, and moves the ledger into the git common
// directory by hand, as the config spec says.
func migrateParityFixture(t *testing.T, workspace string) {
	t.Helper()
	copyParityFixture(t, filepath.Join("..", "testdata", "v01_parity", "fixture"), workspace)
	closureRun(t, workspace, "mv", ".fid", ".git/fid")
}

func parityProjectionDump(t *testing.T, dbPath string) string {
	t.Helper()

	snapshot, err := projectioncmp.ReadFile(dbPath, integrationProjectionBuild(t))
	if err != nil {
		t.Fatal(err)
	}
	raw, err := json.Marshal(snapshot)
	if err != nil {
		t.Fatal(err)
	}
	return string(raw)
}

func integrationProjectionBuild(t *testing.T) projectioncmp.Build {
	t.Helper()
	info, err := buildinfo.ReadFile(integrationFIDBinary(t))
	if err != nil {
		t.Fatal(err)
	}
	return projectioncmp.BuildFromInfo(info)
}

func copyParityFixture(t *testing.T, source, destination string) {
	t.Helper()

	entries, err := os.ReadDir(source)
	if err != nil {
		t.Fatalf("read fixture directory %s: %v", source, err)
	}
	for _, entry := range entries {
		sourcePath := filepath.Join(source, entry.Name())
		destinationPath := filepath.Join(destination, entry.Name())
		if entry.IsDir() {
			if err := os.MkdirAll(destinationPath, 0o755); err != nil {
				t.Fatalf("create fixture directory %s: %v", destinationPath, err)
			}
			copyParityFixture(t, sourcePath, destinationPath)
			continue
		}
		copyParityFixtureFile(t, sourcePath, destinationPath)
	}
}

func copyParityFixtureFile(t *testing.T, source, destination string) {
	t.Helper()

	input, err := os.Open(source)
	if err != nil {
		t.Fatalf("open fixture file %s: %v", source, err)
	}
	defer func() { _ = input.Close() }()
	if err := os.MkdirAll(filepath.Dir(destination), 0o755); err != nil {
		t.Fatalf("create fixture parent %s: %v", destination, err)
	}
	output, err := os.Create(destination)
	if err != nil {
		t.Fatalf("create fixture file %s: %v", destination, err)
	}
	if _, err := io.Copy(output, input); err != nil {
		_ = output.Close()
		t.Fatalf("copy fixture file %s: %v", source, err)
	}
	if err := output.Close(); err != nil {
		t.Fatalf("close fixture file %s: %v", destination, err)
	}
}

func parityDiff(want, got []byte) string {
	limit := len(want)
	if len(got) < limit {
		limit = len(got)
	}
	for index := 0; index < limit; index++ {
		if want[index] != got[index] {
			return fmt.Sprintf("first difference at byte %d: want %q, got %q", index, want[index], got[index])
		}
	}
	return fmt.Sprintf("length differs: want %d bytes, got %d bytes", len(want), len(got))
}

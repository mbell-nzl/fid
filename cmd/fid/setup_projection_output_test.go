package main

import (
	"bytes"
	"fmt"
	"path/filepath"
	"strings"
	"testing"

	"github.com/mbell-nzl/fid/internal/cli"
	"github.com/mbell-nzl/fid/internal/config"
	fiddb "github.com/mbell-nzl/fid/internal/db"
	"github.com/mbell-nzl/fid/internal/gittest"
	"github.com/mbell-nzl/fid/internal/maintenance"
)

func TestSetupProjectionHumanReceipts(t *testing.T) {
	t.Parallel()
	t.Run("init", func(t *testing.T) {
		t.Parallel()
		workspace := gittest.NewWorkspace(t)
		got := executeCommandForTest(workspace, "init", "--prefix", "FID")
		id, err := config.ReadProjectIdentity(workspace)
		if err != nil {
			t.Fatal(err)
		}
		ledger := filepath.ToSlash(config.LedgerDir(gittest.ResolvedPath(t, workspace))) + "/"
		if got.err != nil || got.stderr != "" || !strings.HasPrefix(got.stdout, "✓ Initialized "+id+" · ledger "+ledger+"\n") {
			t.Fatalf("init receipt = %#v", got)
		}
		instruction := strings.Join(strings.Fields(got.stdout[strings.Index(got.stdout, "\n")+1:]), " ")
		path := filepath.Join(gittest.ResolvedPath(t, workspace), config.ProjectIdentityFileName)
		if instruction != "→ Commit "+path+" to keep this identity in clones" {
			t.Fatalf("commit instruction = %q", instruction)
		}
	})
	for _, verbose := range []bool{false, true} {
		t.Run(fmt.Sprintf("empty rebuild verbose=%t", verbose), func(t *testing.T) {
			t.Parallel()
			workspace := newRebuildWorkspace(t)
			args := []string{"rebuild"}
			if verbose {
				args = append(args, "--verbose")
			}
			got := executeCommandForTest(workspace, args...)
			database := filepath.ToSlash(filepath.Join(config.LedgerDir(gittest.ResolvedPath(t, workspace)), config.DatabaseFileName))
			want := "✓ Rebuilt " + database + " · replayed 0 events from 0 journal files\n"
			if got.err != nil || got.stderr != "" || !strings.HasPrefix(got.stdout, want) {
				t.Fatalf("empty rebuild receipt = %#v, want prefix %q", got, want)
			}
			if !strings.Contains(got.stdout, fmt.Sprintf("  schema version: %d\n", fiddb.ActiveMigrationVersion)) || !strings.Contains(got.stdout, "  elapsed: ") || strings.Contains(got.stdout, "rebuilding") {
				t.Fatalf("rebuild lost evidence or describes unfinished work: %q", got.stdout)
			}
			if strings.Contains(got.stdout, "  upgraded 0 events\n") != verbose {
				t.Fatalf("verbose upgrade count = %q", got.stdout)
			}
		})
	}
	t.Run("maintenance pass", func(t *testing.T) {
		t.Parallel()
		got := executeCommandForTest(clonePristineWorkspace(t), "maintenance", "check")
		if got.err != nil || got.stderr != "" || got.stdout != "✓ Checked maintenance · pass\n" {
			t.Fatalf("maintenance receipt = %#v", got)
		}
	})
	t.Run("vacuum unavailable", func(t *testing.T) {
		t.Parallel()
		workspace := clonePristineWorkspace(t)
		before := mustReadJournal(t, workspace)
		got := executeCommandForTest(workspace, "maintenance", "vacuum")
		if cli.ExitCode(got.err) != 5 || got.stdout != "" || !strings.HasPrefix(got.stderr, "✗ error: maintenance vacuum is unavailable;") || !strings.Contains(strings.Join(strings.Fields(got.stderr), " "), "compacting the projection is not implemented") || !strings.Contains(got.stderr, "reason: capability-unavailable;") {
			t.Fatalf("vacuum refusal = %#v, exit %d", got, cli.ExitCode(got.err))
		}
		if !bytes.Equal(before, mustReadJournal(t, workspace)) {
			t.Fatal("vacuum changed journal bytes")
		}
	})
}

func TestMaintenanceHumanShowsAllFindingKinds(t *testing.T) {
	t.Parallel()
	cmd := newRootCommandAt(t.TempDir())
	var stdout, stderr bytes.Buffer
	cmd.SetOut(&stdout)
	cmd.SetErr(&stderr)
	err := renderMaintenanceDivergence(cmd, maintenanceCheckResult{
		Status:   "fail",
		Errors:   []maintenance.Finding{{Check: "workflow_state", EntityID: "FID-task", Message: "unknown workflow"}},
		Warnings: []maintenance.Finding{{Check: "test-warning", EntityID: "FID-task", Message: "warning promoted"}},
	})
	want := "✗ error: maintenance check found integrity divergence\n  reason: projection-divergence; status=fail\n" +
		"✗ error: workflow_state · FID-task: unknown workflow\n⚠ test-warning · FID-task: warning promoted\n"
	if cli.ExitCode(err) != 6 || stdout.Len() != 0 || stderr.String() != want {
		t.Fatalf("maintenance findings = (%v, %q, %q), want %q", err, stdout.String(), stderr.String(), want)
	}
}

func TestMaintenanceHumanWarnAndPromotion(t *testing.T) {
	t.Parallel()
	for _, promote := range []bool{false, true} {
		t.Run(fmt.Sprintf("promote=%t", promote), func(t *testing.T) {
			t.Parallel()
			cmd := newRootCommandAt(t.TempDir())
			var stdout, stderr bytes.Buffer
			cmd.SetOut(&stdout)
			cmd.SetErr(&stderr)
			result := maintenanceCheckResponse(maintenance.Result{
				Warnings: []maintenance.Finding{
					{Check: "test-warning", EntityID: "FID-one", Message: "First warning"},
					{Check: "test-warning", EntityID: "FID-two", Message: "Second warning"},
				},
			}, promote)
			var err error
			if promote {
				err = renderMaintenanceDivergence(cmd, result)
			} else {
				err = renderMaintenanceSuccess(cmd, result)
			}
			want := "⚠ test-warning · FID-one: First warning\n⚠ test-warning · FID-two: Second warning\n"
			if promote {
				want = "✗ error: maintenance check found integrity divergence\n  reason: projection-divergence; status=fail\n" + want
				if cli.ExitCode(err) != 6 || stdout.Len() != 0 || stderr.String() != want {
					t.Fatalf("promoted warning = (%v, %q, %q)", err, stdout.String(), stderr.String())
				}
			} else if err != nil || stderr.Len() != 0 || stdout.String() != "⚠ Maintenance check: warn\n"+want {
				t.Fatalf("successful warning = (%v, %q, %q)", err, stdout.String(), stderr.String())
			}
		})
	}
}

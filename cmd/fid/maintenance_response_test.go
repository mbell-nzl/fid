package main

import (
	"bytes"
	"errors"
	"reflect"
	"testing"

	"github.com/mbell-nzl/fid/internal/cli"
	"github.com/mbell-nzl/fid/internal/maintenance"
)

func TestMaintenanceCheckWarningPromotionPreservesFindingsAndInfo(t *testing.T) {
	t.Parallel()
	result := maintenance.Result{
		Errors:   []maintenance.Finding{},
		Warnings: []maintenance.Finding{{Check: "test-warning", EntityID: "FID-test", Message: "Test warning"}},
		Info:     maintenance.Info{IssueCount: 3, RecentActivity: 2},
	}
	warn := maintenanceCheckResponse(result, false)
	promoted := maintenanceCheckResponse(result, true)
	if warn.Status != "warn" || promoted.Status != "fail" {
		t.Fatalf("statuses = %s, %s", warn.Status, promoted.Status)
	}
	warn.Status = promoted.Status
	if !reflect.DeepEqual(warn, promoted) {
		t.Fatalf("promotion changed findings or info: %#v, %#v", warn, promoted)
	}
}

func TestMaintenanceCheckHumanFindingsEscapeControls(t *testing.T) {
	t.Parallel()
	cmd := newRootCommandAt(t.TempDir())
	var stdout, stderr bytes.Buffer
	cmd.SetOut(&stdout)
	cmd.SetErr(&stderr)
	result := maintenanceCheckResult{
		Status: "fail",
		Errors: []maintenance.Finding{{
			Check: "journal", EntityID: "/journal\tname.jsonl:7", Message: "invalid field\nwith\rcontrols\x1b",
		}},
		Warnings: []maintenance.Finding{{
			Check: "journal", EntityID: "/journal\tdir", Message: "projection checks were skipped\nreason",
		}},
	}
	err := renderMaintenanceDivergence(cmd, result)
	var failure *cli.FailureError
	if !errors.As(err, &failure) || failure.Code != cli.CodeProjectionDivergence || cli.ExitCode(err) != 6 || stdout.Len() != 0 {
		t.Fatalf("human failure = (%v, %q), want stderr-only divergence", err, stdout.String())
	}
	want := "✗ error: maintenance check found integrity divergence\n  reason: projection-divergence; status=fail\n" +
		"✗ error: journal · /journal\\tname.jsonl:7: invalid\n         field\\nwith\\rcontrols\\u001b\n" +
		"⚠ journal · /journal\\tdir: projection checks were skipped\\nreason\n"
	if stderr.String() != want {
		t.Fatalf("human output = %q, want %q", stderr.String(), want)
	}
}

//go:build !fid_epic_rehearsal

package mergework

import (
	"context"
	"strings"
	"testing"

	"github.com/mbell-nzl/fid/internal/github"
)

func TestEpicMergePermissionDisabledInNormalBuild(t *testing.T) {
	t.Parallel()
	runner := func(context.Context, []string, []string) github.Result {
		t.Fatal("disabled build contacted GitHub")
		return github.Result{}
	}
	o := Options{Actor: "agent:loop", WorkspaceRoot: t.TempDir()}
	if err := VerifyEpicRunBranches(context.Background(), o, "FID-disabled", "EPR-disabled", runner); err == nil || !strings.Contains(err.Error(), "disabled in this build") {
		t.Fatalf("normal build verified epic run branches: %v", err)
	}
	if _, err := PrepareEpicMerge(context.Background(), o, EpicMergeRequest{}, runner); err == nil || !strings.Contains(err.Error(), "disabled in this build") {
		t.Fatalf("normal build did not refuse as disabled: %v", err)
	}
	if _, err := RecordEpicMergeAttempt(context.Background(), o, EpicMergePermit{}, runner); err == nil || !strings.Contains(err.Error(), "disabled in this build") {
		t.Fatalf("normal build recorded an attempt: %v", err)
	}
	if _, err := ObserveEpicMerge(context.Background(), o, "EMA-disabled", runner); err == nil || !strings.Contains(err.Error(), "disabled in this build") {
		t.Fatalf("normal build observed a merge: %v", err)
	}
	if err := RecheckEpicMerge(context.Background(), o, EpicMergePermit{}, runner, func(EpicMergePermit) error {
		t.Fatal("disabled build attempted epic merge")
		return nil
	}); err == nil || !strings.Contains(err.Error(), "disabled in this build") {
		t.Fatalf("normal build rechecked epic permission: %v", err)
	}
}

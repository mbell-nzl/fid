package status

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/mbell-nzl/fid/internal/checkrun/checkslots"
	"github.com/mbell-nzl/fid/internal/display"
	"github.com/mbell-nzl/fid/internal/holds"
	"github.com/mbell-nzl/fid/internal/next"
)

func TestWriteTextKeepsKnownPathsWhole(t *testing.T) {
	t.Parallel()
	path := "/tmp/" + strings.Repeat("long directory ", 5) + "work tree"
	for _, tc := range []struct {
		name string
		set  func(*Result)
	}{
		{"backup warning", func(r *Result) {
			action := "fix " + path + ", then fid backup"
			r.Backup = Backup{State: "warning", Summary: "Can't read user config " + path, NextAction: &action, UserConfigPath: &path}
		}},
		{"backup needs you", func(r *Result) {
			action := "fix or remove " + path + ", then fid backup"
			r.Backup = Backup{State: "needs-you", RecordPath: path}
			r.NeedsYou = []NeedsYouItem{{Summary: "Can't read the backup record " + path, NextAction: &action}}
		}},
		{"missing worktree", func(r *Result) {
			r.entries = map[string]next.Entry{"FID-a": {Kept: &holds.Kept{Worktree: path}}}
			r.NeedsYou = []NeedsYouItem{{Summary: "FID-a is kept for a worktree that no longer exists: " + path}}
		}},
		{"unverified worktree", func(r *Result) {
			r.entries = map[string]next.Entry{"FID-a": {Working: &holds.Working{Worktree: path}}}
			r.Warnings = []Warning{NewWarning("worktree-unverified", "Couldn't check the worktree kept for FID-a: "+path, "look at "+path+", then fid status", nil)}
		}},
		{"waiting check and holder", func(r *Result) {
			r.WaitingChecks = []checkslots.Waiting{{Info: checkslots.Info{TaskID: "FID-a", Check: "test", Worktree: path}, Holders: []checkslots.Info{{TaskID: "FID-b", Check: "lint", Worktree: path + " two"}}}}
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			result := Result{GeneratedAt: testAt}
			tc.set(&result)
			before, err := json.Marshal(result.Fields())
			if err != nil {
				t.Fatal(err)
			}
			for _, renderer := range []display.Renderer{{}, {Color: true}} {
				got := fidColors.Replace(writeText(t, result, renderer, false))
				if !strings.Contains(got, path) {
					t.Fatalf("path %q was split:\n%s", path, got)
				}
				if tc.name == "waiting check and holder" && !strings.Contains(got, path+" two") {
					t.Fatalf("holder path was split:\n%s", got)
				}
				assertNoRawControls(t, got)
			}
			after, err := json.Marshal(result.Fields())
			if err != nil || string(before) != string(after) {
				t.Fatalf("rendering changed JSON: before=%s after=%s err=%v", before, after, err)
			}
		})
	}
}

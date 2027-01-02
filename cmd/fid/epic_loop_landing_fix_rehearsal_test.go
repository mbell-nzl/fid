//go:build fid_epic_rehearsal

package main

import (
	"encoding/json"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/mbell-nzl/fid/internal/epicwork"
)

// The real loop fixes a failed draft and then a whole-epic review finding.
// The draft stays open, both fixes use their own task PR, and the complete
// review page is prepared for the latest merge.
func TestPreApprovalRehearsalLoopRepairsLanding(t *testing.T) {
	t.Parallel()
	r := newEpicLoopRehearsal(t)
	f := r.ledger
	cmd := exec.CommandContext(t.Context(), filepath.Join(r.fixture.repository, "loops/loop.py"))
	cmd.Dir, cmd.Env = f.workspace, append(r.env, "STUB_FAIL_LANDING_CI=1", "STUB_LANDING_REVIEW_CHANGES=1")
	out, err := cmd.CombinedOutput()
	if err != nil {
		for _, path := range agentStderrFiles(t, f.workspace) {
			t.Logf("%s:\n%s", path, mustReadCommandFile(t, path))
		}
		t.Fatalf("loop landing fix rehearsal: %v\n%s", err, out)
	}
	branch := "epic/" + r.fixture.epic
	tip := strings.TrimSpace(identityGit(t, r.fixture.remote, "rev-parse", "refs/heads/"+branch))
	if main := strings.TrimSpace(identityGit(t, r.fixture.remote, "rev-parse", "refs/heads/trunk")); main != r.fixture.base {
		t.Fatalf("landing fix moved main: %s", main)
	}
	var fixes []string
	roles := map[string][]string{}
	var mergeCount int
	var landingHeads []string
	for _, line := range strings.Split(strings.TrimSpace(string(mustReadCommandFile(t, filepath.Join(r.state, "calls.jsonl")))), "\n") {
		var row struct{ Kind, Task, Role, Branch, Head string }
		if err := json.Unmarshal([]byte(line), &row); err != nil {
			t.Fatal(err)
		}
		switch row.Kind {
		case "agent":
			if row.Task != r.fixture.first && row.Task != r.fixture.second {
				if row.Role == "builder" {
					fixes = append(fixes, row.Task)
				}
				roles[row.Task] = append(roles[row.Task], row.Role)
			}
		case "merge":
			mergeCount++
			if row.Branch != branch {
				t.Fatalf("merged into %s", row.Branch)
			}
		case "landing-agent":
			landingHeads = append(landingHeads, row.Head)
		}
	}
	if len(fixes) != 2 || fixes[0] == fixes[1] || mergeCount != 4 {
		t.Fatalf("wanted two distinct fixes and four task merges, got %v, %d", fixes, mergeCount)
	}
	for _, id := range fixes {
		if !slices.Equal(roles[id], []string{"builder", "primary", "separate", "judge"}) {
			t.Fatalf("repair %s sessions: %v", id, roles[id])
		}
		assertEpicTaskState(t, f.workspace, id, "in_epic")
		shown, _ := lifecycleResult(t, f.run("--json", "show", id), "issue.show")
		// assertEpicTaskState also checks the Assured approval view is
		// missing, ordinary completion absent, and attribution exact.
		permit := shown["epic_merge"].(map[string]any)["attempt"].(map[string]any)["permit"].(map[string]any)
		if len(permit["review_ids"].([]any)) != 3 || len(permit["check_ids"].([]any)) == 0 ||
			permit["update"].(map[string]any)["landing_fix"] == nil {
			t.Fatalf("repair merge lacks its own Assured receipts: %v", permit)
		}
	}
	if len(landingHeads) != 4 || landingHeads[0] == tip || !slices.Equal(landingHeads[1:], []string{tip, tip, tip}) {
		t.Fatalf("whole reviews did not restart after each fix: %v, tip %s", landingHeads, tip)
	}
	plan, err := epicwork.LandingPlan(reviewRunOptions(f, r.fixture.epic), r.fixture.run)
	if err != nil || plan.Binding == nil || plan.Binding.Head != tip || plan.WholeReview == nil || plan.WholeReview.Next != "complete" || len(plan.WholeReview.Records) != 4 ||
		!plan.CICurrent || len(plan.MissingChecks) != 0 || len(plan.MissingValidations) != 1 {
		t.Fatalf("final landing page missing fresh evidence: %+v %v", plan, err)
	}
	prs, err := filepath.Glob(filepath.Join(r.state, "pr-*.json"))
	if err != nil || len(prs) != 5 {
		t.Fatalf("wanted two planned task PRs, two fix PRs and one draft: %v %v", prs, err)
	}
	var draft struct {
		State, HeadRefName, BaseRefName, HeadRefOid string
		IsDraft                                     bool
	}
	if err := json.Unmarshal(mustReadCommandFile(t, filepath.Join(r.state, "pr-3.json")), &draft); err != nil ||
		!draft.IsDraft || draft.State != "OPEN" || draft.HeadRefName != branch || draft.BaseRefName != "trunk" || draft.HeadRefOid != tip {
		t.Fatalf("landing draft was not retained and refreshed: %+v %v", draft, err)
	}
}

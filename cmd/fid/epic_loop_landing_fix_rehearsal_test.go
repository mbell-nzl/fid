//go:build fid_epic_rehearsal

package main

import (
	"encoding/json"
	"fmt"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/mbell-nzl/fid/internal/epicwork"
)

// The real loop waits while local checks and a running draft are red, then
// fixes the completed CI failure and a subsequent whole-epic review finding.
// Both fixes use their own PR, and the draft's page is prepared for the
// latest merge.
func TestPreApprovalRehearsalLoopRepairsLanding(t *testing.T) {
	t.Parallel()
	git, err := exec.LookPath("git")
	if err != nil {
		t.Fatal(err)
	}
	r := newEpicLoopRehearsal(t, func(raw string) string {
		// The check executor strips the stub's environment, so use the
		// real Git executable for local read-only inspection. Task checks
		// pass, but the landing merge fails until the first repair enters.
		command := `parents=$("$1" rev-list --parents -n 1 HEAD) || exit 2; if [ "$(echo "$parents" | wc -w)" -eq 3 ]; then "$1" log --format=%s | grep -q "^Fix the combined result$"; fi`
		return strings.Replace(raw, "run = ['true']", fmt.Sprintf("run = ['sh','-c','%s','landing-check',%q]", command, git), 1)
	})
	f := r.ledger
	cmd := exec.CommandContext(t.Context(), filepath.Join(r.fixture.repository, "loops/loop.py"))
	cmd.Dir, cmd.Env = f.workspace, append(r.env, "STUB_FAIL_LANDING_CI=1", "STUB_DELAY_FAILED_LANDING_CI=1", "STUB_LANDING_REVIEW_CHANGES=1")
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
	var initialDraft, finishingRed string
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
		case "landing-draft":
			initialDraft = row.Head
		case "landing-ci-finishing-red":
			finishingRed = row.Head
		}
	}
	if initialDraft == "" || finishingRed != initialDraft || !strings.Contains(string(out), "epic landing: waiting for draft CI on "+initialDraft) {
		t.Fatalf("loop did not wait for the failing initial draft: draft=%s pending=%s", initialDraft, finishingRed)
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
	var failedLocal bool
	for _, receipt := range plan.Records {
		if receipt.Binding.Head == initialDraft && receipt.Check != nil && receipt.Check.Result.Outcome == "failed" && !receipt.Check.Result.Counts {
			failedLocal = true
		}
	}
	if !failedLocal {
		for _, receipt := range plan.Records {
			if receipt.Check != nil {
				t.Logf("landing check %s at %s: %s, counts=%v, output=%q", receipt.Check.Name, receipt.Binding.Head,
					receipt.Check.Result.Outcome, receipt.Check.Result.Counts, receipt.Check.Result.OutputExcerpt)
			}
		}
		t.Fatal("loop lost the failed local evidence on the original draft")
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

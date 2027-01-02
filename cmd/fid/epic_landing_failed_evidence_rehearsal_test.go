//go:build fid_epic_rehearsal

package main

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/mbell-nzl/fid/internal/epiclanding"
	"github.com/mbell-nzl/fid/internal/epicwork"
)

func TestPreApprovalRehearsalLandingPollRetainsFailedCheck(t *testing.T) {
	t.Parallel()
	marker := filepath.Join(t.TempDir(), "failed-once")
	m := newEpicPermitFixtureWithSetup(t, "human:mark", "assured", "work.go", true, true, true, nil, nil, func(raw string) string {
		// Pass on the task, fail once on the combined merge, then pass if
		// ever executed again. The marker lives outside the disposable checkout.
		command := `if [ "$(git rev-list --parents -n 1 HEAD | wc -w)" -eq 3 ] && [ ! -f "` + marker + `" ]; then touch "` + marker + `"; exit 1; fi`
		return strings.Replace(raw, "run = ['true']", "run = ['sh','-c','"+command+"']", 1)
	})
	head, base := recordEpicHistoryMerge(t, m), m.request.Base
	pr := landingRemote(t, m, head, base)
	o := reviewRunOptions(m.f, m.epic)
	runID := m.request.Target.RunID
	workflow := m.remote["actions/runs/23"].(map[string]any)
	workflow["status"], workflow["conclusion"] = "in_progress", ""
	first, err := epicwork.CollectLanding(t.Context(), o, runID, head, base, pr, m.runner(t))
	if err != nil || first.State != "waiting-ci" || len(first.Records) != 1 ||
		!slices.Equal(first.MissingChecks, []string{"unit"}) {
		t.Fatalf("first poll did not retain failed check: %+v %v", first, err)
	}
	failed := first.Records[0]
	if !failed.Current || failed.Check == nil || failed.Check.Result.Outcome != "failed" || failed.Check.Result.Counts {
		t.Fatalf("expected the current failed check receipt: %+v", failed)
	}
	// Restarting collection from the rebuilt ledger must also preserve it.
	if rebuilt := m.f.run("rebuild"); rebuilt.err != nil {
		t.Fatal(rebuilt.stderr)
	}
	pending, err := epicwork.CollectLanding(t.Context(), o, runID, head, base, pr, m.runner(t))
	if err != nil || pending.State != "waiting-ci" || !reflect.DeepEqual(pending.Records, first.Records) ||
		!slices.Equal(pending.MissingChecks, []string{"unit"}) {
		t.Fatalf("poll retried a failed check while CI was pending: %+v %v", pending, err)
	}
	workflow["status"], workflow["conclusion"] = "completed", "success"
	settled, err := epicwork.CollectLanding(t.Context(), o, runID, head, base, pr, m.runner(t))
	if err != nil || settled.State != "collect" || !settled.CICurrent || len(settled.Records) != 2 ||
		!reflect.DeepEqual(settled.Records[0], failed) || !slices.Equal(settled.MissingChecks, []string{"unit"}) {
		t.Fatalf("green CI must leave the failed local evidence blocking review: %+v %v", settled, err)
	}
	// An investigated failure can be retried deliberately. CI polling never
	// requests this flag, and the earlier receipt remains in the history.
	before := startEventCount(t, m.f.workspace)
	if bad := runEpicLoopCommand(m, newEpicLandingCommand(m.runner(t)), m.epic, runID,
		"--actor", o.Actor, "--retry-failed-checks"); bad.err == nil || startEventCount(t, m.f.workspace) != before {
		t.Fatalf("retry without a landing draft admitted: %+v", bad)
	}
	reply, _ := lifecycleResult(t, runEpicLoopCommand(m, newEpicLandingCommand(m.runner(t)), m.epic, runID,
		"--actor", o.Actor, "--pr", pr, "--head", head, "--base", base, "--retry-failed-checks"), "merge.epic-landing")
	if len(reply["missing_checks"].([]any)) != 0 || reply["ci_current"] != true {
		t.Fatalf("explicit check retry did not restore counting evidence: %v", reply)
	}
	restored, err := epicwork.LandingPlan(o, runID)
	if err != nil || len(restored.Records) != 3 ||
		restored.Records[0].ID != failed.ID || restored.Records[0].Current ||
		!restored.Records[2].Current || restored.Records[2].Check == nil || !restored.Records[2].Check.Result.Counts {
		t.Fatalf("explicit retry must retain the failed receipt in history: %+v %v", restored, err)
	}
	newHead := advanceLandingTestMain(t, m, head, base)
	fresh, err := epicwork.LandingPlan(o, runID)
	if err != nil || fresh.Binding == nil || fresh.Binding.Head != newHead || fresh.Binding.Tree != first.Binding.Tree {
		t.Fatalf("expected a new binding with the same tree: %+v %v", fresh, err)
	}
	pr = landingRemote(t, m, newHead, fresh.Binding.Base)
	fresh, err = epicwork.CollectLanding(t.Context(), o, runID, newHead, fresh.Binding.Base, pr, m.runner(t))
	if err != nil || !fresh.CICurrent || len(fresh.MissingChecks) != 0 || len(fresh.Records) != 5 ||
		!fresh.Records[3].Current || fresh.Records[3].Check == nil || !fresh.Records[3].Check.Result.Counts {
		t.Fatalf("historical failed check blocked checks on a fresh binding: %+v %v", fresh, err)
	}
}

func TestPreApprovalRehearsalLandingResumesCancelledCheck(t *testing.T) {
	t.Parallel()
	marker := filepath.Join(t.TempDir(), "interrupted-once")
	m := newEpicPermitFixture(t, "assured", "work.go", true, true, true, func(raw string) string {
		// Only the first landing execution blocks long enough to be interrupted.
		command := `if [ "$(git rev-list --parents -n 1 HEAD | wc -w)" -eq 3 ] && [ ! -f "` + marker + `" ]; then touch "` + marker + `"; exec sleep 60; fi`
		return strings.Replace(raw, "run = ['true']", "run = ['sh','-c','"+command+"']", 1)
	})
	head, base := recordEpicHistoryMerge(t, m), m.request.Base
	pr := landingRemote(t, m, head, base)
	o := reviewRunOptions(m.f, m.epic)
	runID := m.request.Target.RunID
	workflow := m.remote["actions/runs/23"].(map[string]any)
	workflow["status"], workflow["conclusion"] = "in_progress", ""

	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	stopped := make(chan struct{})
	go func() {
		defer close(stopped)
		ticker := time.NewTicker(10 * time.Millisecond)
		defer ticker.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-ticker.C:
				if _, err := os.Stat(marker); err == nil {
					cancel()
					return
				}
			}
		}
	}()
	_, err := epicwork.CollectLanding(ctx, o, runID, head, base, pr, m.runner(t))
	cancel()
	<-stopped
	t.Logf("interrupted collection returned: %v", err)
	interrupted, err := epicwork.LandingPlan(o, runID)
	if err != nil || len(interrupted.Records) != 1 || !slices.Equal(interrupted.MissingChecks, []string{"unit"}) {
		t.Fatalf("interruption did not retain the check receipt: %+v %v", interrupted, err)
	}
	receipt := interrupted.Records[0]
	if !receipt.Current || receipt.Check == nil || receipt.Check.Result.Outcome != "cancelled" || receipt.Check.Result.Counts {
		t.Fatalf("expected a current cancelled receipt: %+v", receipt)
	}
	if rebuilt := m.f.run("rebuild"); rebuilt.err != nil {
		t.Fatal(rebuilt.stderr)
	}
	workflow["status"], workflow["conclusion"] = "completed", "success"
	resumed, err := epicwork.CollectLanding(t.Context(), o, runID, head, base, pr, m.runner(t))
	if err != nil || resumed.State != "collect" || !resumed.CICurrent || len(resumed.MissingChecks) != 0 || len(resumed.Records) != 3 {
		t.Fatalf("ordinary collection did not resume the cancelled check: %+v %v", resumed, err)
	}
	if resumed.Records[0].ID != receipt.ID || resumed.Records[0].Current ||
		!resumed.Records[1].Current || resumed.Records[1].Check == nil || !resumed.Records[1].Check.Result.Counts {
		t.Fatalf("resumed collection must retain cancellation in history and record a counting pass: %+v", resumed)
	}
}

// The real loop must stop on green draft CI if a fail-once local execution
// has already recorded a failure on the current binding. Exercise both the
// Assured check and the separate check validation using actual receipts.
func TestPreApprovalRehearsalLoopRetainsFailedLandingEvidence(t *testing.T) {
	t.Parallel()
	git, err := exec.LookPath("git")
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		name, failAt, wantError, outcome, validationState string
		missingChecks                                     []string
	}{
		{"check", "1", "epic landing checks need attention: unit", "failed", "missing", []string{"unit"}},
		{"validation", "2", "epic landing validation failed", "passed", "failed", []string{}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			counter := filepath.Join(t.TempDir(), "landing-executions")
			r := newEpicLoopRehearsal(t, func(raw string) string {
				command := `parents=$("$1" rev-list --parents -n 1 HEAD) || exit 2; if [ "$(echo "$parents" | wc -w)" -eq 3 ]; then count=0; if [ -f "$2" ]; then read -r count < "$2"; fi; count=$((count+1)); echo "$count" > "$2"; [ "$count" -ne "$3" ]; fi`
				return strings.Replace(raw, "run = ['true']", fmt.Sprintf("run = ['sh','-c','%s','landing-check',%q,%q,%q]", command, git, counter, tc.failAt), 1)
			})
			f := r.ledger
			cmd := exec.CommandContext(t.Context(), filepath.Join(r.fixture.repository, "loops/loop.py"))
			cmd.Dir, cmd.Env = f.workspace, append(r.env, "STUB_DELAY_LANDING_CI=1")
			out, err := cmd.CombinedOutput()
			if err == nil || !strings.Contains(string(out), tc.wantError) {
				t.Fatalf("loop did not stop on failed landing evidence: %v\n%s", err, out)
			}
			assertEpicTaskState(t, f.workspace, r.fixture.first, "in_epic")
			second, _ := lifecycleResult(t, f.run("--json", "show", r.fixture.second), "issue.show")
			if second["issue"].(map[string]any)["status"] != "in_epic" || second["completion"] != nil {
				t.Fatalf("failed landing changed the second task's state: %v", second)
			}
			tip := strings.TrimSpace(identityGit(t, r.fixture.remote, "rev-parse", "refs/heads/epic/"+r.fixture.epic))
			assertLandingRegistrationWait(t, r.state, tip, r.fixture.base, string(out))
			if count := strings.TrimSpace(string(mustReadCommandFile(t, counter))); count != tc.failAt {
				t.Fatalf("polling reran a failed execution: %s executions, want %s", count, tc.failAt)
			}
			plan, err := epicwork.LandingPlan(reviewRunOptions(f, r.fixture.epic), r.fixture.run)
			if err != nil || plan.Binding == nil || plan.Binding.Head != tip || !plan.CICurrent ||
				!slices.Equal(plan.MissingChecks, tc.missingChecks) || len(plan.Records) != 2 || plan.WholeReview == nil || plan.WholeReview.Next != "primary" || len(plan.WholeReview.Records) != 0 {
				t.Fatalf("green CI bypassed failed local evidence: %+v %v", plan, err)
			}
			local := plan.Records[0]
			if local.Check == nil || !local.Current || local.Check.Result.Outcome != tc.outcome ||
				!slices.Contains(plan.MissingValidations, epiclanding.ValidationNeed{ID: "V2", Verifier: "check:unit", State: tc.validationState}) {
				t.Fatalf("loop did not retain the exact local evidence: %+v", plan)
			}
			if main := strings.TrimSpace(identityGit(t, r.fixture.remote, "rev-parse", "refs/heads/trunk")); main != r.fixture.base {
				t.Fatalf("failed landing moved main: %s", main)
			}
		})
	}
}

//go:build fid_epic_rehearsal

package main

import (
	"fmt"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/mbell-nzl/fid/internal/epicrecord"
	"github.com/mbell-nzl/fid/internal/epicreview"
	"github.com/mbell-nzl/fid/internal/epicrun"
	"github.com/mbell-nzl/fid/internal/epicwork"
	"github.com/mbell-nzl/fid/internal/github"
	"github.com/mbell-nzl/fid/internal/journal"
	"github.com/mbell-nzl/fid/internal/policy"
	"github.com/mbell-nzl/fid/internal/reviewrecord"
	"github.com/mbell-nzl/fid/internal/reviewwork"
)

func TestPreApprovalRehearsalLandingFixRespectsZeroReworkCap(t *testing.T) {
	t.Parallel()
	for _, source := range []string{"review", "ci"} {
		t.Run(source, func(t *testing.T) {
			t.Parallel()
			m, o, b := finishedReviewFixture(t, landingReworkCap(0))
			if source == "review" {
				landingCapChangesReview(t, o, b)
			} else {
				setLandingFailure(m, b.Head)
			}
			assertLandingCapRefusal(t, m, o, b, "0 automatic returns, cap 0")
		})
	}
}

func TestPreApprovalRehearsalLandingFixCapAcrossMerges(t *testing.T) {
	t.Parallel()
	m, o, b := finishedReviewFixture(t, landingReworkCap(1))
	review := landingCapChangesReview(t, o, b)
	setLandingFailure(m, b.Head)
	plan, err := epicwork.CollectLanding(t.Context(), o, b.RunID, b.Head, b.Base, m.facts.PR.URL, m.runner(t))
	if err != nil || plan.State != "repair" || plan.RepairID == "" {
		t.Fatalf("first return at cap one must be allowed: %+v %v", plan, err)
	}
	// Finish the repair with all its own gates, and prepare the new page.
	// Exhausting the return budget cannot prevent a successful landing.
	imported := finishLandingFix(t, m, o, b, plan.RepairID, review.ID)
	plan, err = epicwork.LandingPlan(o, b.RunID)
	if err != nil || plan.Binding == nil || plan.Binding.Head == b.Head || plan.WholeReview.Next != "complete" {
		t.Fatalf("landing did not advance after the allowed repair: %+v %v", plan, err)
	}
	fresh := *plan.Binding
	setLandingFailure(m, fresh.Head)
	assertLandingCapRefusal(t, m, o, fresh, "1 automatic returns, cap 1")
	if rebuilt := m.f.run("rebuild"); rebuilt.err != nil {
		t.Fatal(rebuilt.stderr)
	}
	assertLandingCapRefusal(t, m, o, fresh, "1 automatic returns, cap 1")

	// Journal admission must also refuse an excess return on an imported
	// ledger without any Git objects for the new landing commit.
	assertLandingCapEventRefused(t, imported, m, fresh)
}

func TestPreApprovalRehearsalLandingFixUsesCurrentDefaultCap(t *testing.T) {
	t.Parallel()
	m, o, b := finishedReviewFixture(t, landingReworkCap(1))
	identityGit(t, m.f.workspace, "checkout", "--detach", b.Base)
	path := filepath.Join(m.f.workspace, ".fid.toml")
	raw := string(mustReadCommandFile(t, path))
	writeBackupTestFile(t, path, strings.Replace(raw, "rework_cap = 1", "rework_cap = 0", 1))
	identityGit(t, m.f.workspace, "add", ".fid.toml")
	identityGit(t, m.f.workspace, "commit", "-qm", "Reduce the default landing repair budget")
	main := strings.TrimSpace(identityGit(t, m.f.workspace, "rev-parse", "HEAD"))
	head := mergeLandingTestMain(t, m, b.Head, main)
	pr := landingRemote(t, m, head, main)
	m.greenDefault(t, main)
	setLandingFailure(m, head)
	// The draft fails before it has any green CI receipt that would have
	// snapshotted the changed policy. The repair writer must do so itself.
	plan, err := epicwork.CollectLanding(t.Context(), o, b.RunID, head, main, pr, m.runner(t))
	if err == nil || !strings.Contains(err.Error(), "0 automatic returns, cap 0") || plan.RepairID != "" {
		t.Fatalf("automatic repair escaped the current default policy: %+v %v", plan, err)
	}
	if rebuilt := m.f.run("rebuild"); rebuilt.err != nil {
		t.Fatal(rebuilt.stderr)
	}
	b.Head, b.Base, b.Tree = head, main, m.tree
	assertLandingCapRefusal(t, m, o, b, "0 automatic returns, cap 0")
}

func landingReworkCap(cap int) func(string) string {
	return func(raw string) string {
		return strings.Replace(raw, "[lanes.assured]", fmt.Sprintf("[lanes.assured]\nrework_cap = %d", cap), 1)
	}
}

func landingCapChangesReview(t *testing.T, o epicwork.Options, b epicrecord.LandingBinding) epicreview.View {
	t.Helper()
	in := landingReviewInput(epicreview.Primary, "agent:reviewer", "cap-changes")
	in.Verdict = "CHANGES"
	in.Findings = []reviewrecord.FindingInput{{Profile: "code", Severity: "major", Summary: "Combined behavior is wrong", Evidence: "Wrong result", Fix: "Correct work.go"}}
	review, err := submitWholeReview(t, o, b, in)
	if err != nil {
		t.Fatal(err)
	}
	return review
}

func assertLandingCapRefusal(t *testing.T, m *epicPermitFixture, o epicwork.Options, b epicrecord.LandingBinding, why string) {
	t.Helper()
	before := startEventCount(t, m.f.workspace)
	plan, err := epicwork.CollectLanding(t.Context(), o, b.RunID, b.Head, b.Base, m.facts.PR.URL, m.runner(t))
	if err == nil || !strings.Contains(err.Error(), "landing rework cap") || !strings.Contains(err.Error(), why) ||
		plan.RepairID != "" || startEventCount(t, m.f.workspace) != before {
		t.Fatalf("expected landing cap refusal %q without creating work: %+v %v", why, plan, err)
	}
	status, _ := lifecycleResult(t, m.f.run("--json", "status"), "project.status")
	if status["epic_run"].(map[string]any)["repair"] != nil {
		t.Fatalf("refused return reserved repair work: %v", status)
	}
	next, _ := lifecycleResult(t, m.f.run("--json", "next", "--epic", m.epic), "next.get")
	if next["kind"] != "none" {
		t.Fatalf("refused return selected builder work: %v", next)
	}
}

func assertLandingCapEventRefused(t *testing.T, root string, m *epicPermitFixture, b epicrecord.LandingBinding) {
	t.Helper()
	q, err := reviewwork.OpenProjection(root)
	if err != nil {
		t.Fatal(err)
	}
	defer closeCommandDB(t, q)
	fix := epicrun.LandingFix{PR: m.facts.PR.URL,
		Failure: &github.EpicFailure{Check: "tests (1)", RunID: 23, Attempt: 1, JobID: 202, CheckRunID: 102}}
	ci := m.remote["actions/runs?head_sha="+b.Base+"&per_page=100&page=1&branch=trunk&event=push"].(map[string]any)["runs"].([]github.WorkflowRun)
	at := m.f.clock().UTC().Truncate(time.Second)
	r := epicrun.Repair{RunID: b.RunID, ApprovalID: b.ApprovalID, Actor: "agent:loop", At: at.Format(time.RFC3339), CI: ci,
		Update: epicrun.Update{EpicID: b.EpicID, Base: b.Head, Main: policy.Source{Ref: "origin/trunk", Commit: b.Base}, Tree: b.Tree,
			Conflicts: []string{}, RepairID: "FID-extra", Reason: "Landing draft CI failed tests (1) at https://github.com/example/practice/actions/runs/23/job/202 (attempt 1)", LandingFix: &fix}}
	effects, err := journal.EpicRepairEffects(r)
	if err != nil {
		t.Fatal(err)
	}
	event := journal.Event{EventSchema: journal.EventSchemaV2, EventType: journal.EpicLandingFixFamily, CommandName: journal.EpicLandingFixFamily,
		Aggregate: journal.Aggregate{Type: "epic-repair", ID: r.RepairID, Sequence: 1}, OccurredAt: at,
		ActorV2: journal.EventActor{ActorType: "agent", ActorID: "loop", Producer: "fid-standalone", ProvenanceRef: "project-local-attribution"}, Effects: effects}
	if err := journal.DryRunProjectEvent(q, event); err == nil || !strings.Contains(err.Error(), "1 automatic returns, cap 1") {
		t.Fatalf("imported ledger did not enforce the spent cap: %v", err)
	}
}

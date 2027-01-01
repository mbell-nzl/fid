//go:build fid_epic_rehearsal

package main

import (
	"context"
	"reflect"
	"testing"

	"github.com/mbell-nzl/fid/internal/epiclanding"
	"github.com/mbell-nzl/fid/internal/epicwork"
)

func TestPreApprovalRehearsalLandingReapprovalCurrency(t *testing.T) {
	t.Parallel()
	m := newEpicPermitFixtureWithSetup(t, "human:mark", "assured", "work.go", true, true, true, nil, func(f *statusFixture, epic, _ string) {
		lifecycleResult(t, f.run("--json", "epic", "validation", "add", epic, "--claim", "Check the combined epic", "--verifier", "check:unit", "--actor", "human:mark", "--idempotency-key", "landing-check"), "epic.validation.add")
	})
	head, base := recordEpicHistoryMerge(t, m), m.request.Base
	pr := landingRemote(t, m, head, base)
	runID := m.request.Target.RunID
	o := reviewRunOptions(m.f, m.epic)
	collect := func(key string) epiclanding.Evidence {
		t.Helper()
		if _, err := epicwork.CollectLanding(context.Background(), o, runID, head, base, pr, m.runner(t)); err != nil {
			t.Fatalf("collect %s: %v", key, err)
		}
		validation := o
		validation.IdempotencyKey = key + "-verify"
		verified, err := epicwork.Verify(context.Background(), validation)
		if err != nil || len(verified.Checks) != 1 || verified.Checks[0].Commit != head || verified.Checks[0].Outcome != "passed" {
			t.Fatalf("verify %s: %+v %v", key, verified, err)
		}
		validation.Actor, validation.ValidationID, validation.Reason, validation.IdempotencyKey = "human:mark", "V1", "Reviewed the combined result", key+"-pass"
		if _, err := epicwork.Pass(validation); err != nil {
			t.Fatalf("person pass %s: %v", key, err)
		}
		plan, err := epicwork.LandingPlan(o, runID)
		if err != nil || plan.State != "complete" || plan.Binding == nil || plan.Binding.Head != head || plan.Binding.Base != base || plan.Binding.Tree != m.tree ||
			!plan.CICurrent || len(plan.MissingChecks) != 0 || len(plan.MissingValidations) != 0 {
			t.Fatalf("incomplete evidence %s: %+v %v", key, plan, err)
		}
		return plan
	}
	original := collect("first-approval")
	if len(original.Records) != 2 || !original.Records[0].Current || !original.Records[1].Current {
		t.Fatalf("initial check and CI receipts are missing: %+v", original.Records)
	}

	// Change the approved plan without changing either branch or the tree.
	addPlanCriterion(t, m.f, m.task, "Confirmed additional criterion", 1)
	reapproved := runPreApproval(m.f, preApprovalRunner(t, m.f, "success"), "human:mark", m.epic, "yes current\n"+m.epic+"\n", true, true)
	if reapproved.err != nil {
		t.Fatalf("reapproval: %#v", reapproved)
	}
	fresh, err := epicwork.LandingPlan(o, runID)
	if err != nil || fresh.Binding == nil || fresh.Binding.ApprovalID == original.Binding.ApprovalID ||
		fresh.Binding.RunID != runID || fresh.Binding.Head != head || fresh.Binding.Base != base || fresh.Binding.Tree != m.tree {
		t.Fatalf("expected a new approval for the same run, head, base and tree: %+v %v", fresh, err)
	}
	if fresh.State != "collect" || fresh.CICurrent || !reflect.DeepEqual(fresh.MissingChecks, []string{"unit"}) ||
		!reflect.DeepEqual(fresh.MissingValidations, []epiclanding.ValidationNeed{
			{ID: "V1", Verifier: "review:code", State: "stale"}, {ID: "V2", Verifier: "check:unit", State: "stale"},
		}) {
		t.Fatalf("reapproval inherited evidence: %+v", fresh)
	}
	if len(fresh.Records) != 2 {
		t.Fatalf("reapproval lost historical receipts: %+v", fresh.Records)
	}
	for i, old := range fresh.Records {
		if old.Current || !reflect.DeepEqual(old.Record, original.Records[i].Record) {
			t.Fatalf("old receipt changed or remained current: %+v", old)
		}
	}

	renewed := collect("second-approval")
	if *renewed.Binding != *fresh.Binding || len(renewed.Records) != 4 {
		t.Fatalf("renewal did not record fresh evidence: %+v", renewed)
	}
	for i, receipt := range renewed.Records {
		if i < 2 {
			if receipt.Current || !reflect.DeepEqual(receipt.Record, original.Records[i].Record) {
				t.Fatalf("old receipt changed or revived: %+v", receipt)
			}
		} else if !receipt.Current || receipt.Binding != *fresh.Binding {
			t.Fatalf("new receipt did not count for the renewed binding: %+v", receipt)
		}
	}
	assertEpicTaskState(t, m.f.workspace, m.task, "in_epic")
}

//go:build fid_epic_rehearsal

package main

import (
	"strings"
	"testing"

	"github.com/mbell-nzl/fid/internal/epicrun"
	"github.com/mbell-nzl/fid/internal/epicwork"
	"github.com/mbell-nzl/fid/internal/journal"
	"github.com/mbell-nzl/fid/internal/mergework"
)

func TestPreApprovalRehearsalLandingFixCannotClaimCleanUpdate(t *testing.T) {
	t.Parallel()
	m, _ := cleanUpdateStopFixture(t)
	prior := landingValidationProjection(t, m)
	attempt, err := mergework.RecordCleanEpicUpdate(t.Context(), m.options, m.request, "", m.runner(t))
	if err != nil {
		t.Fatal(err)
	}
	event := mustReadLastJournalEvent(t, m.f.workspace)
	if err := journal.DryRunProjectEvent(prior, event); err != nil {
		t.Fatalf("valid clean update refused: %v", err)
	}

	// An otherwise admissible clean-update receipt must never carry landing
	// fix evidence, which requires a work item and its Assured gates.
	attempt.Permit.Update.LandingFix = &epicrun.LandingFix{
		PR: "https://github.com/example/practice/pull/17", ReviewID: "ELR-review",
	}
	effect, err := journal.EpicMergeAttemptEffect(attempt)
	if err != nil {
		t.Fatal(err)
	}
	event.Effects = []journal.Effect{effect}
	if err := journal.DryRunProjectEvent(prior, event); err == nil || !strings.Contains(err.Error(), "clean epic update differs") {
		t.Fatalf("clean update carrying a landing fix was admitted: %v", err)
	}
}

func TestPreApprovalRehearsalLandingFixRequiresItsEventFamily(t *testing.T) {
	t.Parallel()
	m, o, b := finishedReviewFixture(t)
	landingCapChangesReview(t, o, b)
	prior := landingValidationProjection(t, m)
	plan, err := epicwork.CollectLanding(t.Context(), o, b.RunID, b.Head, b.Base, m.facts.PR.URL, m.runner(t))
	if err != nil || plan.State != "repair" || plan.RepairID == "" {
		t.Fatalf("expected a landing fix: %+v %v", plan, err)
	}
	event := mustReadLastJournalEvent(t, m.f.workspace)
	if event.EventType != journal.EpicLandingFixFamily {
		t.Fatalf("landing fix has wrong event family: %s", event.EventType)
	}
	if err := journal.DryRunProjectEvent(prior, event); err != nil {
		t.Fatalf("valid landing fix refused: %v", err)
	}

	// The same repair cannot be introduced under the main-update family.
	event.EventType, event.CommandName = journal.EpicRepairFamily, journal.EpicRepairFamily
	if err := journal.DryRunProjectEvent(prior, event); err == nil || !strings.Contains(err.Error(), "epic update repair differs from event") {
		t.Fatalf("landing fix accepted under update-repair event family: %v", err)
	}
}

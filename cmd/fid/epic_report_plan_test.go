package main

import (
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/mbell-nzl/fid/internal/config"
)

func TestEpicReportDocumentCurrency(t *testing.T) {
	t.Parallel()
	f, epic := epicReportFixture(t)
	lifecycleResult(t, f.run("--json", "issue", "update", epic, "--spec-md", "brief.md", "--actor", "human:mark", "--idempotency-key", "link"), "issue.update")
	lifecycleResult(t, f.run("--json", "epic", "validation", "add", epic, "--claim", "Inspect", "--verifier", "human", "--recipe", "recipe.md", "--actor", "human:mark", "--idempotency-key", "recipe"), "epic.validation.add")
	commitPlanDocument(t, f, "brief.md", "Approved brief")
	commitPlanDocument(t, f, "recipe.md", "Approved recipe")
	approveTestEpic(t, f, epic)
	approval := readPlanApproval(t, f, epic).ID
	read := func() map[string]any {
		t.Helper()
		before := snapshotWorkspace(t, f.workspace)
		result, event := lifecycleResult(t, f.run("--json", "epic", "report", epic), "epic.report")
		if event != nil || !reflect.DeepEqual(before, snapshotWorkspace(t, f.workspace)) {
			t.Fatal("report changed repository or ledger")
		}
		return result
	}
	commitPlanDocument(t, f, "unrelated.md", "Unrelated commit")
	reportFact(t, read(), "PLAN CHANGES", "", approval, "full plan current")
	commitPlanDocument(t, f, "brief.md", "Changed brief")
	report := read()
	reportFact(t, report, "PLAN CHANGES", "", approval, "full plan stale", "validation list current")
	reportFact(t, report, "PLAN CHANGES", "", epic+" brief.md document changed", "awaiting approval (since "+approval+")")
	commitPlanDocument(t, f, "recipe.md", "Changed recipe")
	reportFact(t, read(), "PLAN CHANGES", "", "V1 recipe.md document changed", "awaiting approval (since "+approval+")")
	identityGit(t, f.workspace, "update-ref", "-d", "refs/remotes/origin/trunk")
	report = read()
	reportFact(t, report, "PLAN CHANGES", "", approval, "full plan stale")
	reportFact(t, report, "PLAN CHANGES", "", "plan documents unavailable")
}

func TestEpicReportDocumentApprovalHistory(t *testing.T) {
	t.Parallel()
	f, epic := epicReportFixture(t)
	lifecycleResult(t, f.run("--json", "issue", "update", epic, "--spec-md", "brief.md", "--actor", "human:mark", "--idempotency-key", "link"), "issue.update")
	lifecycleResult(t, f.run("--json", "epic", "validation", "add", epic, "--claim", "Inspect", "--verifier", "human", "--recipe", "recipe.md", "--actor", "human:mark", "--idempotency-key", "recipe"), "epic.validation.add")
	commitPlanDocument(t, f, "brief.md", "Original brief")
	approveTestEpic(t, f, epic)
	first := readPlanApproval(t, f, epic).ID
	commitPlanDocument(t, f, "brief.md", "Changed brief")
	commitPlanDocument(t, f, "recipe.md", "Previously missing recipe")
	approveTestEpic(t, f, epic)
	second := readPlanApproval(t, f, epic).ID
	for _, offline := range []bool{false, true} {
		if offline {
			identityGit(t, f.workspace, "update-ref", "-d", "refs/remotes/origin/trunk")
		}
		before := snapshotWorkspace(t, f.workspace)
		report, event := lifecycleResult(t, f.run("--json", "epic", "report", epic), "epic.report")
		if event != nil || !reflect.DeepEqual(before, snapshotWorkspace(t, f.workspace)) {
			t.Fatal("report changed repository or ledger")
		}
		for _, document := range []string{epic + " brief.md", "V1 recipe.md"} {
			reportFact(t, report, "PLAN CHANGES", "", document+" document changed", "confirmed by approval "+second, "human:mark", "(since "+first+")")
		}
	}
}

func TestEpicReportFullPlanHistory(t *testing.T) {
	t.Parallel()
	f, epic := epicReportFixture(t)
	task := epicReportTask(t, f, epic, "Original task")
	approveTestEpic(t, f, epic)
	first := readPlanApproval(t, f, epic).ID
	addPlanCriterion(t, f, task, "New requirement", 1)
	added := epicReportTask(t, f, epic, "Added task")
	pending := readEpicReport(t, f, epic, "pending")
	reportFact(t, pending, "PLAN CHANGES", "", first, "full plan stale", "validation list current")
	reportFact(t, pending, "PLAN CHANGES", "", task+" criteria changed", "awaiting approval")
	reportFact(t, pending, "PLAN CHANGES", "", added+" added to plan", "awaiting approval")

	approveTestEpic(t, f, epic)
	second := readPlanApproval(t, f, epic).ID
	confirmed := readEpicReport(t, f, epic, "reapproved")
	reportFact(t, confirmed, "PLAN CHANGES", "", second, "full plan current")
	reportFact(t, confirmed, "PLAN CHANGES", "", task+" criteria changed", "confirmed by approval "+second, "human:mark")
	reportFact(t, confirmed, "PLAN CHANGES", "", added+" added to plan", "confirmed by approval "+second, "human:mark")
	if strings.Contains(mustJSON(t, confirmed), "awaiting approval") {
		t.Fatal("confirmed plan change still awaiting approval")
	}

	addPlanCriterion(t, f, task, "Another requirement", 2)
	approveTestEpic(t, f, epic)
	third := readPlanApproval(t, f, epic).ID
	lifecycleResult(t, f.run("--json", "issue", "update", task, "--lane", "standard", "--actor", "human:mark", "--idempotency-key", "lane"), "issue.update")
	report := readEpicReport(t, f, epic, "later-change")
	reportFact(t, report, "PLAN CHANGES", "", task+" criteria changed", "confirmed by approval "+second)
	reportFact(t, report, "PLAN CHANGES", "", task+" criteria changed", "confirmed by approval "+third)
	reportFact(t, report, "PLAN CHANGES", "", task+" planned lane changed", "awaiting approval")
	if err := os.Remove(filepath.Join(config.LedgerDir(f.workspace), config.DatabaseFileName)); err != nil {
		t.Fatal(err)
	}
	before := snapshotWorkspace(t, f.workspace)
	if replayed := readEpicReport(t, f, epic, "later-change"); !reflect.DeepEqual(report, replayed) || !reflect.DeepEqual(before, snapshotWorkspace(t, f.workspace)) {
		t.Fatalf("private replay changed plan history or installed files: %v", replayed)
	}
}

func TestEpicReportLegacyPlanHistory(t *testing.T) {
	t.Parallel()
	f, epic := epicReportFixture(t)
	task := epicReportTask(t, f, epic, "Legacy task")
	approveTestEpic(t, f, epic)
	legacy := readPlanApproval(t, f, epic).ID
	replayHistoricalBlockerApproval(t, f)
	addPlanCriterion(t, f, task, "Requirement after legacy approval", 1)
	report := readEpicReport(t, f, epic, "legacy")
	reportFact(t, report, "PLAN CHANGES", "", legacy, "stale, validation list current")
	reportFact(t, report, "PLAN CHANGES", "", legacy, "validation list only", "plan changes not known")
	approveTestEpic(t, f, epic)
	full := readPlanApproval(t, f, epic).ID
	report = readEpicReport(t, f, epic, "full-approval")
	reportFact(t, report, "PLAN CHANGES", "", legacy, "validation list only", "plan changes not known")
	reportFact(t, report, "PLAN CHANGES", "", full, "first full-plan approval")
	if strings.Contains(mustJSON(t, report), task+" criteria changed") {
		t.Fatal("report inferred a change without a prior full-plan snapshot")
	}
}

func TestEpicReportPlanBlockerException(t *testing.T) {
	t.Parallel()
	f, epic := epicReportFixture(t)
	target := epicReportTask(t, f, epic, "Planned task")
	approveTestEpic(t, f, epic)
	approval := readPlanApproval(t, f, epic).ID
	created, _ := lifecycleResult(t, f.run("--json", "issue", "create", "--kind", "task", "--epic", epic, "--title", "Discovered blocker", "--lane", "standard", "--actor", "agent:builder", "--idempotency-key", "blocker"), "issue.create")
	blocker := created["issue"].(map[string]any)["id"].(string)
	linkPlanBlocker(t, f, blocker, target)
	report := readEpicReport(t, f, epic, "exception")
	reportFact(t, report, "PLAN CHANGES", "", approval, "full plan current")
	row := reportFact(t, report, "PLAN CHANGES", blocker, "blocker exception", target, approval)
	if strings.Contains(row, "confirmed by approval") || strings.Contains(mustJSON(t, report), "awaiting approval") {
		t.Fatalf("blocker exception mislabeled: %s", row)
	}
	addPlanCriterion(t, f, blocker, "Requirement after the exception", 1)
	report = readEpicReport(t, f, epic, "edited-exception")
	reportFact(t, report, "PLAN CHANGES", blocker, "blocker exception", target, approval)
	reportFact(t, report, "PLAN CHANGES", "", blocker+" criteria changed", "awaiting approval")
}

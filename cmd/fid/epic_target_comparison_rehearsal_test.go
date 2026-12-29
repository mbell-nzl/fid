//go:build fid_epic_rehearsal

package main

import (
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/mbell-nzl/fid/internal/defaultconflict"
	"github.com/mbell-nzl/fid/internal/doneeval"
	"github.com/mbell-nzl/fid/internal/epicrun"
	"github.com/mbell-nzl/fid/internal/fingerprint"
	"github.com/mbell-nzl/fid/internal/github"
	"github.com/mbell-nzl/fid/internal/gittest"
	"github.com/mbell-nzl/fid/internal/journal"
	"github.com/mbell-nzl/fid/internal/reviewrecord"
	"github.com/mbell-nzl/fid/internal/reviewwork"
)

func TestPreApprovalRehearsalTaskComparison(t *testing.T) {
	t.Parallel()
	f, epic, task := preApprovalFixture(t, "sequential", `[".fid.toml", "guarded/**"]`, "")
	configureEpicTargetMerge(t, f)
	path := filepath.Join(f.workspace, ".fid.toml")
	original, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	mainPolicy := strings.ReplaceAll(string(original), "checks = []", "checks = ['probe', 'go']") + `
[checks.probe]
run = ['true']
timeout = '1m'
[checks.go]
run = ['true']
timeout = '1m'
when_changed = ['**/*.go']
`
	mainPolicy = strings.ReplaceAll(mainPolicy, "test_adequacy = []", "test_adequacy = ['**/*.go']")
	writeBackupTestFile(t, path, mainPolicy)
	main := policyCommit(t, f.workspace)
	identityGit(t, f.workspace, "update-ref", "refs/remotes/origin/trunk", main)
	run := approveWithdrawalTestRun(t, f, epic)
	branch := "epic/" + epic
	ref := "refs/remotes/origin/" + branch
	// Stand in for an earlier task already merged into the epic. Deliberately
	// change every kind of policy on the branch to exercise the trust boundary.
	reportCommit(t, f, "earlier.go", "shared.md")
	epicPolicy := strings.ReplaceAll(mainPolicy, "['true']", "['false']")
	epicPolicy = strings.ReplaceAll(epicPolicy, "paths = ['**/*.md']", "paths = ['**/*.go']")
	epicPolicy = strings.ReplaceAll(epicPolicy, `"guarded/**"`, `"different/**"`)
	epicPolicy = strings.ReplaceAll(epicPolicy, "test_adequacy = ['**/*.go']", "test_adequacy = ['**/*.md']")
	writeBackupTestFile(t, path, epicPolicy)
	base := policyCommit(t, f.workspace)
	identityGit(t, f.workspace, "update-ref", ref, base)
	hold := reportStart(t, f, epic, task)
	head := reportCommit(t, f, "notes.md")
	shown, _ := lifecycleResult(t, f.run("--json", "show", task), "issue.show")
	if floor := shown["floor"].(map[string]any); floor["lane"] != "routine" || !reflect.DeepEqual(floor["paths"], []any{"notes.md"}) || shown["checks_base"] != base {
		t.Fatalf("show counted earlier work or used epic policy: floor=%v, base=%v", floor, shown["checks_base"])
	}
	checked, _ := lifecycleResult(t, f.run("--json", "check", "--hold", hold, "--actor", "agent:builder", "--idempotency-key", "check"), "check.execute")
	checks := checked["checks"].([]any)
	if len(checks) != 1 || checks[0].(map[string]any)["name"] != "probe" || checks[0].(map[string]any)["counts"] != true {
		t.Fatalf("check used wrong base or policy: %v", checked)
	}
	facts := doneeval.GitHubFacts{PR: &github.PullRequest{Number: 63, URL: "https://github.com/example/practice/pull/63", State: "OPEN", HeadSHA: head, BaseSHA: base, BaseRef: branch}}
	handed, _ := lifecycleResult(t, runEpicTargetHandoff(t, f, doneRunner(t, facts, nil), "--json", "handoff", "--hold", hold, "--actor", "agent:builder", "--idempotency-key", "handoff", "--pr", facts.PR.URL), "task.handoff")
	if handed["base"] != base || !reflect.DeepEqual(handed["required_checks"], []any{"probe"}) {
		t.Fatalf("hand-off used wrong base or checks: %v", handed)
	}
	q, err := reviewwork.OpenProjection(f.workspace)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = q.Close() }()
	record, err := reviewrecord.LatestHandoff(q, task)
	if err != nil || record.Base != base || record.Lane != "routine" || !slices.Equal(record.Paths(), []string{"notes.md"}) {
		t.Fatalf("hand-off receipt: %+v, %v", record, err)
	}
	permission, err := epicrun.RequireCurrent(q, f.workspace, epic, run["id"].(string))
	if err != nil || !slices.Equal(permission.ProtectedPaths, []string{".fid.toml", "guarded/**"}) {
		t.Fatalf("protected paths changed with epic policy: %v, %v", permission.ProtectedPaths, err)
	}
	reviewer := *f
	reviewer.workspace = gittest.AddWorktree(t, f.workspace)
	next, _ := lifecycleResult(t, reviewer.run("--json", "next", "--epic", epic, "--actor", "agent:sol-judge"), "next.get")
	assertRunReviewWork(t, next, task, "judge", "judge", handed["handoff_id"])
	judge := judgeInput("MERGE")
	delete(judge, "lane_raise")
	lifecycleResult(t, recordReviewTask(t, f, judge, "judge", "agent:sol-judge", task), "review.record")
	rounds, err := reviewrecord.Read(q, task)
	want, fpErr := fingerprint.Compute(f.workspace, base, head)
	if err != nil || fpErr != nil || len(rounds) != 1 || rounds[0].Binding != reviewrecord.Bind(want) {
		t.Fatalf("judge fingerprint does not describe this task: %v, %v, %v", rounds, err, fpErr)
	}
}

func TestPreApprovalRehearsalTaskComparisonCurrency(t *testing.T) {
	t.Parallel()
	f, epic, task := preApprovalFixture(t, "sequential", `[".fid.toml"]`, "")
	configureEpicTargetMerge(t, f)
	run := approveWithdrawalTestRun(t, f, epic)
	branch := "epic/" + epic
	ref := "refs/remotes/origin/" + branch
	main := run["base"].(map[string]any)["commit"].(string)
	base := reportCommit(t, f, "earlier.md")
	identityGit(t, f.workspace, "update-ref", ref, base)
	hold := reportStart(t, f, epic, task)
	head := reportCommit(t, f, "notes.md")
	facts := doneeval.GitHubFacts{PR: &github.PullRequest{Number: 63, URL: "https://github.com/example/practice/pull/63", State: "OPEN", HeadSHA: head, BaseSHA: base, BaseRef: branch}}
	handed, _ := lifecycleResult(t, runEpicTargetHandoff(t, f, doneRunner(t, facts, nil), "--json", "handoff", "--hold", hold, "--actor", "agent:builder", "--idempotency-key", "handoff", "--pr", facts.PR.URL), "task.handoff")
	reviewer := *f
	reviewer.workspace = gittest.AddWorktree(t, f.workspace)
	identityGit(t, f.workspace, "update-ref", ref, head)
	args := []string{"--json", "next", "--epic", epic, "--actor", "agent:sol-judge"}
	stale, _ := lifecycleResult(t, reviewer.run(args...), "next.get")
	assertNoRunReviewWork(t, stale)
	identityGit(t, f.workspace, "update-ref", ref, base)
	current, _ := lifecycleResult(t, reviewer.run(args...), "next.get")
	assertRunReviewWork(t, current, task, "judge", "judge", handed["handoff_id"])
	judge := judgeInput("MERGE")
	delete(judge, "lane_raise")
	lifecycleResult(t, recordReviewTask(t, f, judge, "judge", "agent:sol-judge", task), "review.record")
	// Advance main with a conflict on the task's file. That is immaterial to
	// this task: its own base has not moved.
	identityGit(t, f.workspace, "checkout", "--detach", main)
	writeBackupTestFile(t, filepath.Join(f.workspace, "notes.md"), "Different change on main\n")
	identityGit(t, f.workspace, "add", "notes.md")
	identityGit(t, f.workspace, "commit", "-qm", "Main change")
	identityGit(t, f.workspace, "update-ref", "refs/remotes/origin/trunk", "HEAD")
	assertEpicComparisonCurrency(t, f, epic, task, false, "")
	assertNoOrdinaryConflictReceipt(t, f, task, branch)
	// Now the epic tip itself moves, first without and then with a conflict.
	// In both cases it must wait for epic-specific reconciliation.
	identityGit(t, f.workspace, "checkout", "--detach", base)
	newBase := reportCommit(t, f, "unrelated.md")
	identityGit(t, f.workspace, "update-ref", ref, newBase)
	assertEpicComparisonCurrency(t, f, epic, task, true, "behind origin/"+branch)
	writeBackupTestFile(t, filepath.Join(f.workspace, "notes.md"), "Different change on epic\n")
	identityGit(t, f.workspace, "add", "notes.md")
	identityGit(t, f.workspace, "commit", "-qm", "Epic change")
	identityGit(t, f.workspace, "update-ref", ref, "HEAD")
	assertEpicComparisonCurrency(t, f, epic, task, true, "conflicts with origin/"+branch)
	identityGit(t, f.workspace, "update-ref", "-d", ref)
	assertEpicComparisonCurrency(t, f, epic, task, true, "origin/"+branch+" is unavailable")
}

func TestPreApprovalRehearsalTaskComparisonDivergedBeforeHandoff(t *testing.T) {
	t.Parallel()
	f, epic, task := preApprovalFixture(t, "sequential", `[".fid.toml"]`, "")
	configureEpicTargetMerge(t, f)
	approveWithdrawalTestRun(t, f, epic)
	branch := "epic/" + epic
	ref := "refs/remotes/origin/" + branch
	base := reportCommit(t, f, "earlier.md")
	identityGit(t, f.workspace, "update-ref", ref, base)
	hold := reportStart(t, f, epic, task)
	head := reportCommit(t, f, "notes.md")
	// The epic advances independently before any check or hand-off. The PR
	// reports that new tip, while the task's comparison uses the common base.
	identityGit(t, f.workspace, "checkout", "--detach", base)
	tip := reportCommit(t, f, "epic-only.go")
	identityGit(t, f.workspace, "update-ref", ref, tip)
	identityGit(t, f.workspace, "checkout", "--detach", head)
	lifecycleResult(t, f.run("--json", "check", "--hold", hold, "--actor", "agent:builder", "--idempotency-key", "check"), "check.execute")
	facts := doneeval.GitHubFacts{PR: &github.PullRequest{Number: 63, URL: "https://github.com/example/practice/pull/63", State: "OPEN", HeadSHA: head, BaseSHA: tip, BaseRef: branch}}
	handed, _ := lifecycleResult(t, runEpicTargetHandoff(t, f, doneRunner(t, facts, nil), "--json", "handoff", "--hold", hold, "--actor", "agent:builder", "--idempotency-key", "handoff", "--pr", facts.PR.URL), "task.handoff")
	if handed["base"] != base {
		t.Fatalf("hand-off base = %v, want common ancestor %s (epic tip %s)", handed["base"], base, tip)
	}
	q, err := reviewwork.OpenProjection(f.workspace)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = q.Close() }()
	record, err := reviewrecord.LatestHandoff(q, task)
	if err != nil || record.Base != base || record.Lane != "routine" || !slices.Equal(record.Paths(), []string{"notes.md"}) {
		t.Fatalf("hand-off receipt counted independent epic work: %+v, %v", record, err)
	}
	shown, _ := lifecycleResult(t, f.run("--json", "show", task), "issue.show")
	ready := shown["merge_readiness"].(map[string]any)
	if ready["ready"] != false || !slices.Contains(ready["missing"].([]any), any("base-not-current")) {
		t.Fatalf("show missed divergence before hand-off: %v", ready)
	}
}

func assertEpicComparisonCurrency(t *testing.T, f *statusFixture, epic, task string, behind bool, unavailable string) {
	t.Helper()
	shown, _ := lifecycleResult(t, f.run("--json", "show", task), "issue.show")
	ready := shown["merge_readiness"].(map[string]any)
	missing := ready["missing"].([]any)
	if ready["ready"] != false || !slices.Contains(missing, any("epic-run-target")) || slices.Contains(missing, any("base-not-current")) != behind {
		t.Fatalf("wrong base currency: %v", ready)
	}
	before := startEventCount(t, f.workspace)
	for _, args := range [][]string{{"--json", "next", "--epic", epic}, {"--json", "next", "--epic", epic, "--claim", "--actor", "agent:builder", "--model", "codex/gpt-6.1-sol"}} {
		operation := "next.get"
		if slices.Contains(args, "--claim") {
			operation = "next.claim"
		}
		got, _ := lifecycleResult(t, f.run(args...), operation)
		if got["kind"] != "none" || got["rework"] != nil || (unavailable == "" && got["rework_unavailable"] != nil) || (unavailable != "" && !strings.Contains(got["rework_unavailable"].(string), unavailable)) {
			t.Fatalf("wrong comparison diagnostic, want %q: %v", unavailable, got)
		}
	}
	if unavailable != "" {
		out := f.run("next", "--epic", epic, "--explain")
		if out.err != nil || !strings.Contains(strings.Join(strings.Fields(out.stdout), " "), "Epic target comparison:") {
			t.Fatalf("text misidentifies epic comparison: %#v", out)
		}
	}
	if before != startEventCount(t, f.workspace) {
		t.Fatal("epic base inspection recorded an ordinary return")
	}
}

func TestPreApprovalRehearsalTaskComparisonMissingRef(t *testing.T) {
	t.Parallel()
	f, epic, task := preApprovalFixture(t, "sequential", `[".fid.toml"]`, "")
	configureEpicTargetMerge(t, f)
	run := approveWithdrawalTestRun(t, f, epic)
	branch := "epic/" + epic
	ref := "refs/remotes/origin/" + branch
	base := run["base"].(map[string]any)["commit"].(string)
	identityGit(t, f.workspace, "update-ref", "-d", ref)
	identityGit(t, f.workspace, "branch", branch, base)
	// A ref with this spelling only as a tag is not the tracking branch.
	identityGit(t, f.workspace, "tag", ref, base)
	hold := reportStart(t, f, epic, task)
	head := reportCommit(t, f, "notes.md")
	facts := doneeval.GitHubFacts{PR: &github.PullRequest{Number: 63, URL: "https://github.com/example/practice/pull/63", State: "OPEN", HeadSHA: head, BaseSHA: base, BaseRef: branch}}
	for _, scenario := range []string{"missing", "descendant", "symbolic", "non-commit"} {
		switch scenario {
		case "descendant":
			identityGit(t, f.workspace, "update-ref", ref+"/child", base)
		case "symbolic":
			identityGit(t, f.workspace, "update-ref", "-d", ref+"/child")
			identityGit(t, f.workspace, "symbolic-ref", ref, "refs/remotes/origin/trunk")
		case "non-commit":
			identityGit(t, f.workspace, "symbolic-ref", "--delete", ref)
			identityGit(t, f.workspace, "update-ref", ref, base+"^{tree}")
		}
		before := startEventCount(t, f.workspace)
		check := f.run("--json", "check", "--hold", hold, "--actor", "agent:builder", "--idempotency-key", "check")
		assertJSONFailureCode(t, check.stderr, "check.execute", "comparison-unavailable")
		if scenario == "non-commit" && !strings.Contains(check.stderr, "does not name a commit") {
			t.Fatalf("non-commit target not identified: %#v", check)
		}
		handoff := runEpicTargetHandoff(t, f, doneRunner(t, facts, nil), "--json", "handoff", "--hold", hold, "--actor", "agent:builder", "--idempotency-key", "handoff", "--pr", facts.PR.URL)
		assertJSONFailureCode(t, handoff.stderr, "task.handoff", "comparison-unavailable")
		shown, _ := lifecycleResult(t, f.run("--json", "show", task), "issue.show")
		if !strings.Contains(check.stderr, "origin/"+branch) || !strings.Contains(handoff.stderr, "origin/"+branch) || before != startEventCount(t, f.workspace) {
			t.Fatalf("%s target was accepted or not identified: check=%#v handoff=%#v", scenario, check, handoff)
		}
		if !slices.ContainsFunc(shown["warnings"].([]any), func(item any) bool {
			warning := item.(map[string]any)
			return warning["kind"] == "comparison-unavailable" && warning["ref"] == "origin/"+branch &&
				strings.Contains(warning["next_action"].(string), "origin/"+branch)
		}) {
			t.Fatalf("%s target warning must direct the builder to the epic branch: %v", scenario, shown["warnings"])
		}
	}
	identityGit(t, f.workspace, "update-ref", ref, base)
	identityGit(t, f.workspace, "tag", "-d", ref)
	facts.PR.BaseSHA = head
	before := startEventCount(t, f.workspace)
	stale := runEpicTargetHandoff(t, f, doneRunner(t, facts, nil), "--json", "handoff", "--hold", hold, "--actor", "agent:builder", "--idempotency-key", "handoff", "--pr", facts.PR.URL)
	if stale.err == nil || !strings.Contains(stale.stderr, "PR base differs") || !strings.Contains(stale.stderr, branch) || before != startEventCount(t, f.workspace) {
		t.Fatalf("hand-off accepted stale tracking ref: %#v", stale)
	}
	facts.PR.BaseSHA = base
	lifecycleResult(t, f.run("--json", "check", "--hold", hold, "--actor", "agent:builder", "--idempotency-key", "check"), "check.execute")
	lifecycleResult(t, runEpicTargetHandoff(t, f, doneRunner(t, facts, nil), "--json", "handoff", "--hold", hold, "--actor", "agent:builder", "--idempotency-key", "handoff", "--pr", facts.PR.URL), "task.handoff")
}

// An observation of main really would conflict, but replay/admission must
// never mistake an ordinary return receipt for work on an epic base.
func assertNoOrdinaryConflictReceipt(t *testing.T, f *statusFixture, task, branch string) {
	t.Helper()
	conn, err := reviewwork.OpenProjection(f.workspace)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = conn.Close() }()
	snapshot, err := doneeval.GatherReviews(f.workspace, conn, task, nil)
	if err != nil {
		t.Fatal(err)
	}
	evidence, err := defaultconflict.Inspect(f.workspace, snapshot.Handoff.ID, snapshot.Handoff.Head)
	if err != nil || evidence == nil {
		t.Fatalf("expected main conflict: %v, %v", evidence, err)
	}
	fp, err := fingerprint.Compute(f.workspace, snapshot.Handoff.Base, snapshot.Handoff.Head)
	if err != nil {
		t.Fatal(err)
	}
	record := defaultconflict.Record{Evidence: *evidence, Binding: fp}
	now := f.clock()
	effects, err := journal.DefaultConflictEffects(conn, task, snapshot.Handoff.HoldID, "DFC-abcdef", record, now)
	if err != nil {
		t.Fatal(err)
	}
	event := journal.Event{EventSchema: journal.EventSchemaV2, EventType: "task.default-conflict", CommandName: "next.claim", OccurredAt: now, ActorV2: journal.EventActor{ActorType: "agent", ActorID: "builder", Producer: "fid-standalone", ProvenanceRef: "test"}, Aggregate: journal.Aggregate{ID: "DFC-abcdef", Type: "default-conflict", Sequence: 1}, Effects: effects}
	if err := journal.DryRunProjectEvent(conn, event); err == nil || !strings.Contains(err.Error(), branch) {
		t.Fatalf("ordinary return admitted for epic comparison: %v", err)
	}
}

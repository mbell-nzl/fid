//go:build fid_epic_rehearsal

package main

import (
	"context"
	"encoding/json"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/mbell-nzl/fid/internal/doneeval"
	"github.com/mbell-nzl/fid/internal/github"
	"github.com/mbell-nzl/fid/internal/gittest"
	"github.com/mbell-nzl/fid/internal/journal"
	fidmigrations "github.com/mbell-nzl/fid/migrations"
)

func TestPreApprovalRehearsalClaimRetainsTarget(t *testing.T) {
	t.Parallel()
	for _, kind := range []string{"new", "resume", "rework"} {
		t.Run(kind, func(t *testing.T) {
			t.Parallel()
			f, epic, task := preApprovalFixture(t, "sequential", `[".fid.toml"]`, "")
			configureEpicTargetMerge(t, f)
			approveTestEpic(t, f, epic)
			var ordinaryHold string
			if kind != "new" {
				ordinaryHold = reportStart(t, f, epic, task)
			}
			var ordinaryHandoff string
			if kind == "rework" {
				reportCommit(t, f, "work.go")
				handed, _ := lifecycleResult(t, f.run("--json", "handoff", "--hold", ordinaryHold, "--actor", "agent:builder", "--idempotency-key", "ordinary-handoff", "--pr", "https://github.com/example/practice/pull/63"), "task.handoff")
				ordinaryHandoff = handed["handoff_id"].(string)
				in := reviewInput()
				in["verdict"] = "CHANGES"
				in["findings"] = []any{reviewFinding("major")}
				lifecycleResult(t, recordReviewTask(t, f, in, "changes", "agent:reviewer", task), "review.record")
			}
			ordinary, _ := lifecycleResult(t, f.run("--json", "show", task), "issue.show")
			approved := runPreApproval(f, preApprovalRunner(t, f, "success"), "human:mark", epic, epic+"\n", true, true)
			if approved.err != nil {
				t.Fatalf("pre-approval: %#v", approved)
			}
			run := decodeCanonicalResult(t, approved.stdout)["run"].(map[string]any)
			branch := "epic/" + epic
			claim := []string{"--json", "next", "--claim", "--epic", epic, "--actor", "agent:builder", "--model", "codex/gpt-6.1-sol"}
			claimed, _ := lifecycleResult(t, f.run(claim...), "next.claim")
			hold := claimed["hold"].(map[string]any)["id"].(string)
			if claimed["kind"] != kind || claimed["target"].(map[string]any)["run_id"] != run["id"] || claimed["target"].(map[string]any)["branch"] != branch || (kind == "resume") != (hold == ordinaryHold) {
				t.Fatalf("claim did not offer %s under the run: %v", kind, claimed)
			}
			before := startEventCount(t, f.workspace)
			repeated, _ := lifecycleResult(t, f.run(claim...), "next.claim")
			if repeated["hold"].(map[string]any)["id"] != hold || startEventCount(t, f.workspace) != before {
				t.Fatalf("repeat claim changed the hold or wrote another event: %v", repeated)
			}
			// New work has yet to start. Already-started work can proceed
			// directly to a fix and check. Withdraw before either records
			// a run start, check or hand-off.
			head := reportCommit(t, f, "fix.md")
			lifecycleResult(t, f.run("--json", "epic", "withdraw", epic, "--actor", "human:mark", "--reason", "Stop before check"), "epic.withdraw")
			if rebuilt := f.run("rebuild"); rebuilt.err != nil {
				t.Fatalf("rebuild: %#v", rebuilt)
			}
			if kind == "new" {
				before = startEventCount(t, f.workspace)
				refused := f.run("--json", "start", "--hold", hold, "--actor", "agent:builder", "--idempotency-key", "run-start")
				if refused.err == nil || !strings.Contains(refused.stderr, branch) || !strings.Contains(refused.stderr, "withdrawn") || startEventCount(t, f.workspace) != before {
					t.Fatalf("first start after withdrawal escaped to ordinary work: %#v", refused)
				}
			}
			refused := f.run("--json", "check", "--hold", hold, "--actor", "agent:builder", "--idempotency-key", "run-check")
			if refused.err == nil || !strings.Contains(refused.stderr, branch) || !strings.Contains(refused.stderr, "withdrawn") {
				t.Fatalf("claimed run check escaped to ordinary work: %#v", refused)
			}
			assertJSONFailureCode(t, refused.stderr, "check.execute", "transition-not-permitted")
			failure := decodeCommandJSONStructure(t, refused.stderr).(map[string]any)["error"].(map[string]any)
			if details := failure["details"].(map[string]any); details["from_state"] != ordinary["issue"].(map[string]any)["status"] {
				t.Fatalf("check refusal misstates the task status: %v", failure)
			}
			assertWithdrawnClaimTarget(t, f, task, epic, branch, ordinaryHandoff, hold, head, run, ordinary)
		})
	}
}

func assertWithdrawnClaimTarget(t *testing.T, f *statusFixture, task, epic, branch, handoff, hold, head string, run, ordinary map[string]any) {
	t.Helper()
	before := startEventCount(t, f.workspace)
	shown, _ := lifecycleResult(t, f.run("--json", "show", task), "issue.show")
	if !reflect.DeepEqual(shown["approved_brief"], ordinary["approved_brief"]) || shown["issue"].(map[string]any)["revision"] != ordinary["issue"].(map[string]any)["revision"] || shown["issue"].(map[string]any)["status"] != ordinary["issue"].(map[string]any)["status"] {
		t.Fatalf("claim changed the original approved brief, task status or revision: %v", shown)
	}
	if target, ok := shown["target"].(map[string]any); !ok || target["run_id"] != run["id"] || target["branch"] != branch {
		t.Fatalf("withdrawn claim lost its run target: %v", shown)
	}
	planned, _ := lifecycleResult(t, f.run("--json", "next", "--epic", epic), "next.get")
	entry := planned["queue"].([]any)[0].(map[string]any)
	if planned["task"] != nil || entry["run_state"] != "withdrawn" || entry["target"].(map[string]any)["run_id"] != run["id"] {
		t.Fatalf("withdrawn claim lost its run target: %v", planned)
	}
	pr := doneeval.GitHubFacts{PR: &github.PullRequest{Number: 63, URL: "https://github.com/example/practice/pull/63", HeadSHA: head, BaseRef: "trunk"}}
	for _, refused := range []commandExecutionResult{
		runEpicTargetHandoff(t, f, func(context.Context, []string, []string) github.Result {
			t.Fatal("withdrawn run contacted GitHub")
			return github.Result{}
		}, "--json", "handoff", "--hold", hold, "--actor", "agent:builder", "--idempotency-key", "run-handoff", "--pr", pr.PR.URL),
		f.run("--json", "merge", "record", task, "--handoff", handoff, "--head", head, "--attempt", "ordinary-attempt", "--actor", "agent:merger"),
		runDone(t, f, doneRunner(t, pr, nil), "--json", "done", task, "--actor", "agent:finisher"),
	} {
		if refused.err == nil || !strings.Contains(refused.stderr, branch) {
			t.Fatalf("withdrawn claim escaped to ordinary work: %#v", refused)
		}
	}
	if before != startEventCount(t, f.workspace) {
		t.Fatal("withdrawn claim recorded new work")
	}
	archive := filepath.Join(t.TempDir(), "claim-target.zip")
	lifecycleResult(t, f.run("--json", "export", "create", archive), "export.create")
	imported := gittest.NewWorkspace(t)
	lifecycleResult(t, executeCommandForTest(imported, "--json", "export", "import", archive, "--repository", imported, "--idempotency-key", "import-target"), "export.import")
	shown, _ = lifecycleResult(t, executeCommandForTest(imported, "--json", "show", task), "issue.show")
	if target := shown["target"].(map[string]any); target["run_id"] != run["id"] || target["branch"] != branch {
		t.Fatalf("import lost withdrawn claim target: %v", shown)
	}
	assertClaimBindingReplayRefusesWrongReceipt(t, imported, branch)
}

func assertClaimBindingReplayRefusesWrongReceipt(t *testing.T, root, branch string) {
	t.Helper()
	for _, path := range mustJournalPaths(t, root) {
		lines := splitJournalLines(mustReadCommandFile(t, path))
		for i, line := range lines {
			var event journal.Event
			if err := json.Unmarshal([]byte(line), &event); err != nil {
				t.Fatal(err)
			}
			if event.EventType != "task.run-bound" {
				continue
			}
			effect := event.Effects[0]
			var receipt map[string]any
			if err := json.Unmarshal([]byte(effect.Values["result_json"].(string)), &receipt); err != nil {
				t.Fatal(err)
			}
			fields := receipt["fields"].(map[string]any)
			status := fields["status"]
			fields["status"] = "todo"
			if status == "todo" {
				fields["status"] = "in_progress"
			}
			effect.Values["result_json"] = mergeAdmissionJSON(t, receipt)
			lines[i] = mergeAdmissionJSON(t, event)
			writeBackupTestFile(t, path, strings.Join(lines, "\n")+"\n")
			if _, err := journal.RebuildWorkspace(root, fidmigrations.FS); err == nil || !strings.Contains(err.Error(), "invalid task start result") {
				t.Fatalf("replay accepted claim with wrong status: %v", err)
			}
			fields["status"] = status
			lane := fields["lane"]
			fields["lane"] = nil
			if lane == nil {
				fields["lane"] = "routine"
			}
			effect.Values["result_json"] = mergeAdmissionJSON(t, receipt)
			lines[i] = mergeAdmissionJSON(t, event)
			writeBackupTestFile(t, path, strings.Join(lines, "\n")+"\n")
			if _, err := journal.RebuildWorkspace(root, fidmigrations.FS); err == nil || !strings.Contains(err.Error(), "task start result differs from planned task") {
				t.Fatalf("replay accepted claim with wrong lane: %v", err)
			}
			delete(fields, "lane")
			effect.Values["result_json"] = mergeAdmissionJSON(t, receipt)
			lines[i] = mergeAdmissionJSON(t, event)
			writeBackupTestFile(t, path, strings.Join(lines, "\n")+"\n")
			if _, err := journal.RebuildWorkspace(root, fidmigrations.FS); err == nil || !strings.Contains(err.Error(), "task start result") {
				t.Fatalf("replay accepted claim with missing lane field: %v", err)
			}
			fields["lane"] = lane
			fields["target"].(map[string]any)["branch"] = "epic/FID-000000"
			effect.Values["result_json"] = mergeAdmissionJSON(t, receipt)
			lines[i] = mergeAdmissionJSON(t, event)
			writeBackupTestFile(t, path, strings.Join(lines, "\n")+"\n")
			if _, err := journal.RebuildWorkspace(root, fidmigrations.FS); err == nil || !strings.Contains(err.Error(), branch) {
				t.Fatalf("replay accepted claim with wrong target: %v", err)
			}
			return
		}
	}
	t.Fatal("imported claim binding event missing")
}

func TestPreApprovalRehearsalClaimWithoutLaneRetainsTarget(t *testing.T) {
	t.Parallel()
	f, epic, task := preApprovalFixtureWithTask(t, "sequential", `[".fid.toml"]`, "", "human:mark", "")
	configureEpicTargetMerge(t, f)
	approveTestEpic(t, f, epic)
	ordinary, _ := lifecycleResult(t, f.run("--json", "show", task), "issue.show")
	approved := runPreApproval(f, preApprovalRunner(t, f, "success"), "human:mark", epic, epic+"\n", true, true)
	if approved.err != nil {
		t.Fatalf("pre-approval: %#v", approved)
	}
	run := decodeCanonicalResult(t, approved.stdout)["run"].(map[string]any)
	branch := "epic/" + epic
	claim := []string{"--json", "next", "--claim", "--epic", epic, "--actor", "agent:builder", "--model", "codex/gpt-6.1-sol"}
	claimed, _ := lifecycleResult(t, f.run(claim...), "next.claim")
	hold := claimed["hold"].(map[string]any)["id"].(string)
	target := claimed["target"].(map[string]any)
	if claimed["kind"] != "new" || target["run_id"] != run["id"] || target["branch"] != branch || claimed["task"].(map[string]any)["lane"] != nil {
		t.Fatalf("claim without a planned lane: %v", claimed)
	}
	before := startEventCount(t, f.workspace)
	start := f.run("--json", "start", "--hold", hold, "--actor", "agent:builder", "--idempotency-key", "start")
	assertJSONFailureCode(t, start.stderr, "task.start", "lane-not-set")
	if start.err == nil || startEventCount(t, f.workspace) != before {
		t.Fatalf("start without a planned lane: %#v", start)
	}
	if rebuilt := f.run("rebuild"); rebuilt.err != nil {
		t.Fatalf("rebuild: %#v", rebuilt)
	}
	repeated, _ := lifecycleResult(t, f.run(claim...), "next.claim")
	if repeated["hold"].(map[string]any)["id"] != hold || !reflect.DeepEqual(repeated["target"], target) || startEventCount(t, f.workspace) != before {
		t.Fatalf("claim retry lost its target or wrote another event: %v", repeated)
	}
	head := reportCommit(t, f, "notes.md")
	lifecycleResult(t, f.run("--json", "epic", "withdraw", epic, "--actor", "human:mark", "--reason", "Stop before planning lane"), "epic.withdraw")
	if rebuilt := f.run("rebuild"); rebuilt.err != nil {
		t.Fatalf("rebuild after withdrawal: %#v", rebuilt)
	}
	before = startEventCount(t, f.workspace)
	refused := f.run("--json", "check", "--hold", hold, "--actor", "agent:builder", "--idempotency-key", "run-check")
	if refused.err == nil || !strings.Contains(refused.stderr, branch) || !strings.Contains(refused.stderr, "withdrawn") || startEventCount(t, f.workspace) != before {
		t.Fatalf("claim without a lane escaped to the ordinary check route: %#v", refused)
	}
	assertWithdrawnClaimTarget(t, f, task, epic, branch, "", hold, head, run, ordinary)
}

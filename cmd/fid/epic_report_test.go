package main

import (
	"bytes"
	"os"
	"path/filepath"
	"reflect"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/mbell-nzl/fid/internal/cli"
	"github.com/mbell-nzl/fid/internal/config"
	"github.com/mbell-nzl/fid/internal/display"
	"github.com/mbell-nzl/fid/internal/gittest"
)

// The report journey uses a private repository and locally installed tracking
// refs. The origin has no server behind it; the report must work offline.
func epicReportFixture(t *testing.T) (*statusFixture, string) {
	t.Helper()
	root := gittest.NewWorkspace(t)
	// Workspace snapshots must not race Git maintenance after a commit.
	identityGit(t, root, "config", "--local", "maintenance.auto", "false")
	identityGit(t, root, "config", "--local", "gc.auto", "0")
	runInitCommand(t, root, "init")
	appendPolicy(t, root, `
[checks.unit]
run = ['true']
timeout = '1m'
defined_by = ['checks/**']
[lanes.routine]
checks = ['unit']
[lanes.standard]
checks = ['unit']
[lanes.assured]
checks = ['unit']
paths = ['AGENTS.md']
[review]
test_adequacy = []
`)
	base := policyCommit(t, root)
	identityGit(t, root, "remote", "add", "origin", filepath.Join(t.TempDir(), "absent.git"))
	identityGit(t, root, "update-ref", "refs/remotes/origin/trunk", base)
	identityGit(t, root, "symbolic-ref", "refs/remotes/origin/HEAD", "refs/remotes/origin/trunk")
	f := &statusFixture{t: t, workspace: root, home: t.TempDir(), configHome: t.TempDir(), clock: time.Now}
	created, _ := lifecycleResult(t, f.run("--json", "issue", "create", "--kind", "epic", "--title", "Receipts for a change", "--scheduling", "prioritised", "--actor", "human:mark", "--idempotency-key", "epic"), "issue.create")
	return f, created["issue"].(map[string]any)["id"].(string)
}

func epicReportTask(t *testing.T, f *statusFixture, epic, title string) string {
	t.Helper()
	created, _ := lifecycleResult(t, f.run("--json", "issue", "create", "--kind", "task", "--epic", epic, "--title", title, "--lane", "assured", "--actor", "human:mark", "--idempotency-key", title), "issue.create")
	return created["issue"].(map[string]any)["id"].(string)
}

func TestEpicReportMissingEvidence(t *testing.T) {
	t.Parallel()
	f, epic := epicReportFixture(t)
	task := epicReportTask(t, f, epic, "Unbuilt work")
	subtask, _ := lifecycleResult(t, f.run("--json", "issue", "create", "--kind", "subtask", "--parent", task, "--title", "Subtask sentinel", "--actor", "human:mark", "--idempotency-key", "subtask"), "issue.create")
	lifecycleResult(t, f.run("--json", "epic", "validation", "add", epic, "--claim", "Read the final result", "--verifier", "review:code", "--actor", "human:mark", "--idempotency-key", "validation"), "epic.validation.add")

	// A different task's checkout cannot establish the unbuilt task's paths.
	writeBackupTestFile(t, filepath.Join(f.workspace, "AGENTS.md"), "Unrelated work\n")
	runGitForTest(t, f.workspace, "add", "AGENTS.md")
	runGitForTest(t, f.workspace, "commit", "-qm", "Unrelated work")
	before := snapshotWorkspace(t, f.workspace)
	readEpicReport(t, f, epic, "unbuilt")
	got := f.run("epic", "report", epic)
	if got.err != nil || got.stderr != "" {
		t.Fatalf("report = %#v", got)
	}
	assertEpicReportText(t, f, got.stdout)
	for _, want := range []string{
		"RULES CHANGED", task + " · changed paths missing",
		"WAIVERS", "waivers: none recorded",
		"OPEN FINDINGS", "findings not known",
		"CHECKS BY COMMIT", "check evidence missing",
		"CI BY COMMIT", "CI evidence missing",
		"REVIEWS", "review evidence missing", "builder model not known",
		"CONFLICTS", "conflicts not known",
		"QUESTIONS", "question history not known",
		"PLAN CHANGES", "plan changes not known", "epic approval missing",
		"VALIDATIONS", "V1 · missing", "Read the final result",
	} {
		if !strings.Contains(got.stdout, want) {
			t.Errorf("report missing %q:\n%s", want, got.stdout)
		}
	}
	if strings.Contains(got.stdout, "AGENTS.md") || strings.Contains(got.stdout, "safe") || strings.Contains(got.stdout, "all clear") || strings.Contains(got.stdout, subtask["issue"].(map[string]any)["id"].(string)) {
		t.Fatalf("unattributed change or verdict in report:\n%s", got.stdout)
	}
	after := snapshotWorkspace(t, f.workspace)
	for path, entry := range before {
		if !reflect.DeepEqual(entry, after[path]) {
			t.Errorf("report changed or removed %s", path)
		}
	}
	for path := range after {
		if _, existed := before[path]; !existed {
			t.Errorf("report created %s", path)
		}
	}
}

func TestEpicReportWithoutInstalledProjection(t *testing.T) {
	t.Parallel()
	f, epic := epicReportFixture(t)
	task := epicReportTask(t, f, epic, "Work in journal")
	if err := os.Remove(filepath.Join(config.LedgerDir(f.workspace), config.DatabaseFileName)); err != nil {
		t.Fatal(err)
	}
	before := snapshotWorkspace(t, f.workspace)
	readEpicReport(t, f, epic, "private-replay")
	got := f.run("epic", "report", epic)
	if got.err != nil || !strings.Contains(got.stdout, task) || !strings.Contains(got.stdout, "Work in journal") {
		t.Fatalf("report without projection = %#v", got)
	}
	if !reflect.DeepEqual(before, snapshotWorkspace(t, f.workspace)) {
		t.Fatal("report wrote to the repository while reading the journal")
	}
}

func TestEpicReportRefusesInvalidEpic(t *testing.T) {
	t.Parallel()
	f, epic := epicReportFixture(t)
	task := epicReportTask(t, f, epic, "A task cannot be reported as an epic")
	before := snapshotWorkspace(t, f.workspace)
	for _, tc := range []struct {
		id      string
		code    string
		message string
		exit    int
	}{
		{"FID-missing", "issue-not-found", "issue was not found", 3},
		{task, "invalid-argument", "report requires an epic", 2},
	} {
		result := f.run("--json", "epic", "report", tc.id)
		if cli.ExitCode(result.err) != tc.exit || result.stdout != "" {
			t.Fatalf("report %s = %#v, want refusal with exit %d", tc.id, result, tc.exit)
		}
		assertJSONFailureCode(t, result.stderr, "epic.report", tc.code)
		if !strings.Contains(result.stderr, tc.message) {
			t.Fatalf("report %s refusal missing %q: %s", tc.id, tc.message, result.stderr)
		}
	}
	if !reflect.DeepEqual(before, snapshotWorkspace(t, f.workspace)) {
		t.Fatal("refused report changed workspace")
	}
}

func readEpicReport(t *testing.T, f *statusFixture, epic, stage string) map[string]any {
	t.Helper()
	result, event := lifecycleResult(t, f.run("--json", "epic", "report", epic), "epic.report")
	if event != nil || result["epic_id"] != epic {
		t.Fatalf("report identity or event: %v, %v", result, event)
	}
	sections := result["sections"].([]any)
	if len(sections) != 10 || sections[0].(map[string]any)["heading"] != "RULES CHANGED" {
		t.Fatalf("rules must come first: %v", sections)
	}
	assertEpicReportFacts(t, f, result, stage)
	return result
}

func reportFact(t *testing.T, report map[string]any, section, task string, parts ...string) string {
	t.Helper()
	for _, raw := range report["sections"].([]any) {
		s := raw.(map[string]any)
		if s["heading"] != section {
			continue
		}
		for _, raw := range s["facts"].([]any) {
			row := raw.(map[string]any)
			if task != "" && row["task_id"] != task {
				continue
			}
			text := row["text"].(string)
			match := true
			for _, part := range parts {
				match = match && strings.Contains(text, part)
			}
			if match {
				return text
			}
		}
		t.Fatalf("%s missing fact for %s containing %v: %v", section, task, parts, s)
	}
	t.Fatalf("section %s missing", section)
	return ""
}

func claimReportTask(t *testing.T, f *statusFixture, epic, task string) string {
	t.Helper()
	claimed, _ := lifecycleResult(t, f.run("--json", "next", "--claim", "--epic", epic, "--actor", "agent:builder", "--model", "codex/gpt-6.1-sol"), "next.claim")
	if claimed["task"] == nil || claimed["task"].(map[string]any)["id"] != task {
		t.Fatalf("claim = %v, want %s", claimed, task)
	}
	return claimed["hold"].(map[string]any)["id"].(string)
}

func reportStart(t *testing.T, f *statusFixture, epic, task string) string {
	t.Helper()
	hold := claimReportTask(t, f, epic, task)
	lifecycleResult(t, f.run("--json", "start", "--hold", hold, "--actor", "agent:builder", "--idempotency-key", "start"), "task.start")
	return hold
}

func reportCommit(t *testing.T, f *statusFixture, paths ...string) string {
	t.Helper()
	for _, path := range paths {
		writeBackupTestFile(t, filepath.Join(f.workspace, path), "Task work\n")
	}
	runGitForTest(t, f.workspace, append([]string{"add", "--"}, paths...)...)
	runGitForTest(t, f.workspace, "commit", "-qm", "Task work")
	return strings.TrimSpace(identityGit(t, f.workspace, "rev-parse", "HEAD"))
}

func reportCheckAndHandoff(t *testing.T, f *statusFixture, task, hold string) string {
	t.Helper()
	checked, _ := lifecycleResult(t, f.run("--json", "check", "--hold", hold, "--actor", "agent:builder", "--idempotency-key", "check"), "check.execute")
	reviewHandoffTask(t, f, "handoff", task)
	return checked["checks"].([]any)[0].(map[string]any)["id"].(string)
}

func TestEpicReportCheckPolicy(t *testing.T) {
	t.Parallel()
	f, epic := epicReportFixture(t)
	task := epicReportTask(t, f, epic, "Define a new check")
	approveTestEpic(t, f, epic)
	hold := reportStart(t, f, epic, task)
	appendPolicy(t, f.workspace, `
[checks.smoke]
run = ['true']
timeout = '1m'
`)
	policyCommit(t, f.workspace)
	reportCheckAndHandoff(t, f, task, hold)
	report := readEpicReport(t, f, epic, "check-policy")
	reportFact(t, report, "RULES CHANGED", task, `".fid.toml" · Assured · check policy`)
}

func TestEpicReportRulePath(t *testing.T) {
	t.Parallel()
	f, epic := epicReportFixture(t)
	task := epicReportTask(t, f, epic, "Change a check with spaces in its path")
	const recipe = "docs/recipes/verify production release configuration.md"
	lifecycleResult(t, f.run("--json", "epic", "validation", "add", epic, "--claim", "Read the result", "--verifier", "human", "--recipe", recipe, "--actor", "human:mark", "--idempotency-key", "validation"), "epic.validation.add")
	approveTestEpic(t, f, epic)
	hold := reportStart(t, f, epic, task)
	const path = "checks/verify production release configuration results.sh"
	const quotedPath = `checks/verify "production" release configuration.sh`
	const unsupportedPath = "checks/verify\xff.sh"
	reportCommit(t, f, path, quotedPath, unsupportedPath)
	reportCheckAndHandoff(t, f, task, hold)
	input := reviewInput()
	finding := reviewFinding("minor")
	finding["location"] = map[string]any{"file": path, "line": 1}
	input["findings"] = []any{finding}
	lifecycleResult(t, recordReviewTask(t, f, input, "review", "human:courier", task), "review.record")
	report := readEpicReport(t, f, epic, "paths")
	for _, name := range []string{path, quotedPath} {
		reportFact(t, report, "RULES CHANGED", task, strconv.Quote(name)+" · Assured · check definition: unit")
	}
	reportFact(t, report, "RULES CHANGED", task, strconv.Quote(unsupportedPath)+" · Assured · check definition not known (unsupported path)")
	got := f.run("epic", "report", epic)
	if got.err != nil || !strings.Contains(got.stdout, "\n    "+strconv.Quote(path)) || !strings.Contains(got.stdout, strconv.Quote(quotedPath)) {
		t.Fatalf("text report split or lost the check path: %#v", got)
	}
	if !strings.Contains(got.stdout, path+":1") || strings.Count(got.stdout, recipe) != 2 {
		t.Fatalf("text report split or lost a finding location or recipe: %s", got.stdout)
	}
	assertEpicReportText(t, f, got.stdout)
}

func TestEpicReportRecordedEvidence(t *testing.T) {
	t.Parallel()
	f, epic := epicReportFixture(t)
	task := epicReportTask(t, f, epic, "Recorded work")
	lifecycleResult(t, f.run("--json", "epic", "validation", "add", epic, "--claim", "Review the result", "--verifier", "review:code", "--actor", "human:mark", "--idempotency-key", "validation"), "epic.validation.add")
	approveTestEpic(t, f, epic)
	hold := reportStart(t, f, epic, task)
	parked, _ := lifecycleResult(t, f.run("--json", "park", "--hold", hold, "--actor", "agent:builder", "--waiting", "Which rule applies?", "--idempotency-key", "question"), "hold.park")
	pending := readEpicReport(t, f, epic, "question-pending")
	reportFact(t, pending, "QUESTIONS", task, parked["question_id"].(string), "Which rule applies?")
	reportFact(t, pending, "QUESTIONS", task, parked["question_id"].(string), "answer missing")
	answered, _ := lifecycleResult(t, f.run("--json", "answer", task, "Keep the old rule.", "--actor", "human:mark", "--idempotency-key", "answer"), "task.answer")
	if raw := mustJSON(t, readEpicReport(t, f, epic, "question-answered")); strings.Contains(raw, "answer missing") {
		t.Fatalf("answered question still has a missing answer: %s", raw)
	}
	hold = claimReportTask(t, f, epic, task)
	head := reportCommit(t, f, "AGENTS.md", "checks/unit.sh", "ordinary.txt")
	check := reportCheckAndHandoff(t, f, task, hold)
	waived := waiveSuccess(t, waiveForTest(f, task, task+"\n", true, "--lane", "standard"))["decision"].(map[string]any)

	in := reviewInput()
	in["reviewer"].(map[string]any)["model"] = "codex/gpt-6.1-sol"
	open, closed := reviewFinding("minor"), reviewFinding("nit")
	closed["summary"] = "Closed finding sentinel"
	in["findings"] = []any{open, closed}
	review, _ := lifecycleResult(t, recordReviewTask(t, f, in, "primary", "human:courier", task), "review.record")
	round := review["round"].(map[string]any)
	findings := round["findings"].([]any)
	openID, closedID := findings[0].(map[string]any)["id"].(string), findings[1].(map[string]any)["id"].(string)
	lifecycleResult(t, closeFinding(f, closedID, "human:mark", "Handled", "close-finding"), "finding.close")

	// The judge is sealed until a person makes an explicit call.
	judge := judgeInput("HOLD")
	delete(judge, "lane_raise")
	lifecycleResult(t, recordReviewTask(t, f, judge, "judge", "agent:sol-judge", task), "review.record")
	before := snapshotWorkspace(t, f.workspace)
	hidden := readEpicReport(t, f, epic, "judge-sealed")
	reportFact(t, hidden, "REVIEWS", task, "judge", "sealed")
	if raw := mustJSON(t, hidden); strings.Contains(raw, "HOLD") || strings.Contains(raw, "sentinel") {
		t.Fatalf("sealed judge or closed finding leaked: %s", raw)
	}
	if !reflect.DeepEqual(before, snapshotWorkspace(t, f.workspace)) {
		t.Fatal("JSON report changed workspace")
	}

	// The real recording path accepts stub GitHub results in this fixture.
	_, remote := doneRemoteFixture(t, f, task)
	lifecycleResult(t, f.runWithEpicTerminals("--json", "epic", "validation", "pass", epic, "V1", "--actor", "human:mark", "--reason", "Read the result", "--idempotency-key", "validate"), "epic.validation.pass")
	base := strings.TrimSpace(identityGit(t, f.workspace, "rev-parse", "origin/trunk"))
	// The report is independent of the calling worktree and dirty policy.
	original := f.workspace
	other := gittest.AddWorktree(t, original)
	writeBackupTestFile(t, filepath.Join(other, ".fid.toml"), "not valid policy\n")
	f.workspace = other
	result := readEpicReport(t, f, epic, "merge-observed")
	reportFact(t, result, "REVIEWS", task, "judge · sealed · current for recorded hand-off")
	reportFact(t, result, "RULES CHANGED", task, "AGENTS.md", "Assured")
	reportFact(t, result, "RULES CHANGED", task, "checks/unit.sh", "check definition: unit")
	reportFact(t, result, "RULES CHANGED", task, head, "Recorded work")
	reportFact(t, result, "WAIVERS", task, waived["decision_id"].(string), "current", "human:mark", "standard", head, "Reviewed risk")
	reportFact(t, result, "OPEN FINDINGS", task, openID, "minor", "Retry conflicts lack coverage")
	reportFact(t, result, "CHECKS BY COMMIT", task, check, head, "unit", "passed")
	reportFact(t, result, "CI BY COMMIT", task, remote.PR.MergeCommit, "run 101 attempt 1", "success")
	reportFact(t, result, "REVIEWS", task, round["id"].(string), "primary", "codex/gpt-6.1-sol", "same model family as builder")
	reportFact(t, result, "QUESTIONS", task, parked["question_id"].(string), "Which rule applies?", "agent:builder")
	reportFact(t, result, "QUESTIONS", task, answered["decision_id"].(string), "Keep the old rule.", "recorded answerer human:mark", "actual answerer not known")
	reportFact(t, result, "PLAN CHANGES", "", "plan changes not known")
	reportFact(t, result, "VALIDATIONS", "", "V1", "current", "passed at "+base, "human:mark")
	if raw := mustJSON(t, result); strings.Contains(raw, "ordinary.txt") || strings.Contains(raw, closedID) || strings.Contains(raw, "Closed finding sentinel") {
		t.Fatalf("report included ordinary paths or a closed finding: %s", raw)
	}
	// Replay all the same durable evidence privately without reinstalling
	// the deleted projection. The facts must survive replay unchanged.
	if err := os.Remove(filepath.Join(config.LedgerDir(original), config.DatabaseFileName)); err != nil {
		t.Fatal(err)
	}
	before = snapshotWorkspace(t, original)
	replayed := readEpicReport(t, f, epic, "merge-observed")
	if !reflect.DeepEqual(result, replayed) || !reflect.DeepEqual(before, snapshotWorkspace(t, original)) {
		t.Fatalf("private replay changed facts or installed files: %v", replayed)
	}
	f.workspace = original
	lifecycleResult(t, f.run("--json", "hold", task, "--actor", "human:mark", "--reason", "Inspect the merged change", "--idempotency-key", "person-call"), "task.hold")
	revealed := readEpicReport(t, f, epic, "person-call")
	reportFact(t, revealed, "REVIEWS", task, "judge · HOLD", head, "current for recorded hand-off")
}

func TestEpicReportSameFamily(t *testing.T) {
	t.Parallel()
	f, epic := epicReportFixture(t)
	task := epicReportTask(t, f, epic, "Review by a different model in the builder's family")
	approveTestEpic(t, f, epic)
	hold := reportStart(t, f, epic, task)
	reportCommit(t, f, "AGENTS.md")
	reportCheckAndHandoff(t, f, task, hold)
	input := reviewInput()
	input["reviewer"].(map[string]any)["model"] = "codex/gpt-6.3-astra"
	result, _ := lifecycleResult(t, recordReviewTask(t, f, input, "primary", "human:courier", task), "review.record")
	roundID := result["round"].(map[string]any)["id"].(string)
	report := readEpicReport(t, f, epic, "same-family")
	fact := reportFact(t, report, "REVIEWS", task, roundID, "codex/gpt-6.3-astra", "same model family as builder (codex/gpt-6.1-sol)")
	if strings.Contains(fact, "different from recorded builder model families") {
		t.Fatalf("same-family review mislabeled: %s", fact)
	}
}

func TestEpicReportPendingAndChangedJournal(t *testing.T) {
	t.Parallel()
	for _, edited := range []bool{false, true} {
		t.Run(map[bool]string{false: "pending", true: "edited"}[edited], func(t *testing.T) {
			t.Parallel()
			f, epic := epicReportFixture(t)
			dbPath := filepath.Join(config.LedgerDir(f.workspace), config.DatabaseFileName)
			old := mustReadCommandFile(t, dbPath)
			task := epicReportTask(t, f, epic, "Old task title")
			title := "Old task title"
			if edited {
				for _, path := range mustJournalPaths(t, f.workspace) {
					raw := mustReadCommandFile(t, path)
					if bytes.Contains(raw, []byte(title)) {
						if err := os.WriteFile(path, bytes.ReplaceAll(raw, []byte(title), []byte("New task title")), 0o600); err != nil {
							t.Fatal(err)
						}
					}
				}
				title = "New task title"
			} else if err := os.WriteFile(dbPath, old, 0o600); err != nil {
				t.Fatal(err)
			}
			before := snapshotWorkspace(t, f.workspace)
			readEpicReport(t, f, epic, "canonical-journal")
			got := f.run("--json", "epic", "report", epic)
			if got.err != nil || !strings.Contains(got.stdout, task) || !strings.Contains(got.stdout, title) {
				t.Fatalf("report of canonical journal = %#v", got)
			}
			if edited && (!strings.Contains(got.stdout, "applied journal file") || !strings.Contains(got.stdout, "private projection")) {
				t.Fatalf("edited history warning = %s", got.stdout)
			}
			if !reflect.DeepEqual(before, snapshotWorkspace(t, f.workspace)) {
				t.Fatal("report installed or refreshed a projection")
			}
		})
	}
}

func TestEpicReportConflictsAndBoundaries(t *testing.T) {
	t.Parallel()
	f, epic := epicReportFixture(t)
	task := epicReportTask(t, f, epic, "Conflict work")
	lifecycleResult(t, f.run("--json", "epic", "validation", "add", epic, "--claim", "Old claim", "--verifier", "review:code", "--actor", "human:mark", "--idempotency-key", "validation"), "epic.validation.add")
	approveTestEpic(t, f, epic)
	hold := reportStart(t, f, epic, task)
	const rawPath = "notes\xff.md"
	const longPath = "x verify production release configuration results.md"
	head := reportCommit(t, f, "notes.md", ".github/workflows/ci.yml", rawPath, longPath)
	reportCheckAndHandoff(t, f, task, hold)
	review, _ := lifecycleResult(t, recordReviewTask(t, f, reviewInput(), "primary", "human:courier", task), "review.record")
	report := readEpicReport(t, f, epic, "primary-only")
	roundID := review["round"].(map[string]any)["id"].(string)
	modelFact := reportFact(t, report, "REVIEWS", task, roundID, "claude/opus-5.5", "different from recorded builder model families")
	if strings.Contains(modelFact, "same model family as builder") {
		t.Fatalf("other-family review mislabeled: %s", modelFact)
	}
	reportFact(t, report, "RULES CHANGED", task, ".github/workflows/ci.yml", "CI definition")
	reportFact(t, report, "REVIEWS", task, "separate review evidence missing", head)
	reportFact(t, report, "CI BY COMMIT", task, "PR-head CI evidence missing", head)

	in := reviewInput()
	in["stream"] = "separate"
	in["reviewer"].(map[string]any)["session_id"] = "separate-session"
	lifecycleResult(t, recordReviewTask(t, f, in, "separate", "human:courier", task), "review.record")
	judge := judgeInput("MERGE")
	delete(judge, "lane_raise")
	lifecycleResult(t, recordReviewTask(t, f, judge, "judge-before-conflict", "agent:sol-judge", task), "review.record")
	approveSuccess(t, approveForTest(f, task, task+"\n", true))
	other := gittest.AddWorktree(t, f.workspace)
	identityGit(t, other, "checkout", "--detach", "origin/trunk")
	for _, path := range []string{"notes.md", longPath} {
		writeBackupTestFile(t, filepath.Join(other, path), "default branch change\n")
	}
	runGitForTest(t, other, "add", "--", "notes.md", longPath)
	runGitForTest(t, other, "commit", "-qm", "Move default")
	defaultCommit := strings.TrimSpace(identityGit(t, other, "rev-parse", "HEAD"))
	identityGit(t, other, "update-ref", "refs/remotes/origin/trunk", defaultCommit)
	// Claiming a reviewed Assured conflict now requires an open draft PR
	// on the local task branch. Keep the report journey offline.
	identityGit(t, f.workspace, "switch", "-c", "task")
	origin := strings.TrimSpace(identityGit(t, f.workspace, "remote", "get-url", "origin"))
	stubOpenUpdatePR(t, f, task)
	claimed, _ := lifecycleResult(t, f.run("--json", "next", "--claim", "--actor", "agent:builder", "--model", "codex/gpt-6.1-sol", "--epic", epic), "next.claim")
	identityGit(t, f.workspace, "remote", "set-url", "origin", origin)
	f.nextRunner = nil
	if claimed["kind"] != "rework" {
		t.Fatalf("expected a recorded conflict: %v", claimed)
	}
	lifecycleResult(t, f.run("--json", "epic", "validation", "update", epic, "V1", "--claim", "New claim", "--verifier", "review:code", "--actor", "human:mark", "--idempotency-key", "edit-plan"), "epic.validation.update")

	// A task outside the epic must not enter any of its sections.
	outside, _ := lifecycleResult(t, f.run("--json", "issue", "create", "--kind", "task", "--title", "Outside sentinel", "--lane", "assured", "--actor", "human:mark", "--idempotency-key", "outside"), "issue.create")
	outsideID := outside["issue"].(map[string]any)["id"].(string)
	report = readEpicReport(t, f, epic, "conflict")
	reportFact(t, report, "CONFLICTS", task, "default-conflict", "notes.md", head, defaultCommit, "origin/trunk")
	reportFact(t, report, "CONFLICTS", task, strconv.Quote(longPath))
	text := f.run("epic", "report", epic)
	if text.err != nil || !strings.Contains(text.stdout, strconv.Quote(longPath)) {
		t.Fatalf("text report lost or split conflict paths: %#v", text)
	}
	assertEpicReportText(t, f, text.stdout)
	reportFact(t, report, "RULES CHANGED", task, "updated hand-off missing")
	reportFact(t, report, "PLAN CHANGES", "", "V1", "changed since approval", "New claim")
	reportFact(t, report, "PLAN CHANGES", "", "validation list stale")
	reportFact(t, report, "VALIDATIONS", "", "V1", "missing", "New claim")
	// A judge on the previous hand-off cannot establish evidence for the
	// conflict resolution. Its revealed call remains a historical fact.
	runGitForTest(t, f.workspace, "merge", "-s", "ours", "--no-edit", "origin/trunk")
	newHead := strings.TrimSpace(identityGit(t, f.workspace, "rev-parse", "HEAD"))
	hold = claimed["hold"].(map[string]any)["id"].(string)
	lifecycleResult(t, f.run("--json", "check", "--hold", hold, "--actor", "agent:builder", "--idempotency-key", "check-resolution"), "check.execute")
	reviewHandoffTask(t, f, "resolved-handoff", task)
	report = readEpicReport(t, f, epic, "resolved")
	reportFact(t, report, "REVIEWS", task, "judge", "MERGE", head, "stale")
	reportFact(t, report, "REVIEWS", task, "judge evidence missing", newHead)
	if raw := mustJSON(t, report); strings.Contains(raw, outsideID) || strings.Contains(raw, "Outside sentinel") {
		t.Fatalf("foreign task in report: %s", raw)
	}
	for _, wrong := range []string{task, "FID-absent"} {
		got := f.run("--json", "epic", "report", wrong)
		if got.err == nil || got.stdout != "" {
			t.Fatalf("non-epic report: %#v", got)
		}
	}
	// With an old hand-off and no local comparison, a judge from a different
	// hand-off is historical evidence whose currency cannot be established.
	startSQL(t, f, `UPDATE handoffs SET record_json=json_remove(record_json,'$.judge_binding')`)
	removeReportCommit(t, f, newHead)
	report = readEpicReport(t, f, epic, "unknown-judge-currency")
	reportFact(t, report, "REVIEWS", task, "judge", "MERGE", head, "currency not known")
	reportFact(t, report, "REVIEWS", task, "judge evidence missing", newHead)
	// Exercise the reader's raw-byte conflict format in an isolated historical
	// projection, independently of current conflict-return admission.
	paths := mustJSON(t, []string{"notes.md", longPath, strings.ToValidUTF8(rawPath, "\ufffd")})
	pathBytes := mustJSON(t, [][]byte{[]byte("notes.md"), []byte(longPath), []byte(rawPath)})
	startSQL(t, f, `UPDATE default_conflicts SET record_json=json_set(record_json,'$.conflicting_paths',json('`+paths+`'),'$.conflicting_path_bytes',json('`+pathBytes+`'))`)
	report = readEpicReport(t, f, epic, "historical-conflict-bytes")
	reportFact(t, report, "CONFLICTS", task, strconv.Quote(rawPath), strconv.Quote(longPath))
}

func TestEpicReportTextEscapesAndNeverPages(t *testing.T) {
	t.Parallel()
	f, epic := epicReportFixture(t)
	lifecycleResult(t, f.run("--json", "epic", "validation", "add", epic, "--claim", "Read the claim"+statusControls, "--verifier", "review:code", "--actor", "human:mark", "--idempotency-key", "controls"), "epic.validation.add")
	f.screen = &display.Screen{Width: 80, Height: 2}
	// A pager would consume the text and discard it. The report must emit
	// the facts directly even when a screen is short.
	f.environ = []string{"PAGER=/bin/false"}
	before := snapshotWorkspace(t, f.workspace)
	readEpicReport(t, f, epic, "controls")
	got := executeReportFromProject(t, f, epic)
	if got.err != nil || got.stderr != "" || !strings.Contains(got.stdout, statusEscaped) || strings.Contains(got.stdout, statusControls) {
		t.Fatalf("unsafe or missing report text: %#v", got)
	}
	assertEpicReportText(t, f, got.stdout)
	if !reflect.DeepEqual(before, snapshotWorkspace(t, f.workspace)) {
		t.Fatal("text report changed workspace")
	}
}

func executeReportFromProject(t *testing.T, f *statusFixture, epic string) commandExecutionResult {
	t.Helper()
	root := f.workspace
	f.workspace = gittest.NewWorkspace(t)
	defer func() { f.workspace = root }()
	return f.run("--project", root, "epic", "report", epic)
}

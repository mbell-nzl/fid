//go:build fid_epic_rehearsal

package main

import (
	"fmt"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/mbell-nzl/fid/internal/doneeval"
	"github.com/mbell-nzl/fid/internal/epicrecord"
	"github.com/mbell-nzl/fid/internal/epicreview"
	"github.com/mbell-nzl/fid/internal/github"
	"github.com/mbell-nzl/fid/internal/gittest"
	"github.com/mbell-nzl/fid/internal/journal"
	"github.com/mbell-nzl/fid/internal/reviewrecord"
	"github.com/mbell-nzl/fid/internal/reviewwork"
)

type landingSessionCase struct {
	name, task, actor, session, want string
}

// Exercise every way a task can identify a builder or reviewer, in every
// whole-epic review stream. Give each recorded source a distinct session so
// another receipt cannot accidentally satisfy the refusal.
func TestPreApprovalRehearsalLandingReviewIndependence(t *testing.T) {
	t.Parallel()
	f, epic, first := preApprovalFixtureWithTask(t, "sequential", `[".fid.toml"]`, "", "human:mark", "assured")
	appendPolicy(t, f.workspace, "\n[checks.first]\nrun = ['/bin/true']\ntimeout = '1m'\n[checks.second]\nrun = ['/bin/true']\ntimeout = '1m'\n")
	configureEpicTargetMerge(t, f)
	second, _ := lifecycleResult(t, f.run("--json", "issue", "create", "--kind", "task", "--epic", epic, "--sequence", "2", "--title", "Second work", "--lane", "assured", "--actor", "human:mark", "--idempotency-key", "creation-only-start"), "issue.create")
	secondID := second["issue"].(map[string]any)["id"].(string)
	lifecycleResult(t, f.run("--json", "issue", "update", secondID, "--title", "Later work", "--actor", "human:mark", "--idempotency-key", "rename-only-handoff"), "issue.update")
	lifecycleResult(t, f.run("--json", "issue", "update", secondID, "--title", "Second task", "--actor", "human:mark", "--idempotency-key", "update-only-update-handoff"), "issue.update")
	approved := runPreApproval(f, preApprovalRunner(t, f, "success"), "human:mark", epic, epic+"\n", true, true)
	if approved.err != nil {
		t.Fatalf("pre-approval: %#v", approved)
	}
	run := decodeCanonicalResult(t, approved.stdout)["run"].(map[string]any)
	runID := run["id"].(string)
	head := run["base"].(map[string]any)["commit"].(string)
	tree := strings.TrimSpace(identityGit(t, f.workspace, "rev-parse", head+"^{tree}"))
	b := epicrecord.LandingBinding{EpicID: epic, RunID: runID, ApprovalID: runID, Head: head, Base: head, Tree: tree}

	firstHold := claimReportTask(t, f, epic, first)
	cases := landingTaskSessions(t, f, epic, first, firstHold, "agent:builder", "first", b.Head, 63)
	linked := *f
	linked.workspace = gittest.AddWorktree(t, f.workspace)
	identityGit(t, linked.workspace, "checkout", "--detach", b.Head)
	// Take over the later task for this rehearsal while the first awaits
	// merge. Both tasks have genuine independent ledger histories.
	taken, _ := lifecycleResult(t, linked.run("--json", "takeover", secondID, "--actor", "human:second-builder", "--model", "codex/gpt-6.1-sol", "--reason", "Prepare later task for the independence rehearsal"), "task.takeover")
	cases = append(cases, landingTaskSessions(t, &linked, epic, secondID, taken["hold_id"].(string), "human:second-builder", "second", b.Head, 64)...)

	other, otherTask, otherHold := landingReviewUnrelatedBuilder(t, f)
	// Use an unrelated task to verify that exclusion is scoped to the epic.
	unrelated := landingTaskSessions(t, other, "", otherTask, otherHold, "agent:outside-builder", "outside", b.Head, 65)
	unrelated = append(unrelated,
		landingSessionCase{name: "issue creation key", actor: "agent:alias", session: "creation-only"},
		landingSessionCase{name: "issue rename key", actor: "agent:alias", session: "rename-only"},
		landingSessionCase{name: "issue update key", actor: "agent:alias", session: "update-only"},
		landingSessionCase{name: "check key case", actor: "agent:alias", session: "FIRST-empty-loop-capture-retry"},
		landingSessionCase{name: "check key underscore", actor: "agent:alias", session: "first_empty-loop-capture-retry"},
	)

	before := startEventCount(t, f.workspace)
	for _, stream := range []string{epicreview.Primary, epicreview.Separate, epicreview.Judge} {
		for _, tc := range cases {
			in := landingReviewInput(stream, tc.actor, tc.session)
			err := dryRunLandingSession(t, f, b, in)
			if err == nil || !strings.Contains(err.Error(), tc.want+" "+tc.task) || startEventCount(t, f.workspace) != before {
				t.Fatalf("%s/%s (%s, session %s): expected %q without a journal write, got %v", stream, tc.name, tc.task, tc.session, tc.want+" "+tc.task, err)
			}
		}
		assertFreshLandingSessions(t, f, b, stream, unrelated)
		assertFreshLandingSessions(t, f, b, stream, []landingSessionCase{{name: "fresh reviewer", actor: "agent:reviewer", session: "fresh-" + stream}})
	}
	// The detailed session histories above are still unmerged. The exact
	// review boundary must refuse even independent sessions until they finish.
	// Exercise successful independent admission on a separate finished epic.
	_, o, finished := finishedReviewFixture(t)
	completeLandingReviews(t, o, finished, "fresh")
	if !readLandingEvidence(t, o).Complete {
		t.Fatal("fresh independent reviews did not complete the evidence")
	}
}

func landingTaskSessions(t *testing.T, f *statusFixture, epic, task, hold, actor, prefix, base string, pr int64) []landingSessionCase {
	t.Helper()
	cases := []landingSessionCase{
		{name: prefix + "/builder actor", task: task, actor: actor, session: prefix + "-unrecorded", want: "built task"},
		{name: prefix + "/build hold", task: task, actor: "agent:alias", session: hold, want: "built task"},
	}
	add := func(name, session, want string) {
		cases = append(cases, landingSessionCase{name: prefix + "/" + name, task: task, actor: "agent:alias", session: session, want: want})
	}
	lifecycleResult(t, f.run("--json", "start", "--hold", hold, "--actor", actor, "--idempotency-key", prefix+"-start-session-start"), "task.start")
	add("start", prefix+"-start-session", "built task")
	reportCommit(t, f, prefix+".go")

	// A resumed start may write no event. Usage and a question can each
	// be the only recorded association between a session UUID and its task.
	parkLandingSession(t, f, hold, actor, prefix+"-initial-park")
	actor = "agent:" + prefix + "-builder"
	hold = resumeLandingSession(t, f, epic, task, hold, actor, prefix+"-usage-session", "resume")
	reportCommit(t, f, prefix+"-usage.go")
	recordLandingUsage(t, f, task, hold, actor, prefix+"-usage-session", "build")
	add("build usage", prefix+"-usage-session", "recorded session for task")
	parkLandingSession(t, f, hold, actor, prefix+"-usage-park")
	hold = resumeLandingSession(t, f, epic, task, hold, actor, prefix+"-waiting-session", "resume")
	reportCommit(t, f, prefix+"-waiting.go")
	parked, _ := lifecycleResult(t, f.run("--json", "park", "--hold", hold, "--actor", actor, "--waiting", "Which rule applies?", "--idempotency-key", prefix+"-waiting-session-waiting"), "hold.park")
	answered, _ := lifecycleResult(t, f.run("--json", "answer", task, "Use the agreed rule.", "--actor", "human:mark", "--idempotency-key", prefix+"-answer"), "task.answer")
	if parked["task_id"] != task || parked["hold_id"] != hold || parked["mode"] != "waiting" || answered["question_id"] != parked["question_id"] {
		t.Fatalf("waiting receipt did not identify the resumed task: %v %v", parked, answered)
	}
	add("waiting", prefix+"-waiting-session", "built task")
	hold = resumeLandingSession(t, f, epic, task, hold, actor, prefix+"-check-builder", "resume")

	recordLandingSessionChecks(t, f, hold, actor, prefix, add)
	landingSessionHandoff(t, f, epic, base, pr, hold, actor, prefix+"-handoff-session-handoff")
	add("hand-off", prefix+"-handoff-session", "built task")

	// A real CHANGES round supplies rework and a second hand-off. The old
	// primary session and the two hand-off keys must all remain excluded.
	reviewer := *f
	reviewer.workspace = gittest.AddWorktree(t, f.workspace)
	change := changesInput("primary")
	change["reviewer"].(map[string]any)["session_id"] = prefix + "-old-primary"
	recorded, _ := lifecycleResult(t, recordReviewTask(t, &reviewer, change, prefix+"-old-primary-key", "agent:reviewer", task), "review.record")
	finding := recorded["round"].(map[string]any)["findings"].([]any)[0].(map[string]any)["id"].(string)
	add("superseded primary round", prefix+"-old-primary", "already reviewed task")
	add("superseded primary key", prefix+"-old-primary-key", "already reviewed task")
	hold = resumeLandingSession(t, f, epic, task, hold, actor, prefix+"-fix-session", "rework")
	recordLandingUsage(t, f, task, hold, actor, prefix+"-fix-session", "fix")
	add("fix usage", prefix+"-fix-session", "recorded session for task")
	reportCommit(t, f, prefix+"-fix.go")
	landingSessionHandoff(t, f, epic, base, pr, hold, actor, prefix+"-update-handoff-session-update-handoff")
	add("update hand-off", prefix+"-update-handoff-session", "built task")

	recordLandingTaskReviews(t, &reviewer, epic, task, prefix, finding, add)
	return cases
}

func recordLandingSessionChecks(t *testing.T, f *statusFixture, hold, actor, prefix string, add func(string, string, string)) {
	t.Helper()
	for _, check := range []struct {
		name, suffix string
		names        []string
	}{
		{"empty loop check", "-check", nil},
		{"numbered empty check", "-check-1", nil},
		{"empty update check", "-update-check", nil},
		{"empty loop capture retry", "-check-capture-retry", nil},
		{"empty update capture retry", "-update-check-capture-retry", nil},
		{"completed loop check", "-check", []string{"first"}},
		{"multiple numbered checks", "-check-2", []string{"first", "second"}},
		{"completed update check", "-update-check", []string{"first"}},
		{"completed loop capture retry", "-check-capture-retry", []string{"first"}},
		{"completed update capture retry", "-update-check-capture-retry", []string{"first"}},
	} {
		session := prefix + "-" + strings.ReplaceAll(check.name, " ", "-")
		args := append([]string{"--json", "check"}, check.names...)
		args = append(args, "--hold", hold, "--actor", actor, "--idempotency-key", session+check.suffix)
		checked, _ := lifecycleResult(t, f.run(args...), "check.execute")
		if results := checked["checks"].([]any); len(results) != len(check.names) {
			t.Fatalf("expected %d completed checks: %v", len(check.names), checked)
		} else {
			for _, result := range results {
				if result.(map[string]any)["outcome"] != "passed" {
					t.Fatalf("expected passing check: %v", result)
				}
			}
		}
		add(check.name, session, "built task")
	}
}

func recordLandingTaskReviews(t *testing.T, reviewer *statusFixture, epic, task, prefix, finding string, add func(string, string, string)) {
	t.Helper()
	for _, stream := range []string{"primary", "separate", "judge"} {
		session := prefix + "-" + stream
		claimActor, role := "agent:reviewer", "review"
		input := reviewInput()
		input["stream"] = stream
		if stream == "primary" {
			input["dispositions"] = []any{disposition(finding, "resolved")}
		}
		if stream == "judge" {
			claimActor, role = "agent:sol-judge", "judge"
			input = judgeInput("MERGE")
			delete(input, "lane_raise")
		}
		input["reviewer"].(map[string]any)["session_id"] = session + "-round"
		input["reviewer"].(map[string]any)["model"] = "codex/gpt-6.1-sol"
		claim := claimLandingSessionReview(t, reviewer, epic, task, stream, claimActor)
		add(stream+" claim", claim, "already held a review of task")
		recordLandingUsage(t, reviewer, task, claim, claimActor, session+"-usage-session", role)
		add(stream+" usage", session+"-usage-session", "recorded session for task")
		lifecycleResult(t, recordReviewTask(t, reviewer, input, session+"-key", claimActor, task), "review.record")
		add(stream+" round", session+"-round", "already reviewed task")
		add(stream+" record key", session+"-key", "already reviewed task")
	}
}

func parkLandingSession(t *testing.T, f *statusFixture, hold, actor, key string) {
	t.Helper()
	lifecycleResult(t, f.run("--json", "park", "--hold", hold, "--actor", actor, "--interrupted", "--reason", "Interrupted", "--idempotency-key", key), "hold.park")
}

func claimLandingSession(t *testing.T, f *statusFixture, epic, actor string) map[string]any {
	t.Helper()
	args := []string{"--json", "next", "--claim", "--actor", actor, "--model", "codex/gpt-6.1-sol"}
	if epic != "" {
		args = append(args, "--epic", epic)
	}
	claimed, _ := lifecycleResult(t, f.run(args...), "next.claim")
	return claimed
}

func resumeLandingSession(t *testing.T, f *statusFixture, epic, task, previousHold, actor, session, kind string) string {
	t.Helper()
	claimed := claimLandingSession(t, f, epic, actor)
	if claimed["kind"] != kind || claimed["task"].(map[string]any)["id"] != task {
		t.Fatalf("expected %s for %s: %v", kind, task, claimed)
	}
	reservation := claimed["hold"].(map[string]any)
	if reservation["replaces"] != previousHold {
		t.Fatalf("expected replacement of %s: %v", previousHold, reservation)
	}
	hold := reservation["id"].(string)
	before := startEventCount(t, f.workspace)
	_, event := lifecycleResult(t, f.run("--json", "start", "--hold", hold, "--actor", actor, "--idempotency-key", session+"-start"), "task.start")
	if event != nil || before != startEventCount(t, f.workspace) {
		t.Fatalf("already bound resume unexpectedly wrote a start event: %v", event)
	}
	return hold
}

func recordLandingUsage(t *testing.T, f *statusFixture, task, hold, actor, session, role string) {
	t.Helper()
	output := filepath.Join(t.TempDir(), "agent.stdout")
	writeBackupTestFile(t, output, `{"type":"turn.completed","usage":{"input_tokens":20,"cached_input_tokens":0,"cache_write_input_tokens":0,"output_tokens":5,"reasoning_output_tokens":0}}`)
	usage, _ := lifecycleResult(t, f.run("--json", "usage", "record", "--hold", hold, "--actor", actor, "--tool", "codex", "--tool-output", output, "--idempotency-key", session+"-usage"), "usage.record")
	record := usage["usage"].(map[string]any)
	if record["task_id"] != task || record["hold_id"] != hold || record["role"] != role {
		t.Fatalf("usage did not identify %s of %s: %v", role, task, record)
	}
}

func landingSessionHandoff(t *testing.T, f *statusFixture, epic, base string, pr int64, hold, actor, key string) {
	t.Helper()
	branch := "trunk"
	if epic != "" {
		branch = "epic/" + epic
	}
	head := strings.TrimSpace(identityGit(t, f.workspace, "rev-parse", "HEAD"))
	url := fmt.Sprintf("https://github.com/example/practice/pull/%d", pr)
	facts := doneeval.GitHubFacts{PR: &github.PullRequest{Number: pr, URL: url, State: "OPEN", HeadSHA: head, BaseSHA: base, BaseRef: branch, Body: "## Rollback\nRevert the merge."}}
	lifecycleResult(t, runEpicTargetHandoff(t, f, doneRunner(t, facts, nil), "--json", "handoff", "--hold", hold, "--actor", actor, "--idempotency-key", key, "--pr", url), "task.handoff")
}

func claimLandingSessionReview(t *testing.T, f *statusFixture, epic, task, stream, actor string) string {
	t.Helper()
	claimed := claimLandingSession(t, f, epic, actor)
	kind := "review"
	if stream == "judge" {
		kind = "judge"
	}
	if claimed["kind"] != kind || claimed["task"].(map[string]any)["id"] != task || claimed["review"].(map[string]any)["stream"] != stream {
		t.Fatalf("expected %s claim for %s: %v", stream, task, claimed)
	}
	return claimed["hold"].(map[string]any)["id"].(string)
}

func landingReviewUnrelatedBuilder(t *testing.T, f *statusFixture) (*statusFixture, string, string) {
	t.Helper()
	other := *f
	other.workspace = gittest.AddWorktree(t, f.workspace)
	identityGit(t, other.workspace, "checkout", "--detach", "origin/trunk")
	created, _ := lifecycleResult(t, other.run("--json", "issue", "create", "--kind", "task", "--title", "Unrelated work", "--lane", "assured", "--actor", "human:mark", "--idempotency-key", "other-task"), "issue.create")
	task := created["issue"].(map[string]any)["id"].(string)
	claimed := claimLandingSession(t, &other, "", "agent:outside-builder")
	if claimed["task"].(map[string]any)["id"] != task {
		t.Fatalf("expected unrelated task: %v", claimed)
	}
	return &other, task, claimed["hold"].(map[string]any)["id"].(string)
}

// Dry-run the actual journal gate using the full review format. For these
// unfinished task histories, a fresh session reaches the task-boundary
// refusal, while an associated session must be refused for its association.
func assertFreshLandingSessions(t *testing.T, f *statusFixture, b epicrecord.LandingBinding, stream string, cases []landingSessionCase) {
	t.Helper()
	for _, tc := range cases {
		input := landingReviewInput(stream, tc.actor, tc.session)
		if err := dryRunLandingSession(t, f, b, input); err == nil || !strings.Contains(err.Error(), "epic update must wait for task") {
			t.Fatalf("%s/%s fresh session %s did not reach the task-boundary gate: %v", stream, tc.name, tc.session, err)
		}
	}
}

func dryRunLandingSession(t *testing.T, f *statusFixture, b epicrecord.LandingBinding, input reviewrecord.Input) error {
	t.Helper()
	q, err := reviewwork.OpenProjection(f.workspace)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = q.Close() }()
	at := f.clock().UTC().Truncate(time.Second)
	record := epicreview.Record{ID: "ELR-session", Kind: input.Stream, Binding: epicreview.ReviewBinding(b), Landing: &b, Review: &input, RecordedBy: "agent:loop", At: at.Format(time.RFC3339)}
	if input.Stream == epicreview.Primary {
		record.Assessment = &epicreview.Assessment{Commits: map[string]string{}, LaterValidations: map[string]epicreview.LaterAssessment{}, CheckEffect: "not-weakened", CheckReason: "Same checks", Rollback: rehearsalRollback}
	}
	return journal.DryRunProjectEvent(q, landingReviewEvent(t, record))
}

//go:build fid_epic_rehearsal

package main

import (
	"database/sql"
	"encoding/json"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/mbell-nzl/fid/internal/config"
	"github.com/mbell-nzl/fid/internal/epicreview"
	"github.com/mbell-nzl/fid/internal/epicwork"
	"github.com/mbell-nzl/fid/internal/gittest"
	"github.com/mbell-nzl/fid/internal/journal"
	"github.com/mbell-nzl/fid/internal/reviewrecord"
	"github.com/mbell-nzl/fid/internal/reviewwork"
	fidmigrations "github.com/mbell-nzl/fid/migrations"
)

func landingReviewInput(stream, actor, session string) reviewrecord.Input {
	in := reviewrecord.Input{Reviewer: reviewrecord.Reviewer{Actor: actor, Model: "openai/gpt-6.1-sol", SessionID: session},
		Stream: stream, Profiles: []string{"code", "test-adequacy"}, Verdict: "APPROVE", Purpose: "Review the entire epic",
		Findings: []reviewrecord.FindingInput{}, Verification: "Inspected the complete diff and its checks."}
	if stream == epicreview.Judge {
		in.Profiles, in.Verdict, in.Reason = []string{"merge"}, "HOLD", "private-judge-reason"
		in.Purpose, in.Verification = "private-judge-purpose", "private-judge-verification"
		in.Provenance = &reviewrecord.Provenance{Output: "private-judge-output"}
	}
	return in
}

func reviewRunOptions(f *statusFixture, epic string) epicwork.Options {
	return epicwork.Options{WorkspaceRoot: f.workspace, MigrationsFS: fidmigrations.FS, EpicID: epic, Actor: "agent:loop", Clock: f.clock}
}

func readLandingEvidence(t *testing.T, o epicwork.Options) epicreview.Evidence {
	t.Helper()
	result, err := epicwork.ReadLandingReviews(o)
	if err != nil {
		t.Fatal(err)
	}
	return result
}

func recordWholeReview(t *testing.T, o epicwork.Options, b epicreview.Binding, stream, actor, session string) epicreview.View {
	t.Helper()
	result, err := epicwork.RecordLandingReview(o, b, landingReviewInput(stream, actor, session))
	if err != nil {
		t.Fatal(err)
	}
	if result.Kind != stream || result.Binding != b || result.ID == "" || !result.Current {
		t.Fatalf("whole-epic receipt not bound to the review request: %+v", result)
	}
	return result
}

func TestPreApprovalRehearsalLandingReviewEvidence(t *testing.T) {
	t.Parallel()
	m := newEpicPermitFixture(t, "assured", "work.go", true, true, true)
	o := reviewRunOptions(m.f, m.epic)
	b := epicreview.Binding{EpicID: m.epic, RunID: m.request.Target.RunID, ApprovalID: m.request.Target.RunID, Head: m.request.Base}
	before := readLandingEvidence(t, o)
	if before.Complete || len(before.Records) != 0 || before.Binding == nil || *before.Binding != b {
		t.Fatalf("task reviews counted as epic reviews: %+v", before)
	}
	// The same configured reviewer actor may return in a fresh session.
	primary := recordWholeReview(t, o, b, epicreview.Primary, "agent:reviewer", "whole-primary")
	if primary.Review == nil || primary.Review.Verdict != "APPROVE" || primary.RecordedBy != o.Actor || primary.Review.Reviewer.SessionID != "whole-primary" {
		t.Fatalf("primary attribution lost: %+v", primary)
	}
	separate := recordWholeReview(t, o, b, epicreview.Separate, "agent:reviewer", "whole-separate")
	if separate.Review == nil || separate.Review.Reviewer.SessionID != "whole-separate" {
		t.Fatalf("separate attribution lost: %+v", separate)
	}
	missingRollback := landingReviewInput(epicreview.Judge, "agent:whole-judge", "no-rollback")
	if _, err := epicwork.RecordLandingReview(o, b, missingRollback); err == nil || !strings.Contains(err.Error(), "rollback evidence") {
		t.Fatalf("judge counted without rollback: %v", err)
	}
	rollback, err := epicwork.RecordLandingRollback(o, b, "Revert the epic merge commit.")
	if err != nil || !rollback.Current || rollback.Rollback != "Revert the epic merge commit." || rollback.Binding != b {
		t.Fatalf("rollback: %+v %v", rollback, err)
	}
	if got := readLandingEvidence(t, o); got.Complete || len(got.Records) != 3 {
		t.Fatalf("missing judge counted as complete: %+v", got)
	}
	judge := recordWholeReview(t, o, b, epicreview.Judge, "agent:whole-judge", "whole-judge-session")
	assertSealedEpicJudge(t, judge)
	complete := readLandingEvidence(t, o)
	if !complete.Complete || len(complete.Records) != 4 {
		t.Fatalf("complete receipts missing: %+v", complete)
	}
	assertSealedEpicJudge(t, complete.Records[3])
	report, _ := lifecycleResult(t, m.f.run("--json", "epic", "report", m.epic), "epic.report")
	reportFact(t, report, "REVIEWS", "", primary.ID, "whole epic", "primary", "APPROVE", b.Head, "current")
	reportFact(t, report, "REVIEWS", "", judge.ID, "whole epic", "judge", "sealed", b.Head, "current")
	if strings.Contains(encodeTestJSON(t, report), "private-judge") {
		t.Fatal("epic report leaked the sealed judge")
	}

	assertLandingReviewRecovery(t, m.f, o, complete)
	// Another commit changes the branch tip while keeping the approved plan.
	identityGit(t, m.f.workspace, "update-ref", "refs/remotes/origin/"+m.request.Target.Branch, m.request.Head)
	stale := readLandingEvidence(t, o)
	if stale.Complete || stale.Binding == nil || stale.Binding.Head != m.request.Head || len(stale.Records) != 4 {
		t.Fatalf("new commit retained landing review currency: %+v", stale)
	}
	for _, receipt := range stale.Records {
		if receipt.Current {
			t.Fatalf("old head still current: %+v", receipt)
		}
	}
	assertSealedEpicJudge(t, stale.Records[3])
	report, _ = lifecycleResult(t, m.f.run("--json", "epic", "report", m.epic), "epic.report")
	reportFact(t, report, "REVIEWS", "", judge.ID, "sealed", b.Head, "stale")
	newBinding := *stale.Binding
	recordWholeReview(t, o, newBinding, epicreview.Primary, "agent:reviewer", "new-primary")
	// Old separate, rollback and judge receipts cannot count for a fresh head.
	if result := readLandingEvidence(t, o); result.Complete || len(result.Records) != 5 || !result.Records[4].Current {
		t.Fatalf("new head inherited old reviews or rollback: %+v", result)
	}
	identityGit(t, m.f.workspace, "commit", "--allow-empty", "-qm", "Same tree, new commit")
	laterHead := strings.TrimSpace(identityGit(t, m.f.workspace, "rev-parse", "HEAD"))
	if laterHead == newBinding.Head || strings.TrimSpace(identityGit(t, m.f.workspace, "rev-parse", "HEAD^{tree}")) != m.tree {
		t.Fatal("fixture did not create a different commit with the same tree")
	}
	identityGit(t, m.f.workspace, "update-ref", "refs/remotes/origin/"+m.request.Target.Branch, laterHead)
	if result := readLandingEvidence(t, o); result.Binding == nil || result.Binding.Head != laterHead || result.Complete || result.Records[4].Current {
		t.Fatalf("same-tree commit retained earlier review currency: %+v", result)
	}
	beforeCount := startEventCount(t, m.f.workspace)
	lateReview := landingReviewInput(epicreview.Separate, "agent:reviewer", "late-separate")
	if _, err := epicwork.RecordLandingReview(o, newBinding, lateReview); err == nil || !strings.Contains(err.Error(), "branch head") || startEventCount(t, m.f.workspace) != beforeCount {
		t.Fatalf("review of superseded branch head admitted: %v", err)
	}
	if _, err := epicwork.RecordLandingRollback(o, b, "Rollback from old head"); err == nil || !strings.Contains(err.Error(), "branch head") || startEventCount(t, m.f.workspace) != beforeCount {
		t.Fatalf("old head accepted: %v", err)
	}
	identityGit(t, m.f.workspace, "update-ref", "-d", "refs/remotes/origin/"+m.request.Target.Branch)
	if result := readLandingEvidence(t, o); result.Complete || result.Binding != nil || len(result.Records) != 5 {
		t.Fatalf("missing branch treated as current: %+v", result)
	}
}

func assertSealedEpicJudge(t *testing.T, judge epicreview.View) {
	t.Helper()
	raw, err := json.Marshal(judge)
	if err != nil {
		t.Fatal(err)
	}
	if !judge.Sealed || judge.Review != nil || judge.Answer != nil {
		t.Fatalf("judge exposed before the person's decision: %s", raw)
	}
	for _, secret := range []string{"HOLD", "private-judge", "whole-judge-session", "agent:whole-judge"} {
		if strings.Contains(string(raw), secret) {
			t.Fatalf("sealed judge exposed %q: %s", secret, raw)
		}
	}
}

func assertLandingReviewRecovery(t *testing.T, f *statusFixture, o epicwork.Options, expected epicreview.Evidence) {
	t.Helper()
	if rebuilt := f.run("rebuild"); rebuilt.err != nil {
		t.Fatalf("rebuild: %#v", rebuilt)
	}
	if actual := readLandingEvidence(t, o); !reflect.DeepEqual(actual, expected) {
		t.Fatal("rebuild changed the receipts")
	}
	archive := filepath.Join(t.TempDir(), "landing-reviews.zip")
	lifecycleResult(t, f.run("--json", "export", "create", archive), "export.create")
	imported := gittest.NewWorkspace(t)
	lifecycleResult(t, executeCommandForTest(imported, "--json", "export", "import", archive, "--repository", imported, "--idempotency-key", "landing-review-import"), "export.import")
	backup := newBackupFixture(t)
	backup.setTarget(backup.target)
	decodeBackupSuccess(t, backup.backup(f.workspace, "--json"))
	project, err := config.ReadProjectIdentity(f.workspace)
	if err != nil {
		t.Fatal(err)
	}
	restored := backup.restoreWorkspace(project)
	decodeRestoreSuccess(t, backup.restore(restored, "--json"))
	for _, root := range []string{imported, restored} {
		o.WorkspaceRoot = root
		actual := readLandingEvidence(t, o)
		if actual.Complete || actual.Binding != nil || len(actual.Records) != len(expected.Records) {
			t.Fatalf("offline recovered receipts: %+v", actual)
		}
		for i, want := range expected.Records {
			want.Current = false
			if !reflect.DeepEqual(actual.Records[i], want) {
				t.Fatalf("recovery changed receipt %s: %+v", want.ID, actual.Records[i])
			}
		}
	}
}

func TestPreApprovalRehearsalLandingReviewRefusals(t *testing.T) {
	t.Parallel()
	m := newEpicPermitFixture(t, "assured", "work.go", true, false, false, func(raw string) string {
		return strings.Replace(raw, "[lanes.assured]", "[lanes.assured]\nseparate_review = false", 1)
	})
	waiveSuccess(t, waiveForTest(m.f, m.task, m.task+"\n", true, "--lane", "standard", "--idempotency-key", "task-waiver"))
	o := reviewRunOptions(m.f, m.epic)
	b := *readLandingEvidence(t, o).Binding
	refuse := func(in reviewrecord.Input, want string) {
		t.Helper()
		before := startEventCount(t, m.f.workspace)
		if _, err := epicwork.RecordLandingReview(o, b, in); err == nil || !strings.Contains(err.Error(), want) || startEventCount(t, m.f.workspace) != before {
			t.Fatalf("expected refusal %q for %s/%s: %v", want, in.Stream, in.Reviewer.SessionID, err)
		}
	}
	judge := landingReviewInput(epicreview.Judge, "agent:whole-judge", "whole-judge-session")
	refuse(judge, "two approving reviews and rollback")
	refuse(landingReviewInput(epicreview.Separate, "agent:fresh", "separate-first"), "approving primary")
	refuse(landingReviewInput(epicreview.Primary, "agent:builder", "different-builder-session"), "built task "+m.task)
	// The hand-off key is the only receipt naming this builder session.
	refuse(landingReviewInput(epicreview.Primary, "agent:alias", "builder-late"), "built task "+m.task)
	refuse(landingReviewInput(epicreview.Primary, "agent:alias", "review-session-1"), "already reviewed task "+m.task)
	bad := landingReviewInput(epicreview.Primary, "agent:fresh", "invalid-primary")
	bad.Profiles = []string{"test-adequacy"}
	refuse(bad, "code profile")
	bad.Profiles = []string{"code"}
	bad.Verdict = "CHANGES"
	refuse(bad, "major findings")
	bad.Verdict = "APPROVE"
	bad.Findings = []reviewrecord.FindingInput{{Profile: "code", Severity: "major", Summary: "Whole-epic defect", Evidence: "Combined changes disagree", Fix: "Resolve the conflict"}}
	refuse(bad, "major findings")

	recordWholeReview(t, o, b, epicreview.Primary, "agent:fresh", "primary-session")
	refuse(landingReviewInput(epicreview.Separate, "agent:alias", "primary-session"), "fresh session")
	refuse(landingReviewInput(epicreview.Primary, "agent:fresh", "second-primary"), "already recorded")
	refuse(judge, "two approving reviews and rollback")
	if _, err := epicwork.RecordLandingRollback(o, b, " \n "); err == nil || !strings.Contains(err.Error(), "rollback plan") {
		t.Fatalf("empty rollback accepted: %v", err)
	}
	if _, err := epicwork.RecordLandingRollback(o, b, "Revert the whole merge."); err != nil {
		t.Fatal(err)
	}
	refuse(judge, "two approving reviews and rollback")
	recordWholeReview(t, o, b, epicreview.Separate, "agent:fresh", "separate-session")
	refuse(landingReviewInput(epicreview.Judge, "agent:alias", "primary-session"), "fresh session")
	recordWholeReview(t, o, b, epicreview.Judge, "agent:whole-judge", "whole-judge-session")
	if !readLandingEvidence(t, o).Complete {
		t.Fatal("valid independent evidence refused")
	}
}

func TestPreApprovalRehearsalLandingReviewBuilderSession(t *testing.T) {
	t.Parallel()
	f, epic, task := preApprovalFixture(t, "sequential", `[".fid.toml"]`, "")
	appendPolicy(t, f.workspace, "\n[checks.first]\nrun = ['/bin/true']\ntimeout = '1m'\n[checks.second]\nrun = ['/bin/true']\ntimeout = '1m'\n")
	identityGit(t, f.workspace, "update-ref", "refs/remotes/origin/trunk", policyCommit(t, f.workspace))
	approved := runPreApproval(f, preApprovalRunner(t, f, "success"), "human:mark", epic, epic+"\n", true, true)
	if approved.err != nil {
		t.Fatalf("pre-approval: %#v", approved)
	}
	hold := claimReportTask(t, f, epic, task)
	lifecycleResult(t, f.run("--json", "start", "--hold", hold, "--actor", "agent:builder", "--idempotency-key", "builder-session-start"), "task.start")
	empty, _ := lifecycleResult(t, f.run("--json", "check", "--hold", hold, "--actor", "agent:builder", "--idempotency-key", "checked-session-check-1"), "check.execute")
	if len(empty["checks"].([]any)) != 0 {
		t.Fatalf("expected empty check request: %v", empty)
	}
	multi, _ := lifecycleResult(t, f.run("--json", "check", "first", "second", "--hold", hold, "--actor", "agent:builder", "--idempotency-key", "multi-check-session-check-1"), "check.execute")
	checks := multi["checks"].([]any)
	if len(checks) != 2 {
		t.Fatalf("expected two completed checks: %v", multi)
	}
	for _, check := range checks {
		if check.(map[string]any)["outcome"] != "passed" {
			t.Fatalf("expected passing check: %v", check)
		}
	}
	o := reviewRunOptions(f, epic)
	b := *readLandingEvidence(t, o).Binding
	before := startEventCount(t, f.workspace)
	for _, session := range []string{"builder-session", "checked-session", "multi-check-session", hold} {
		if _, err := epicwork.RecordLandingReview(o, b, landingReviewInput(epicreview.Primary, "agent:alias", session)); err == nil || !strings.Contains(err.Error(), "built task "+task) || startEventCount(t, f.workspace) != before {
			t.Fatalf("builder session %s relabelled as a reviewer: %v", session, err)
		}
	}
	recordWholeReview(t, o, b, epicreview.Primary, "agent:alias", "fresh-session")
}

func TestPreApprovalRehearsalLandingReviewAnswer(t *testing.T) {
	t.Parallel()
	for _, decision := range []string{"accept", "send-back", "refuse"} {
		t.Run(decision, func(t *testing.T) {
			t.Parallel()
			f, epic, _ := preApprovalFixture(t, "sequential", `[".fid.toml"]`, "")
			approved := runPreApproval(f, preApprovalRunner(t, f, "success"), "human:mark", epic, epic+"\n", true, true)
			if approved.err != nil {
				t.Fatalf("pre-approval: %#v", approved)
			}
			o := reviewRunOptions(f, epic)
			b := *readLandingEvidence(t, o).Binding
			judge := completeLandingReviews(t, o, b, "first")
			assertSealedEpicJudge(t, judge)
			answer := epicreview.Answer{JudgeID: judge.ID, Binding: b, Actor: "human:mark", Decision: decision,
				Reason: "My decision on the exact reviewed epic", At: f.clock().UTC().Truncate(time.Second).Format(time.RFC3339)}
			refuseLandingAnswers(t, f, answer)
			recordLandingAnswer(t, f, answer)
			result := readLandingEvidence(t, o)
			revealed := result.Records[3]
			if revealed.Sealed || revealed.Review == nil || revealed.Review.Verdict != "HOLD" || revealed.Review.Reason != "private-judge-reason" || !reflect.DeepEqual(revealed.Answer, &answer) {
				t.Fatalf("person's %s did not reveal the exact recorded judge: %+v", decision, revealed)
			}
			report, _ := lifecycleResult(t, f.run("--json", "epic", "report", epic), "epic.report")
			reportFact(t, report, "REVIEWS", "", judge.ID, "HOLD", "private-judge-reason", decision, "human:mark")
			if decision == "accept" {
				assertLandingReviewRecovery(t, f, o, result)
			}
			head := reportCommit(t, f, "later.md")
			identityGit(t, f.workspace, "update-ref", "refs/remotes/origin/epic/"+epic, head)
			newBinding := *readLandingEvidence(t, o).Binding
			newJudge := completeLandingReviews(t, o, newBinding, "second")
			assertSealedEpicJudge(t, newJudge)
			after := readLandingEvidence(t, o)
			if after.Records[3].Sealed || after.Records[3].Current || !after.Records[7].Sealed || !after.Records[7].Current {
				t.Fatalf("decision transferred to a new head or lost the first disclosure: %+v", after)
			}
		})
	}
}

func completeLandingReviews(t *testing.T, o epicwork.Options, b epicreview.Binding, session string) epicreview.View {
	t.Helper()
	recordWholeReview(t, o, b, epicreview.Primary, "agent:reviewer", session+"-primary")
	recordWholeReview(t, o, b, epicreview.Separate, "agent:reviewer", session+"-separate")
	if _, err := epicwork.RecordLandingRollback(o, b, "Revert the entire epic merge."); err != nil {
		t.Fatal(err)
	}
	return recordWholeReview(t, o, b, epicreview.Judge, "agent:whole-judge", session+"-judge")
}

func landingAnswerEvent(t *testing.T, a epicreview.Answer) journal.Event {
	t.Helper()
	at, err := time.Parse(time.RFC3339, a.At)
	if err != nil {
		t.Fatal(err)
	}
	effect, err := journal.EpicLandingReviewAnswerEffect(a)
	if err != nil {
		t.Fatal(err)
	}
	actorType, actorID, _ := strings.Cut(a.Actor, ":")
	return journal.Event{EventSchema: journal.EventSchemaV2, EventType: journal.EpicLandingReviewAnswerFamily, CommandName: journal.EpicLandingReviewAnswerFamily,
		Aggregate:  journal.Aggregate{Type: "epic-landing-review-answer", ID: a.JudgeID, Sequence: 1},
		OccurredAt: at, ActorV2: journal.EventActor{ActorType: actorType, ActorID: actorID, Producer: "fid-standalone", ProvenanceRef: "project-local-attribution"},
		Effects: []journal.Effect{effect}}
}

func refuseLandingAnswers(t *testing.T, f *statusFixture, answer epicreview.Answer) {
	t.Helper()
	q, err := reviewwork.OpenProjection(f.workspace)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = q.Close() }()
	for _, change := range []func(*epicreview.Answer){
		func(a *epicreview.Answer) { a.Actor = "agent:loop" },
		func(a *epicreview.Answer) { a.Binding.Head = strings.Repeat("a", 40) },
		func(a *epicreview.Answer) { a.Binding.ApprovalID = "EPR-other" },
		func(a *epicreview.Answer) { a.Binding.RunID = "EPR-other" },
		func(a *epicreview.Answer) { a.JudgeID = "ELR-other" },
		func(a *epicreview.Answer) { a.Decision = "preview" },
	} {
		a := answer
		change(&a)
		event := landingAnswerEvent(t, a)
		if err := journal.DryRunProjectEvent(q, event); err == nil {
			t.Fatalf("invalid disclosure accepted: %+v", a)
		}
	}
}

// The later landing-decision command writes this receipt only once the person
// has made their decision. Exercise its actual journal admission in rehearsal.
func recordLandingAnswer(t *testing.T, f *statusFixture, answer epicreview.Answer) {
	t.Helper()
	event := landingAnswerEvent(t, answer)
	writeHistoricalBlockerEvent(t, f, event.EventType, event.CommandName, event.Aggregate.Type, answer.JudgeID, func(q *sql.DB, lock *journal.WriteLock, _ journal.Event) error {
		_, err := journal.CommitEvent(lock, q, event)
		return err
	})
}

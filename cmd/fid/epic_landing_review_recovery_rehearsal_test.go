//go:build fid_epic_rehearsal

package main

import (
	"crypto/sha256"
	"database/sql"
	"encoding/json"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/mbell-nzl/fid/internal/config"
	"github.com/mbell-nzl/fid/internal/epiclanding"
	"github.com/mbell-nzl/fid/internal/epicrecord"
	"github.com/mbell-nzl/fid/internal/epicreview"
	"github.com/mbell-nzl/fid/internal/epicwork"
	"github.com/mbell-nzl/fid/internal/gittest"
	"github.com/mbell-nzl/fid/internal/journal"
	"github.com/mbell-nzl/fid/internal/reviewrecord"
	"github.com/mbell-nzl/fid/internal/reviewwork"
)

// Supply a semantically invalid but structurally intact archive. Both
// archive validation and import must reach the same gate as journal replay.
func assertReviewReplayAndArchiveRefused(t *testing.T, f *statusFixture, q *sql.DB, r epicreview.Record, want string) {
	t.Helper()
	event := landingReviewEvent(t, r)
	if err := journal.DryRunProjectEvent(q, event); err == nil || !strings.Contains(err.Error(), want) {
		t.Fatalf("journal admitted invalid landing review (want %q): %v", want, err)
	}
	archive := filepath.Join(t.TempDir(), "valid-prefix.zip")
	lifecycleResult(t, f.run("--json", "export", "create", archive), "export.create")
	raw, err := os.ReadFile(archive)
	if err != nil {
		t.Fatal(err)
	}
	members := exportMembersForBackup(t, raw)
	bad := appendLandingReviewArchive(t, members, r)
	assertLandingArchiveRefused(t, f, bad, want)
}

func assertLandingArchiveRefused(t *testing.T, f *statusFixture, bad, want string) {
	t.Helper()
	imported := *f
	imported.workspace = gittest.NewWorkspace(t)
	for _, tc := range []struct {
		operation string
		result    commandExecutionResult
	}{
		{"export.validate", f.run("--json", "export", "validate", bad)},
		{"export.import", imported.run("--json", "export", "import", bad, "--repository", imported.workspace, "--idempotency-key", "invalid-landing-review")},
	} {
		if tc.result.err == nil || !strings.Contains(tc.result.stderr, want) {
			t.Fatalf("%s admitted invalid review (want %q): %+v", tc.operation, want, tc.result)
		}
		assertJSONFailureCode(t, tc.result.stderr, tc.operation, "archive-invalid")
	}
	if _, err := os.Stat(config.LedgerDir(imported.workspace)); !os.IsNotExist(err) {
		t.Fatalf("refused import installed a ledger: %v", err)
	}
}

func appendLandingReviewArchive(t *testing.T, members map[string][]byte, r epicreview.Record) string {
	t.Helper()
	var manifest map[string]any
	if err := json.Unmarshal(members["manifest.json"], &manifest); err != nil {
		t.Fatal(err)
	}
	const path = "journal/00000001.jsonl"
	lines := splitJournalLines(members[path])
	var last journal.Event
	if len(lines) == 0 {
		t.Fatal("archive journal is empty")
	}
	if err := json.Unmarshal([]byte(lines[len(lines)-1]), &last); err != nil {
		t.Fatal(err)
	}
	parts := strings.Split(last.EventID, "-")
	sequence, err := strconv.Atoi(parts[2])
	if err != nil {
		t.Fatal(err)
	}
	// Keep the archive's terminal date even if a test crosses midnight.
	r.At = last.OccurredAt.UTC().Format(time.RFC3339)
	event := landingReviewEvent(t, r)
	event.EventID = fmt.Sprintf("%s-%s-%06d", parts[0], parts[1], sequence+1)
	members[path] = append(members[path], []byte(mergeAdmissionJSON(t, event)+"\n")...)
	manifest["terminal_event_hash"], err = journal.HashEvent(event)
	if err != nil {
		t.Fatal(err)
	}
	manifest["event_count"] = manifest["event_count"].(float64) + 1
	for _, raw := range manifest["entries"].([]any) {
		entry := raw.(map[string]any)
		if entry["path"] == path {
			entry["size_bytes"] = len(members[path])
			entry["digest"] = fmt.Sprintf("sha256:%x", sha256.Sum256(members[path]))
		}
	}
	members["manifest.json"] = []byte(mergeAdmissionJSON(t, manifest))
	return writeTargetArchive(t, members)
}

func assertReviewReceiptIdentityRefusals(t *testing.T, m *epicPermitFixture, q *sql.DB, r epicreview.Record) {
	t.Helper()
	for _, tc := range []struct {
		name  string
		alter func(*epicreview.Record)
		want  string
	}{
		{"head-only", func(r *epicreview.Record) { r.Landing, r.Assessment, r.Evidence = nil, nil, nil }, "head-only record from an earlier rehearsal build"},
		{"missing freeze", func(r *epicreview.Record) { r.Evidence = nil }, "earlier rehearsal build"},
		{"missing checks", func(r *epicreview.Record) { r.Evidence.Checks = map[string]string{} }, "differs from current check"},
		{"missing conditional check", func(r *epicreview.Record) { delete(r.Evidence.Checks, "changed-go") }, "differs from current check"},
		{"wrong CI", func(r *epicreview.Record) { r.Evidence.CI = r.Evidence.Checks["unit"] }, "differs from current check"},
		{"wrong validation", func(r *epicreview.Record) { r.Evidence.Validations["V3"] = r.Evidence.Checks["unit"] }, "differs from current check"},
	} {
		t.Logf("refuse %s", tc.name)
		changed := r
		e := *r.Evidence
		e.Checks, e.Validations = maps.Clone(e.Checks), maps.Clone(e.Validations)
		changed.Evidence = &e
		tc.alter(&changed)
		assertReviewReplayAndArchiveRefused(t, m.f, q, changed, tc.want)
	}
}

// Record a genuine non-counting execution after a passing one; a review may
// not fall back to the earlier pass, even though it names that exact receipt.
func assertNonCountingReviewRefused(t *testing.T, m *epicPermitFixture, q *sql.DB, r epicreview.Record) {
	t.Helper()
	f := m.f
	var raw string
	if err := q.QueryRow(`SELECT record_json FROM epic_landing_evidence WHERE id=?`, r.Evidence.Checks["unit"]).Scan(&raw); err != nil {
		t.Fatal(err)
	}
	var failed epiclanding.Record
	if err := json.Unmarshal([]byte(raw), &failed); err != nil {
		t.Fatal(err)
	}
	failed.ID = "ELE-review-noncounting"
	failed.Check.Result.Outcome, failed.Check.Result.Counts = "failed", false
	code := 1
	failed.Check.Result.ExitCode = &code
	writeHistoricalBlockerEvent(t, f, journal.EpicLandingEvidenceFamily, journal.EpicLandingEvidenceFamily, "epic-landing-evidence", failed.ID, func(conn *sql.DB, lock *journal.WriteLock, e journal.Event) error {
		failed.At = e.OccurredAt.UTC().Format(time.RFC3339)
		fx, err := journal.EpicLandingEvidenceEffect(failed)
		if err != nil {
			return err
		}
		e.ActorV2.ActorType, e.ActorV2.ActorID = "agent", "loop"
		e.Effects = []journal.Effect{fx}
		_, err = journal.CommitEvent(lock, conn, e)
		return err
	})
	latest := r
	failedEvidence := *r.Evidence
	failedEvidence.Checks = maps.Clone(r.Evidence.Checks)
	failedEvidence.Checks["unit"] = failed.ID
	latest.Evidence = &failedEvidence
	assertReviewReplayAndArchiveRefused(t, f, q, latest, "missing counting check unit")
	assertReviewReplayAndArchiveRefused(t, f, q, r, "missing counting check unit")
	// Ordinary collection preserves the failed receipt. An explicit retry
	// restores counting evidence, but the earlier review is still stale.
	o := reviewRunOptions(f, m.epic)
	pr := m.facts.PR.URL
	if _, err := epicwork.CollectLanding(t.Context(), o, r.Landing.RunID, r.Landing.Head, r.Landing.Base, pr, m.runner(t)); err != nil {
		t.Fatal(err)
	}
	assertReviewReplayAndArchiveRefused(t, f, q, r, "missing counting check unit")
	o.RetryFailedLandingChecks = true
	if _, err := epicwork.CollectLanding(t.Context(), o, r.Landing.RunID, r.Landing.Head, r.Landing.Base, pr, m.runner(t)); err != nil {
		t.Fatal(err)
	}
	assertReviewReplayAndArchiveRefused(t, f, q, r, "differs from current check")
}

// A later failed verification of the same revision replaces its previous
// pass, even when the landing check itself still has a counting receipt.
func assertNonCountingValidationRefused(t *testing.T, m *epicPermitFixture, q *sql.DB, r epicreview.Record, marker string) {
	t.Helper()
	current, _, err := epiclanding.ReviewEvidence(q, *r.Landing)
	if err != nil {
		t.Fatal(err)
	}
	r.Evidence = &current
	writeBackupTestFile(t, marker, "fail the next validation execution")
	o := reviewRunOptions(m.f, m.epic)
	o.IdempotencyKey = "failed-review-validation"
	result, err := epicwork.Verify(t.Context(), o)
	if err != nil || len(result.Checks) != 1 || result.Checks[0].Outcome != "failed" || result.Checks[0].Check.Counts {
		t.Fatalf("expected a real non-counting validation receipt: %+v %v", result, err)
	}
	latest := r
	failedEvidence := *r.Evidence
	failedEvidence.Validations = maps.Clone(r.Evidence.Validations)
	failedEvidence.Validations["V3"] = result.Checks[0].ID
	latest.Evidence = &failedEvidence
	assertReviewReplayAndArchiveRefused(t, m.f, q, latest, "current check validation V3")
	assertReviewReplayAndArchiveRefused(t, m.f, q, r, "current check validation V3")
	if err := os.Remove(marker); err != nil {
		t.Fatal(err)
	}
	o.IdempotencyKey = "renew-review-validation"
	result, err = epicwork.Verify(t.Context(), o)
	if err != nil || len(result.Checks) != 1 || result.Checks[0].Outcome != "passed" || !result.Checks[0].Check.Counts {
		t.Fatalf("renew the check validation: %+v %v", result, err)
	}
	assertReviewReplayAndArchiveRefused(t, m.f, q, r, "differs from current check")
}

func assertOtherBindingReviewRefused(t *testing.T, m *epicPermitFixture, o epicwork.Options, b epicrecord.LandingBinding) {
	t.Helper()
	previous := readLandingEvidence(t, o).Records[0]
	in := landingReviewInput(epicreview.Primary, "agent:reviewer", "foreign-evidence-primary")
	s := rehearsalSubmission(t, o, b, in)
	r := epicreview.Record{ID: "ELR-other-binding", Kind: epicreview.Primary, Binding: epicreview.ReviewBinding(b), Landing: &b, Assessment: s.Assessment,
		Review: &in, Evidence: previous.Evidence, RecordedBy: "agent:loop", At: m.f.clock().UTC().Truncate(time.Second).Format(time.RFC3339)}
	q, err := reviewwork.OpenProjection(m.f.workspace)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = q.Close() }()
	assertReviewReplayAndArchiveRefused(t, m.f, q, r, "current checks and CI")
}

func assertLaterStageReplayRefused(t *testing.T, m *epicPermitFixture, b epicrecord.LandingBinding, in reviewrecord.Input, want string) {
	t.Helper()
	q, err := reviewwork.OpenProjection(m.f.workspace)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = q.Close() }()
	e, _, err := epiclanding.ReviewEvidence(q, b)
	if err != nil {
		t.Fatal(err)
	}
	if in.Stream == epicreview.Judge {
		e.CI = "ELE-unrelated"
	}
	r := epicreview.Record{ID: "ELR-stage-probe", Kind: in.Stream, Binding: epicreview.ReviewBinding(b), Landing: &b,
		Evidence: &e, Review: &in, RecordedBy: "agent:loop", At: m.f.clock().UTC().Truncate(time.Second).Format(time.RFC3339)}
	assertReviewReplayAndArchiveRefused(t, m.f, q, r, want)
}

// The same epic head can have two valid landing binding observations when
// the default ref advances to a commit already incorporated by the epic.
// Exercise the journal uniqueness and read currency for both full bindings.
func TestPreApprovalRehearsalLandingReviewSameHeadDifferentBase(t *testing.T) {
	t.Parallel()
	m, o, initial := finishedReviewFixture(t)
	oldPlan, err := epicwork.LandingPlan(o, initial.RunID)
	if err != nil {
		t.Fatal(err)
	}
	head := advanceLandingTestMain(t, m, initial.Head, initial.Base)
	base := strings.TrimSpace(identityGit(t, m.f.workspace, "rev-parse", "origin/trunk"))
	current := collectReviewFixture(t, m, head, base)
	plan, err := epicwork.LandingPlan(o, current.RunID)
	if err != nil {
		t.Fatal(err)
	}
	// Rehearse a ledger containing observations of both ancestor bases.
	// Check observations are of the same head and tree, and the older CI
	// observation has the green push receipt for its own base. No PR or
	// actual tracking branch is changed outside the throwaway fixture.
	older := current
	older.Base = initial.Base
	var oldCI *epiclanding.CI
	for _, receipt := range oldPlan.Records {
		if receipt.CI != nil && receipt.Current {
			oldCI = receipt.CI
		}
	}
	if oldCI == nil {
		t.Fatal("fixture lacks green CI at the earlier base")
	}
	for _, receipt := range plan.Records {
		if !receipt.Current {
			continue
		}
		r := receipt.Record
		r.ID += "-older-base"
		r.Binding = older
		if r.CI != nil {
			ci := *r.CI
			ci.DefaultCI = oldCI.DefaultCI
			r.CI = &ci
		}
		writeHistoricalBlockerEvent(t, m.f, journal.EpicLandingEvidenceFamily, journal.EpicLandingEvidenceFamily, "epic-landing-evidence", r.ID, func(q *sql.DB, lock *journal.WriteLock, e journal.Event) error {
			r.At = e.OccurredAt.UTC().Format(time.RFC3339)
			fx, err := journal.EpicLandingEvidenceEffect(r)
			if err != nil {
				return err
			}
			e.ActorV2.ActorType, e.ActorV2.ActorID = "agent", "loop"
			e.Effects = []journal.Effect{fx}
			_, err = journal.CommitEvent(lock, q, e)
			return err
		})
	}
	identityGit(t, m.f.workspace, "update-ref", "refs/remotes/origin/trunk", older.Base)
	first := recordWholeReview(t, o, older, epicreview.Primary, "agent:reviewer", "earlier-default-primary")
	identityGit(t, m.f.workspace, "update-ref", "refs/remotes/origin/trunk", current.Base)
	second := recordWholeReview(t, o, current, epicreview.Primary, "agent:reviewer", "later-default-primary")
	evidence := readLandingEvidence(t, o)
	if first.ID == second.ID || evidence.Binding == nil || *evidence.Binding != current || len(evidence.Records) != 2 ||
		evidence.Records[0].Current || !evidence.Records[1].Current || evidence.Complete {
		t.Fatalf("different base inherited the earlier review: %+v", evidence)
	}
	assertLandingReviewRecovery(t, m.f, o, evidence)
}

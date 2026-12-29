//go:build integration

package integration

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/mbell-nzl/fid/internal/config"
	"github.com/mbell-nzl/fid/internal/gittest"
	"github.com/mbell-nzl/fid/internal/journal"
)

// A historical or manual hand-off can carry forward CHANGES without fixing
// the change. Only the kept builder can pick it up again.
func TestNextReturnsUnchangedReviewToBuilder(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name    string
		newHead bool
		legacy  bool
	}{
		{"same-head", false, false},
		{"same-fingerprint", true, false},
		{"legacy-same-head", false, true},
		{"legacy-same-fingerprint", true, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			root, binary := handoffJourneyRepo(t, true)
			builder := loopWorker{t, binary, root, "agent:builder"}
			reviewer := loopWorker{t, binary, gittest.AddWorktree(t, root), "agent:reviewer"}
			task := builder.create("task", "Unchanged review return", "")
			builder.build("", task, "initial")
			reviewer.wantNext("", true, "review", task)
			changes := loopRound(reviewer, task, "CHANGES", "changes", []string{"code"})
			roundID := p21PathString(t, changes, "result", "round", "id")
			if tc.newHead {
				closureRun(t, root, "git", "-c", "user.name=fid test", "-c", "user.email=fid@example.test", "commit", "--allow-empty", "-qm", "Same change, new head")
			}
			handoff, hold := unchangedReviewHandoff(t, builder, task, "unchanged")
			if tc.legacy {
				legacyReviewHandoffReceipt(t, root, handoff)
				builder.call("rebuild")
			}
			before := p21Path(t, builder.call("review", "list", task), "result", "rounds").([]any)
			if len(before) != 1 || before[0].(map[string]any)["current"] != true {
				t.Fatalf("fixture must retain the fingerprint-bound review: %v", before)
			}
			builder.wantNext("", false, "rework", task)
			reviewer.wantNext("", true, "none", "")
			if got := builder.call("show", task); p21PathString(t, got, "result", "issue", "status") != "in_review" {
				t.Fatalf("reading next changed the task: %v", got)
			}
			taken := builder.wantNext("", true, "rework", task)
			if p21PathString(t, taken, "result", "hold", "replaces") != hold || p21PathString(t, taken, "result", "task", "status") != "in_progress" {
				t.Fatalf("return did not link the kept hand-off: %v", taken)
			}
			newHold := p21PathString(t, taken, "result", "hold", "id")
			builder.call("rebuild")
			if got := builder.call("show", task); p21PathString(t, got, "result", "handoff", "id") != handoff || p21PathString(t, got, "result", "issue", "status") != "in_progress" {
				t.Fatalf("rebuild lost the returned work: %v", got)
			}
			if got := builder.wantNext("", true, "resume", task); p21PathString(t, got, "result", "hold", "id") != newHold || p21PathString(t, got, "result", "hold", "replaces") != hold {
				t.Fatalf("rebuild lost the linked reservation: %v", got)
			}
			builder.call("start", "--hold", newHold, "--actor", builder.actor, "--idempotency-key", "restart")
			archive := filepath.Join(t.TempDir(), "returned-review.zip")
			builder.call("export", "create", archive)
			builder.call("export", "validate", archive)
			rounds := p21Path(t, builder.call("review", "list", task), "result", "rounds").([]any)
			if len(rounds) != 1 || rounds[0].(map[string]any)["id"] != roundID || rounds[0].(map[string]any)["findings"].([]any)[0].(map[string]any)["open"] != true {
				t.Fatalf("return changed the review evidence: %v", rounds)
			}
			if !reflect.DeepEqual(rounds, before) {
				t.Fatalf("returned review evidence differs after rebuild: %v / %v", before, rounds)
			}
		})
	}
}

// The old writer observed judge_binding only after a judge round. Recreate that
// receipt format in the test-owned journal before rebuilding the projection.
// The hand-off is the final event, and all its other evidence stays intact.
func legacyReviewHandoffReceipt(t *testing.T, root, handoff string) {
	t.Helper()
	files, err := filepath.Glob(filepath.Join(config.LedgerDir(root), "journal", "*.jsonl"))
	if err != nil || len(files) == 0 {
		t.Fatalf("find fixture journal: %v / %v", files, err)
	}
	path := files[len(files)-1]
	raw := bytes.TrimSuffix(readP21File(t, path), []byte("\n"))
	start := bytes.LastIndexByte(raw, '\n') + 1
	var event journal.Event
	if err := json.Unmarshal(raw[start:], &event); err != nil {
		t.Fatal(err)
	}
	if event.EventType != "task.handed-off" || len(event.Effects) == 0 || event.Effects[0].Table != "handoffs" || event.Effects[0].PK["id"] != handoff {
		t.Fatalf("last event is not the fixture hand-off: %v", event)
	}
	var receipt map[string]json.RawMessage
	values := event.Effects[0].Values
	if err := json.Unmarshal([]byte(values["record_json"].(string)), &receipt); err != nil {
		t.Fatal(err)
	}
	delete(receipt, "judge_binding")
	legacy, err := json.Marshal(receipt)
	if err != nil {
		t.Fatal(err)
	}
	values["record_json"] = string(legacy)
	encoded, err := journal.MarshalCanonicalJSON(event)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, append(append(raw[:start], encoded...), '\n'), 0o600); err != nil {
		t.Fatal(err)
	}
}

func unchangedReviewHandoff(t *testing.T, builder loopWorker, task, key string) (string, string) {
	t.Helper()
	taken := builder.wantNext("", true, "rework", task)
	hold := p21PathString(t, taken, "result", "hold", "id")
	builder.call("check", "--hold", hold, "--actor", builder.actor, "--idempotency-key", key+"-check")
	handed := builder.call("handoff", "--hold", hold, "--actor", builder.actor, "--pr", "https://github.com/mbell-nzl/fid/pull/63", "--idempotency-key", key+"-handoff")
	return p21PathString(t, handed, "result", "handoff_id"), hold
}

func TestNextEvidenceOnlyRework(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name, stream string
		answerCount  int
		approve      bool
	}{
		{"partial", "primary", 1, false},
		{"late-answers", "primary", 0, false},
		{"other-actor", "primary", 0, false},
		{"primary-approve", "primary", 2, true},
		{"separate-approve", "separate", 2, true},
		{"still-changes", "primary", 2, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			root, binary := handoffJourneyRepo(t, true)
			configureUnchangedReviewPolicy(t, root)
			builder := loopWorker{t, binary, root, "agent:builder"}
			reviewer := loopWorker{t, binary, gittest.AddWorktree(t, root), "agent:reviewer"}
			judge := loopWorker{t, binary, gittest.AddWorktree(t, root), "agent:judge"}
			lane := "standard"
			if tc.stream == "separate" {
				lane = "assured"
			}
			task := builder.create("task", "Evidence rather than edits", "", "--lane", lane)
			builder.build("", task, "initial")
			reviewer.wantNext("", true, "review", task)
			if lane == "assured" {
				loopRound(reviewer, task, "APPROVE", "primary-approved", []string{"code"})
				reviewer.wantNext("", true, "review", task)
			}
			findings := []any{
				map[string]any{"profile": "code", "severity": "major", "summary": "First missing fact", "location": nil, "evidence": "Missing test result", "fix": "Show the test result"},
				map[string]any{"profile": "code", "severity": "major", "summary": "Second missing fact", "location": nil, "evidence": "Missing replay result", "fix": "Show the replay result"},
			}
			first := evidenceReviewRound(reviewer, task, tc.stream, "CHANGES", "changes", findings, nil)
			original := p21Path(t, first, "result", "round", "findings").([]any)
			ids := []string{original[0].(map[string]any)["id"].(string), original[1].(map[string]any)["id"].(string)}
			for _, id := range ids[:tc.answerCount] {
				builder.call("finding", "answer", id, "--actor", builder.actor, "--text", "The observed result is successful.")
			}
			if tc.name == "other-actor" {
				for _, id := range ids {
					builder.call("finding", "answer", id, "--actor", "human:mark", "--text", "The observed result is successful.")
				}
			}
			handoff, _ := unchangedReviewHandoff(t, builder, task, "evidence")
			if tc.name == "late-answers" {
				for _, id := range ids {
					builder.call("finding", "answer", id, "--actor", builder.actor, "--text", "The observed result is successful.")
				}
			}
			if tc.answerCount != len(ids) {
				reviewer.wantNext("", true, "none", "")
				builder.wantNext("", true, "rework", task)
				return
			}
			peek := reviewer.wantNext("", false, "review", task)
			if p21PathString(t, peek, "result", "review", "stream") != tc.stream || p21PathString(t, peek, "result", "review", "handoff", "id") != handoff {
				t.Fatalf("fresh review has the wrong stream or hand-off: %v", peek)
			}
			for _, f := range p21Path(t, peek, "result", "review", "findings").([]any) {
				finding := f.(map[string]any)
				if finding["open"] != true || len(finding["responses"].([]any)) != 1 {
					t.Fatalf("evidence must be visible and leave the finding open: %v", finding)
				}
			}
			claimed := reviewer.wantNext("", true, "review", task)
			claim := p21PathString(t, claimed, "result", "hold", "id")
			judge.wantNext("", true, "none", "")
			builder.wantNext("", true, "none", "")
			builder.call("rebuild")
			if got := reviewer.wantNext("", true, "review", task); p21PathString(t, got, "result", "hold", "id") != claim {
				t.Fatalf("review claim did not survive replay: %v", got)
			}
			if tc.approve {
				dispositions := []any{}
				for _, id := range ids {
					dispositions = append(dispositions, map[string]any{"finding_id": id, "disposition": "resolved", "reason": "The evidence satisfies the finding"})
				}
				evidenceReviewRound(reviewer, task, tc.stream, "APPROVE", "approved", []any{}, dispositions)
				judge.wantNext("", true, "judge", task)
				builder.wantNext("", true, "none", "")
				return
			}
			// CHANGES can leave earlier majors open without creating new ones.
			evidenceReviewRound(reviewer, task, tc.stream, "CHANGES", "still-changes", []any{}, nil)
			reviewer.wantNext("", true, "none", "")
			capped := builder.wantNext("", true, "none", "")
			if p21PathString(t, capped, "result", "waiting", "kind") != "rework-cap" {
				t.Fatalf("second CHANGES did not count towards the cap: %v", capped)
			}
			builder.call("rework", "allow", task, "--rounds", "1", "--actor", "human:mark", "--reason", "One more fix")
			for _, id := range ids {
				builder.call("finding", "answer", id, "--actor", builder.actor, "--text", "The observed result is successful.")
			}
			unchangedReviewHandoff(t, builder, task, "repeat-old-evidence")
			reviewer.wantNext("", true, "none", "")
			builder.wantNext("", true, "rework", task)
		})
	}
}

func evidenceReviewRound(w loopWorker, task, stream, verdict, key string, findings, dispositions []any) map[string]any {
	w.t.Helper()
	in := map[string]any{"reviewer": map[string]any{"actor": w.actor, "model": "claude/opus-5.5", "session_id": key},
		"stream": stream, "profiles": []string{"code"}, "verdict": verdict, "purpose": "Check the evidence", "verification": "Exercised the public commands", "findings": findings}
	if dispositions != nil {
		in["dispositions"] = dispositions
	}
	input := p21Input(w.t, w.t.TempDir(), "round", in)
	return w.call("review", "record", task, "--input", input, "--actor", "human:courier", "--idempotency-key", key)
}

func configureUnchangedReviewPolicy(t *testing.T, root string) {
	t.Helper()
	path := filepath.Join(root, ".fid.toml")
	raw := string(readP21File(t, path))
	raw = strings.Replace(raw, "[lanes.standard]\n", "[lanes.standard]\nrework_cap=1\n", 1)
	raw += "\n[lanes.assured]\nchecks=['test']\nrework_cap=1\n"
	p22Write(t, root, ".fid.toml", raw)
	closureRun(t, root, "git", "add", ".fid.toml")
	closureRun(t, root, "git", "-c", "user.name=fid test", "-c", "user.email=fid@example.test", "commit", "-qm", "Cap at one")
	closureRun(t, root, "git", "update-ref", "refs/remotes/origin/trunk", "HEAD")
}

func TestFirstLoopUnchangedRework(t *testing.T) {
	t.Parallel()
	for _, evidence := range []bool{false, true} {
		name := "no-evidence"
		if evidence {
			name = "new-evidence"
		}
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			j := newFirstLoop(t, "changes")
			answers := "[]"
			if evidence {
				answers = `[{"finding_id": f["id"], "answer": "The existing focused retry test passes."} for r in context["reviews"]["rounds"] for f in r["findings"] if f["open"]]`
			}
			firstLoopReplaceStub(t, j, "agent", `    Path("change_test.go").write_text`, `    if not first:
        Path(os.environ["LOOP_ANSWERS"]).write_text(json.dumps(`+answers+`))
        Path(os.environ["LOOP_REPORT"]).write_text("Evidence-only rework session.\n")
        sys.exit(0)
    Path("change_test.go").write_text`)
			exit := 1
			if evidence {
				exit = 0
			}
			out := j.run(t, exit)
			w := loopWorker{t, j.binary, j.root, "agent:sol-builder"}
			rounds := p21Path(t, w.call("review", "list", j.task), "result", "rounds").([]any)
			if !evidence {
				if len(rounds) != 1 || !strings.Contains(out, "Evidence-only rework session") {
					t.Fatalf("unchanged session reached another review or lost its report: %s / %v", out, rounds)
				}
				shown := w.call("show", j.task)
				if p21PathString(t, shown, "result", "kept", "mode") != "interrupted" || !strings.Contains(p21PathString(t, shown, "result", "kept", "reason"), "Evidence-only rework session") {
					t.Fatalf("missing interrupted reservation with the report: %v", shown)
				}
				w.wantNext("", false, "resume", j.task)
				return
			}
			if len(rounds) != 3 {
				t.Fatalf("expected CHANGES, fresh approval and judge: %v", rounds)
			}
			first, second := rounds[0].(map[string]any), rounds[1].(map[string]any)
			finding := first["findings"].([]any)[0].(map[string]any)
			if first["verdict"] != "CHANGES" || second["verdict"] != "APPROVE" || first["handoff_id"] == second["handoff_id"] || first["binding"].(map[string]any)["head"] != second["binding"].(map[string]any)["head"] || finding["open"] != false || len(finding["responses"].([]any)) != 1 {
				t.Fatalf("evidence-only rework was not reviewed and resolved on the same head: %v", rounds)
			}
		})
	}
}

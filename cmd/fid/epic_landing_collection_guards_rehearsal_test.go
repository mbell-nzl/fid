//go:build fid_epic_rehearsal

package main

import (
	"context"
	"maps"
	"net/url"
	"reflect"
	"strings"
	"testing"

	"github.com/mbell-nzl/fid/internal/epiclanding"
	"github.com/mbell-nzl/fid/internal/epicwork"
	"github.com/mbell-nzl/fid/internal/github"
	"github.com/mbell-nzl/fid/internal/mergework"
)

func TestPreApprovalRehearsalLandingRefsMoveDuringCheck(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name, want string
		command    string
	}{
		{"default", "binding changed", `ref=refs/remotes/origin/trunk; next=$(git rev-parse HEAD^2)`},
		{"epic", "accounted", `ref=$(git -C "$source" for-each-ref --format="%(refname)" refs/remotes/origin/epic/); next=$(git rev-parse HEAD^1)`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			m := newEpicPermitFixtureWithSetup(t, "human:mark", "assured", "work.go", true, true, true, nil, nil, func(raw string) string {
				// Only the whole-epic check runs on a two-parent commit.
				// Its clone points to the isolated fixture workspace. Move
				// a fetched ref there while this check is executing.
				command := `if [ "$(git rev-list --parents -n 1 HEAD | wc -w)" -eq 3 ]; then source=$(git remote get-url origin); ` + tc.command + `; git -C "$source" update-ref "$ref" "$next"; fi`
				return strings.Replace(raw, "run = ['true']", "run = ['sh','-c','"+command+"']", 1)
			})
			head, base := recordEpicHistoryMerge(t, m), m.request.Base
			pr := landingRemote(t, m, head, base)
			ref, moved := "refs/remotes/origin/trunk", m.request.Head
			if tc.name == "epic" {
				ref, moved = "refs/remotes/origin/"+m.request.Target.Branch, base
			}
			before := startEventCount(t, m.f.workspace)
			plan, err := epicwork.CollectLanding(context.Background(), reviewRunOptions(m.f, m.epic), m.request.Target.RunID, head, base, pr, m.runner(t))
			if actual := identityGit(t, m.f.workspace, "rev-parse", ref); strings.TrimSpace(actual) != moved {
				t.Fatalf("check did not move %s to %s: %s", ref, moved, actual)
			}
			if tc.name == "epic" {
				// A local read must also refuse an unaccounted fetched tip,
				// independent of the in-flight writer's binding comparison.
				if fresh, err := epicwork.LandingPlan(reviewRunOptions(m.f, m.epic), m.request.Target.RunID); err == nil || !strings.Contains(err.Error(), "accounted") {
					t.Fatalf("local landing plan admitted the unaccounted tip: %+v %v", fresh, err)
				}
			}
			if after := startEventCount(t, m.f.workspace); err == nil || !strings.Contains(err.Error(), tc.want) || after != before {
				t.Fatalf("moved %s: want refusal %q and %d events, got %d events, %+v %v", tc.name, tc.want, before, after, plan, err)
			}
		})
	}
}

func TestPreApprovalRehearsalLandingCICollectionGuards(t *testing.T) {
	t.Parallel()
	m := newEpicPermitFixture(t, "assured", "work.go", true, true, true)
	head, base := recordEpicHistoryMerge(t, m), m.request.Base
	pr := landingRemote(t, m, head, base)
	o := reviewRunOptions(m.f, m.epic)
	runID := m.request.Target.RunID
	collect := func(runner github.Runner) (epiclanding.Evidence, error) {
		return epicwork.CollectLanding(context.Background(), o, runID, head, base, pr, runner)
	}
	// Establish only the local check, while draft CI is still running.
	workflow := m.remote["actions/runs/23"].(map[string]any)
	workflow["status"], workflow["conclusion"] = "in_progress", ""
	waiting, err := collect(m.runner(t))
	if err != nil || waiting.State != "waiting-ci" || waiting.CICurrent || len(waiting.Records) != 1 || len(waiting.MissingChecks) != 0 {
		t.Fatalf("waiting for CI: %+v %v", waiting, err)
	}
	workflow["status"], workflow["conclusion"] = "completed", "success"
	before := startEventCount(t, m.f.workspace)
	refuse := func(runner github.Runner, want string) {
		t.Helper()
		plan, err := collect(runner)
		if err == nil || !strings.Contains(err.Error(), want) || startEventCount(t, m.f.workspace) != before {
			t.Fatalf("expected refusal %q without a new receipt: %+v %v", want, plan, err)
		}
		fresh, err := epicwork.LandingPlan(o, runID)
		if err != nil || fresh.CICurrent || !reflect.DeepEqual(fresh.Records, waiting.Records) {
			t.Fatalf("refusal changed recorded evidence: %+v %v", fresh, err)
		}
	}
	for _, branch := range []string{"trunk", m.request.Target.Branch} {
		path := "rules/branches/" + url.PathEscape(branch) + "?per_page=100"
		original := m.remote[path]
		m.remote[path] = []any{[]map[string]any{}}
		refuse(m.runner(t), "branch "+branch+" lacks active no-bypass")
		m.remote[path] = original
	}

	// Change one remote fact only after the tested commit has been read.
	// Every initial observation, including the CI attestation, is green.
	for _, tc := range []struct {
		key, want string
		replace   func(any) any
	}{
		{"git/ref/heads/trunk", "default branch tip changed", func(any) any { return practiceBranchRef("trunk", m.request.Head) }},
		{"git/ref/heads/" + url.PathEscape(m.request.Target.Branch), "epic branch tip changed", func(any) any {
			return practiceBranchRef(m.request.Target.Branch, base)
		}},
		{"pr", "landing PR changed during CI observation", func(original any) any {
			changed := maps.Clone(original.(map[string]any))
			changed["body"] = "The draft changed while CI was being observed."
			return changed
		}},
		{"pr", "landing requires an open draft", func(original any) any {
			changed := maps.Clone(original.(map[string]any))
			changed["isDraft"] = false
			return changed
		}},
	} {
		original := m.remote[tc.key]
		runner := m.runner(t)
		changed := false
		refuse(func(ctx context.Context, args, env []string) github.Result {
			result := runner(ctx, args, env)
			if len(args) > 5 && args[5] == "repos/"+practiceRepo+"/git/commits/"+practiceTestedCommit {
				m.remote[tc.key], changed = tc.replace(original), true
			}
			return result
		}, tc.want)
		if !changed {
			t.Fatalf("remote fact %s never changed", tc.key)
		}
		m.remote[tc.key] = original
	}

	// The same draft can be collected when all facts agree.
	green, err := collect(m.runner(t))
	if err != nil || !green.CICurrent || len(green.Records) != 2 || startEventCount(t, m.f.workspace) != before+1 {
		t.Fatalf("green CI refused: %+v %v", green, err)
	}
	// A later failed attempt on the same head must refuse a fresh
	// collection. An offline plan still describes the last recorded success.
	workflow["run_attempt"], workflow["conclusion"] = 2, "failure"
	if _, err := collect(m.runner(t)); err == nil || !strings.Contains(err.Error(), "no successful completion") || startEventCount(t, m.f.workspace) != before+1 {
		t.Fatalf("failed CI rerun admitted: %v", err)
	}
	offline, err := epicwork.LandingPlan(o, runID)
	if err != nil || !offline.CICurrent || !reflect.DeepEqual(offline, green) {
		t.Fatalf("offline plan lost its last successful observation: %+v %v", offline, err)
	}
}

func TestPreApprovalRehearsalLandingDefaultMovesWhileCIWaits(t *testing.T) {
	t.Parallel()
	m := newEpicPermitFixture(t, "assured", "work.go", true, true, true)
	head, base := recordEpicHistoryMerge(t, m), m.request.Base
	pr := landingRemote(t, m, head, base)
	o := reviewRunOptions(m.f, m.epic)
	newer := practiceHistoryCommit(t, m, base+"^{tree}", "Independent default advance", base)
	workflowPath := "actions/runs?head_sha=" + head + "&per_page=100&page=1&branch=" + url.QueryEscape(m.request.Target.Branch) + "&event=pull_request"
	m.remote[workflowPath] = map[string]any{"total_count": 0, "runs": []any{}}
	runner := m.runner(t)
	fetched := false
	before := startEventCount(t, m.f.workspace)
	plan, err := epicwork.CollectLanding(t.Context(), o, m.request.Target.RunID, head, base, pr, func(ctx context.Context, args, env []string) github.Result {
		response := runner(ctx, args, env)
		if len(args) > 5 && args[5] == "repos/"+practiceRepo+"/"+workflowPath {
			identityGit(t, m.f.workspace, "update-ref", "refs/remotes/origin/trunk", newer)
			m.greenDefault(t, newer)
			fetched = true
		}
		return response
	})
	if !fetched || err != nil || plan.State != "not-due" || plan.Binding != nil || plan.CICurrent {
		t.Fatalf("advanced default while CI waited should return not-due without a binding: fetched=%v, %+v %v", fetched, plan, err)
	}
	if after := startEventCount(t, m.f.workspace); after != before+1 {
		t.Fatalf("only the check before the fetch should be recorded: %d -> %d", before, after)
	}
}

func TestPreApprovalRehearsalLandingStoppedRunRefusesEvidence(t *testing.T) {
	t.Parallel()
	m := newEpicPermitFixtureWithSetup(t, "human:mark", "assured", "work.go", true, true, true, nil, func(f *statusFixture, epic, _ string) {
		lifecycleResult(t, f.run("--json", "epic", "validation", "add", epic, "--claim", "Check the combined epic", "--verifier", "check:unit", "--actor", "human:mark", "--idempotency-key", "landing-check"), "epic.validation.add")
	})
	head, base := recordEpicHistoryMerge(t, m), m.request.Base
	pr := landingRemote(t, m, head, base)
	o := reviewRunOptions(m.f, m.epic)
	o.IdempotencyKey = "stopped-landing-verify"
	runID := m.request.Target.RunID
	initial, err := epicwork.LandingPlan(o, runID)
	if err != nil || initial.State != "collect" || initial.Binding == nil {
		t.Fatalf("finished epic must be eligible for evidence before the stop: %+v %v", initial, err)
	}

	key := "actions/runs?head_sha=" + base + "&per_page=100&page=1&branch=trunk&event=push"
	runs := m.remote[key].(map[string]any)["runs"].([]github.WorkflowRun)
	runs[0].Conclusion = "failure"
	if err := mergework.VerifyEpicRunForWork(t.Context(), m.options, m.epic, runID, m.runner(t)); err == nil || !strings.Contains(err.Error(), "default branch CI is not green") {
		t.Fatalf("red default CI must stop the run: %v", err)
	}
	runs[0].Conclusion, runs[0].Attempt = "success", 2
	assertRunStopped(t, m, "default branch CI", "fid merge clear")
	before := startEventCount(t, m.f.workspace)
	refuse := func(name string, err error) {
		t.Helper()
		if err == nil || !strings.Contains(err.Error(), "default branch CI") || startEventCount(t, m.f.workspace) != before {
			t.Errorf("%s on stopped run must refuse without recording evidence: %v", name, err)
		}
	}
	_, err = epicwork.LandingPlan(o, runID)
	refuse("plan", err)
	_, err = epicwork.CollectLanding(t.Context(), o, runID, head, base, pr, m.runner(t))
	refuse("collect", err)
	_, err = epicwork.Verify(t.Context(), o)
	refuse("verify", err)
	person := o
	person.Actor, person.ValidationID, person.Reason, person.IdempotencyKey = "human:mark", "V1", "Reviewed", "stopped-landing-pass"
	_, err = epicwork.Pass(person)
	refuse("pass", err)

	lifecycleResult(t, m.f.run("--json", "merge", "clear", "--actor", "human:mark", "--reason", "Investigated the failed CI"), "merge.clear")
	plan, err := epicwork.CollectLanding(t.Context(), o, runID, head, base, pr, m.runner(t))
	if err != nil || !plan.CICurrent || len(plan.MissingChecks) != 0 || len(plan.Records) != 2 {
		t.Fatalf("cleared run should collect on the same tips: %+v %v", plan, err)
	}
	if _, err := epicwork.Verify(t.Context(), o); err != nil {
		t.Fatalf("cleared run should verify: %v", err)
	}
	if _, err := epicwork.Pass(person); err != nil {
		t.Fatalf("cleared run should accept a person pass: %v", err)
	}
}

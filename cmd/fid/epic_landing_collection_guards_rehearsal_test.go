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

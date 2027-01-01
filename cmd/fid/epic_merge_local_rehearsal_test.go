//go:build fid_epic_rehearsal

package main

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/mbell-nzl/fid/internal/github"
	"github.com/mbell-nzl/fid/internal/gittest"
	"github.com/mbell-nzl/fid/internal/mergework"
)

func TestPreApprovalRehearsalEpicMergeLanes(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		lane, path string
		primary    bool
		reviews    int
	}{
		{"routine", "notes.md", false, 1}, {"standard", "work.go", true, 2},
	} {
		t.Run(tc.lane, func(t *testing.T) {
			t.Parallel()
			m := newEpicPermitFixture(t, tc.lane, tc.path, tc.primary, false, true)
			// Neither lower lane needs a rollback section or an individual approval.
			m.remote["pr"].(map[string]any)["body"] = "Reviewed change"
			permit := m.permit(t)
			if permit.Lane != tc.lane || len(permit.ReviewIDs) != tc.reviews {
				t.Fatalf("wrong lane or reviews: %+v", permit)
			}
			ctx := context.Background()
			attempt, err := mergework.RecordEpicMergeAttempt(ctx, m.options, permit, m.runner(t))
			if err != nil {
				t.Fatal(err)
			}
			m.mergedResponse(attempt)
			observed, err := mergework.ObserveEpicMerge(ctx, m.options, attempt.ID, m.runner(t))
			if err != nil || !observed.InEpic {
				t.Fatalf("merge observation: %+v, %v", observed, err)
			}
			for _, args := range [][]string{{"issue", "list", "--status", "in_epic"}, {"issue", "get", m.task}} {
				out := m.f.run(args...)
				if out.err != nil || !strings.Contains(out.stdout, "● "+m.task) || !strings.Contains(out.stdout, "in the epic") {
					t.Errorf("issue state %v: %#v", args, out)
				}
			}
		})
	}
}

func TestPreApprovalRehearsalEpicMergeMissingReviews(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name                                        string
		primary, separate, judge, waiver, policyOff bool
		want                                        string
	}{
		{"primary missing", false, false, false, false, false, "primary review"},
		{"separate missing", true, false, false, false, false, "separate review"},
		{"judge missing", true, true, false, false, false, "judge's MERGE"},
		{"separate review policy off", true, false, true, false, true, "separate review"},
		{"waiver cannot replace separate review", true, false, false, true, false, "separate review"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			m := newEpicPermitFixture(t, "assured", "work.go", tc.primary, tc.separate, tc.judge, func(raw string) string {
				if tc.policyOff {
					return strings.Replace(raw, "[lanes.assured]", "[lanes.assured]\nseparate_review = false", 1)
				}
				return raw
			})
			if tc.waiver {
				waiveSuccess(t, waiveForTest(m.f, m.task, m.task+"\n", true, "--lane", "standard", "--idempotency-key", "waiver"))
				in := judgeInput("MERGE")
				delete(in, "lane_raise")
				lifecycleResult(t, recordReviewTask(t, m.f, in, "judge", "agent:sol-judge", m.task), "review.record")
			}
			m.refuseInitial(t, tc.want)
		})
	}
}

func TestPreApprovalRehearsalEpicMergeProtectedPaths(t *testing.T) {
	t.Parallel()
	for _, path := range []string{"protected/rule.go", ".fid.toml", ".github/workflows/new.yml", "Makefile", ".github/scripts/ci_tests.py", "non-text\nname"} {
		t.Run(path, func(t *testing.T) {
			t.Parallel()
			hard := strings.HasPrefix(path, "protected/") || path == ".fid.toml" || strings.Contains(path, "\n")
			m := newEpicPermitFixture(t, "assured", path, !hard, !hard, !hard)
			want := "protected path"
			if strings.Contains(path, "\n") {
				want = "unsupported changed path"
			}
			m.refuseInitial(t, want)
		})
	}
}

func TestPreApprovalRehearsalEpicMergeRequestIdentity(t *testing.T) {
	t.Parallel()
	m := newEpicPermitFixture(t, "routine", "notes.md", false, false, true)
	original := m.request
	for _, change := range []func(*mergework.EpicMergeRequest){
		func(r *mergework.EpicMergeRequest) { r.HandoffID = "HOF-other" },
		func(r *mergework.EpicMergeRequest) { r.PR = "https://github.com/example/practice/pull/64" },
		func(r *mergework.EpicMergeRequest) { r.Head = r.Base },
		func(r *mergework.EpicMergeRequest) { r.Base = r.Head },
		func(r *mergework.EpicMergeRequest) { r.Target.Branch = "trunk" },
		func(r *mergework.EpicMergeRequest) { r.Target.RunID = "RUN-other" },
	} {
		m.request = original
		change(&m.request)
		m.refuseInitial(t, "epic merge request differs", "current epic run and target")
	}
	m.request = original
	m.options.Actor = "human:mark"
	m.refuseInitial(t, "agent work actor")
}

func TestPreApprovalRehearsalEpicMergeRechecksLedger(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name, want string
		change     func(*testing.T, *epicPermitFixture)
	}{
		{"withdrawn", "withdrawn", func(t *testing.T, m *epicPermitFixture) {
			lifecycleResult(t, m.f.run("--json", "epic", "withdraw", m.epic, "--actor", "human:mark", "--reason", "Stop the run"), "epic.withdraw")
		}},
		{"changed plan", "criteria changed", func(t *testing.T, m *epicPermitFixture) { addPlanCriterion(t, m.f, m.task, "Changed requirement", 1) }},
		{"held", "held", func(t *testing.T, m *epicPermitFixture) {
			lifecycleResult(t, m.f.run("--json", "hold", m.task, "--actor", "human:mark", "--reason", "Wait"), "task.hold")
		}},
		{"epic tip", "base differs", func(t *testing.T, m *epicPermitFixture) {
			identityGit(t, m.f.workspace, "update-ref", "refs/remotes/origin/"+m.request.Target.Branch, m.request.Head)
		}},
		{"protected list changed", "protected paths changed", func(t *testing.T, m *epicPermitFixture) {
			m.changeDefaultPolicy(t, func(raw string) string {
				return strings.Replace(raw, `"protected/**"`, `"protected/**", "other/**"`, 1)
			})
		}},
		{"new check", "checks unsatisfied", func(t *testing.T, m *epicPermitFixture) {
			sha := m.changeDefaultPolicy(t, func(raw string) string {
				return strings.ReplaceAll(raw, "checks = ['unit']", "checks = ['unit', 'new']") + "\n[checks.new]\nrun = ['true']\ntimeout = '1m'\n"
			})
			m.greenDefault(t, sha)
		}},
		{"new protected definition", "protected path", func(t *testing.T, m *epicPermitFixture) {
			sha := m.changeDefaultPolicy(t, func(raw string) string {
				return strings.Replace(raw, "defined_by = ['Makefile']", "defined_by = ['Makefile', 'work.go']", 1)
			})
			m.greenDefault(t, sha)
		}},
		{"project stop", "automatic merges stopped", func(t *testing.T, m *epicPermitFixture) { m.stopAutomaticMerges(t) }},
		{"review changes", "in-review", func(t *testing.T, m *epicPermitFixture) {
			in := reviewInput()
			in["verdict"] = "CHANGES"
			in["findings"] = []any{map[string]any{"profile": "code", "severity": "major", "summary": "Missing behavior", "location": nil, "evidence": "A required case fails", "fix": "Fix the behavior"}}
			lifecycleResult(t, recordReviewTask(t, m.f, in, "new-finding", "agent:reviewer", m.task), "review.record")
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			m := newEpicPermitFixture(t, "assured", "work.go", true, true, true)
			permit := m.permit(t)
			tc.change(t, m)
			m.refuseRecheck(t, permit, tc.want)
		})
	}
}

func TestPreApprovalRehearsalEpicMergeRaisedLaneFloor(t *testing.T) {
	t.Parallel()
	m := newEpicPermitFixture(t, "standard", "work.go", true, false, true)
	permit := m.permit(t)
	if permit.Lane != "standard" || len(permit.ReviewIDs) != 2 {
		t.Fatalf("expected a Standard permit with primary review and judge: %+v", permit)
	}

	// Main now requires Assured review for this path. Keep the hand-off,
	// checks, reviews and epic tip unchanged, with green CI on the new main.
	sha := m.changeDefaultPolicy(t, func(raw string) string {
		return strings.Replace(raw, "[lanes.assured]", "[lanes.assured]\npaths = ['work.go']", 1)
	})
	m.greenDefault(t, sha)
	t.Run("recheck", func(t *testing.T) {
		m.refuseRecheck(t, permit, "lane no longer meets the path floor")
	})
	t.Run("fresh request", func(t *testing.T) {
		m.refuseInitial(t, "lane no longer meets the path floor")
	})
}

func (m *epicPermitFixture) changeDefaultPolicy(t *testing.T, change func(string) string) string {
	t.Helper()
	return changeDefaultPolicyAt(t, m.f, m.request.Base, change)
}

func changeDefaultPolicyAt(t *testing.T, f *statusFixture, base string, change func(string) string) string {
	t.Helper()
	root := gittest.AddWorktree(t, f.workspace)
	identityGit(t, root, "checkout", "--detach", base)
	path := filepath.Join(root, ".fid.toml")
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	writeBackupTestFile(t, path, change(string(raw)))
	sha := policyCommit(t, root)
	identityGit(t, root, "update-ref", "refs/remotes/origin/trunk", sha)
	return sha
}

func (m *epicPermitFixture) stopAutomaticMerges(t *testing.T) {
	t.Helper()
	other := *m.f
	other.workspace = gittest.AddWorktree(t, m.f.workspace)
	identityGit(t, other.workspace, "checkout", "--detach", m.request.Base)
	created, _ := lifecycleResult(t, other.run("--json", "issue", "create", "--kind", "task", "--lane", "routine", "--title", "Unrelated work", "--actor", "human:mark", "--idempotency-key", "other-task"), "issue.create")
	task := created["issue"].(map[string]any)["id"].(string)
	claimed, _ := lifecycleResult(t, other.run("--json", "next", "--claim", "--actor", "agent:builder2", "--model", "codex/gpt-6.1-sol"), "next.claim")
	hold := claimed["hold"].(map[string]any)["id"].(string)
	lifecycleResult(t, other.run("--json", "start", "--hold", hold, "--actor", "agent:builder2", "--idempotency-key", "other-start"), "task.start")
	head := reportCommit(t, &other, "other.md")
	lifecycleResult(t, other.run("--json", "check", "--hold", hold, "--actor", "agent:builder2", "--idempotency-key", "other-check"), "check.execute")
	lifecycleResult(t, other.run("--json", "handoff", "--hold", hold, "--actor", "agent:builder2", "--idempotency-key", "other-handoff", "--pr", "https://github.com/example/practice/pull/64"), "task.handoff")
	in := judgeInput("MERGE")
	delete(in, "lane_raise")
	lifecycleResult(t, recordReviewTask(t, &other, in, "other-judge", "agent:sol-judge", task), "review.record")
	shown, _ := lifecycleResult(t, other.run("--json", "show", task), "issue.show")
	handoff := shown["handoff"].(map[string]any)
	confirmAutomaticIntent(t, &other, task, handoff)
	o, merged, pr := observeAutomaticFixture(t, &other, task, handoff, head)
	ci := completedCI(pr)
	ci.Runs[0].URL = "https://github.com/example/practice/actions/runs/101"
	if _, err := mergework.RecordCI(o, merged.ID, pr.BaseRepository, ci); err != nil {
		t.Fatal(err)
	}
}

func (m *epicPermitFixture) permit(t *testing.T) mergework.EpicMergePermit {
	t.Helper()
	permit, err := mergework.PrepareEpicMerge(context.Background(), m.options, m.request, m.runner(t))
	if err != nil {
		t.Fatalf("eligible merge refused: %v", err)
	}
	return permit
}

func (m *epicPermitFixture) refuseInitial(t *testing.T, wants ...string) {
	t.Helper()
	before := startEventCount(t, m.f.workspace)
	_, err := mergework.PrepareEpicMerge(context.Background(), m.options, m.request, func(context.Context, []string, []string) github.Result {
		t.Fatal("ineligible local merge contacted GitHub")
		return github.Result{}
	})
	assertEpicMergeRefusal(t, err, wants...)
	if startEventCount(t, m.f.workspace) != before {
		t.Fatal("refusal wrote an event")
	}
}

func (m *epicPermitFixture) refuseRecheck(t *testing.T, permit mergework.EpicMergePermit, wants ...string) {
	t.Helper()
	before := startEventCount(t, m.f.workspace)
	err := mergework.RecheckEpicMerge(context.Background(), m.options, permit, m.runner(t), func(mergework.EpicMergePermit) error {
		t.Fatal("changed permission dispatched a merge attempt")
		return nil
	})
	assertEpicMergeRefusal(t, err, wants...)
	if startEventCount(t, m.f.workspace) != before {
		t.Fatal("refusal wrote an event")
	}
}

func assertEpicMergeRefusal(t *testing.T, err error, wants ...string) {
	t.Helper()
	for _, want := range wants {
		if err != nil && strings.Contains(err.Error(), want) {
			return
		}
	}
	t.Fatalf("expected epic merge refusal mentioning %v, got %v", wants, err)
}

func TestPreApprovalRehearsalEpicMergeProtectsTargetCheckDefinitions(t *testing.T) {
	t.Parallel()
	// The run started when work.go was a file defining a check. Main removed
	// that definition before hand-off. The epic still has the older version,
	// so its own check-defining file must remain protected.
	m := newEpicPermitFixtureWithMainMove(t, "assured", "work.go", true, true, true, func(f *statusFixture, base string) {
		changeDefaultPolicyAt(t, f, base, func(raw string) string {
			return strings.Replace(raw, "defined_by = ['Makefile', 'work.go']", "defined_by = ['Makefile']", 1)
		})
	}, func(raw string) string {
		return strings.Replace(raw, "defined_by = ['Makefile']", "defined_by = ['Makefile', 'work.go']", 1)
	})
	m.refuseInitial(t, "protected path")
}

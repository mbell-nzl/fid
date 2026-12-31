package loops

import (
	"os"
	"slices"
	"testing"

	"github.com/mbell-nzl/fid/internal/config"
	"github.com/mbell-nzl/fid/internal/handoffrecord"
	"github.com/mbell-nzl/fid/internal/policy"
	"github.com/mbell-nzl/fid/internal/reviewrecord"
)

func TestIntegrationRequiredForSuiteInputs(t *testing.T) {
	t.Parallel()
	effective := repositoryPolicy(t)
	for _, test := range []struct {
		path     string
		required bool
	}{
		{"cmd/fid/main.go", true}, {"cmd/fid/integration/testdata/first-loop-stub.py", true},
		{"internal/journal/testdata/removed-families.txt", true}, {"migrations/0001_baseline.sql", true},
		{"go.mod", true}, {"go.sum", true}, {"loops/loop.py", true},
		{"loops/prompts/builder.md", true}, {"loops/prompts/reviewer.md", true}, {"loops/prompts/judge.md", true},
		{"docs/specs/LOOP_CONTRACT.md", true}, {"docs/recipes/v1-stuck-task.md", true},
		{"README.md", false}, {"docs/adr/0013-reset-fid-to-a-ledger-with-receipts.md", false},
	} {
		t.Run(test.path, func(t *testing.T) {
			paths := []string{test.path}
			floor, err := policy.ComputeFloor(effective, paths)
			if err != nil {
				t.Fatal(err)
			}
			// Exercise the actual policy at each one-file change's lowest lane.
			names, err := policy.Required(effective, *floor.Lane, "fixture-task", paths)
			if err != nil {
				t.Fatal(err)
			}
			if got := slices.Contains(names, "integration"); got != test.required {
				t.Fatalf("%s-only change in lane %s requires %v; integration required = %t, want %t", test.path, *floor.Lane, names, got, test.required)
			}
		})
	}
}

func TestTestAdequacyRequiredForRepositoryTests(t *testing.T) {
	t.Parallel()
	effective := repositoryPolicy(t)
	for _, test := range []struct {
		path     string
		required bool
	}{
		{"internal/example_test.go", true}, {"internal/example.go", true},
		{"cmd/fid/example.go", true},
		{"internal/example/testdata/fixture.json", true},
		{"loops/selftest.py", true}, {"loops/selftest_stubs.py", true},
		{"loops/selftest_leftovers.py", true},
		{"loops/loop.py", true}, {"loops/loop_merge.py", true},
		{".github/scripts/test_ci_tests.py", true},
		{".github/scripts/test_new_check.py", true}, {".github/scripts/ci_tests.py", true},
		{"docs/guide.md", false},
	} {
		t.Run(test.path, func(t *testing.T) {
			for _, lane := range []string{"routine", "standard", "assured"} {
				profiles, err := reviewrecord.RequiredProfiles(handoffrecord.Record{
					Lane: lane, ChangedPaths: []string{test.path},
				}, effective)
				if err != nil {
					t.Fatal(err)
				}
				var want []string
				if lane != "routine" {
					want = append(want, "code")
				}
				if test.required {
					want = append(want, "test-adequacy")
				}
				if !slices.Equal(profiles, want) {
					t.Errorf("%s-only change in lane %s requires profiles %v, want %v", test.path, lane, profiles, want)
				}
			}
		})
	}
}

func TestRepositoryLaneFloors(t *testing.T) {
	t.Parallel()
	effective := repositoryPolicy(t)
	for _, test := range []struct {
		path string
		lane string
	}{
		{"loops/loop.py", "assured"},
		{"loops/loop_merge.py", "assured"},
		{"loops/loop_disk.py", "assured"},
		{"loops/loop_epic.py", "assured"},
		{"loops/prompts/builder.md", "assured"},
		{"internal/epicplan/record.go", "assured"},
		{"internal/epicrun/record.go", "assured"},
		{"internal/epicrun/disabled.go", "assured"},
		{"internal/epicwork/write.go", "assured"},
		{"cmd/fid/epic.go", "assured"},
		{"cmd/fid/epic_verify.go", "assured"},
		{"internal/next/next.go", "assured"},
		{"AGENTS.md", "assured"},
		{"CLAUDE.md", "assured"},
		{".agents/skills/build/SKILL.md", "assured"},
		{"docs/specs/LOOP_CONTRACT.md", "assured"},
		{"internal/holdwork/accept.go", "assured"},
		{"internal/workrecord/allowance.go", "assured"},
		{"internal/epicrecord/epic.go", "assured"},
		{"internal/completionrecord/record.go", "assured"},
		{"internal/mergehold/write.go", "assured"},
		{"internal/questions/questions.go", "assured"},
		{"internal/decisionview/approval.go", "assured"},
		{"internal/policysnapshot/snapshot.go", "assured"},
		{"internal/config/policy_config.go", "assured"},
		{"internal/config/accept_build.go", "assured"},
		{"internal/config/accepted_build.go", "assured"},
		{"internal/config/accepted_build_digest.go", "assured"},
		{"internal/config/accepted_build_test.go", "assured"},
		{"internal/config/ledger_access.go", "assured"},
		{"internal/config/ledger_access_test.go", "assured"},
		{"internal/issues/lane.go", "assured"},
		{"internal/issues/transition.go", "assured"},
		{"internal/issues/work.go", "assured"},
		{"internal/issues/move.go", "assured"},
		{".codex/config.toml", "assured"},
		{".codex/agents/reviewer.toml", "assured"},
		{".claude/agents/reviewer.md", "assured"},
		{".claude/skills/build", "assured"},
		{"RESET.md", "assured"},
		{"docs/briefs/FID-8f65bb.md", "routine"},
		{"docs/recipes/rules-need-mark.md", "routine"},
		{"internal/holds/holds.go", "standard"},
		{"internal/project/repository.go", "standard"},
		{"internal/status/status.go", "standard"},
		{"internal/show/show.go", "standard"},
		{"internal/issues/detail.go", "standard"},
		{"internal/config/config.go", "standard"},
		{"cmd/fid/main.go", "standard"},
		{"loops/README.md", "routine"},
		{"loops/selftest.py", "standard"},
	} {
		t.Run(test.path, func(t *testing.T) {
			floor, err := policy.ComputeFloor(effective, []string{test.path})
			if err != nil {
				t.Fatal(err)
			}
			if floor.Lane == nil {
				t.Fatal("missing lane floor for a one-file change")
			}
			if *floor.Lane != test.lane {
				t.Errorf("%s-only change has lane floor %s, want %s", test.path, *floor.Lane, test.lane)
			}
		})
	}
}

func repositoryPolicy(t *testing.T) policy.Effective {
	t.Helper()
	raw, err := os.ReadFile("../.fid.toml")
	if err != nil {
		t.Fatal(err)
	}
	file, err := config.DecodeProject(raw)
	if err != nil {
		t.Fatal(err)
	}
	return policy.Resolve(file)
}

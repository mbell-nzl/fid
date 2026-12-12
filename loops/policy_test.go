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
	raw, err := os.ReadFile("../.fid.toml")
	if err != nil {
		t.Fatal(err)
	}
	file, err := config.DecodeProject(raw)
	if err != nil {
		t.Fatal(err)
	}
	effective := policy.Resolve(file)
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
	raw, err := os.ReadFile("../.fid.toml")
	if err != nil {
		t.Fatal(err)
	}
	file, err := config.DecodeProject(raw)
	if err != nil {
		t.Fatal(err)
	}
	effective := policy.Resolve(file)
	for _, test := range []struct {
		path     string
		required bool
	}{
		{"internal/example_test.go", true}, {"internal/example.go", false},
		{"internal/example/testdata/fixture.json", true},
		{"loops/selftest.py", true}, {"loops/selftest_stubs.py", true},
		{"loops/selftest_leftovers.py", true}, {"loops/loop.py", false},
		{".github/scripts/test_ci_tests.py", true},
		{".github/scripts/test_new_check.py", true}, {".github/scripts/ci_tests.py", false},
	} {
		t.Run(test.path, func(t *testing.T) {
			for _, lane := range []string{"routine", "standard", "assured"} {
				profiles, err := reviewrecord.RequiredProfiles(handoffrecord.Record{
					Lane: lane, ChangedPaths: []string{test.path},
				}, effective)
				if err != nil {
					t.Fatal(err)
				}
				if got := slices.Contains(profiles, "test-adequacy"); got != test.required {
					t.Errorf("%s-only change in lane %s requires profiles %v; test adequacy required = %t, want %t", test.path, lane, profiles, got, test.required)
				}
			}
		})
	}
}

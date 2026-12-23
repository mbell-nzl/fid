package main

import (
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/mbell-nzl/fid/internal/gittest"
)

// These subprocess fixtures exercise the same runner every validation target
// uses. They run in make test too, so a missing-test green cannot regress.
func TestNamedCheckRunnerRequiresEveryNamedTestToRunAndPass(t *testing.T) {
	t.Parallel()
	runner, err := filepath.Abs("../../.github/scripts/named_test.py")
	if err != nil {
		t.Fatal(err)
	}
	gittest.TrackInputs(t, filepath.Dir(runner))
	pycache := t.TempDir()
	for _, tc := range []struct {
		name, body, extra string
		tests             []string
		pass              bool
	}{
		{"missing", "", "", []string{"TestWanted"}, false},
		{"skipped", `t.Skip("unavailable")`, "", []string{"TestWanted"}, false},
		{"failing", `t.Fatal("broken")`, "", []string{"TestWanted"}, false},
		{"passing", "", "", []string{"TestWanted"}, true},
		{"one of two missing", "", "", []string{"TestWanted", "TestMissing"}, false},
		{"both passing", "", "func TestSecond(t *testing.T) {}", []string{"TestWanted", "TestSecond"}, true},
		{"prefix is not a match", "", "", []string{"TestWant"}, false},
		{"package fails after test passes", "", "func TestMain(m *testing.M) { m.Run(); os.Exit(1) }", []string{"TestWanted"}, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			root := t.TempDir()
			writeBackupTestFile(t, filepath.Join(root, "go.mod"), "module fixture\n\ngo 1.26\n")
			source := "package fixture\nimport (\"testing\"; \"os\")\nvar _ = os.Exit\nvar _ = testing.Short\n"
			if tc.name != "missing" {
				source += "func TestWanted(t *testing.T) {" + tc.body + "}\n"
			}
			writeBackupTestFile(t, filepath.Join(root, "fixture_test.go"), source+tc.extra)
			cmd := exec.CommandContext(t.Context(), "python3", append([]string{runner, "."}, tc.tests...)...)
			cmd.Dir = root
			cmd.Env = append(cmd.Environ(), "PYTHONPYCACHEPREFIX="+pycache)
			out, err := cmd.CombinedOutput()
			if (err == nil) != tc.pass {
				t.Fatalf("runner = %v, want pass=%v\n%s", err, tc.pass, out)
			}
			message := "named tests passed:"
			if !tc.pass {
				message = "named tests failed:"
			}
			if !strings.Contains(string(out), message) {
				t.Fatalf("missing runner diagnostic %q: %s", message, out)
			}
			switch tc.name {
			case "missing", "skipped", "one of two missing", "prefix is not a match":
				if !strings.Contains(string(out), "named tests failed: go exit=0;") {
					t.Fatalf("expected the runner to reject a successful Go process: %s", out)
				}
			}
		})
	}
}

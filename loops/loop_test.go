package loops

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/mbell-nzl/fid/internal/gittest"
)

func TestV9LoopSelftest(t *testing.T) {
	t.Parallel()
	gittest.TrackInputs(t, ".", "../docs/specs/LOOP_CONTRACT.md", "../.github/workflows/ci.yml")
	cmd := exec.CommandContext(t.Context(), "sh", "selftest.sh")
	cmd.Env = append(cmd.Environ(),
		"XDG_CONFIG_HOME="+t.TempDir(),
		"PYTHONPYCACHEPREFIX="+t.TempDir(),
		// Read the setting explicitly so Go tracks it as a test cache input.
		"FID_SELFTEST_JOBS="+os.Getenv("FID_SELFTEST_JOBS"),
	)
	output, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("loop selftest: %v\n%s", err, output)
	}
	// Keep Python's test count and elapsed time in verbose/JSON test logs.
	t.Logf("loop selftest:\n%s", output)
}

// Replace only the test cases. Run the real shell entry point and Python runner.
const selftestProbe = `import os
from pathlib import Path
import signal
import time
import unittest
from selftest_runner import main

class Probe(unittest.TestCase):
    def run(self, result=None):
        if self._testMethodName == "test_a":
            if MODE == "missing":
                return result
            if MODE == "wrong":
                return Probe("test_b").run(result)
            if MODE == "repeated":
                super().run(result)
        return super().run(result)

    def setUp(self):
        Path(self._testMethodName + ".pid").write_text(str(os.getpid()))

    def wait_for_peer(self, worker, peer):
        Path(worker + ".ready").touch()
        ready = Path(peer + ".ready")
        deadline = time.monotonic() + 15
        while not ready.exists():
            if time.monotonic() >= deadline:
                self.fail(f"{peer} did not start")
            time.sleep(0.02)

    def test_a(self):
        if MODE == "overlap":
            self.wait_for_peer("first worker", "second worker")
        if MODE == "failure":
            print("output from failing test")
            self.fail("deliberate assertion failure")
        if MODE == "crash":
            os._exit(73)
        if MODE == "killed":
            os.kill(os.getpid(), signal.SIGKILL)
        if MODE == "exit-zero":
            os._exit(0)
        if MODE == "skip":
            self.skipTest("deliberately skipped")

    def test_b(self):
        if MODE == "overlap":
            self.wait_for_peer("second worker", "first worker")
        if MODE == "later-failure":
            print("output from second worker's failing test")
            self.fail("deliberate second worker assertion failure")

    def test_c(self):
        pass

    def test_d(self):
        pass

    def test_e(self):
        pass

MODE = os.environ["SELFTEST_PROBE_MODE"]
if MODE == "empty":
    del Probe
elif MODE == "duplicate":
    ProbeAlias = Probe

if __name__ == "__main__":
    main()
`

func TestLoopSelftestWorkerCount(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name, jobs string
		want       int
	}{
		{name: "default", want: 4},
		{name: "two", jobs: "2", want: 2},
		{name: "one", jobs: "1", want: 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			root, output, err := runSelftestProbe(t, tc.jobs, "")
			if err != nil {
				t.Fatalf("selftest: %v\n%s", err, output)
			}
			pids := map[string]bool{}
			for _, name := range []string{"test_a", "test_b", "test_c", "test_d", "test_e"} {
				pid, err := os.ReadFile(filepath.Join(root, name+".pid"))
				if err != nil {
					t.Fatal(err)
				}
				pids[string(pid)] = true
			}
			if len(pids) != tc.want {
				t.Fatalf("ran in %d test processes, want %d\n%s", len(pids), tc.want, output)
			}
		})
	}
}

func TestLoopSelftestWorkersOverlap(t *testing.T) {
	t.Parallel()
	// Each worker must see the other's signal before its test can pass.
	_, output, err := runSelftestProbe(t, "2", "overlap")
	if err != nil {
		t.Fatalf("selftest workers did not complete together: %v\n%s", err, output)
	}
}

func TestLoopSelftestRejectsIncompleteRun(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		mode string
		want []string
	}{
		{"failure", []string{"test_a", "output from failing test", "deliberate assertion failure"}},
		{"later-failure", []string{"part 2: exited with status 1", "test_b", "output from second worker's failing test", "deliberate second worker assertion failure"}},
		{"crash", []string{"test_a", "exited with status 73"}},
		{"killed", []string{"test_a", "exited with status -9"}},
		{"exit-zero", []string{"test_a", "no valid test report"}},
		{"missing", []string{"missing tests: __main__.Probe.test_a"}},
		{"wrong", []string{"missing tests: __main__.Probe.test_a", "extra tests: __main__.Probe.test_b"}},
		{"repeated", []string{"extra tests: __main__.Probe.test_a"}},
		{"skip", []string{"test_a", "deliberately skipped"}},
	} {
		t.Run(tc.mode, func(t *testing.T) {
			t.Parallel()
			_, output, err := runSelftestProbe(t, "2", tc.mode)
			if err == nil {
				t.Fatalf("incomplete run passed:\n%s", output)
			}
			for _, want := range tc.want {
				if !strings.Contains(output, want) {
					t.Errorf("output missing %q:\n%s", want, output)
				}
			}
		})
	}
}

func TestLoopSelftestRejectsInvalidStartup(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name, jobs, mode, want string
	}{
		{name: "too-many-workers", jobs: "5", want: "FID_SELFTEST_JOBS must be an integer from 1 to 4"},
		{name: "empty", jobs: "2", mode: "empty", want: "no tests discovered"},
		{name: "duplicate", jobs: "2", mode: "duplicate", want: "duplicate test IDs discovered"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			_, output, err := runSelftestProbe(t, tc.jobs, tc.mode)
			if err == nil || !strings.Contains(output, tc.want) {
				t.Fatalf("expected refusal with %q, got %v:\n%s", tc.want, err, output)
			}
		})
	}
}

func TestLoopSelftestRunsNamedTest(t *testing.T) {
	t.Parallel()
	root, output, err := runSelftestProbe(t, "2", "failure", "Probe.test_b")
	if err != nil || !strings.Contains(output, "Ran 1 test") {
		t.Fatalf("named selftest: %v\n%s", err, output)
	}
	pids, err := filepath.Glob(filepath.Join(root, "*.pid"))
	if err != nil || len(pids) != 1 || filepath.Base(pids[0]) != "test_b.pid" {
		t.Fatalf("expected only test_b to run, got %v (%v)", pids, err)
	}
}

func runSelftestProbe(t *testing.T, jobs, mode string, args ...string) (string, string, error) {
	t.Helper()
	root := t.TempDir()
	for _, name := range []string{"selftest.sh", "selftest_runner.py"} {
		contents, err := os.ReadFile(name)
		if err != nil {
			t.Fatal(err)
		}
		writeCheckFile(t, root, name, string(contents), 0o600)
	}
	writeCheckFile(t, root, "selftest.py", selftestProbe, 0o600)
	cmd := exec.CommandContext(t.Context(), "sh", append([]string{"selftest.sh"}, args...)...)
	cmd.Dir = root
	cmd.Env = append(cmd.Environ(),
		"XDG_CONFIG_HOME="+t.TempDir(),
		"PYTHONPYCACHEPREFIX="+t.TempDir(),
		"FID_SELFTEST_JOBS="+jobs,
		"SELFTEST_PROBE_MODE="+mode,
	)
	output, err := cmd.CombinedOutput()
	return root, strings.TrimSpace(string(output)), err
}

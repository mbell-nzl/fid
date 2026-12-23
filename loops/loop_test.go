package loops

import (
	"os/exec"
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
	)
	output, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("loop selftest: %v\n%s", err, output)
	}
	// Keep Python's test count and elapsed time in verbose/JSON test logs.
	t.Logf("loop selftest:\n%s", output)
}

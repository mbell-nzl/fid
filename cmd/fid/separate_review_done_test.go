package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/mbell-nzl/fid/internal/gittest"
)

func TestSeparateReviewDoneReceiptReplayExport(t *testing.T) {
	t.Parallel()
	f, task, hold := doneBuildFixture(t, "assured", true, func(f *statusFixture) {
		setSeparateReviewPolicy(t, f, true)
	})
	lifecycleResult(t, f.run(append([]string{"--json"}, doneHandoffArgs(hold)...)...), "task.handoff")
	in := reviewInput()
	in["reviewer"].(map[string]any)["model"] = "codex/gpt-6.1-sol"
	lifecycleResult(t, recordReviewTask(t, f, in, "primary", "human:courier", task), "review.record")
	approveSuccess(t, approveForTest(f, task, task+"\n", true))
	fields, _ := lifecycleResult(t, runDone(t, f, doneRunner(t, doneFacts(t, f, task), nil), "--json", "done", task, "--actor", "agent:finisher"), "task.done")
	if fields["status"] != "done" {
		t.Fatalf("done=%v", fields)
	}
	assertShown := func(root string) {
		t.Helper()
		shown, _ := lifecycleResult(t, executeCommandForTest(root, "--json", "show", task), "issue.show")
		if shown["no_separate_review"] != true || shown["no_other_model_review"] != true {
			t.Fatalf("completed disclosure=%v", shown)
		}
		c := shown["completion"].(map[string]any)
		if len(c["rounds"].([]any)) != 1 || c["approval"] == nil || c["rollback_present"] != true {
			t.Fatalf("completion=%v", c)
		}
		text := executeCommandForTest(root, "show", task)
		if text.err != nil || !strings.Contains(text.stdout, "no separate review") {
			t.Fatalf("completed show=%+v", text)
		}
	}
	assertShown(f.workspace)
	runFIDCommand(t, f.workspace, "rebuild")
	assertShown(f.workspace)
	archive, _ := exportForTest(t, f.workspace)
	path := filepath.Join(t.TempDir(), "completed.zip")
	if err := os.WriteFile(path, archive, 0o600); err != nil {
		t.Fatal(err)
	}
	target := gittest.NewWorkspace(t)
	lifecycleResult(t, executeCommandForTest(target, "--json", "export", "import", path, "--repository", target, "--idempotency-key", "completed-import"), "export.import")
	assertShown(target)
}

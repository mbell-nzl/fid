//go:build integration

package integration

import (
	"bytes"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

func TestUsageReportOfflineJourney(t *testing.T) {
	t.Parallel()
	j := newDoneJourney(t, "standard", true)
	path := filepath.Join(t.TempDir(), "usage.jsonl")
	if err := os.WriteFile(path, readP21File(t, "../../../internal/usagerecord/testdata/codex.jsonl"), 0600); err != nil {
		t.Fatal(err)
	}
	p21Run(t, j.binary, j.root, "--json", "usage", "record", "--hold", j.hold, "--actor", "agent:builder", "--tool", "codex", "--tool-output", path, "--idempotency-key", "report-usage")
	j.review(t, "primary", "APPROVE", "review")
	if out, stderr, err := j.run(t, "--json", "done", j.task, "--actor", "agent:finisher", "--idempotency-key", "done"); err != nil || stderr != "" {
		t.Fatalf("done = %s / %s / %v", out, stderr, err)
	}
	before := p21JournalEventCount(t, j.root)
	log, err := os.ReadFile(j.log)
	if err != nil {
		t.Fatal(err)
	}
	args := []string{"--json", "--project", j.root, "usage", "report", "--epic", j.epic}
	out, stderr, err := j.run(t, args...)
	if err != nil || stderr != "" {
		t.Fatalf("report = %s / %s / %v", out, stderr, err)
	}
	envelope := p23Envelope(t, out)
	if envelope["operation"] != "usage.report" || envelope["event"] != nil {
		t.Fatalf("envelope = %v", envelope)
	}
	result := p21Path(t, envelope, "result").(map[string]any)
	tasks := result["tasks"].([]any)
	if len(tasks) != 1 {
		t.Fatalf("tasks = %v", tasks)
	}
	task := tasks[0].(map[string]any)
	if task["id"] != j.task || task["fresh"] != float64(15752) || task["total"] != float64(15752) || task["sessions"] != float64(1) {
		t.Fatalf("task = %v", task)
	}
	for _, field := range readLoopDeclaration(t).Fields["usage.report"] {
		loopField(t, result, strings.Split(field, "."))
	}
	if after, err := os.ReadFile(j.log); err != nil || !bytes.Equal(log, after) {
		t.Fatalf("report contacted GitHub: %s / %v", after, err)
	}
	if p21JournalEventCount(t, j.root) != before {
		t.Fatal("report appended an Event")
	}
	p21Run(t, j.binary, j.root, "--json", "rebuild")
	after := p21Run(t, j.binary, j.root, args...)
	if !reflect.DeepEqual(envelope, after) {
		t.Fatalf("rebuild changed report: %v / %v", envelope, after)
	}
}

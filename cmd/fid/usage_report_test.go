package main

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/mbell-nzl/fid/internal/display"
	"github.com/mbell-nzl/fid/internal/usagereport"
)

func TestUsageReportEmpty(t *testing.T) {
	t.Parallel()
	f := newStatusFixture(t, 100*time.Hour)
	before := startEventCount(t, f.workspace)
	got := f.run("--json", "usage", "report", "--since", "2026-11-27", "--until", "2026-12-13")
	result, _ := lifecycleResult(t, got, "usage.report")
	if !strings.Contains(got.stdout, `"event":null`) || !strings.Contains(got.stdout, `"tasks":[]`) || !strings.Contains(got.stdout, `"median_fresh":null`) {
		t.Fatalf("empty report = %s (%v)", got.stdout, result)
	}
	text := f.run("usage", "report")
	if text.err != nil || !strings.Contains(text.stdout, "No matching completed tasks with usage") {
		t.Fatalf("text = %+v", text)
	}
	if startEventCount(t, f.workspace) != before {
		t.Fatal("report wrote an Event")
	}
}

func TestUsageReportInvalidArguments(t *testing.T) {
	t.Parallel()
	f := newStatusFixture(t, 100*time.Hour)
	for _, args := range [][]string{{"--since", "2026-02-30"}, {"--until", "yesterday"}, {"--since", "2026-12-14", "--until", "2026-12-13"}, {"unexpected"}} {
		got := f.run(append([]string{"--json", "usage", "report"}, args...)...)
		assertJSONFailureCode(t, got.stderr, "usage.report", "invalid-argument")
	}
}

func TestUsageReportCompletedTask(t *testing.T) {
	t.Parallel()
	f, task, hold := doneBuildFixture(t, "standard", false)
	path := filepath.Join(t.TempDir(), "stdout.jsonl")
	raw := `{"type":"turn.completed","usage":{"input_tokens":100,"cached_input_tokens":40,"cache_write_input_tokens":7,"output_tokens":20,"reasoning_output_tokens":5}}`
	if err := os.WriteFile(path, []byte(raw), 0600); err != nil {
		t.Fatal(err)
	}
	lifecycleResult(t, f.run("--json", "usage", "record", "--hold", hold, "--actor", "human:builder", "--tool", "codex", "--tool-output", path, "--idempotency-key", "report-usage"), "usage.record")
	active, _ := lifecycleResult(t, f.run("--json", "usage", "report"), "usage.report")
	if len(active["tasks"].([]any)) != 0 {
		t.Fatal("included active task")
	}
	lifecycleResult(t, f.run(append([]string{"--json"}, doneHandoffArgs(hold)...)...), "task.handoff")
	lifecycleResult(t, recordReviewTask(t, f, reviewInput(), "review", "human:courier", task), "review.record")
	lifecycleResult(t, runDone(t, f, doneRunner(t, doneFacts(t, f, task), nil), "--json", "done", task, "--actor", "agent:finisher"), "task.done")
	before := startEventCount(t, f.workspace)
	got := f.run("--json", "--project", f.workspace, "usage", "report")
	result, _ := lifecycleResult(t, got, "usage.report")
	data, err := json.Marshal(result)
	if err != nil {
		t.Fatal(err)
	}
	var report usagereport.Result
	if err = json.Unmarshal(data, &report); err != nil {
		t.Fatal(err)
	}
	if len(report.Tasks) != 1 || report.Tasks[0].ID != task || report.Tasks[0].Fresh != 80 || report.Tasks[0].CacheRead != 40 || report.Tasks[0].Total != 127 || report.Tasks[0].ByModel["codex/gpt-6.1-sol"].Sessions != 1 {
		t.Fatalf("report = %+v", report)
	}
	for _, screen := range []*display.Screen{nil, {Width: 20, Height: 4}, {Width: 120, Height: 4}} {
		f.screen = screen
		text := f.run("usage", "report")
		if text.err != nil || text.stderr != "" {
			t.Fatalf("text = %+v", text)
		}
		for _, want := range []string{task, "standard", "role build", "model codex/gpt-6.1-sol", "tool codex", "fresh 80", "cache reads 40", "total 127", "Median tokens per task"} {
			if !strings.Contains(strings.Join(strings.Fields(text.stdout), " "), want) {
				t.Fatalf("missing %q: %s", want, text.stdout)
			}
		}
		width := 72
		if screen != nil {
			width = max(53, screen.Width)
		}
		for _, line := range strings.Split(text.stdout, "\n") {
			if display.VisibleWidth(line) > width {
				t.Fatalf("line exceeds width %d: %q", width, line)
			}
		}
	}
	if startEventCount(t, f.workspace) != before {
		t.Fatal("report wrote an Event")
	}
}

func TestUsageReportEscapesModelControls(t *testing.T) {
	t.Parallel()
	r := usagereport.Result{Tasks: []usagereport.Task{{ID: "FID-aaaaaa", Lane: "standard", ByModel: map[string]usagereport.Usage{"\x1b[2J\ninjected": {}}}}}
	var out strings.Builder
	if err := writeUsageReport(&out, r, display.Renderer{}, 72); err != nil {
		t.Fatal(err)
	}
	if strings.ContainsAny(out.String(), "\x1b\r") || !strings.Contains(out.String(), `\u001b[2J\ninjected`) {
		t.Fatalf("unescaped text: %q", out.String())
	}
}

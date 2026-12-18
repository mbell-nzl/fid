package main

import (
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"github.com/mbell-nzl/fid/internal/cli"
)

func TestReviewGolden(t *testing.T) {
	t.Parallel()
	f := reviewFixture(t)
	in := reviewInput()
	in["verdict"] = "CHANGES"
	in["findings"] = []any{reviewFinding("major"), reviewFinding("minor"), reviewFinding("nit")}
	first := recordReview(t, f, in, "golden", "human:courier")
	lifecycleResult(t, first, "review.record")
	normalize := func(s string) string {
		s = f.placeholders(s)
		s = regexp.MustCompile(`RND-[0-9a-f]{6}`).ReplaceAllString(s, "RND-<new>")
		s = regexp.MustCompile(`HOF-[0-9a-f]{6}`).ReplaceAllString(s, "HOF-<new>")
		s = regexp.MustCompile(`\b(?:[0-9a-f]{64}|[0-9a-f]{40})\b`).ReplaceAllString(s, "<fingerprint-or-commit>")
		return s
	}
	assertGolden(t, filepath.Join("review", "record.json"), normalize(first.stdout))
	for _, jsonMode := range []bool{false, true} {
		args, ext := []string{"review", "list", "FID-9f13aa"}, "txt"
		if jsonMode {
			args = append([]string{"--json"}, args...)
			ext = "json"
		}
		got := f.run(args...)
		if got.err != nil {
			t.Fatal(got)
		}
		assertGolden(t, filepath.Join("review", "list."+ext), normalize(got.stdout))
	}
	// The house list is a 72-column box; external review prose is not a label.
	text := f.run("review", "list", "FID-9f13aa")
	if !strings.HasPrefix(text.stdout, "╭ fid review") || strings.Contains(text.stdout, "claim") || strings.Contains(text.stdout, "runs") {
		t.Fatalf("house text=%q", text.stdout)
	}
}

func TestReviewListEmptyAndRefusal(t *testing.T) {
	t.Parallel()
	f := reviewFixture(t)
	before := reviewProjection(t, f)
	empty := f.run("review", "list", "FID-9f13aa")
	if empty.err != nil || empty.stderr != "" || !strings.Contains(empty.stdout, "  ○ No reviews recorded\n") {
		t.Fatalf("empty list: %#v", empty)
	}
	assertGolden(t, filepath.Join("review", "empty.txt"), empty.stdout)
	json, _ := lifecycleResult(t, f.run("--json", "review", "list", "FID-9f13aa"), "review.list")
	if json["task_id"] != "FID-9f13aa" || len(json["rounds"].([]any)) != 0 || len(json) != 2 {
		t.Fatalf("empty JSON changed: %v", json)
	}
	refused := f.run("review", "list", "FID-e3a1c0")
	if refused.err == nil || cli.ExitCode(refused.err) != 2 || refused.stdout != "" || !strings.Contains(refused.stderr, "review list requires a task") {
		t.Fatalf("refusal: %#v", refused)
	}
	assertGolden(t, filepath.Join("review", "list-refusal.txt"), refused.stderr)
	jsonRefusal := f.run("--json", "review", "list", "FID-e3a1c0")
	assertJSONFailureCode(t, jsonRefusal.stderr, "review.list", "invalid-argument")
	if jsonRefusal.stdout != "" || cli.ExitCode(jsonRefusal.err) != 2 || reviewProjection(t, f) != before {
		t.Fatalf("list changed state or refusal contract: %#v", jsonRefusal)
	}
}

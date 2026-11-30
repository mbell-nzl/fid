package main

import (
	"encoding/json"
	"strings"
	"testing"
	"time"
)

func TestStatusSince(t *testing.T) {
	t.Parallel()
	f := newStatusFixture(t, time.Hour)
	for _, tc := range []struct {
		input string
		start time.Time
	}{
		{"2026-11-07", time.Date(2026, 11, 7, 0, 0, 0, 0, statusNow.Location())},
		{"36h", statusNow.Add(-36 * time.Hour)},
		{"7d", statusNow.Add(-7 * 24 * time.Hour)},
	} {
		t.Run(tc.input, func(t *testing.T) {
			r := f.run("--json", "status", "--all", "--since", tc.input)
			if r.err != nil {
				t.Fatalf("status: %v %s", r.err, r.stderr)
			}
			var out struct {
				Result struct {
					Since  string `json:"merged_since"`
					Merged []any  `json:"merged"`
				}
			}
			if err := json.Unmarshal([]byte(r.stdout), &out); err != nil {
				t.Fatal(err)
			}
			if out.Result.Since != tc.start.UTC().Format(time.RFC3339) || out.Result.Merged == nil {
				t.Fatalf("window: %s", r.stdout)
			}
		})
	}
	for _, input := range []string{"yesterday", "1.5h", "-1d", "1m", "2026-02-30", "", "999999999999999999999d", strings.Repeat("x", 600)} {
		t.Run("invalid_"+input, func(t *testing.T) {
			r := f.run("--json", "status", "--since", input)
			if r.err == nil || !strings.Contains(r.stderr, `"code":"invalid-argument"`) || !strings.Contains(r.stderr, "YYYY-MM-DD") || !strings.Contains(r.stderr, "36h") {
				t.Fatalf("refusal: %v %s", r.err, r.stderr)
			}
			human := f.run("status", "--since", input)
			if human.err == nil || !strings.Contains(human.stdout+human.stderr, "YYYY-MM-DD") || !strings.Contains(human.stdout+human.stderr, "36h") {
				t.Fatalf("human refusal: %v %s %s", human.err, human.stdout, human.stderr)
			}
		})
	}
}

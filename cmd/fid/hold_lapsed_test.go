package main

import (
	"fmt"
	"strings"
	"testing"
	"time"
)

func TestStatusLapsedHoldNeedsPerson(t *testing.T) {
	t.Parallel()
	for _, test := range []struct {
		name, state, kind string
		age               time.Duration
		park, missing     bool
	}{
		{"lapsed", "in_progress", "hold-lapsed", 2 * time.Hour, false, false},
		{"at expiry", "in_progress", "hold-lapsed", time.Hour, false, false},
		{"live", "in_progress", "", time.Minute, false, false},
		{"parked", "in_progress", "", time.Minute, true, false},
		{"unstarted", "todo", "", 2 * time.Hour, false, false},
		{"missing", "in_progress", "worktree-missing", 2 * time.Hour, false, true},
	} {
		t.Run(test.name, func(t *testing.T) {
			t.Parallel()
			f := newStatusFixtureAt(t, 100*time.Hour, "", "builder")
			f.seed([]readyCommandRow{statusTask("FID-aaaaaa", "Finish the greeting", test.state, nil, nil, nil)}, nil)
			worktree := ""
			if test.missing {
				worktree = "/w/missing-builder"
			}
			f.hold("HLD-aaaaaa", "FID-aaaaaa", worktree, test.age)
			if test.park {
				lifecycleResult(t, f.run("--json", "park", "--hold", "HLD-aaaaaa", "--actor", "agent:claude-builder", "--interrupted", "--reason", "Stopped deliberately", "--idempotency-key", "park"), "hold.park")
				f.clock = func() time.Time { return statusNow.Add(2 * time.Hour) }
			}
			result, event := lifecycleResult(t, f.run("--json", "status"), "project.status")
			items := result["needs_you"].([]any)
			// The old genesis also needs a backup; the task's item comes first.
			want := 1
			if test.kind != "" {
				want++
			}
			if event != nil || len(items) != want {
				t.Fatalf("needs_you = %v, event = %v; want %d items", items, event, want)
			}
			if test.kind == "" {
				if items[0].(map[string]any)["kind"] != "backup" {
					t.Fatalf("unexpected task item: %v", items)
				}
				return
			}
			item := items[0].(map[string]any)
			if item["kind"] != test.kind || fmt.Sprint(item["subject"]) != "map[id:FID-aaaaaa type:task]" || item["next_action"] != `fid takeover FID-aaaaaa --actor human:<name> --reason "<why>"` {
				t.Fatalf("task item = %v", item)
			}
			if test.kind == "hold-lapsed" {
				for _, part := range []string{"agent:claude-builder", "without a park", "builder", statusNow.Add(time.Hour - test.age).Format("2006-01-02 15:04")} {
					if !strings.Contains(item["summary"].(string), part) {
						t.Errorf("summary %q omits %q", item["summary"], part)
					}
				}
			}
		})
	}
}

func TestStatusLapsedHoldGolden(t *testing.T) {
	t.Parallel()
	f := newStatusFixtureAt(t, 2*time.Hour, "", "builder")
	f.setTarget()
	f.writeRecord(statusRecordLine{outcome: "pushed", ago: time.Hour})
	f.seed([]readyCommandRow{statusTask("FID-aaaaaa", "Finish the greeting", "in_progress", nil, nil, nil)}, nil)
	f.hold("HLD-aaaaaa", "FID-aaaaaa", "", 2*time.Hour)
	for _, jsonMode := range []bool{false, true} {
		args, ext := []string{"status"}, ".txt"
		if jsonMode {
			args, ext = []string{"--json", "status"}, ".json"
		}
		out := f.run(args...)
		if out.err != nil || !strings.Contains(out.stdout, "without a park") {
			t.Fatalf("lapsed status = %#v", out)
		}
		f.golden("status/hold-lapsed"+ext, args...)
	}
}

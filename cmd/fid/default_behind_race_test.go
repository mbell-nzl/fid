package main

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

//nolint:paralleltest // The Git wrapper changes PATH for each subtest.
func TestAssuredDefaultMovesDuringInspection(t *testing.T) {
	for _, tc := range []struct {
		name, trigger string
		claim         bool
	}{
		{"before preview", "check-attr", true},
		{"after preview", "merge-tree", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f, task, _ := behindJudgeFixtureForLane(t, "assured")
			moveConflictDefault(t, f, false)
			advanced := emptyDefaultAdvance(t, f)
			installDefaultAdvanceGit(t, f.workspace, tc.trigger, advanced)
			args := []string{"--json", "next"}
			op := "next.get"
			if tc.claim {
				args = append(args, "--claim", "--actor", "agent:builder", "--model", "codex/gpt-6.1-sol")
				op = "next.claim"
			}
			before := startEventCount(t, f.workspace)
			result, event := lifecycleResult(t, f.run(args...), op)
			if tip := strings.TrimSpace(identityGit(t, f.workspace, "rev-parse", "origin/trunk")); tip != advanced {
				t.Fatalf("Git wrapper did not move default: %s, want %s", tip, advanced)
			}
			if result["kind"] != "none" || result["rework_unavailable"] != "default branch changed during merge inspection; retry next" || event != nil || startEventCount(t, f.workspace) != before {
				t.Fatalf("stale inspection offered work: %v event=%v", result, event)
			}
			shown, _ := lifecycleResult(t, f.run("--json", "show", task), "issue.show")
			if shown["issue"].(map[string]any)["status"] != "in_review" {
				t.Fatalf("inspection changed task: %v", shown)
			}
			retry, _ := lifecycleResult(t, f.run("--json", "next", "--claim", "--actor", "agent:builder", "--model", "codex/gpt-6.1-sol"), "next.claim")
			if retry["kind"] != "rework" || retry["rework"].(map[string]any)["default_commit"] != advanced {
				t.Fatalf("retry did not use the new default: %v", retry)
			}
		})
	}
}

func installDefaultAdvanceGit(t *testing.T, root, trigger, commit string) {
	t.Helper()
	git, err := exec.LookPath("git")
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	writeDoneExecutable(t, filepath.Join(dir, "git"), []byte(`#!/bin/sh
"$FID_ADVANCE_REAL_GIT" "$@"
status=$?
case " $* " in
  *" $FID_ADVANCE_TRIGGER "*)
    if [ ! -e "$FID_ADVANCE_MARKER" ]; then
      : > "$FID_ADVANCE_MARKER"
      "$FID_ADVANCE_REAL_GIT" -C "$FID_ADVANCE_ROOT" update-ref refs/remotes/origin/trunk "$FID_ADVANCE_COMMIT" || exit 1
    fi;;
esac
exit "$status"
`))
	t.Setenv("PATH", dir+string(os.PathListSeparator)+os.Getenv("PATH"))
	t.Setenv("FID_ADVANCE_REAL_GIT", git)
	t.Setenv("FID_ADVANCE_ROOT", root)
	t.Setenv("FID_ADVANCE_TRIGGER", trigger)
	t.Setenv("FID_ADVANCE_COMMIT", commit)
	t.Setenv("FID_ADVANCE_MARKER", filepath.Join(dir, "advanced"))
}

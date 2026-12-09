package main

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func TestStatusReusesHandoffObservations(t *testing.T) {
	t.Parallel()
	for _, state := range []string{"missing", "current", "not-required"} {
		t.Run(state, func(t *testing.T) {
			t.Parallel()
			f, taskID := canonicalReviewFixtureWithLane(t, "assured")
			for _, stream := range []string{"primary", "separate"} {
				input := reviewInput()
				input["stream"] = stream
				input["reviewer"].(map[string]any)["session_id"] = stream + "-session"
				lifecycleResult(t, recordReviewTask(t, f, input, stream, "human:courier", taskID), "review.record")
			}
			if state == "current" {
				approveSuccess(t, approveForTest(f, taskID, taskID+"\n", true))
			}
			if state == "not-required" {
				waiveSuccess(t, waiveForTest(f, taskID, taskID+"\n", true, "--lane", "standard"))
			}
			before := startEventCount(t, f.workspace)
			lifecycleResult(t, f.run("--json", "status"), "project.status")
			got, trace := statusWithGitTrace(t, f)
			result, _ := lifecycleResult(t, got, "project.status")
			task := result["in_progress"].(map[string]any)["tasks"].([]any)[0].(map[string]any)
			var disclosure any = false
			if state == "not-required" {
				disclosure = nil
			}
			if task["approval"].(map[string]any)["state"] != state || task["no_other_model_review"] != disclosure {
				t.Fatalf("approval evidence changed: %v", task)
			}
			wantKind := "approval"
			if state != "missing" {
				wantKind = "merge"
			}
			if !strings.Contains(got.stdout, `"kind":"`+wantKind+`"`) {
				t.Errorf("missing %s action: %s", wantKind, got.stdout)
			}
			// Count expensive observations instead of imposing a machine-dependent
			// time limit. The approval display and review actions share next's work.
			for _, command := range []string{"diff", "merge-tree"} {
				if n := strings.Count(trace, command+"\n"); n != 1 {
					t.Errorf("status ran git %s %d times, want once; trace:\n%s", command, n, trace)
				}
			}
			// A later command in this process must inspect the objects again.
			head := strings.TrimSpace(identityGit(t, f.workspace, "rev-parse", "HEAD"))
			objects := strings.TrimSpace(identityGit(t, f.workspace, "rev-parse", "--path-format=absolute", "--git-path", "objects"))
			if err := os.Remove(filepath.Join(objects, head[:2], head[2:])); err != nil {
				t.Fatal(err)
			}
			later, _ := lifecycleResult(t, f.run("--json", "status"), "project.status")
			laterTask := later["in_progress"].(map[string]any)["tasks"].([]any)[0].(map[string]any)
			if laterTask["no_other_model_review"] != nil || (state != "missing" && laterTask["approval"] != nil) {
				t.Errorf("lost objects left evidence current: %v", laterTask)
			}
			warnings := 0
			for _, raw := range later["warnings"].([]any) {
				if raw.(map[string]any)["kind"] == "approval-unavailable" {
					warnings++
				}
			}
			if warnings != 1 {
				t.Errorf("want one approval-unavailable warning: %v", later)
			}
			if startEventCount(t, f.workspace) != before {
				t.Fatal("status appended an Event")
			}
		})
	}
}

func TestStatusInspectsMergeWhenJudgeFingerprintUnavailable(t *testing.T) {
	t.Parallel()
	f, _ := canonicalReviewFixtureWithLane(t, "routine")
	ref := strings.TrimSpace(identityGit(t, f.workspace, "symbolic-ref", "refs/remotes/origin/HEAD"))
	base := strings.TrimSpace(identityGit(t, f.workspace, "merge-base", ref, "HEAD"))
	baseTree := strings.TrimSpace(identityGit(t, f.workspace, "rev-parse", base+"^{tree}"))
	// The current default already contains the change, so merge inspection
	// needs no old base tree. Judge selection still needs it for a fingerprint.
	identityGit(t, f.workspace, "update-ref", ref, "HEAD")
	objects := strings.TrimSpace(identityGit(t, f.workspace, "rev-parse", "--path-format=absolute", "--git-path", "objects"))
	if err := os.Remove(filepath.Join(objects, baseTree[:2], baseTree[2:])); err != nil {
		t.Fatal(err)
	}
	got, trace := statusWithGitTrace(t, f)
	result, _ := lifecycleResult(t, got, "project.status")
	if n := strings.Count(trace, "merge-tree\n"); n != 1 {
		t.Errorf("status ran merge inspection %d times, want once; trace:\n%s", n, trace)
	}
	if !strings.Contains(got.stdout, `"kind":"merge"`) || len(result["warnings"].([]any)) != 0 {
		t.Fatalf("Routine work without required reviews lost its merge action: %v", result)
	}
}

func statusWithGitTrace(t *testing.T, f *statusFixture) (commandExecutionResult, string) {
	t.Helper()
	bin := t.TempDir()
	git, err := exec.LookPath("git")
	if err != nil {
		t.Fatal(err)
	}
	log := filepath.Join(bin, "git.log")
	writeDoneExecutable(t, filepath.Join(bin, "git"), []byte("#!/bin/sh\n"+
		"for arg do\n case \"$arg\" in diff|merge-tree) printf '%s\\n' \"$arg\" >>\"$FID_TEST_GIT_LOG\";; esac\ndone\n"+
		"exec \"$FID_TEST_REAL_GIT\" \"$@\"\n"))
	binary, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	cmd := exec.CommandContext(t.Context(), binary, "--json", "--project", f.workspace, "status")
	cmd.Dir = f.workspace
	cmd.Env = append(os.Environ(), runAsFIDVariable+"=1", "XDG_CONFIG_HOME="+f.configHome,
		"PATH="+bin+string(os.PathListSeparator)+os.Getenv("PATH"), "FID_TEST_REAL_GIT="+git, "FID_TEST_GIT_LOG="+log)
	if testing.CoverMode() != "" {
		cmd.Env = append(cmd.Env, "GOCOVERDIR="+t.TempDir())
	}
	var stdout, stderr strings.Builder
	cmd.Stdout, cmd.Stderr = &stdout, &stderr
	err = cmd.Run()
	trace, readErr := os.ReadFile(log)
	if readErr != nil {
		t.Fatalf("read git trace: %v; stderr: %s", readErr, stderr.String())
	}
	return commandExecutionResult{stdout: stdout.String(), stderr: stderr.String(), err: err}, string(trace)
}

package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/mbell-nzl/fid/internal/gittest"
)

// V4 uses public commands and their output to recover half-built work, with
// an injected clock standing in for the builder's hour-long absence.
func TestV4InterruptedTaskResumesInItsWorktreeFromFidAlone(t *testing.T) {
	t.Parallel()
	for _, mode := range []string{"interrupted", "lapsed", "waiting"} {
		t.Run(mode, func(t *testing.T) {
			t.Parallel()
			f, task, hold := v4StartedWork(t)
			main := f.workspace
			other := gittest.AddWorktree(t, main)
			v4Commit(t, main, "first part\n")
			committed := strings.TrimSpace(identityGit(t, main, "rev-parse", "HEAD"))
			writeBackupTestFile(t, filepath.Join(main, "progress.txt"), "first part\nuncommitted second part\n")
			switch mode {
			case "interrupted":
				lifecycleResult(t, f.run("--json", "park", "--hold", hold, "--actor", "agent:builder", "--interrupted", "--reason", "Usage limit during build", "--idempotency-key", "stop"), "hold.park")
			case "waiting":
				lifecycleResult(t, f.run("--json", "park", "--hold", hold, "--actor", "agent:builder", "--waiting", waitingQuestion, "--idempotency-key", "stop"), "hold.park")
			case "lapsed":
				later := f.clock().Add(2 * time.Hour)
				f.clock = func() time.Time { return later }
			}
			f.workspace = other
			away, _ := lifecycleResult(t, f.run("--json", "next", "--claim", "--actor", "agent:other", "--model", "openai/gpt-6.1-sol"), "next.claim")
			if away["kind"] != "none" || away["task"] != nil || away["hold"] != nil {
				t.Fatalf("other worktree took kept work: %v", away)
			}
			f.workspace = main
			preview, _ := lifecycleResult(t, f.run("--json", "next"), "next.get")
			v4AssertRecoveryOutput(t, f, preview, mode, task, main)
			if mode == "waiting" {
				lifecycleResult(t, f.run("--json", "answer", task, "Exclude authentication failures.", "--actor", "human:mark", "--idempotency-key", "answer"), "task.answer")
			}
			resumed, _ := lifecycleResult(t, f.run("--json", "next", "--claim", "--actor", "agent:replacement", "--model", "openai/gpt-6.1-sol"), "next.claim")
			if resumed["kind"] != "resume" || resumed["worktree"] != main || resumed["task"].(map[string]any)["id"] != task || resumed["hold"].(map[string]any)["replaces"] != hold {
				t.Fatalf("resume = %v", resumed)
			}
			// Carry on using only the worktree named by fid; both the commit and
			// uncommitted edits must still be there before finishing the file.
			recovered := resumed["worktree"].(string)
			data, err := os.ReadFile(filepath.Join(recovered, "progress.txt"))
			if err != nil || string(data) != "first part\nuncommitted second part\n" || strings.TrimSpace(identityGit(t, recovered, "rev-parse", "HEAD")) != committed {
				t.Fatalf("recovered work = %q, %v", data, err)
			}
			v4Commit(t, recovered, string(data)+"finished\n")
		})
	}
}

func v4StartedWork(t *testing.T) (*statusFixture, string, string) {
	t.Helper()
	f := newLifecycleFixture(t)
	f.clock = time.Now
	created, _ := lifecycleResult(t, f.run("--json", "issue", "create", "--kind", "task", "--title", "Resume half-built work", "--lane", "standard", "--actor", "human:mark", "--idempotency-key", "create"), "issue.create")
	task := created["issue"].(map[string]any)["id"].(string)
	taken, _ := lifecycleResult(t, f.run("--json", "next", "--claim", "--actor", "agent:builder", "--model", "openai/gpt-6.1-sol"), "next.claim")
	hold := taken["hold"].(map[string]any)["id"].(string)
	lifecycleResult(t, f.run("--json", "start", "--hold", hold, "--actor", "agent:builder", "--idempotency-key", "start"), "task.start")
	return f, task, hold
}

func v4Commit(t *testing.T, root, content string) {
	t.Helper()
	writeBackupTestFile(t, filepath.Join(root, "progress.txt"), content)
	identityGit(t, root, "add", "progress.txt")
	identityGit(t, root, "-c", "user.name=fid test", "-c", "user.email=fid@example.test", "-c", "commit.gpgsign=false", "commit", "-qm", "Build part")
}

func v4AssertRecoveryOutput(t *testing.T, f *statusFixture, result map[string]any, mode, task, worktree string) {
	t.Helper()
	entry := result["queue"].([]any)[0].(map[string]any)
	kept := entry["kept"].(map[string]any)
	if entry["id"] != task || result["worktree"] != worktree || kept["worktree"] != worktree || kept["here"] != true {
		t.Fatalf("recovery location = %v", result)
	}
	text := f.run("next")
	if text.err != nil || !strings.Contains(text.stdout, task) {
		t.Fatalf("next text = %#v", text)
	}
	message := "Usage limit during build"
	if mode == "waiting" {
		message = waitingQuestion
		waiting := result["waiting"].(map[string]any)
		if result["kind"] != "none" || waiting["task_id"] != task || waiting["question"] != waitingQuestion || kept["question"] != waitingQuestion {
			t.Fatalf("waiting recovery = %v", result)
		}
	} else if result["kind"] != "resume" || result["task"].(map[string]any)["id"] != task {
		t.Fatalf("resume preview = %v", result)
	} else if mode == "lapsed" {
		message = "without a park"
		if entry["working"].(map[string]any)["lapsed"] != true || kept["reason"] != nil {
			t.Fatalf("lapsed recovery = %v", result)
		}
	} else if kept["reason"] != message {
		t.Fatalf("park recovery = %v", result)
	}
	if !strings.Contains(strings.Join(strings.Fields(text.stdout), " "), message) {
		t.Fatalf("next text lacks %q: %s", message, text.stdout)
	}
}

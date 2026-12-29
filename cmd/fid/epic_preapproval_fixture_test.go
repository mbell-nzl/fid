package main

import (
	"testing"
	"time"
)

func preApprovalFixture(t *testing.T, scheduling, protected, timing string) (*statusFixture, string, string) {
	t.Helper()
	return preApprovalFixtureWithTask(t, scheduling, protected, timing, "human:mark", "routine")
}

func preApprovalFixtureWithTask(t *testing.T, scheduling, protected, timing, taskActor, lane string) (*statusFixture, string, string) {
	t.Helper()
	f := newLifecycleFixture(t)
	f.clock = time.Now
	appendPolicy(t, f.workspace, "\n[epic]\nprotected_paths = "+protected+"\n")
	policyCommit(t, f.workspace)
	identityGit(t, f.workspace, "update-ref", "refs/remotes/origin/trunk", "HEAD")
	identityGit(t, f.workspace, "remote", "set-url", "origin", "https://github.com/example/practice.git")
	e, _ := lifecycleResult(t, f.run("--json", "issue", "create", "--kind", "epic", "--title", "Practice run", "--scheduling", scheduling, "--actor", "human:mark", "--idempotency-key", "epic"), "issue.create")
	epic := e["issue"].(map[string]any)["id"].(string)
	taskArgs := []string{"--json", "issue", "create", "--kind", "task", "--epic", epic, "--title", "Planned work", "--actor", taskActor, "--idempotency-key", "task"}
	if lane != "" {
		taskArgs = append(taskArgs, "--lane", lane)
	}
	if scheduling == "sequential" {
		taskArgs = append(taskArgs, "--sequence", "1")
	}
	created, _ := lifecycleResult(t, f.run(taskArgs...), "issue.create")
	task := created["issue"].(map[string]any)["id"].(string)
	args := []string{"--json", "epic", "validation", "add", epic, "--claim", "Entire result works", "--verifier", "review:code", "--actor", "human:mark", "--idempotency-key", "validation"}
	if timing != "" {
		args = append(args, "--after-landing", timing)
	}
	lifecycleResult(t, f.run(args...), "epic.validation.add")
	return f, epic, task
}

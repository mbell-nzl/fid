//go:build fid_epic_rehearsal

package main

import (
	"bytes"
	"context"
	"strings"
	"testing"

	"github.com/spf13/cobra"
)

func TestPreApprovalRehearsalLoopMergeCommands(t *testing.T) {
	t.Parallel()
	m := newEpicPermitFixture(t, "assured", "work.go", true, true, true)
	request := m.request
	args := []string{m.task, "--actor", "agent:loop", "--handoff", request.HandoffID, "--head", request.Head,
		"--base", request.Base, "--pr", request.PR, "--run-id", request.Target.RunID, "--branch", request.Target.Branch}
	record := func() commandExecutionResult {
		return runEpicLoopCommand(m, newEpicMergeRecordCommand(m.runner(t)), args...)
	}
	before := startEventCount(t, m.f.workspace)
	verified := runEpicLoopCommand(m, newEpicMergeVerifyCommand(m.runner(t)), m.epic, request.Target.RunID, "--actor", "agent:loop")
	lifecycleResult(t, verified, "merge.epic-verify")

	// All head checks passed, but the Actions workflow itself has not yet
	// finished. Retrying this refusal cannot send or record a merge.
	workflow := m.remote["actions/runs/23"].(map[string]any)
	workflow["status"], workflow["conclusion"] = "in_progress", ""
	waiting := record()
	if waiting.err == nil || !strings.Contains(waiting.stderr, `"code":"done-ci-waiting"`) || !strings.Contains(waiting.stderr, `"retryable":true`) || startEventCount(t, m.f.workspace) != before {
		t.Fatalf("unsettled workflow should be retryable with no attempt: %+v", waiting)
	}
	workflow["status"], workflow["conclusion"] = "completed", "success"
	attempt, _ := lifecycleResult(t, record(), "merge.epic-record")
	if _, found := attempt["permit"].(map[string]any)["update"]; found {
		t.Fatalf("ordinary task receipt contains an update: %v", attempt)
	}
	if attempt["attribution"] != "epic-pre-approval" || startEventCount(t, m.f.workspace) != before+1 {
		t.Fatalf("missing permitted attempt: %v", attempt)
	}
	if retry := record(); retry.err == nil || startEventCount(t, m.f.workspace) != before+1 {
		t.Fatalf("second send permitted: %+v", retry)
	}

	// Observation is a separate command. An open PR is never counted.
	id := attempt["id"].(string)
	observe := func() commandExecutionResult {
		return runEpicLoopCommand(m, newEpicMergeObserveCommand(m.runner(t)), m.task, id, "--actor", "agent:loop")
	}
	if pending := observe(); pending.err == nil || startEventCount(t, m.f.workspace) != before+1 {
		t.Fatalf("unconfirmed attempt counted: %+v", pending)
	}
	pr := m.remote["pr"].(map[string]any)
	pr["state"], pr["mergedAt"], pr["mergeCommit"] = "MERGED", attempt["at"], map[string]any{"oid": practiceMergedCommit}
	m.remote["git/commits/"+practiceMergedCommit] = map[string]any{"sha": practiceMergedCommit, "tree": m.tree, "parents": []string{request.Base, request.Head}}
	m.remote["git/ref/heads/"+strings.ReplaceAll(request.Target.Branch, "/", "%2F")] = practiceBranchRef(request.Target.Branch, practiceMergedCommit)
	observed, _ := lifecycleResult(t, observe(), "merge.epic-observe")
	if observed["in_epic"] != true || observed["attempt_id"] != id || startEventCount(t, m.f.workspace) != before+2 {
		t.Fatalf("missing verified observation: %v", observed)
	}
	assertEpicTaskState(t, m.f.workspace, m.task, "in_epic")
}

func runEpicLoopCommand(m *epicPermitFixture, replacement *cobra.Command, args ...string) commandExecutionResult {
	root := newRootCommandAt(m.f.workspace)
	group, _, _ := root.Find([]string{"merge"})
	old, _, _ := group.Find([]string{replacement.Name()})
	group.RemoveCommand(old)
	group.AddCommand(replacement)
	var out, errout bytes.Buffer
	root.SetContext(context.WithValue(root.Context(), displayEnvironmentKey{}, m.f.commandEnvironment()))
	root.SetOut(&out)
	root.SetErr(&errout)
	root.SetArgs(append([]string{"--json", "merge", replacement.Name()}, args...))
	err := root.Execute()
	return commandExecutionResult{stdout: out.String(), stderr: errout.String(), err: err}
}

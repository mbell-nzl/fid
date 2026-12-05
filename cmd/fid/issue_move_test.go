package main

import (
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/mbell-nzl/fid/internal/gittest"
)

func moveCreate(t *testing.T, f *statusFixture, kind, parent, scheduling, actor string, sequence int) string {
	t.Helper()
	args := []string{"--json", "issue", "create", "--kind", kind, "--title", kind, "--actor", actor, "--idempotency-key", fmt.Sprint("create-", startEventCount(t, f.workspace))}
	if kind == "task" {
		args = append(args, "--epic", parent, "--lane", "standard", "--priority", "2")
	}
	if kind == "subtask" {
		args = append(args, "--parent", parent)
	}
	if scheduling != "" {
		args = append(args, "--scheduling", scheduling)
	}
	if sequence > 0 {
		args = append(args, "--sequence", fmt.Sprint(sequence))
	}
	r, _ := lifecycleResult(t, f.run(args...), "issue.create")
	return r["issue"].(map[string]any)["id"].(string)
}

func TestIssueMovePersonJourney(t *testing.T) {
	t.Parallel()
	f := newMoveFixture(t, true)
	from := moveCreate(t, f, "epic", "", "sequential", "human:mark", 0)
	to := moveCreate(t, f, "epic", "", "sequential", "human:mark", 0)
	task := moveCreate(t, f, "task", from, "", "human:mark", 2)
	sibling := moveCreate(t, f, "task", from, "", "human:mark", 5)
	sub := moveCreate(t, f, "subtask", task, "", "human:mark", 0)
	moveCreate(t, f, "task", to, "", "human:mark", 3)
	args := []string{"--json", "issue", "move", task, "--epic", to, "--reason", "Split backlog", "--actor", "human:mark", "--idempotency-key", "move"}
	r, event := lifecycleResult(t, f.run(args...), "issue.move")
	if r["task_id"] != task || r["from_epic"] != from || r["to_epic"] != to || r["sequence"] != float64(4) || r["actor"] != "human:mark" || r["reason"] != "Split backlog" {
		t.Fatalf("move=%v", r)
	}
	retry, retryEvent := lifecycleResult(t, f.run(args...), "issue.move")
	if !reflect.DeepEqual(event, retryEvent) || retry["replayed"] != true {
		t.Fatalf("retry=%v,%v", retry, retryEvent)
	}
	for _, rebuild := range []bool{false, true} {
		if rebuild {
			if got := f.run("rebuild"); got.err != nil {
				t.Fatal(got)
			}
		}
		for _, tc := range []struct {
			id, parent string
			sequence   any
		}{{task, to, float64(4)}, {sibling, from, float64(5)}, {sub, task, nil}} {
			got, _ := lifecycleResult(t, f.run("--json", "issue", "get", tc.id), "issue.get")
			i := got["issue"].(map[string]any)
			if i["parent_id"] != tc.parent || i["sequence"] != tc.sequence {
				t.Fatalf("issue=%v", i)
			}
		}

		childView, _ := lifecycleResult(t, f.run("--json", "show", sub), "issue.show")
		if childView["epic"].(map[string]any)["id"] != to {
			t.Fatalf("subtask epic=%v", childView["epic"])
		}
	}
	shown := f.run("show", task)
	for _, want := range []string{from, to, "human:mark", "Split backlog"} {
		if !strings.Contains(shown.stdout, want) {
			t.Fatalf("show missing %q: %#v", want, shown)
		}
	}
	priorityEpic := moveCreate(t, f, "epic", "", "prioritised", "human:mark", 0)
	lifecycleResult(t, f.run("--json", "issue", "move", task, "--epic", priorityEpic, "--reason", "Prioritise", "--actor", "human:mark"), "issue.move")
	got, _ := lifecycleResult(t, f.run("--json", "issue", "get", task), "issue.get")
	i := got["issue"].(map[string]any)
	if i["priority"] != float64(2) || i["sequence"] != nil {
		t.Fatalf("prioritised=%v", i)
	}
	retry, retryEvent = lifecycleResult(t, f.run(args...), "issue.move")
	if !reflect.DeepEqual(event, retryEvent) || retry["to_epic"] != to || retry["sequence"] != float64(4) {
		t.Fatal("retry lost original move")
	}
	changed := append([]string{}, args...)
	for i, arg := range changed {
		if arg == "Split backlog" {
			changed[i] = "Different reason"
		}
	}
	assertJSONFailureCode(t, f.run(changed...).stderr, "issue.move", "idempotency-conflict")
	current, _ := lifecycleResult(t, f.run("--json", "issue", "get", task), "issue.get")
	if current["issue"].(map[string]any)["parent_id"] != priorityEpic {
		t.Fatal("retry moved the task again")
	}

}

func newMoveFixture(t *testing.T, orchestrators bool) *statusFixture {
	t.Helper()
	root := gittest.NewWorkspace(t)
	runInitCommand(t, root, "init", "--json")
	appendPolicy(t, root, configuredStatusPolicy)
	if orchestrators {
		appendPolicy(t, root, "\n[actors]\norchestrators = [\"agent:orchestrator\"]\n")
	}
	commit := policyCommit(t, root)
	identityGit(t, root, "remote", "add", "origin", filepath.Join(t.TempDir(), "unused.git"))
	identityGit(t, root, "update-ref", "refs/remotes/origin/main", commit)
	identityGit(t, root, "symbolic-ref", "refs/remotes/origin/HEAD", "refs/remotes/origin/main")
	return &statusFixture{t: t, workspace: root, home: t.TempDir(), configHome: t.TempDir(), clock: time.Now}
}

func TestIssueMovePolicyFromOriginAndSnapshots(t *testing.T) {
	t.Parallel()
	f := newMoveFixture(t, false)
	from := moveCreate(t, f, "epic", "", "prioritised", "human:mark", 0)
	to := moveCreate(t, f, "epic", "", "sequential", "human:mark", 0)
	task := moveCreate(t, f, "task", from, "", "agent:builder", 0)
	args := []string{"--json", "issue", "move", task, "--epic", to, "--actor", "agent:orchestrator", "--reason", "Split"}
	appendPolicy(t, f.workspace, "\n[actors]\norchestrators=['agent:orchestrator']\n")
	assertJSONFailureCode(t, f.run(args...).stderr, "issue.move", "authority-denied")
	commit := policyCommit(t, f.workspace)
	assertJSONFailureCode(t, f.run(args...).stderr, "issue.move", "authority-denied")
	identityGit(t, f.workspace, "update-ref", "refs/remotes/origin/main", commit)
	lifecycleResult(t, f.run(args...), "issue.move")
	snapshots := policySnapshots(t, f.workspace)
	if len(snapshots) != 1 || !strings.Contains(snapshots[0].Effective, `"orchestrators":["agent:orchestrator"]`) {
		t.Fatalf("snapshots=%+v", snapshots)
	}
	path := filepath.Join(f.workspace, ".fid.toml")
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(strings.Replace(string(raw), "orchestrators=['agent:orchestrator']", "orchestrators=[]", 1)), 0600); err != nil {
		t.Fatal(err)
	}
	identityGit(t, f.workspace, "update-ref", "refs/remotes/origin/main", policyCommit(t, f.workspace))
	// A person can still move after agent authority is removed; it records the
	// changed effective policy as a second snapshot.
	lifecycleResult(t, f.run("--json", "issue", "move", task, "--epic", from, "--actor", "human:mark", "--reason", "Return"), "issue.move")
	snapshots = policySnapshots(t, f.workspace)
	if len(snapshots) != 2 || snapshots[0].Digest == snapshots[1].Digest {
		t.Fatalf("snapshots=%+v", snapshots)
	}
	assertJSONFailureCode(t, f.run(args...).stderr, "issue.move", "authority-denied")
	if got := f.run("rebuild"); got.err != nil {
		t.Fatal(got)
	}
}

func TestIssueMovePreservesCrossEpicBlocks(t *testing.T) {
	t.Parallel()
	f := newMoveFixture(t, true)
	from := moveCreate(t, f, "epic", "", "prioritised", "human:mark", 0)
	to := moveCreate(t, f, "epic", "", "prioritised", "human:mark", 0)
	blocked := moveCreate(t, f, "task", from, "", "human:mark", 0)
	blocker := moveCreate(t, f, "task", from, "", "human:mark", 0)
	lifecycleResult(t, f.run("--json", "link", "add", "--from-type", "issue", blocker, "blocks", blocked, "--to-type", "issue", "--actor", "human:mark", "--idempotency-key", "link"), "link.add")
	lifecycleResult(t, f.run("--json", "issue", "move", blocker, "--epic", to, "--actor", "human:mark", "--reason", "Split"), "issue.move")
	moveApprove(t, f, from)
	moveApprove(t, f, to)
	for _, rebuild := range []bool{false, true} {
		if rebuild {
			if got := f.run("rebuild"); got.err != nil {
				t.Fatal(got)
			}
		}
		got := f.run("--json", "next", "--epic", from, "--explain")
		if got.err != nil || !strings.Contains(got.stdout, `"kind":"none"`) || !strings.Contains(got.stdout, blocker) || !strings.Contains(got.stdout, `"reason":"blocked"`) {
			t.Fatalf("next=%#v", got)
		}
		shown, _ := lifecycleResult(t, f.run("--json", "show", blocked), "issue.show")
		if len(shown["blocked_by"].([]any)) != 1 {
			t.Fatalf("links=%v", shown["blocked_by"])
		}
	}
}

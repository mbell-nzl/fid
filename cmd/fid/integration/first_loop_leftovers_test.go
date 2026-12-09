//go:build integration

package integration

import (
	"slices"
	"strings"
	"testing"
)

func TestFirstLoopFilesLeftovers(t *testing.T) {
	t.Parallel()
	j := newFirstLoop(t, "leftovers")
	w := loopWorker{t, j.binary, j.root, "agent:sol-builder"}
	backlog := w.create("epic", "Configured backlog", "")
	j.env = append(j.env, "LOOP_BACKLOG_EPIC="+backlog)
	// Fail publication after filing. The next loop invocation must reuse the
	// tasks even with a new session, followed by a CHANGES/rework hand-off.
	if out := j.run(t, 1); !strings.Contains(out, "PR create failed after leftovers were filed") {
		t.Fatal(out)
	}
	want := loopLeftoverTasks(t, w, j.task, backlog)
	j.run(t, 0)
	j.run(t, 0) // Repeating an already handed-off item also files nothing.
	got := loopLeftoverTasks(t, w, j.task, backlog)
	if !slices.Equal(want, got) {
		t.Fatalf("restart/rework changed discovered tasks: %v -> %v", want, got)
	}
	var creates, edits int
	for _, call := range j.calls(t) {
		if call["kind"] != "create" && call["kind"] != "edit" {
			continue
		}
		if call["kind"] == "create" {
			creates++
		} else {
			edits++
		}
		for _, id := range got {
			if !strings.Contains(call["body"].(string), "`"+id+"`") {
				t.Fatalf("PR %s body omits %s: %v", call["kind"], id, call)
			}
		}
	}
	if creates != 2 || edits != 1 {
		t.Fatalf("PR creates/edits = %d/%d, want 2/1", creates, edits)
	}
}

func loopLeftoverTasks(t *testing.T, w loopWorker, source, backlog string) []string {
	t.Helper()
	linked := w.call("link", "list", source, "--type", "issue")
	var ids []string
	for _, value := range p21Path(t, linked, "result", "links").([]any) {
		link := value.(map[string]any)
		if link["relation"] == "discovered_from" && link["direction"] == "incoming" {
			ids = append(ids, link["entity_id"].(string))
		}
	}
	slices.Sort(ids)
	if len(ids) != 2 {
		t.Fatalf("discovered tasks = %v, want two; links = %v", ids, linked)
	}
	texts := map[string]bool{"Document retry limits Explain `--timeout` in the guide.": true, "Cover the other retry": true}
	status := w.call("status")
	for _, id := range ids {
		shown := w.call("show", id)
		issue := p21Path(t, shown, "result", "issue").(map[string]any)
		if issue["parent_id"] != backlog || issue["lane"] != "standard" || issue["status"] != "todo" {
			t.Fatalf("discovery fields = %v", issue)
		}
		criteria := issue["acceptance_criteria"].([]any)
		if len(criteria) != 1 || !texts[criteria[0].(map[string]any)["text"].(string)] {
			t.Fatalf("discovery criterion = %v", criteria)
		}
		delete(texts, criteria[0].(map[string]any)["text"].(string))
		awaitingAcceptance := false
		for _, value := range p21Path(t, status, "result", "needs_you").([]any) {
			item := value.(map[string]any)
			if item["kind"] == "accept" && item["subject"].(map[string]any)["id"] == id {
				awaitingAcceptance = strings.Contains(item["summary"].(string), "agent:sol-builder")
			}
		}
		if !awaitingAcceptance {
			t.Fatalf("%s is not waiting for acceptance with builder attribution: %v", id, status)
		}
	}
	return ids
}

func TestLoopLeftoverCommandContract(t *testing.T) {
	t.Parallel()
	root, binary := handoffJourneyRepo(t, true)
	w := loopWorker{t, binary, root, "agent:builder"}
	source := w.create("task", "Source", "")
	backlog := w.create("epic", "Backlog", "")
	c := loopContract{t: t, decl: readLoopDeclaration(t)}
	created := w.call("issue", "create", "--kind", "task", "--title", "Leftover task", "--epic", backlog,
		"--lane", "standard", "--actor", w.actor, "--idempotency-key", "leftover-create")
	c.observe("leftover-create", created, 0)
	id := p21PathString(t, created, "result", "issue", "id")
	criterion := w.call("issue", "ac", "add", id, "--ordinal", "1", "--text", "Leftover criterion",
		"--actor", w.actor, "--idempotency-key", "leftover-criterion")
	c.observe("leftover-criterion", criterion, 0)
	link := w.call("link", "add", id, "discovered_from", source, "--from-type", "issue", "--to-type", "issue",
		"--actor", w.actor, "--idempotency-key", "leftover-link")
	c.observe("leftover-link", link, 0)
}

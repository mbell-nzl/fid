//go:build integration

package integration

import (
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/mbell-nzl/fid/internal/gittest"
)

func TestHandedOffCIFailureReturnsBuilder(t *testing.T) {
	t.Parallel()
	handedOffCIFailureReturnsBuilder(t, false)
}

func TestHandedOffCIFailureReturnsScopedBuilder(t *testing.T) {
	t.Parallel()
	handedOffCIFailureReturnsBuilder(t, true)
}

func handedOffCIFailureReturnsBuilder(t *testing.T, inEpic bool) {
	t.Helper()
	j := newDoneJourney(t, "assured", inEpic)
	builder := loopWorker{t, j.binary, j.root, "agent:builder"}
	if got := p21Path(t, builder.call("status"), "result", "ci_candidates"); got != nil {
		t.Fatalf("CI candidate without required check names: %v", got)
	}
	other := gittest.AddWorktree(t, j.root)
	behindGit(t, other, "checkout", "--detach", "origin/trunk")
	config := string(readP21File(t, filepath.Join(other, ".fid.toml")))
	p22Write(t, other, ".fid.toml", config+"\n[merge]\nrequired_github_checks=['quality']\n")
	behindGit(t, other, "add", ".fid.toml")
	behindGit(t, other, "commit", "-qm", "Configure required CI")
	behindGit(t, other, "update-ref", "refs/remotes/origin/trunk", "HEAD")
	person := loopWorker{t, j.binary, other, "human:mark"}
	shown := builder.call("show", j.task)
	handoff := p21PathString(t, shown, "result", "handoff", "id")
	head := p21PathString(t, shown, "result", "handoff", "head")
	link := "https://github.com/mbell-nzl/fid/actions/runs/123/job/456"
	args := []string{"rework", "ci-failure", j.task, "--handoff", handoff, "--head", head, "--check", "quality", "--run", "123", "--attempt", "2", "--url", link, "--actor", person.actor}
	c := &loopContract{t: t, decl: readLoopDeclaration(t)}
	status := builder.call("status")
	var epicID any
	fixture := "ci-return-candidate"
	if inEpic {
		epicID = j.epic
		fixture = "ci-return-candidate-scoped"
	}
	c.observe(fixture, status, 0)
	wantCandidates := []any{map[string]any{"task_id": j.task, "epic_id": epicID, "handoff_id": handoff, "head": head,
		"pr": "https://github.com/mbell-nzl/fid/pull/63", "required_checks": []any{"quality"}}}
	if got := p21Path(t, status, "result", "ci_candidates"); !reflect.DeepEqual(got, wantCandidates) {
		t.Fatalf("CI candidates = %v, want %v", got, wantCandidates)
	}
	before := p21JournalEventCount(t, j.root)
	first := person.call(args...)
	c.observe("ci-return-recorded", first, 0)
	retry := person.call(args...) // A lost reply must not count another return.
	if p21Path(t, first, "result", "returned") != true || p21Path(t, retry, "result", "returned") != false ||
		p21Path(t, first, "result", "id") != p21Path(t, retry, "result", "id") || p21JournalEventCount(t, j.root) != before+1 {
		t.Fatalf("duplicate return: %v / %v", first, retry)
	}
	if got := p21Path(t, builder.call("status"), "result", "ci_candidates"); got != nil {
		t.Fatalf("returned task still offered as CI candidate: %v", got)
	}
	person.wantNext(j.epic, false, "none", "")
	text, _ := closureRunFID(t, j.binary, j.root, "next")
	if !strings.Contains(text, "CI rework: quality failed") || !strings.Contains(text, link) {
		t.Fatalf("human rework guidance = %s", text)
	}
	taken := builder.wantNext(j.epic, true, "rework", j.task)
	c.observe("ci-return-next", taken, 0)
	if got := p21PathString(t, taken, "result", "hold", "replaces"); got != j.hold {
		t.Fatalf("replaced hold = %s, want %s", got, j.hold)
	}
	failure := taken["result"].(map[string]any)["ci_failure"]
	want := map[string]any{"handoff_id": handoff, "head": head, "check": "quality", "run_id": float64(123), "attempt": float64(2), "url": link}
	if !reflect.DeepEqual(failure, want) {
		t.Fatalf("failure = %v, want %v", failure, want)
	}
	hold := p21PathString(t, taken, "result", "hold", "id")
	builder.call("park", "--hold", hold, "--actor", builder.actor, "--interrupted", "--reason", "Interrupted fixing CI", "--idempotency-key", "park-ci")
	builder.call("rebuild")
	before = p21JournalEventCount(t, j.root)
	retry = person.call(args...)
	if p21Path(t, retry, "result", "returned") != false || p21Path(t, retry, "result", "id") != p21Path(t, first, "result", "id") || p21JournalEventCount(t, j.root) != before {
		t.Fatalf("replayed duplicate failure: %v", retry)
	}
	// A backup/import has no GitHub connection and need not contain the
	// original git objects. The return receipt must still be recoverable.
	archive := filepath.Join(t.TempDir(), "ci-return.zip")
	builder.call("export", "create", archive)
	builder.call("export", "validate", archive)
	destination := gittest.NewWorkspace(t)
	p21Run(t, j.binary, destination, "--json", "export", "import", archive, "--repository", destination, "--idempotency-key", "import-ci-return")
	query := "SELECT * FROM ci_rework_returns"
	original, _ := closureRunFID(t, j.binary, j.root, "sql", query)
	imported, _ := closureRunFID(t, j.binary, destination, "sql", query)
	if original != imported || !strings.Contains(imported, link) {
		t.Fatalf("CI receipt changed after import: %s / %s", original, imported)
	}
	text, _ = closureRunFID(t, j.binary, j.root, "next")
	if !strings.Contains(text, "CI rework: quality failed") || !strings.Contains(text, "Interrupted here") || !strings.Contains(text, link) {
		t.Fatalf("human resumed CI guidance = %s", text)
	}
	resumed := builder.wantNext(j.epic, true, "resume", j.task)
	c.observe("ci-return-resume", resumed, 0)
	if got := resumed["result"].(map[string]any)["ci_failure"]; !reflect.DeepEqual(got, want) {
		t.Fatalf("resumed failure = %v, want %v", got, want)
	}
	rounds := builder.call("review", "list", j.task)["result"].(map[string]any)["rounds"].([]any)
	if len(rounds) != 0 {
		t.Fatalf("CI generated review rounds: %v", rounds)
	}
}

//go:build integration

package integration

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestMergedDigestAndRecipesOfflineJourney(t *testing.T) {
	t.Parallel()
	j := newDoneJourney(t, "standard", true)
	w := loopWorker{t, j.binary, j.root, "agent:builder"}
	w.call("epic", "validation", "add", j.epic, "--claim", "Inspect the fixture", "--verifier", "human", "--recipe", "recipe.md", "--actor", "human:mark", "--idempotency-key", "recipe")
	w.call("epic", "validation", "add", j.epic, "--claim", "Confirm the result", "--verifier", "human", "--recipe", "recipe.md", "--actor", "human:mark", "--idempotency-key", "recipe-again")
	approveJourneyEpic(t, j.root, j.epic)
	j.review(t, "primary", "APPROVE", "first-review")
	held := w.call("hold", j.task, "--actor", "human:mark", "--reason", "Inspect before merge", "--idempotency-key", "first-hold")
	j.pr["mergedAt"] = p21PathString(t, held, "result", "at")
	if out, stderr, err := j.run(t, "--json", "done", j.task, "--actor", "agent:builder"); err != nil {
		t.Fatalf("first merge: %v %s %s", err, out, stderr)
	}
	first := j.task
	second := w.create("task", "Second merged task", j.epic)
	approveJourneyEpic(t, j.root, j.epic)
	took := w.next(j.epic, true)
	hold := p21PathString(t, took, "result", "hold", "id")
	w.call("start", "--hold", hold, "--actor", w.actor, "--idempotency-key", "second-start")
	p22Write(t, j.root, "second.txt", "Second change\n")
	closureRun(t, j.root, "git", "add", ".")
	closureRun(t, j.root, "git", "-c", "user.name=fid test", "-c", "user.email=fid@example.test", "commit", "-qm", "Second task")
	w.call("check", "--hold", hold, "--actor", w.actor, "--idempotency-key", "second-check")
	h := w.call("handoff", "--hold", hold, "--actor", w.actor, "--pr", "https://github.com/mbell-nzl/fid/pull/64", "--idempotency-key", "second-handoff")
	j2 := newDoneObservation(t, j.root, j.binary, second, hold, h)
	j2.pr["number"], j2.pr["url"] = 64, "https://github.com/mbell-nzl/fid/pull/64"
	j2.requests[strings.Replace(donePRRequest, "63", "64", 1)] = map[string]any{"body": j2.pr}
	j2.review(t, "primary", "APPROVE", "second-review")
	// A recorded merge appears even before CI lets done finish.
	j2.ci = []any{}
	if out, stderr, err := j2.run(t, "--json", "done", second, "--actor", "agent:builder"); err == nil || !strings.Contains(stderr, `"code":"done-ci-waiting"`) {
		t.Fatalf("second merge: %v %s %s", err, out, stderr)
	}
	realGit, err := exec.LookPath("git")
	if err != nil {
		t.Fatal(err)
	}
	offlineBin := t.TempDir()
	for name, script := range map[string]string{
		"gh":  "#!/bin/sh\necho 'GitHub is unavailable' >&2\nexit 97\n",
		"git": "#!/bin/sh\nfor arg do\n case \"$arg\" in fetch|push|pull|clone|ls-remote) echo 'network unavailable' >&2; exit 97;; esac\ndone\nexec '" + realGit + "' \"$@\"\n",
	} {
		if err := os.WriteFile(filepath.Join(offlineBin, name), []byte(script), 0o700); err != nil {
			t.Fatal(err)
		}
	}
	configHome := t.TempDir()
	read := func(args ...string) string {
		t.Helper()
		c := exec.CommandContext(t.Context(), j.binary, args...)
		c.Dir = j.root
		c.Env = append(os.Environ(), "PATH="+offlineBin+string(os.PathListSeparator)+os.Getenv("PATH"), "XDG_CONFIG_HOME="+configHome)
		out, err := c.CombinedOutput()
		if err != nil {
			t.Fatalf("offline %v: %v %s", args, err, out)
		}
		return string(out)
	}
	status := read("status", "--all")
	merged := strings.Index(status, "MERGED  last 24 hours")
	if merged < 0 {
		t.Fatalf("no merged section: %s", status)
	}
	section := status[merged:]
	if a, b := strings.Index(section, first), strings.Index(section, second); a < 0 || b <= a || !strings.Contains(strings.Join(strings.Fields(section), " "), "held once") || !strings.Contains(section, "merged manually, waiting for CI") {
		t.Fatalf("merged order or details: %s", status)
	}
	jsonStatus := p23Envelope(t, read("--json", "status"))
	entries := p21Path(t, jsonStatus, "result", "merged").([]any)
	if len(entries) != 2 || entries[0].(map[string]any)["id"] != first || entries[0].(map[string]any)["hold_count"] != float64(1) || entries[1].(map[string]any)["done"] != false {
		t.Fatalf("merged JSON: %v", entries)
	}
	future := time.Now().Add(48 * time.Hour).Format("2006-01-02")
	if later := read("status", "--since", future); strings.Contains(later, "MERGED") || !strings.Contains(later, "IN PROGRESS") || !strings.Contains(later, second) {
		t.Fatalf("later window: %s", later)
	}
	shownText := read("show", j.epic)
	if strings.Contains(shownText, "Inspect the completed fixture.") {
		t.Fatalf("show printed the recipe: %s", shownText)
	}
	for _, row := range []string{
		"V1 [missing] Inspect the fixture · human · recipe.md",
		"V2 [missing] Confirm the result · human · recipe.md",
	} {
		if !strings.Contains(strings.Join(strings.Fields(shownText), " "), row) {
			t.Fatalf("show omitted %q: %s", row, shownText)
		}
	}
	shown := p23Envelope(t, read("--json", "show", j.epic))
	validations := p21Path(t, shown, "result", "validations").([]any)
	if len(validations) != 2 {
		t.Fatalf("validation count: %v", validations)
	}
	for _, validation := range validations {
		v := validation.(map[string]any)
		if recipeError, present := v["recipe_error"]; v["recipe_text"] != "Inspect the completed fixture.\n" || !present || recipeError != nil {
			t.Fatalf("recipe JSON: %v", v)
		}
	}
}

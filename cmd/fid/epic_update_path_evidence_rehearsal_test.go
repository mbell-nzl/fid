//go:build fid_epic_rehearsal

package main

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"maps"
	"os"
	"os/exec"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/mbell-nzl/fid/internal/epicmerge"
	"github.com/mbell-nzl/fid/internal/handoffrecord"
	"github.com/mbell-nzl/fid/internal/journal"
	"github.com/mbell-nzl/fid/internal/mergework"
	"github.com/mbell-nzl/fid/internal/policy"
	"github.com/mbell-nzl/fid/internal/reviewwork"
	fidmigrations "github.com/mbell-nzl/fid/migrations"
)

func assertNeutralRepairChecks(t *testing.T, m *epicPermitFixture, hold, repair, marker, pr, automaticTree, path string) {
	t.Helper()
	check := func(key string, names ...string) commandExecutionResult {
		return m.f.run(append([]string{"--json", "check", "--hold", hold, "--actor", "agent:builder", "--idempotency-key", key}, names...)...)
	}
	refuseHandoff := func(key string) {
		t.Helper()
		before := startEventCount(t, m.f.workspace)
		got := runEpicTargetHandoff(t, m.f, doneRunner(t, m.facts, nil), "--json", "handoff", "--hold", hold, "--actor", "agent:builder", "--idempotency-key", key, "--pr", pr)
		if got.err == nil || !strings.Contains(got.stderr, "checks-unsatisfied") || !strings.Contains(got.stderr, "repair-path") || startEventCount(t, m.f.workspace) != before {
			t.Fatalf("repair hand-off accepted inadequate check evidence: %+v", got)
		}
	}
	lifecycleResult(t, check("only-unit", "unit"), "check.execute")
	pruneRepairTree(t, m.f.workspace, automaticTree)
	refuseHandoff("missing-path-check")
	if err := os.Remove(marker); err != nil {
		t.Fatal(err)
	}
	pruneRepairTree(t, m.f.workspace, automaticTree)
	if got := check("failed-path-check"); got.err == nil || !strings.Contains(got.stderr, "repair-path") {
		t.Fatalf("automatic repair checks skipped the failing path check: %+v", got)
	}
	refuseHandoff("failed-path-handoff")
	writeBackupTestFile(t, marker, "pass")
	shown, _ := lifecycleResult(t, m.f.run("--json", "show", repair), "issue.show")
	for _, raw := range shown["checks"].([]any) {
		check := raw.(map[string]any)
		if check["name"] == "repair-path" && check["required"] == true && check["satisfied"] == false {
			start := check["start"].(map[string]any)
			if !reflect.DeepEqual(start["changed_path_bytes"], []any{base64.StdEncoding.EncodeToString([]byte(path))}) {
				t.Fatalf("check start omits the repair policy path: %v", start)
			}
			return
		}
	}
	t.Fatalf("show did not explain the required failed path check: %v", shown["checks"])
}

func assertNeutralRepairReviewRefused(t *testing.T, m *epicPermitFixture, repair, stream string) {
	t.Helper()
	in := reviewInput()
	in["stream"] = stream
	in["profiles"] = []string{"code"}
	in["reviewer"].(map[string]any)["session_id"] = "missing-test-profile-" + stream
	before := startEventCount(t, m.f.workspace)
	got := recordReviewTask(t, m.f, in, "repair-code-only-"+stream, "agent:reviewer", repair)
	if got.err == nil || !strings.Contains(got.stderr, "missing required profile test-adequacy") || startEventCount(t, m.f.workspace) != before {
		t.Fatalf("repair accepted code-only %s review: %+v", stream, got)
	}
}

// The recorded automatic tree is not reachable from either resolved parent
// or head. A fresh clone or Git garbage collection can leave it absent.
func pruneRepairTree(t *testing.T, root, tree string) {
	t.Helper()
	if tree == "" {
		return
	}
	runGitForTest(t, root, "prune", "--expire=now")
	if err := exec.Command("git", "-C", root, "cat-file", "-e", tree).Run(); err == nil {
		t.Fatal("fixture's automatic merge tree was not pruned")
	}
}

// A newly required conditional check must be enforced at permit preparation
// even though the hand-off already passed its original path-specific policy.
func assertRepairCurrentPathCheck(t *testing.T, m *epicPermitFixture, main, path string) {
	t.Helper()
	changed := changeDefaultPolicyAt(t, m.f, main, func(raw string) string {
		return strings.ReplaceAll(raw, "checks = ['unit', 'repair-path']", "checks = ['unit', 'repair-path', 'new-path']") +
			"\n[checks.new-path]\nrun = ['true']\ntimeout = '1m'\nwhen_changed = ['**/" + path + "']\n"
	})
	setHistoricalMain(t, m, changed)
	m.refuseInitial(t, "checks unsatisfied", "new-path")
	setHistoricalMain(t, m, main)
}

// Exercise both the live Git re-comparison and the journal's offline attempt
// admission. The hand-off policy paths include incoming.go, but that path is
// not an edit made by the repair. Substituting it must not change the scope
// recorded on the permit or the hand-off.
func assertRepairMergePathAdmission(t *testing.T, m *epicPermitFixture, permit mergework.EpicMergePermit) {
	t.Helper()
	q, err := reviewwork.OpenProjection(m.f.workspace)
	if err != nil {
		t.Fatal(err)
	}
	defer closeCommandDB(t, q)
	h, err := handoffrecord.Latest(q, permit.TaskID)
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(h.Paths(), []string{"duplicate.go", "incoming.go"}) || !reflect.DeepEqual(policy.PathsFromBytes(h.RepairPathBytes), []string{"duplicate.go"}) {
		t.Fatalf("hand-off lost its committed or repair-specific paths: %+v", h)
	}
	attempt := epicmerge.Attempt{ID: "probe", Attribution: epicmerge.Attribution, Method: "merge", At: h.At, Permit: permit}
	if err := epicmerge.AdmitAttempt(q, attempt); err != nil {
		t.Fatalf("valid attempt refused offline: %v", err)
	}
	attempt.Permit.RepairPaths = []string{"incoming.go"}
	if err := epicmerge.AdmitAttempt(q, attempt); err == nil || !strings.Contains(err.Error(), "repair paths differ from the hand-off") {
		t.Fatalf("replay accepted a different repair scope: %v", err)
	}
	setHandoff := func(record handoffrecord.Record) {
		t.Helper()
		raw, err := json.Marshal(record)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := q.Exec(`UPDATE handoffs SET record_json=? WHERE id=?`, string(raw), record.ID); err != nil {
			t.Fatal(err)
		}
	}
	defer setHandoff(h)
	wrong := h
	wrong.RepairPathBytes = policy.PathBytes([]string{"incoming.go"})
	setHandoff(wrong)
	m.refuseInitial(t, "repair paths differ from the hand-off")
	// Keep the exact repair evidence but omit it from the paths governing
	// checks and review profiles. The live and offline gates must refuse it.
	wrong = h
	wrong.SetPaths([]string{"incoming.go"})
	index := slices.Index(h.RequiredChecks, "repair-path")
	if index < 0 {
		t.Fatal("fixture lacks the repair check receipt")
	}
	omittedCheck := h.ResultIDs[index]
	wrong.RequiredChecks = slices.Delete(slices.Clone(h.RequiredChecks), index, index+1)
	wrong.ResultIDs = slices.Delete(slices.Clone(h.ResultIDs), index, index+1)
	wrong.DefinitionDigests = maps.Clone(h.DefinitionDigests)
	delete(wrong.DefinitionDigests, "repair-path")
	setHandoff(wrong)
	m.refuseInitial(t, "repair paths differ from the hand-off")
	attempt.Permit = permit
	attempt.Permit.CheckIDs = slices.DeleteFunc(slices.Clone(permit.CheckIDs), func(id string) bool { return id == omittedCheck })
	if err := epicmerge.AdmitAttempt(q, attempt); err == nil || !strings.Contains(err.Error(), "missing from hand-off policy paths") {
		t.Fatalf("replay accepted policy paths omitting the repair: %v", err)
	}
	setHandoff(h)
	if _, err := mergework.PrepareEpicMerge(context.Background(), m.options, m.request, m.runner(t)); err != nil {
		t.Fatalf("restored hand-off was refused: %v", err)
	}
}

// An imported ledger has the receipts but no Git objects for this run. Its
// hand-off must still carry the repair's exact paths, and a counted update
// must have the identical scope. Probe the canonical journal in the isolated
// imported repository, leaving the original repair journey intact.
func assertRepairHandoffReplay(t *testing.T, root, task string, conflict bool) {
	t.Helper()
	for _, file := range mustJournalPaths(t, root) {
		original := mustReadCommandFile(t, file)
		lines := splitJournalLines(original)
		for i, line := range lines {
			var event journal.Event
			if err := json.Unmarshal([]byte(line), &event); err != nil {
				t.Fatal(err)
			}
			if event.EventType != "task.handed-off" || event.Aggregate.ID != task {
				continue
			}
			receipt := event.Effects[0].Values
			var h handoffrecord.Record
			if err := json.Unmarshal([]byte(receipt["record_json"].(string)), &h); err != nil {
				t.Fatal(err)
			}
			defer writeBackupTestFile(t, file, string(original))
			refuse := func(changed handoffrecord.Record, want string) {
				t.Helper()
				receipt["record_json"] = mergeAdmissionJSON(t, changed)
				lines[i] = mergeAdmissionJSON(t, event)
				writeBackupTestFile(t, file, strings.Join(lines, "\n")+"\n")
				if _, err := journal.RebuildWorkspace(root, fidmigrations.FS); err == nil || !strings.Contains(err.Error(), want) {
					t.Fatalf("replay accepted altered repair evidence, want %q: %v", want, err)
				}
			}
			missing := h
			missing.RepairPathBytes = nil
			refuse(missing, "repair hand-off requires its edited paths")
			other := h
			other.RepairPathBytes = policy.PathBytes([]string{"incoming.go"})
			if conflict {
				refuse(other, "repair hand-off omits conflicting path")
			} else {
				refuse(other, "repair paths differ from the hand-off")
				missing = h
				missing.SetPaths([]string{"incoming.go"})
				refuse(missing, "missing from hand-off policy paths")
			}
			return
		}
	}
	t.Fatal("imported journal lacks the repair hand-off")
}

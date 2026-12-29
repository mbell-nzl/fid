//go:build integration

package integration

import (
	"bytes"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/mbell-nzl/fid/internal/checkrecord"
	"github.com/mbell-nzl/fid/internal/config"
	"github.com/mbell-nzl/fid/internal/journal"
	fidmigrations "github.com/mbell-nzl/fid/migrations"
)

func TestCheckRetriesRepositoryCapture(t *testing.T) {
	t.Parallel()
	for _, scenario := range []struct {
		name         string
		changeAfter  int
		names        []string
		wantFinished int
		failGit      bool
	}{
		{"before-start", 0, []string{"pass"}, 0, false},
		{"before-start-git-error", 0, []string{"pass"}, 0, true},
		{"after-child", 4, []string{"pass"}, 1, false},
		{"after-child-with-later-name", 4, []string{"pass", "slow"}, 1, false},
		{"after-failed-child", 4, []string{"fail", "slow"}, 1, true},
		{"before-next-child", 6, []string{"pass", "slow"}, 1, false},
		{"before-next-child-git-error", 6, []string{"pass", "slow"}, 1, true},
	} {
		t.Run(scenario.name, func(t *testing.T) {
			t.Parallel()
			pair, _ := p24LeanPair(t, "")
			binary := integrationFIDBinary(t)
			wantOutcome, wantExit, wantOutput := "passed", float64(0), ""
			if scenario.names[0] == "fail" {
				configureCaptureFailingChild(t, pair.root)
				wantOutcome, wantExit, wantOutput = "failed", float64(7), "sample\n"
			}
			args := append([]string{"--json", "check"}, scenario.names...)
			args = append(args, pair.args[2:]...)
			bin := captureChangingGit(t, scenario.changeAfter, scenario.failGit)
			run := func(args []string, changing bool) (map[string]any, int) {
				t.Helper()
				command := exec.Command(binary, args...)
				command.Dir = pair.root
				if changing {
					command.Env = append(command.Environ(), "PATH="+bin+string(os.PathListSeparator)+os.Getenv("PATH"))
				}
				var stdout, stderr bytes.Buffer
				command.Stdout, command.Stderr = &stdout, &stderr
				err := command.Run()
				raw, exit := stdout.Bytes(), 0
				if err != nil {
					exit = processExitCode(t, err)
					raw = stderr.Bytes()
					if stdout.Len() != 0 {
						t.Fatalf("failure also wrote stdout: %s", stdout.String())
					}
				}
				var reply map[string]any
				if err := json.Unmarshal(raw, &reply); err != nil {
					t.Fatalf("check reply exit %d: %s / %s: %v", exit, stdout.String(), stderr.String(), err)
				}
				return reply, exit
			}
			failed, exit := run(args, true)
			if exit != 4 || failed["operation"] != "check.execute" || failed["ok"] != false ||
				p21PathString(t, failed, "error", "code") != "repository-unavailable" ||
				p21Path(t, failed, "error", "retryable") != true ||
				p21PathString(t, failed, "error", "details", "reason") != "changed-during-capture" {
				t.Fatalf("moving repository: exit=%d, reply=%v", exit, failed)
			}
			wantDetail := "repository evidence changed; retry"
			if scenario.failGit {
				wantDetail = "enumerate untracked changes: exit status 73"
			}
			if detail := p21PathString(t, failed, "error", "details", "detail"); detail != wantDetail {
				t.Fatalf("capture refusal detail = %q, want %q", detail, wantDetail)
			}
			if !scenario.failGit {
				if err := os.Remove(filepath.Join(pair.root, "moving.txt")); err != nil {
					t.Fatal(err)
				}
			}
			conn := p22FaultDB(t, pair.root)
			defer func() { _ = conn.Close() }()
			var starts, results, passes int
			if err := conn.QueryRow(`SELECT (SELECT count(*) FROM check_starts), count(*),
				count(CASE WHEN json_extract(result_json,'$.counts') THEN 1 END) FROM check_results`).Scan(&starts, &results, &passes); err != nil {
				t.Fatal(err)
			}
			wantPasses := 0
			if scenario.changeAfter == 6 {
				wantPasses = 1 // earlier child had a stable, clean tree
			}
			if starts != scenario.wantFinished || results != starts || passes != wantPasses {
				t.Fatalf("starts=%d results=%d counting passes=%d", starts, results, passes)
			}
			if starts != 0 {
				var task string
				if err := conn.QueryRow(`SELECT task_id FROM check_starts LIMIT 1`).Scan(&task); err != nil {
					t.Fatal(err)
				}
				shown := p21Run(t, binary, pair.root, "--json", "show", task)
				found := false
				for _, raw := range p21Path(t, shown, "result", "checks").([]any) {
					check := raw.(map[string]any)
					if check["name"] != scenario.names[0] {
						continue
					}
					found = true
					finished := check["result"].(map[string]any)
					if finished["outcome"] != wantOutcome || finished["exit_code"] != wantExit || finished["output_excerpt"] != wantOutput {
						t.Fatalf("child outcome was lost: %v", finished)
					}
					if finished["counts"] != (wantPasses == 1) || check["satisfied"] != (wantPasses == 1) {
						t.Fatalf("unexpected satisfaction for recorded receipt: %v", check)
					}
					if wantPasses == 0 && (!reflect.DeepEqual(finished["reasons"], []any{"tree-unavailable"}) ||
						!reflect.DeepEqual(finished["tree"], map[string]any{"head": "", "tree": "", "dirty": false, "dirty_digest": nil})) {
						t.Fatalf("unstable end capture invented tree evidence: %v", finished)
					}
				}
				if !found {
					t.Fatalf("show omitted the closed receipt: %v", shown)
				}
				// Replay from the journal must
				// preserve the same failure and allow a fresh keyed execution.
				p21Run(t, binary, pair.root, "--json", "rebuild")
				replayed, replayExit := run(args, false)
				if replayExit != 4 || !reflect.DeepEqual(replayed, failed) {
					t.Fatalf("same-key request did not return its recorded observation failure: %d %v", replayExit, replayed)
				}
			}
			// A fresh key runs on the now stable repository and counts.
			fresh := append([]string{"--json", "check"}, pair.args[1:]...)
			fresh[len(fresh)-1] = "fresh-check"
			passed, exit := run(fresh, false)
			if exit != 0 || passed["ok"] != true {
				t.Fatalf("fresh check failed: %d %v", exit, passed)
			}
			checks := p21Path(t, passed, "result", "checks").([]any)
			if len(checks) != 1 || checks[0].(map[string]any)["counts"] != true {
				t.Fatalf("fresh check did not count: %v", checks)
			}
			if scenario.name == "after-child" {
				assertRebuildRefusesMalformedCaptureRefusal(t, pair.root, args[len(args)-1], func(refusal *checkrecord.Refusal) {
					refusal.Details["detail"] = ""
				})
			}
			if scenario.name == "before-next-child" {
				assertRebuildRefusesMalformedCaptureRefusal(t, pair.root, args[len(args)-1], func(refusal *checkrecord.Refusal) {
					refusal.Details["extra"] = "unexpected"
				})
			}
			if scenario.name == "after-child-with-later-name" {
				assertRebuildRefusesUnfinishedUnavailableEndTree(t, pair.root, args[len(args)-1])
			}
		})
	}
}

// Give just this fixture a child that emits output before failing.
func configureCaptureFailingChild(t *testing.T, root string) {
	t.Helper()
	path := filepath.Join(root, ".fid.toml")
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	policy := strings.Replace(string(raw), "[checks.fail]\nrun=['false']", "[checks.fail]\nrun=['sh','-c','echo sample; exit 7']", 1)
	if policy == string(raw) {
		t.Fatal("fixture lacked the failing check")
	}
	if err := os.WriteFile(path, []byte(policy), 0o600); err != nil {
		t.Fatal(err)
	}
	closureRun(t, root, "git", "add", ".fid.toml")
	closureRun(t, root, "git", "-c", "user.name=fid test", "-c", "user.email=fid@example.test", "commit", "-qm", "Failing child with output")
	closureRun(t, root, "git", "update-ref", "refs/remotes/origin/trunk", "HEAD")
}

func TestCheckCountsAfterRepositoryCaptureSettles(t *testing.T) {
	t.Parallel()
	pair, _ := p24LeanPair(t, "")
	bin := captureChangingGit(t, -1, false)
	command := exec.Command(integrationFIDBinary(t), append([]string{"--json"}, pair.args...)...)
	command.Dir = pair.root
	command.Env = append(command.Environ(), "PATH="+bin+string(os.PathListSeparator)+os.Getenv("PATH"))
	output, err := command.CombinedOutput()
	if err != nil {
		t.Fatalf("settled capture did not pass: %v: %s", err, output)
	}
	var reply map[string]any
	if err := json.Unmarshal(output, &reply); err != nil {
		t.Fatal(err)
	}
	checks := p21Path(t, reply, "result", "checks").([]any)
	if reply["ok"] != true || len(checks) != 1 || checks[0].(map[string]any)["counts"] != true {
		t.Fatalf("settled clean capture did not count: %v", reply)
	}
	reads, err := os.ReadFile(filepath.Join(bin, "reads"))
	if err != nil || string(reads) != "8" {
		t.Fatalf("expected a fresh matching pair after the change, then pairs at start and finish: %q %v", reads, err)
	}
}

// Run real Git, then change the worktree or fail selected untracked
// enumerations. Raw-state reads use a different command. The fixture can
// make a pair disagree or report a specific Git failure.
func captureChangingGit(t *testing.T, changeAfter int, failGit bool) string {
	t.Helper()
	git, err := exec.LookPath("git")
	if err != nil {
		t.Fatal(err)
	}
	bin := t.TempDir()
	script := fmt.Sprintf(`#!/usr/bin/env python3
import subprocess, sys
from pathlib import Path
args = sys.argv[1:]
status = subprocess.run([%q, *args]).returncode
if any(args[i:i+2] == ["ls-files", "--others"] for i in range(len(args)-1)):
    counter = Path(__file__).with_name("reads")
    n = int(counter.read_text()) if counter.exists() else 0
    counter.write_text(str(n+1))
    root = Path(args[args.index("-C")+1])
    assert not (root / ".git/fid/write.lock").exists(), "capture ran under the journal lock"
    path = root / "moving.txt"
    change_after = %d
    if change_after < 0:
        if n == 0:
            path.write_text("change")
        elif n == 1:
            path.unlink()
    elif n >= change_after:
        if %q == "true":
            sys.exit(73)
        with path.open("a") as f:
            f.write("change")
sys.exit(status)
`, git, changeAfter, fmt.Sprint(failGit))
	if err := os.WriteFile(filepath.Join(bin, "git"), []byte(script), 0o700); err != nil {
		t.Fatal(err)
	}
	return bin
}

// The end-tree sentinel can never substantiate a pass, including when a
// journal is replayed. Alter only the observed tree of a real passing receipt.
func TestRebuildRefusesCountingUnavailableEndTree(t *testing.T) {
	t.Parallel()
	pair, _ := p24LeanPair(t, "")
	p21Run(t, integrationFIDBinary(t), pair.root, append([]string{"--json"}, pair.args...)...)
	changed := false
	for file, data := range closureJournalFileBytes(t, pair.root) {
		lines := bytes.Split(data, []byte("\n"))
		for index, raw := range lines {
			if len(raw) == 0 {
				continue
			}
			var event journal.Event
			if err := json.Unmarshal(raw, &event); err != nil {
				t.Fatal(err)
			}
			if event.EventType != "check.result-recorded" {
				continue
			}
			for i, effect := range event.Effects {
				if effect.Table != "check_results" {
					continue
				}
				var result checkrecord.Result
				if err := json.Unmarshal([]byte(effect.Values["result_json"].(string)), &result); err != nil {
					t.Fatal(err)
				}
				if !result.Counts {
					t.Fatal("fixture lacked a counting pass")
				}
				result.Tree = checkrecord.Tree{}
				payload, err := json.Marshal(result)
				if err != nil {
					t.Fatal(err)
				}
				event.Effects[i].Values["result_json"] = string(payload)
				changed = true
			}
			var err error
			lines[index], err = json.Marshal(event)
			if err != nil {
				t.Fatal(err)
			}
		}
		if err := os.WriteFile(filepath.Join(config.LedgerDir(pair.root), "journal", file), bytes.Join(lines, []byte("\n")), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	if !changed {
		t.Fatal("no check result to mutate")
	}
	_, err := journal.RebuildWorkspace(pair.root, fidmigrations.FS)
	if err == nil || !strings.Contains(err.Error(), "check qualification differs from observations") {
		t.Fatalf("rebuild accepted a counting pass with no end tree: %v", err)
	}
}

// A non-counting result with an unavailable end tree must also close its
// request. Keep the recorded result and its matching retry summary, but forge
// an unfinished response that would otherwise be valid between check names.
func assertRebuildRefusesUnfinishedUnavailableEndTree(t *testing.T, root, key string) {
	t.Helper()
	changed := false
	for file, data := range closureJournalFileBytes(t, root) {
		lines := bytes.Split(data, []byte("\n"))
		for index, raw := range lines {
			if len(raw) == 0 {
				continue
			}
			var event journal.Event
			if err := json.Unmarshal(raw, &event); err != nil {
				t.Fatal(err)
			}
			if event.EventType != "check.result-recorded" || event.Idempotency == nil || event.Idempotency.Key != key {
				continue
			}
			effects := slices.DeleteFunc(event.Effects, func(effect journal.Effect) bool {
				return effect.Table == "check_requests"
			})
			if changed || len(effects) != len(event.Effects)-1 {
				t.Fatal("fixture should have exactly one result completing its request")
			}
			event.Effects = effects
			for _, effect := range event.Effects {
				if effect.Table != "idempotency_results" {
					continue
				}
				var response checkrecord.Response
				if err := json.Unmarshal([]byte(effect.Values["result_json"].(string)), &response); err != nil {
					t.Fatal(err)
				}
				if !response.Complete || response.Failure == nil || response.Failure.Code != "repository-unavailable" ||
					!slices.Equal(response.NotStarted, []string{"slow"}) {
					t.Fatalf("fixture lacked a closed capture refusal with a later name: %+v", response)
				}
				response.Complete = false
				response.Failure = nil
				response.EventID = ""
				response.OccurredAt = ""
				response.NotStarted = []string{}
				payload, err := json.Marshal(response)
				if err != nil {
					t.Fatal(err)
				}
				effect.Values["result_json"] = string(payload)
				changed = true
			}
			var err error
			lines[index], err = json.Marshal(event)
			if err != nil {
				t.Fatal(err)
			}
		}
		if err := os.WriteFile(filepath.Join(config.LedgerDir(root), "journal", file), bytes.Join(lines, []byte("\n")), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	if !changed {
		t.Fatal("no completed check response to mutate")
	}
	_, err := journal.RebuildWorkspace(root, fidmigrations.FS)
	if err == nil || !strings.Contains(err.Error(), "missing end tree must complete the check request") {
		t.Fatalf("rebuild accepted or misdiagnosed an unfinished request with no end tree: %v", err)
	}
}

// The diagnostic is not reproducible at replay time, but the refusal's
// closed shape and nonempty detail must still be validated. Alter both copies
// of a completed request so equality between the copies cannot catch it.
func assertRebuildRefusesMalformedCaptureRefusal(t *testing.T, root, key string, edit func(*checkrecord.Refusal)) {
	t.Helper()
	for file, data := range closureJournalFileBytes(t, root) {
		lines := bytes.Split(data, []byte("\n"))
		for index, raw := range lines {
			if len(raw) == 0 {
				continue
			}
			var event journal.Event
			if err := json.Unmarshal(raw, &event); err != nil {
				t.Fatal(err)
			}
			if event.Idempotency == nil || event.Idempotency.Key != key ||
				(event.EventType != "check.result-recorded" && event.EventType != "check.stopped") {
				continue
			}
			changed := 0
			for _, effect := range event.Effects {
				for _, column := range []string{"response_json", "result_json"} {
					if effect.Table != "check_requests" && effect.Table != "idempotency_results" {
						continue
					}
					if raw, ok := effect.Values[column].(string); ok {
						var response checkrecord.Response
						if err := json.Unmarshal([]byte(raw), &response); err != nil {
							t.Fatal(err)
						}
						if !response.Complete || response.Failure == nil || response.Failure.Code != "repository-unavailable" {
							continue
						}
						edit(response.Failure)
						payload, err := json.Marshal(response)
						if err != nil {
							t.Fatal(err)
						}
						effect.Values[column] = string(payload)
						changed++
					}
				}
			}
			if changed == 0 {
				continue
			}
			if changed != 2 {
				t.Fatalf("changed %d response copies, want 2", changed)
			}
			var err error
			lines[index], err = json.Marshal(event)
			if err != nil {
				t.Fatal(err)
			}
			path := filepath.Join(config.LedgerDir(root), "journal", file)
			if err := os.WriteFile(path, bytes.Join(lines, []byte("\n")), 0o600); err != nil {
				t.Fatal(err)
			}
			_, err = journal.RebuildWorkspace(root, fidmigrations.FS)
			if restoreErr := os.WriteFile(path, data, 0o600); restoreErr != nil {
				t.Fatal(restoreErr)
			}
			if err == nil || !strings.Contains(err.Error(), "invalid repository capture refusal") {
				t.Fatalf("rebuild accepted or misdiagnosed a malformed capture refusal: %v", err)
			}
			return
		}
	}
	t.Fatal("no completed capture refusal to mutate")
}

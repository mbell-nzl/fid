//go:build integration

package integration

import (
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
)

func TestFirstLoopReusesBuilderChecks(t *testing.T) {
	t.Parallel()
	for _, tt := range []struct {
		name       string
		builder    string
		wantChecks int
		wantReuse  bool
	}{
		{"passed", "all", 1, true},
		{"later-commit", "all", 2, false},
		{"no-check", "none", 1, false},
		{"missing-required", "test", 2, false},
		{"latest-failed", "all", 3, false},
		{"optional-failed", "all", 2, true},
		{"no-required", "none", 0, true},
	} {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			j := newFirstLoop(t, "approve")
			firstLoopLogChecks(t, &j)
			if tt.name == "missing-required" || tt.name == "latest-failed" || tt.name == "optional-failed" || tt.name == "no-required" {
				policy := string(readP21File(t, filepath.Join(j.root, ".fid.toml")))
				if tt.name == "missing-required" {
					policy = strings.Replace(policy, "checks=['test']", "checks=['test','extra']", 1)
					policy += "\n[checks.extra]\nrun=['true']\ntimeout='1m'\n"
				} else if tt.name == "latest-failed" {
					code := "from pathlib import Path; import sys; sys.exit(Path(" + strconv.Quote(filepath.Join(j.state, "fail-check")) + ").exists())"
					policy = strings.Replace(policy, "run=['true']", "run=['python3','-c','"+code+"']", 1)
				} else if tt.name == "optional-failed" {
					policy += "\n[checks.extra]\nrun=['false']\ntimeout='1m'\n"
				} else {
					policy = strings.Replace(policy, "checks=['test']", "checks=[]", 1)
				}
				p22Write(t, j.root, ".fid.toml", policy)
				closureRun(t, j.root, "git", "add", ".")
				closureRun(t, j.root, "git", "commit", "-qm", "Check reuse policy")
				closureRun(t, j.root, "git", "push", "-q", "origin", "HEAD:trunk")
			}
			firstLoopBuilderCheck(t, j, tt.builder, tt.name == "later-commit")
			if tt.name == "latest-failed" || tt.name == "optional-failed" {
				name := "test"
				if tt.name == "optional-failed" {
					name = "extra"
				}
				firstLoopReplaceStub(t, j, "agent", `    log(kind="builder-checked",`, `    (state / "fail-check").touch()
    failed = subprocess.run([os.environ["LOOP_FID"], "--json", "check", `+strconv.Quote(name)+`, "--hold", os.environ["LOOP_HOLD"],
        "--actor", os.environ["LOOP_ACTOR"], "--idempotency-key", os.environ["LOOP_SESSION"] + "-check-2"], capture_output=True, text=True)
    assert failed.returncode == 8 and json.loads(failed.stderr)["error"]["code"] == "check-unsuccessful", failed
    (state / "fail-check").unlink()
    log(kind="builder-checked",`)
			}
			out := j.run(t, 0)
			var checks, builderChecks int
			for _, call := range j.calls(t) {
				if call["kind"] == "builder-checked" {
					for _, raw := range call["checks"].([]any) {
						check := raw.(map[string]any)
						if tt.name == "missing-required" && check["name"] == "extra" && (check["required"] != true || check["satisfied"] != false || check["result"] != nil) {
							t.Fatalf("fixture lacks a missing required receipt: %v", check)
						}
						if tt.name == "latest-failed" && check["satisfied"] != false {
							t.Fatalf("failed latest check still satisfied: %v", check)
						}
					}
				}
				if call["kind"] != "check" {
					continue
				}
				checks++
				if strings.HasSuffix(call["key"].(string), "-check-1") {
					builderChecks++
				}
			}
			if checks != tt.wantChecks || (builderChecks == 1) != (tt.builder != "none") {
				t.Fatalf("fid check calls=%d (builder=%d), want %d: %s", checks, builderChecks, tt.wantChecks, out)
			}
			reuseLine := "reusing required checks for " + j.task + " on the current tree"
			if got := strings.Count(out, reuseLine); (got == 1) != tt.wantReuse || got > 1 {
				t.Fatalf("reuse lines=%d, want reuse=%t: %s", got, tt.wantReuse, out)
			}
			w := loopWorker{t, j.binary, j.root, "agent:sol-builder"}
			shown := w.call("show", j.task)
			if p21PathString(t, shown, "result", "issue", "status") != "in_review" || p21Path(t, shown, "result", "handoff") == nil {
				t.Fatalf("loop did not hand off: %v", shown)
			}
			for _, raw := range p21Path(t, shown, "result", "checks").([]any) {
				check := raw.(map[string]any)
				if check["required"] == true && check["satisfied"] != true {
					t.Fatalf("hand-off lacks a counting pass: %v", check)
				}
			}
		})
	}
}

// Observe invocations without replacing fid's real receipt evaluation.
func firstLoopLogChecks(t *testing.T, j *firstLoop) {
	t.Helper()
	wrapper := filepath.Join(j.state, "bin", "fid-wrapper")
	script := `#!/usr/bin/env python3
import json, os, sys
from pathlib import Path
args = sys.argv[1:]
if args[:2] == ["--json", "check"]:
    with (Path(os.environ["FIRST_LOOP_STATE"]) / "calls.jsonl").open("a") as log:
        log.write(json.dumps({"kind":"check", "key":args[args.index("--idempotency-key") + 1]}) + "\n")
binary = os.environ["FIRST_LOOP_REAL_FID"]
os.execv(binary, [binary, *args])
`
	if err := os.WriteFile(wrapper, []byte(script), 0o700); err != nil {
		t.Fatal(err)
	}
	j.env = append(j.env, "LOOP_FID="+wrapper, "FIRST_LOOP_REAL_FID="+j.binary)
}

func firstLoopBuilderCheck(t *testing.T, j firstLoop, selection string, laterCommit bool) {
	t.Helper()
	if selection == "none" {
		return
	}
	names := ""
	if selection != "all" {
		names = `"` + selection + `", `
	}
	injection := `    fid("check", ` + names + `"--hold", os.environ["LOOP_HOLD"], "--actor", os.environ["LOOP_ACTOR"],
        "--idempotency-key", os.environ["LOOP_SESSION"] + "-check-1")
    log(kind="builder-checked", checks=fid("show", work["task"]["id"])["checks"])
`
	if laterCommit {
		injection += `    Path("after-check.txt").write_text("Committed after the passing check.\n")
    subprocess.run(["git", "add", "."], check=True)
    subprocess.run(["git", "commit", "-qm", "fix: edit after check"], check=True)
`
	}
	firstLoopReplaceStub(t, j, "agent", `    Path(os.environ["LOOP_REPORT"]).write_text`, injection+`    Path(os.environ["LOOP_REPORT"]).write_text`)
}

//go:build integration

package integration

import (
	"bytes"
	"context"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/mbell-nzl/fid/internal/config"
	"github.com/mbell-nzl/fid/internal/gittest"
)

type firstLoop struct {
	root, binary, task, state string
	env                       []string
}

// A loop invocation can span a build, rework, reviews and several backups.
// Leave room for contention from other tests while still bounding a hang.
const firstLoopRunTimeout = 2 * time.Minute

func TestFirstLoopCtrlCParksBuild(t *testing.T) {
	t.Parallel()
	j := newFirstLoop(t, "ctrl-c")
	ctx, cancel := context.WithTimeout(t.Context(), 30*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, "python3", filepath.Join(integrationRepositoryRoot(), "loops/loop.py"))
	cmd.WaitDelay = 2 * time.Second
	cmd.Dir, cmd.Env = j.root, j.env
	var out bytes.Buffer
	cmd.Stdout, cmd.Stderr = &out, &out
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = cmd.Process.Kill() })
	deadline := time.Now().Add(10 * time.Second)
	for {
		if _, err := os.Stat(filepath.Join(j.state, "built")); err == nil {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("agent did not start before deadline")
		}
		time.Sleep(20 * time.Millisecond)
	}
	if err := cmd.Process.Signal(os.Interrupt); err != nil {
		t.Fatal(err)
	}
	if got := processExitCode(t, cmd.Wait()); got != 1 || !strings.Contains(out.String(), "Ctrl-C") {
		t.Fatalf("interrupted loop exit=%d: %s", got, out.String())
	}
	w := loopWorker{t, j.binary, j.root, "agent:sol-builder"}
	w.wantNext("", false, "resume", j.task)
	j.run(t, 0)
	if outcomes := backupJourneyOutcomes(t, j.root); len(outcomes) != 4 {
		t.Fatalf("backups after interrupt, resumed build and review = %v", outcomes)
	}
}

func newFirstLoop(t *testing.T, scenario string) firstLoop {
	t.Helper()
	root, binary := handoffJourneyRepo(t, true)
	// The loop can make a merge commit; CI has no global git identity.
	closureRun(t, root, "git", "config", "user.name", "fid test")
	closureRun(t, root, "git", "config", "user.email", "fid@example.test")
	p22Write(t, root, "docs/briefs/test.md", "Approved test brief: implement the retry.\n")
	raw := readP21File(t, filepath.Join(root, ".fid.toml"))
	policy := strings.Replace(string(raw), "test_adequacy=[]", "test_adequacy=['**/*_test.go']", 1)
	if scenario == "assured" {
		policy += "\n[lanes.assured]\nchecks=['test']\n"
	}
	p22Write(t, root, ".fid.toml", policy)
	closureRun(t, root, "git", "add", ".")
	closureRun(t, root, "git", "-c", "user.name=fid test", "-c", "user.email=fid@example.test", "commit", "-qm", "Brief and review paths")
	closureRun(t, root, "git", "push", "-q", "origin", "HEAD:trunk")
	w := loopWorker{t, binary, root, "agent:sol-builder"}
	var brief []string
	if scenario != "no-brief" {
		brief = []string{"--spec-md", "docs/briefs/test.md"}
	}
	task := w.create("task", "First loop task", "", brief...)
	if scenario == "assured" {
		w.call("issue", "update", task, "--lane", "assured", "--actor", "human:planner", "--idempotency-key", "assured")
	}
	w.call("issue", "ac", "add", task, "--ordinal", "1", "--text", "Retries are covered", "--actor", "human:planner", "--idempotency-key", "criterion")
	state := t.TempDir()
	bin := filepath.Join(state, "bin")
	if err := os.Mkdir(bin, 0o700); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"agent", "gh", "codex", "claude"} {
		if err := os.WriteFile(filepath.Join(bin, name), readP21File(t, "testdata/first-loop-stub.py"), 0o700); err != nil {
			t.Fatal(err)
		}
	}
	backup := filepath.Join(state, "backups.git")
	closureRun(t, root, "git", "init", "--bare", "-q", backup)
	configHome := filepath.Join(state, "config")
	if err := config.SetBackupTarget(filepath.Join(configHome, "fid/config.toml"), backup); err != nil {
		t.Fatal(err)
	}
	env := append(os.Environ(), "PATH="+bin+string(os.PathListSeparator)+os.Getenv("PATH"),
		"GIT_CONFIG_GLOBAL=/dev/null", "GIT_CONFIG_SYSTEM=/dev/null",
		"XDG_CONFIG_HOME="+configHome, "XDG_CACHE_HOME="+filepath.Join(state, "cache"),
		"LOOP_FID="+binary, "LOOP_GH_REPO=mbell-nzl/fid", "LOOP_BUILDER_COMMAND="+filepath.Join(bin, "agent")+" --json",
		"LOOP_REVIEWER_COMMAND="+filepath.Join(bin, "agent")+" --json", "LOOP_JUDGE_COMMAND="+filepath.Join(bin, "agent")+" --json", "LOOP_JUDGE_ACTOR=agent:sol-judge", "LOOP_JUDGE_MODEL=openai/gpt-6.1-sol", "LOOP_JUDGE_USAGE=codex", "LOOP_EPIC=", "FIRST_LOOP_STATE="+state, "FIRST_LOOP_SCENARIO="+scenario, "FIRST_LOOP_TASK="+task)
	return firstLoop{root, binary, task, state, env}
}

func (j firstLoop) run(t *testing.T, want int) string {
	t.Helper()
	ctx, cancel := context.WithTimeout(t.Context(), firstLoopRunTimeout)
	defer cancel()
	cmd := exec.CommandContext(ctx, "python3", filepath.Join(integrationRepositoryRoot(), "loops/loop.py"))
	cmd.WaitDelay = 2 * time.Second
	cmd.Dir, cmd.Env = j.root, j.env
	started := time.Now()
	out, err := cmd.CombinedOutput()
	t.Logf("loop invocation took %s", time.Since(started).Round(time.Millisecond))
	if err != nil && ctx.Err() == context.DeadlineExceeded {
		t.Fatalf("loop exceeded %s deadline:\n%s", firstLoopRunTimeout, out)
	}
	got := 0
	if err != nil {
		got = processExitCode(t, err)
	}
	if got != want {
		t.Fatalf("loop exit=%d, want %d:\n%s", got, want, out)
	}
	return string(out)
}

func (j firstLoop) calls(t *testing.T) []map[string]any {
	t.Helper()
	raw := readP21File(t, filepath.Join(j.state, "calls.jsonl"))
	var calls []map[string]any
	for _, line := range strings.Split(strings.TrimSpace(string(raw)), "\n") {
		var call map[string]any
		if err := json.Unmarshal([]byte(line), &call); err != nil {
			t.Fatal(err)
		}
		calls = append(calls, call)
	}
	return calls
}

func TestFirstLoopBuildReviewRework(t *testing.T) {
	t.Parallel()
	for _, scenario := range []string{"approve", "changes", "assured"} {
		t.Run(scenario, func(t *testing.T) {
			t.Parallel()
			j := newFirstLoop(t, scenario)
			j.run(t, 0)
			var builds, reviews, creates, ready, comments, edits int
			var pushed string
			for _, call := range j.calls(t) {
				if call["kind"] == "create" || call["kind"] == "edit" {
					pushed = call["head"].(string)
					if call["remote_head"] != pushed {
						t.Fatalf("task head was not pushed before PR %s: %v", call["kind"], call)
					}
				}
				switch call["kind"] {
				case "build":
					builds++
					context := call["context"].(map[string]any)
					issue := context["task"].(map[string]any)
					if issue["id"] != j.task || issue["title"] != "First loop task" || issue["spec_md_path"] != "docs/briefs/test.md" || !strings.Contains(call["prompt"].(string), "Approved test brief") || !strings.Contains(call["prompt"].(string), "Retries are covered") {
						t.Fatalf("lost task brief: %v", call)
					}
					if builds == 2 && !strings.Contains(call["prompt"].(string), "Missing retry case") {
						t.Fatal("fixer was not given open findings")
					}
					if builds == 2 && (!strings.Contains(call["prompt"].(string), "LOOP_ANSWERS") || !strings.Contains(call["prompt"].(string), "GitHub Markdown")) {
						t.Fatal("fixer was not told how to supply finding answers")
					}
				case "review":
					reviews++
					if call["expected_head"] != pushed {
						t.Fatalf("handed-off head differs from pushed head: %v", call)
					}
					if call["cwd"] == j.root || call["actor"] != "agent:sol-reviewer" || call["head"] != call["expected_head"] || call["detached"] != true {
						t.Fatalf("review did not use the detached review worktree at the hand-off head: %v", call)
					}
					prompt := strings.Join(strings.Fields(call["prompt"].(string)), " ")
					for _, instruction := range []string{"required checks have passed", "fid refuses hand-off otherwise", "Do not rerun full suites", "focused tests", "overlay mutations", "GitHub Markdown", "`backticks`", "short Markdown list", "one command per item with its result"} {
						if !strings.Contains(prompt, instruction) {
							t.Errorf("%s review prompt missing %q", call["stream"], instruction)
						}
					}
					if scenario == "assured" && reviews == 2 && (call["stream"] != "separate" || len(call["prior_streams"].([]any)) != 0) {
						t.Fatalf("separate review was given primary rounds: %v", call)
					}
				case "create":
					creates++
					if !strings.Contains(call["body"].(string), "Stub completion report") || call["draft"] != true {
						t.Fatalf("PR body/draft = %v", call)
					}
				case "ready":
					ready++
					if call["recorded"] != true {
						t.Fatal("PR was marked ready before APPROVE was recorded")
					}
				case "comment":
					comments++
					if call["usage"].(map[string]any)["sessions"] != float64(builds+reviews) {
						t.Fatal("review posted before its usage was recorded")
					}
				case "edit":
					edits++
					if !strings.Contains(call["body"].(string), "rework") {
						t.Fatalf("PR body did not get the rework report: %v", call)
					}
				}
			}
			wantBuilds, wantReviews, wantComments := 1, 1, 1
			switch scenario {
			case "changes":
				wantBuilds, wantReviews = 2, 2
				wantComments = 3 // Two rounds and the fixer's answer.
			case "assured":
				wantReviews = 2
				wantComments = 2
			}
			if builds != wantBuilds || reviews != wantReviews || creates != 1 || ready != 1 || comments != wantComments || edits != wantBuilds-1 {
				t.Fatalf("builds/reviews/creates/ready = %d/%d/%d/%d; comments/edits = %d/%d", builds, reviews, creates, ready, comments, edits)
			}
			branch, _ := closureRun(t, j.root, "git", "branch", "--show-current")
			remote, _ := closureRun(t, j.root, "git", "ls-remote", "origin", "refs/heads/"+strings.TrimSpace(branch))
			if refs := strings.Fields(remote); len(refs) != 2 || refs[0] != pushed {
				t.Fatalf("remote task branch after build/rework = %q, want %s", remote, pushed)
			}
			if outcomes := backupJourneyOutcomes(t, j.root); len(outcomes) != wantBuilds+wantReviews+1 {
				t.Fatalf("backup after each build/review = %v", outcomes)
			}
			w := loopWorker{t, j.binary, j.root, "agent:sol-builder"}
			shown := w.call("show", j.task)
			usage := p21Path(t, shown, "result", "usage").(map[string]any)
			if usage["sessions"] != float64(wantBuilds+wantReviews+1) || usage["total"] != float64((wantBuilds+wantReviews+1)*15752) {
				t.Fatalf("session usage = %v", usage)
			}
			roles := usage["by_role"].(map[string]any)
			if roles["judge.judge"] != float64(15752) || roles["build"] != float64(15752) || roles["review.primary"] == nil || scenario == "changes" && roles["fix"] != float64(15752) || scenario == "assured" && roles["review.separate"] != float64(15752) {
				t.Fatalf("usage roles = %v", roles)
			}
			listed := w.call("review", "list", j.task)
			rounds := p21Path(t, listed, "result", "rounds").([]any)
			if len(rounds) != wantReviews+1 || rounds[wantReviews].(map[string]any)["stream"] != "judge" || rounds[wantReviews].(map[string]any)["sealed"] != true || rounds[wantReviews-1].(map[string]any)["verdict"] != "APPROVE" {
				t.Fatalf("recorded reviews = %v", rounds)
			}
			if scenario == "changes" && rounds[0].(map[string]any)["findings"].([]any)[0].(map[string]any)["open"] != false {
				t.Fatal("second review did not close the original major")
			}
		})
	}
}

func TestFirstLoopReviewWorktreeLocation(t *testing.T) {
	t.Parallel()
	for _, override := range []bool{false, true} {
		name := "default"
		if override {
			name = "override"
		}
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			j := newFirstLoop(t, "approve")
			p22Write(t, j.root, ".gitignore", ".worktrees/\n")
			p22Write(t, j.root, "go.mod", "module example.test/loop\n\ngo 1.23\n")
			p22Write(t, j.root, "cmd/probe/main.go", "package main\n\nfunc main() {}\n")
			closureRun(t, j.root, "git", "add", ".")
			closureRun(t, j.root, "git", "-c", "user.name=fid test", "-c", "user.email=fid@example.test", "commit", "-qm", "Go VCS stamping fixture")
			closureRun(t, j.root, "git", "push", "-q", "origin", "HEAD:trunk")
			build := filepath.Join(j.root, ".worktrees", "build")
			closureRun(t, j.root, "git", "worktree", "add", "--detach", build, "HEAD")
			j.root = build
			want := j.root + "-review"
			if override {
				want = filepath.Join(filepath.Dir(build), "custom-review")
				j.env = append(j.env, "LOOP_REVIEW_WORKTREE="+want)
			}
			j.run(t, 0)
			var review string
			for _, call := range j.calls(t) {
				if call["kind"] == "review" {
					review = call["cwd"].(string)
				}
			}
			if review == "" {
				t.Fatal("review agent did not run")
			}
			cmd := exec.CommandContext(t.Context(), "go", "build", "-buildvcs=true", "-o", filepath.Join(j.state, "probe"), "./cmd/probe")
			cmd.Dir, cmd.Env = review, append(j.env, "GOFLAGS=", "GOWORK=off")
			if out, err := cmd.CombinedOutput(); err != nil {
				t.Fatalf("Go VCS stamping in review worktree %s: %v\n%s", review, err, out)
			}
			if review != gittest.ResolvedPath(t, want) {
				t.Fatalf("review worktree = %q, want %q", review, want)
			}
		})
	}
}

func TestFirstLoopRefusesBuildingOnDefaultBranch(t *testing.T) {
	t.Parallel()
	j := newFirstLoop(t, "approve")
	closureRun(t, j.root, "git", "switch", "-c", "trunk", "origin/trunk")
	w := loopWorker{t, j.binary, j.root, "agent:sol-builder"}
	taken := w.wantNext("", true, "new", j.task)
	w.call("start", "--hold", p21PathString(t, taken, "result", "hold", "id"), "--actor", w.actor, "--idempotency-key", "start")
	if out := j.run(t, 1); !strings.Contains(out, "task branch") {
		t.Fatal(out)
	}
}

func TestFirstLoopDefaultConflict(t *testing.T) {
	t.Parallel()
	firstLoopDefaultConflict(t, "approve", 6, false)
}

func TestFirstLoopAssuredDefaultConflict(t *testing.T) {
	t.Parallel()
	firstLoopDefaultConflict(t, "assured", 8, false)
}

func TestFirstLoopAssuredDefaultConflictResume(t *testing.T) {
	t.Parallel()
	firstLoopDefaultConflict(t, "assured", 9, true)
}

func firstLoopDefaultConflict(t *testing.T, scenario string, wantBackups int, interrupted bool) {
	t.Helper()
	j := newFirstLoop(t, scenario)
	if scenario == "assured" {
		// Two builders, four reviewers and two judges are expected.
		firstLoopReplaceStub(t, j, "agent", ">= 6:", ">= 8:")
	}
	j.run(t, 0)
	other := gittest.AddWorktree(t, j.root)
	closureRun(t, other, "git", "checkout", "--detach", "origin/trunk")
	loopCommit(t, other, "Default branch adds the same file")
	closureRun(t, other, "git", "update-ref", "refs/remotes/origin/trunk", "HEAD")
	if scenario == "assured" {
		firstLoopGitHubOrigin(t, j)
	}
	expectedKind := "rework"
	if interrupted {
		// Simulate a previously converted draft and an outage after the
		// claim, before the loop can start the local merge.
		if err := os.Remove(filepath.Join(j.state, "ready")); err != nil {
			t.Fatal(err)
		}
		firstLoopLogChecks(t, &j)
		firstLoopReplaceStub(t, j, "agent", `    log(kind="build", context=context, prompt=prompt, merging=merging)`, `    if work["kind"] == "resume":
        assert merging, "resumed builder must receive the missing default merge"
    log(kind="build", context=context, prompt=prompt, merging=merging)`)
		firstLoopReplaceStub(t, j, "fid-wrapper", "binary = os.environ", `if args[:2] == ["--json", "start"]:
    marker = Path(os.environ["FIRST_LOOP_STATE"]) / "conflict-interrupted"
    if not marker.exists():
        marker.touch()
        (marker.parent / "pr-unavailable").touch()
binary = os.environ`)
		if out := j.run(t, 0); !strings.Contains(out, "default update unavailable") {
			t.Fatalf("fixture did not interrupt the update: %s", out)
		}
		if err := os.Remove(filepath.Join(j.state, "pr-unavailable")); err != nil {
			t.Fatal(err)
		}
		expectedKind = "resume"
	}
	j.run(t, 0)
	builds := 0
	for _, call := range j.calls(t) {
		if call["kind"] != "build" {
			continue
		}
		builds++
		if builds == 2 {
			work := call["context"].(map[string]any)["work"].(map[string]any)
			if work["kind"] != expectedKind || work["rework"].(map[string]any)["cause"] != "default-conflict" || call["merging"] != true {
				t.Fatalf("fixer did not receive the default-conflict merge: %v", call)
			}
		}
	}
	behindGit(t, j.root, "merge-base", "--is-ancestor", "origin/trunk", "HEAD")
	if builds != 2 || len(backupJourneyOutcomes(t, j.root)) != wantBackups {
		t.Fatalf("builds/backups = %d/%v", builds, backupJourneyOutcomes(t, j.root))
	}
}

func TestFirstLoopParkAndResume(t *testing.T) {
	t.Parallel()
	for _, scenario := range []string{"interrupt", "waiting", "dirty"} {
		t.Run(scenario, func(t *testing.T) {
			t.Parallel()
			j := newFirstLoop(t, scenario)
			want := 1
			if scenario == "waiting" {
				want = 0
			}
			out := j.run(t, want)
			w := loopWorker{t, j.binary, j.root, "agent:sol-builder"}
			if scenario == "waiting" {
				if !strings.Contains(out, "waiting-for-you") {
					t.Fatal(out)
				}
				w.call("answer", j.task, "Include both retry edges.", "--actor", "human:mark")
			} else if scenario == "dirty" {
				if !strings.Contains(out, "uncommitted") {
					t.Fatal(out)
				}
			} else if !strings.Contains(out, "agent") {
				t.Fatal(out)
			}
			j.run(t, 0)
			builds := 0
			for _, call := range j.calls(t) {
				if call["kind"] != "build" {
					continue
				}
				builds++
				if builds == 2 {
					context := call["context"].(map[string]any)
					if context["work"].(map[string]any)["kind"] != "resume" {
						t.Fatalf("lost interrupted work: %v", call)
					}
					if scenario == "waiting" && (!strings.Contains(call["prompt"].(string), "Include both retry edges.") || !strings.Contains(call["prompt"].(string), "Which retries?")) {
						t.Fatal("person's question and answer not passed to resumed agent")
					}
				}
			}
			if builds != 2 || len(backupJourneyOutcomes(t, j.root)) != 4 {
				t.Fatalf("builds/backups = %d/%v", builds, backupJourneyOutcomes(t, j.root))
			}
		})
	}
}

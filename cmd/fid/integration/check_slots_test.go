//go:build integration && linux

package integration

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/mbell-nzl/fid/internal/gittest"
)

type slotJourney struct {
	t                     *testing.T
	binary, state, config string
	roots, tasks, holds   []string
}

func newSlotJourney(t *testing.T, setting string) *slotJourney {
	t.Helper()
	return newSlotJourneyAt(t, setting, gittest.NewWorkspace(t))
}

func newSlotJourneyAt(t *testing.T, setting, root string) *slotJourney {
	t.Helper()
	j := &slotJourney{t: t, binary: integrationFIDBinary(t), state: t.TempDir(), config: t.TempDir()}
	j.call(root, "init", "--prefix", "FID")
	script := filepath.Join(j.state, "check.sh")
	p22Write(t, j.state, "check.sh", fmt.Sprintf("#!/bin/sh\nstate='%s'\nname=$(basename \"$PWD\")\ndate -u +%%Y-%%m-%%dT%%H:%%M:%%S.%%NZ > \"$state/$name.start.tmp\"\nmv \"$state/$name.start.tmp\" \"$state/$name.start\"\nwhile [ ! -e \"$state/$name.release\" ]; do sleep 0.01; done\ndate -u +%%Y-%%m-%%dT%%H:%%M:%%S.%%NZ > \"$state/$name.end\"\n", j.state))
	f, err := os.OpenFile(filepath.Join(root, ".fid.toml"), os.O_APPEND|os.O_WRONLY, 0)
	if err != nil {
		t.Fatal(err)
	}
	_, err = fmt.Fprintf(f, "\n[checks.sleep]\nrun = ['sh', '%s']\ntimeout = '30s'\n[lanes.standard]\nchecks = ['sleep']\n", script)
	if err != nil {
		t.Fatal(err)
	}
	if err := f.Close(); err != nil {
		t.Fatal(err)
	}
	for _, args := range [][]string{{"add", "."}, {"-c", "user.name=fid test", "-c", "user.email=fid@example.test", "commit", "-qm", "Policy"}, {"remote", "add", "origin", root}, {"update-ref", "refs/remotes/origin/main", "HEAD"}, {"symbolic-ref", "refs/remotes/origin/HEAD", "refs/remotes/origin/main"}} {
		closureRun(t, root, "git", args...)
	}
	j.roots = []string{root, gittest.AddWorktree(t, root)}
	for i, dir := range j.roots {
		j.holdTask(i, dir)
	}
	if setting != "" {
		j.setConfig(setting)
	}
	return j
}

func (j *slotJourney) holdTask(i int, dir string) {
	j.t.Helper()
	made := j.call(dir, "issue", "create", "--kind", "task", "--title", fmt.Sprintf("Slot task %d", i), "--lane", "standard", "--actor", "human:test", "--idempotency-key", fmt.Sprintf("create-%d", i))
	task := p21PathString(j.t, made, "result", "issue", "id")
	taken := j.call(dir, "takeover", task, "--actor", "human:test", "--reason", "Test slots")
	hold := p21PathString(j.t, taken, "result", "hold_id")
	j.call(dir, "start", "--hold", hold, "--actor", "human:test", "--idempotency-key", fmt.Sprintf("start-%d", i))
	j.tasks = append(j.tasks, task)
	j.holds = append(j.holds, hold)
}

func TestCheckSlotsLiteralWorkspace(t *testing.T) {
	t.Parallel()
	j := newSlotJourneyAt(t, "", gittest.NewNamedWorkspace(t, "work[slots]"))
	first := j.start(0, "first")
	j.stamp(0, "start")
	second := j.start(1, "second")
	if waiting := j.waiting(); waiting["task_id"] != j.tasks[1] {
		t.Fatalf("waiter in literal directory: %v", waiting)
	}
	j.release(0)
	j.wait(first)
	j.stamp(1, "start")
	j.release(1)
	j.wait(second)
}
func (j *slotJourney) setConfig(contents string) {
	j.t.Helper()
	p22Write(j.t, j.config, "fid/config.toml", contents)
}
func (j *slotJourney) command(root string, args ...string) *exec.Cmd {
	ctx, cancel := context.WithTimeout(j.t.Context(), 20*time.Second)
	j.t.Cleanup(cancel)
	c := exec.CommandContext(ctx, j.binary, append([]string{"--json"}, args...)...)
	c.Dir = root
	c.Env = append(os.Environ(), "XDG_CONFIG_HOME="+j.config)
	return c
}
func (j *slotJourney) call(root string, args ...string) map[string]any {
	j.t.Helper()
	out, err := j.command(root, args...).CombinedOutput()
	if err != nil {
		j.t.Fatalf("fid %v: %v %s", args, err, out)
	}
	var v map[string]any
	if err := json.Unmarshal(out, &v); err != nil {
		j.t.Fatalf("decode: %v %s", err, out)
	}
	return v
}

type slotProcess struct {
	cmd         *exec.Cmd
	out, stderr bytes.Buffer
}

func (j *slotJourney) start(i int, key string) *slotProcess {
	j.t.Helper()
	p := &slotProcess{cmd: j.command(j.roots[i], "check", "--hold", j.holds[i], "--actor", "human:test", "--idempotency-key", key)}
	p.cmd.Stdout = &p.out
	p.cmd.Stderr = &p.stderr
	if err := p.cmd.Start(); err != nil {
		j.t.Fatal(err)
	}
	j.t.Cleanup(func() { j.release(i); _ = p.cmd.Process.Kill(); _ = p.cmd.Wait() })
	return p
}
func (j *slotJourney) release(i int) {
	j.t.Helper()
	p22Write(j.t, j.state, filepath.Base(j.roots[i])+".release", "")
}
func (j *slotJourney) stamp(i int, kind string) time.Time {
	j.t.Helper()
	path := filepath.Join(j.state, filepath.Base(j.roots[i])+"."+kind)
	waitFile(j.t, path)
	var stamp time.Time
	deadline := time.Now().Add(time.Second)
	for {
		data, err := os.ReadFile(path)
		if err != nil {
			j.t.Fatal(err)
		}
		stamp, err = time.Parse(time.RFC3339Nano, strings.TrimSpace(string(data)))
		if err == nil {
			break
		}
		if time.Now().After(deadline) {
			j.t.Fatal(err)
		}
		time.Sleep(time.Millisecond)
	}
	return stamp
}
func (j *slotJourney) wait(p *slotProcess) {
	j.t.Helper()
	if err := p.cmd.Wait(); err != nil {
		j.t.Fatalf("check: %v %s %s", err, p.out.String(), p.stderr.String())
	}
	var v map[string]any
	if err := json.Unmarshal(p.out.Bytes(), &v); err != nil {
		j.t.Fatal(err)
	}
	if p.stderr.Len() != 0 {
		j.t.Fatalf("successful JSON check wrote stderr: %q", p.stderr.String())
	}
}
func (j *slotJourney) waiting() map[string]any {
	j.t.Helper()
	deadline := time.Now().Add(4 * time.Second)
	for time.Now().Before(deadline) {
		status := j.call(j.roots[0], "status")
		if waits, ok := p21Path(j.t, status, "result", "waiting_checks").([]any); ok && len(waits) > 0 {
			return waits[0].(map[string]any)
		}
		time.Sleep(20 * time.Millisecond)
	}
	j.t.Fatal("waiting check absent from fid status")
	return nil
}
func TestCheckSlotsAcrossWorktrees(t *testing.T) {
	t.Parallel()
	for _, n := range []int{1, 2} {
		t.Run(fmt.Sprintf("parallel-%d", n), func(t *testing.T) {
			t.Parallel()
			setting := ""
			if n == 2 {
				setting = "[checks]\nmax_parallel = 2\n"
			}
			j := newSlotJourney(t, setting)
			first := j.start(0, "first")
			j.stamp(0, "start")
			second := j.start(1, "second")
			if n == 1 {
				waiting := j.waiting()
				if waiting["task_id"] != j.tasks[1] || waiting["check"] != "sleep" || waiting["worktree"] != gittest.ResolvedPath(t, j.roots[1]) {
					t.Fatalf("waiter: %v", waiting)
				}
				holders := waiting["holders"].([]any)
				holder := holders[0].(map[string]any)
				if holder["task_id"] != j.tasks[0] || holder["check"] != "sleep" || holder["worktree"] != gittest.ResolvedPath(t, j.roots[0]) || holder["since"] == "" {
					t.Fatalf("holder: %v", holder)
				}
				pending := j.call(j.roots[1], "show", j.tasks[1])
				checks := p21Path(t, pending, "result", "checks").([]any)
				if checks[0].(map[string]any)["start"] != nil {
					t.Fatal("waiting check recorded a start before getting a slot")
				}
				writeCtx, cancelWrite := context.WithTimeout(t.Context(), 5*time.Second)
				write := exec.CommandContext(writeCtx, j.binary, "--json", "issue", "create", "--kind", "task", "--title", "Write during wait", "--actor", "human:test", "--idempotency-key", "write")
				write.Dir = j.roots[0]
				write.Env = append(os.Environ(), "XDG_CONFIG_HOME="+j.config)
				out, writeErr := write.CombinedOutput()
				cancelWrite()
				if writeErr != nil {
					t.Fatalf("write blocked while a check waited: %v %s", writeErr, out)
				}
				text := exec.CommandContext(t.Context(), j.binary, "status")
				text.Dir = j.roots[0]
				text.Env = append(os.Environ(), "XDG_CONFIG_HOME="+j.config)
				out, err := text.CombinedOutput()
				if err != nil || !strings.Contains(string(out), "WAITING CHECKS") || !strings.Contains(string(out), j.tasks[1]) {
					t.Fatalf("text status: %v %s", err, out)
				}
				j.release(0)
				j.wait(first)
				end := j.stamp(0, "end")
				start := j.stamp(1, "start")
				if start.Before(end) {
					t.Fatal("checks overlapped with default limit")
				}
				show := j.call(j.roots[1], "show", j.tasks[1])
				checks = p21Path(t, show, "result", "checks").([]any)
				at := p21PathString(t, checks[0].(map[string]any), "start", "started_at")
				stamp, err := time.Parse(time.RFC3339Nano, at)
				if err != nil || stamp.Before(end) {
					t.Fatalf("started_at %s precedes end %s", at, end)
				}
			} else {
				j.stamp(1, "start")
				thirdRoot := gittest.AddWorktree(t, j.roots[0])
				// The probe names its markers by basename; keep all three distinct.
				renamed := filepath.Join(filepath.Dir(thirdRoot), "third")
				closureRun(t, j.roots[0], "git", "worktree", "move", thirdRoot, renamed)
				j.roots = append(j.roots, renamed)
				j.holdTask(2, j.roots[2])
				third := j.start(2, "third")
				waiting := j.waiting()
				holders := waiting["holders"].([]any)
				if waiting["task_id"] != j.tasks[2] || len(holders) != 2 {
					t.Fatalf("configured ceiling waiter: %v", waiting)
				}
				seen := map[string]bool{}
				for _, holder := range holders {
					seen[holder.(map[string]any)["task_id"].(string)] = true
				}
				if !seen[j.tasks[0]] || !seen[j.tasks[1]] {
					t.Fatalf("configured ceiling holders: %v", holders)
				}
				j.release(0)
				j.wait(first)
				if j.stamp(2, "start").Before(j.stamp(0, "end")) {
					t.Fatal("third check started before a configured slot was released")
				}
				j.release(2)
				j.wait(third)
			}
			j.release(1)
			j.wait(second)
			if n == 2 && (!j.stamp(0, "start").Before(j.stamp(1, "end")) || !j.stamp(1, "start").Before(j.stamp(0, "end"))) {
				t.Fatal("checks did not overlap with two slots")
			}
			j.call(j.roots[0], "check", "--hold", j.holds[0], "--actor", "human:test", "--idempotency-key", "released")
		})
	}
}
func TestCheckSlotsInvalidConfig(t *testing.T) {
	t.Parallel()
	j := newSlotJourney(t, "")
	for _, raw := range []string{"0", "-1", "'2'", "1.5", "true", "9223372036854775808", "2\nother = 3"} {
		t.Run(raw, func(t *testing.T) {
			j.setConfig("[checks]\nmax_parallel = " + raw + "\n")
			out, err := j.command(j.roots[0], "check", "--hold", j.holds[0], "--actor", "human:test", "--idempotency-key", "invalid").CombinedOutput()
			if err == nil || !strings.Contains(string(out), "invalid-argument") || !strings.Contains(string(out), filepath.Join(j.config, "fid/config.toml")) || !strings.Contains(string(out), "checks.") {
				t.Fatalf("config %s: %v %s", raw, err, out)
			}
		})
	}
}

func TestCheckSlotsEpicValidation(t *testing.T) {
	t.Parallel()
	j := newSlotJourney(t, "")
	first := j.start(0, "first")
	j.stamp(0, "start")
	made := j.call(j.roots[0], "issue", "create", "--kind", "epic", "--title", "Slot validation", "--scheduling", "prioritised", "--actor", "human:test", "--idempotency-key", "epic")
	epic := p21PathString(t, made, "result", "issue", "id")
	j.call(j.roots[0], "epic", "validation", "add", epic, "--claim", "Slot validation", "--verifier", "check:sleep", "--actor", "human:test", "--idempotency-key", "validation")
	p := &slotProcess{cmd: j.command(j.roots[1], "epic", "validation", "verify", epic, "--actor", "human:test", "--idempotency-key", "verify")}
	p.cmd.Env = append(p.cmd.Env, "TMPDIR="+t.TempDir())
	p.cmd.Stdout = &p.out
	p.cmd.Stderr = &p.stderr
	if err := p.cmd.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { p22Write(t, j.state, "checkout.release", ""); _ = p.cmd.Process.Kill(); _ = p.cmd.Wait() })
	waiting := j.waiting()
	if waiting["task_id"] != epic {
		t.Fatalf("epic waiter: %v", waiting)
	}
	j.release(0)
	j.wait(first)
	// The verification checkout has a generated basename, so release its check
	// using the worktree reported by status, before it reaches its gate.
	worktree := waiting["worktree"].(string)
	p22Write(t, j.state, filepath.Base(worktree)+".release", "")
	j.wait(p)
}

func TestCheckSlotsEmptySelectionRejectsInvalidConfig(t *testing.T) {
	t.Parallel()
	j := newSlotJourney(t, "")
	root := j.roots[0]
	path := filepath.Join(root, ".fid.toml")
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, bytes.ReplaceAll(data, []byte("checks = ['sleep']"), []byte("checks = []")), 0o600); err != nil {
		t.Fatal(err)
	}
	closureRun(t, root, "git", "add", ".")
	closureRun(t, root, "git", "-c", "user.name=fid test", "-c", "user.email=fid@example.test", "commit", "-qm", "Empty checks")
	closureRun(t, root, "git", "update-ref", "refs/remotes/origin/main", "HEAD")
	j.setConfig("[checks]\nmax_parallel = 0\n")
	before := p21JournalEventCount(t, root)
	out, err := j.command(root, "check", "--hold", j.holds[0], "--actor", "human:test", "--idempotency-key", "invalid-empty").CombinedOutput()
	if err == nil || !strings.Contains(string(out), "invalid-argument") || !strings.Contains(string(out), "checks.max_parallel") {
		t.Fatalf("empty checks accepted invalid config: %v %s", err, out)
	}
	if after := p21JournalEventCount(t, root); after != before {
		t.Fatalf("invalid config recorded events: %d -> %d", before, after)
	}
}

func TestCheckSlotsRevalidatePolicyAfterWaiting(t *testing.T) {
	t.Parallel()
	j := newSlotJourney(t, "")
	first := j.start(0, "first")
	j.stamp(0, "start")
	second := j.start(1, "second")
	j.waiting()
	// A default-branch refresh can change the required names during a wait.
	root := j.roots[0]
	path := filepath.Join(root, ".fid.toml")
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	data = bytes.ReplaceAll(data, []byte("sleep"), []byte("asleep"))
	if err := os.WriteFile(path, data, 0o600); err != nil {
		t.Fatal(err)
	}
	closureRun(t, root, "git", "add", ".")
	closureRun(t, root, "git", "-c", "user.name=fid test", "-c", "user.email=fid@example.test", "commit", "-qm", "Rename check")
	closureRun(t, root, "git", "update-ref", "refs/remotes/origin/main", "HEAD")
	j.release(0)
	if err := first.cmd.Wait(); err == nil || !strings.Contains(first.stderr.String(), "tree-changed") {
		t.Fatalf("changed tree check: %v %s", err, first.stderr.String())
	}
	j.stamp(1, "start")
	third := j.start(0, "third")
	waiting := j.waiting()
	holders := waiting["holders"].([]any)
	if len(holders) != 1 || holders[0].(map[string]any)["check"] != "asleep" {
		t.Fatalf("slot holder did not follow resolved policy: %v", holders)
	}
	j.release(1)
	j.wait(second)
	j.wait(third)
}

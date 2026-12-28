//go:build integration && linux

package integration

import (
	"bytes"
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
	"time"

	"github.com/mbell-nzl/fid/internal/gittest"
)

func TestFirstLoopAssuredStaleReadiness(t *testing.T) {
	t.Parallel()
	j := newFirstLoop(t, "assured")
	firstLoopLogChecks(t, &j)
	j.run(t, 0)
	firstLoopApproveBehind(t, j)
	firstLoopGitHubOrigin(t, j)
	w := loopWorker{t, j.binary, j.root, "agent:sol-builder"}
	before := w.call("show", j.task)
	other := gittest.AddWorktree(t, j.root)
	// Another loop reads the ready hand-off, then stalls before it queries
	// GitHub. The builder can meanwhile claim, push and park the update.
	script := `import os, sys, time
from pathlib import Path
sys.path.insert(0, sys.argv[1])
import loop
real_fid = loop.fid

def pause_after_show(cwd, *args):
    response = real_fid(cwd, *args)
    marker = Path(os.environ["FIRST_LOOP_STATE"]) / "readiness-observed"
    if args[0] == "show" and not marker.exists():
        assert response["issue"]["status"] == "in_review"
        marker.touch()
        deadline = time.monotonic() + 120
        while not (marker.parent / "release-readiness").exists():
            if time.monotonic() > deadline: sys.exit("readiness never released")
            time.sleep(0.01)
    return response

loop.fid = pause_after_show
loop.done('.', 'agent:other-loop')
`
	wait := startReadinessProcess(t, j, other, script)
	waitFile(t, filepath.Join(j.state, "readiness-observed"))
	firstLoopAdvanceBehind(t, j)
	firstLoopInterruptBehind(t, j, "before-handoff")
	parked := w.call("show", j.task)
	if p21PathString(t, parked, "result", "handoff", "id") != p21PathString(t, before, "result", "handoff", "id") ||
		p21PathString(t, parked, "result", "kept", "mode") != "interrupted" {
		t.Fatalf("fixture did not park the original update: %v", parked)
	}
	p22Write(t, j.state, "release-readiness", "release")
	out := wait()
	if _, err := os.Stat(filepath.Join(j.state, "ready")); !os.IsNotExist(err) {
		t.Fatalf("stale reconciliation made interrupted update ready: %v: %s", err, out)
	}
	firstLoopAssertBehindUpdate(t, j, before, j.run(t, 0), 3, 2, "current")
	assertAssuredDraftCycle(t, j)
}

func TestFirstLoopAssuredReadinessSerializesClaim(t *testing.T) {
	t.Parallel()
	j := newFirstLoop(t, "assured")
	firstLoopLogChecks(t, &j)
	j.run(t, 0)
	firstLoopApproveBehind(t, j)
	firstLoopGitHubOrigin(t, j)
	w := loopWorker{t, j.binary, j.root, "agent:sol-builder"}
	before := w.call("show", j.task)
	other := gittest.AddWorktree(t, j.root)
	waitReady := startPausedReady(t, j, other)
	firstLoopAdvanceBehind(t, j)
	// A nonblocking first attempt observes contention deterministically.
	// The real blocking call then lets the builder continue once ready
	// finishes. No time-based assumption about the builder's speed is needed.
	buildScript := `import os, sys, fcntl
from pathlib import Path
sys.path.insert(0, sys.argv[1])
import loop
real_flock = fcntl.flock
real_next = loop.next_work

def observe_lock(file, operation):
    marker = Path(os.environ["FIRST_LOOP_STATE"]) / "claim-lock"
    if not marker.exists() and operation == fcntl.LOCK_EX:
        pending = marker.with_suffix(".tmp")
        try:
            real_flock(file, operation | fcntl.LOCK_NB)
        except BlockingIOError:
            pending.write_text("blocked")
            pending.replace(marker)
            return real_flock(file, operation)
        pending.write_text("acquired")
        pending.replace(marker)
        return
    return real_flock(file, operation)

def claim_under_lock(cwd, actor, model, claim=False, transition_lock=None):
    if claim:
        # A separate open file description must still be excluded when the
        # draft preparation has finished and the claim is about to start.
        fcntl.flock = lambda file, operation: real_flock(file, operation | fcntl.LOCK_NB)
        try:
            with loop.pr_transition(cwd):
                raise AssertionError("claim is outside the PR transition lock")
        except BlockingIOError:
            pass
        finally:
            fcntl.flock = observe_lock
    return real_next(cwd, actor, model, claim, transition_lock=transition_lock)

fcntl.flock = observe_lock
loop.next_work = claim_under_lock
loop.main()
`
	waitBuild := startReadinessProcess(t, j, j.root, buildScript)
	marker := filepath.Join(j.state, "claim-lock")
	waitFile(t, marker)
	if got := string(readP21File(t, marker)); got != "blocked" {
		t.Fatalf("builder did not wait for the ready transition: %q", got)
	}
	if shown := w.call("show", j.task); p21PathString(t, shown, "result", "issue", "status") != "in_review" {
		t.Fatalf("builder claimed before the ready transition finished: %v", shown)
	}
	p22Write(t, j.state, "release-ready-request", "release")
	waitReady()
	firstLoopAssertBehindUpdate(t, j, before, waitBuild(), 2, 2, "current")
	assertAssuredDraftCycle(t, j)
}

func TestFirstLoopAssuredReadinessSerializesDirectClaim(t *testing.T) {
	t.Parallel()
	j := newFirstLoop(t, "assured")
	firstLoopLogChecks(t, &j)
	j.run(t, 0)
	firstLoopApproveBehind(t, j)
	firstLoopGitHubOrigin(t, j)
	w := loopWorker{t, j.binary, j.root, "agent:sol-builder"}
	before := w.call("show", j.task)
	waitReady := startPausedReady(t, j, gittest.AddWorktree(t, j.root))
	firstLoopAdvanceBehind(t, j)

	// The direct claimant has no Python lock. Start its local merge preview
	// while another worktree is paused immediately before marking the PR ready.
	// Lock ownership during confirmation and the local recheck is tested below.
	firstLoopReplaceStub(t, j, "git", `if args[0] == "fetch":`, `if "merge-tree" in args and Path.cwd() == Path(os.environ.get("DIRECT_CLAIM_ROOT", "/")):
    (Path(os.environ["FIRST_LOOP_STATE"]) / "direct-preview").touch()
if args[0] == "fetch":`)
	claimScript := `import os, subprocess
os.environ["DIRECT_CLAIM_ROOT"] = os.getcwd()
subprocess.run([os.environ["FIRST_LOOP_REAL_FID"], "--json", "next", "--claim",
                "--actor", "agent:sol-builder", "--model", "openai/gpt-6.1-sol"], check=True)
`
	waitClaim := startReadinessProcess(t, j, j.root, claimScript)
	waitFile(t, filepath.Join(j.state, "direct-preview"))
	p22Write(t, j.state, "release-ready-request", "release")
	waitReady()
	claim := p23Envelope(t, waitClaim())
	if p21PathString(t, claim, "result", "kind") != "none" {
		t.Fatalf("direct claim exposed an update to the pending ready action: %v", claim)
	}
	after := w.call("show", j.task)
	if p21PathString(t, after, "result", "issue", "status") != "in_review" ||
		p21PathString(t, after, "result", "handoff", "id") != p21PathString(t, before, "result", "handoff", "id") {
		t.Fatalf("direct claim replaced the reviewed hand-off: %v", after)
	}
	// Follow the manual draft route now that the competing action is done.
	// Independently probe the lock during GitHub confirmation and the local
	// source recheck. It must span both, independently of claimant speed.
	cmd := exec.CommandContext(t.Context(), filepath.Join(j.state, "bin", "gh"), "pr", "ready", p21PathString(t, before, "result", "handoff", "pr"), "--repo", "mbell-nzl/fid", "--undo")
	cmd.Dir, cmd.Env = j.root, j.env
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("convert fixture PR to draft: %v: %s", err, out)
	}
	firstLoopReplaceStub(t, j, "gh", `        print(json.dumps(pr))`, `        if os.getenv("DIRECT_CLAIM_ROOT") and args[-1].endswith(",isDraft"):
            import fcntl
            with (Path(os.environ["DIRECT_CLAIM_ROOT"]) / ".git/fid-loop/pr-transition.lock").open("a") as lock:
                try:
                    fcntl.flock(lock, fcntl.LOCK_EX | fcntl.LOCK_NB)
                except BlockingIOError:
                    (state / "direct-confirmed").touch()
                else:
                    sys.exit("direct claim confirmed PR before acquiring the transition lock")
        print(json.dumps(pr))`)
	firstLoopReplaceStub(t, j, "git", `if args[0] == "fetch":`, `state = Path(os.environ["FIRST_LOOP_STATE"])
if args == ["branch", "--show-current"] and os.getenv("DIRECT_CLAIM_ROOT") and (state / "direct-confirmed").exists():
    import fcntl
    with (Path(os.environ["DIRECT_CLAIM_ROOT"]) / ".git/fid-loop/pr-transition.lock").open("a") as lock:
        try:
            fcntl.flock(lock, fcntl.LOCK_EX | fcntl.LOCK_NB)
        except BlockingIOError:
            (state / "direct-locked-recheck").touch()
        else:
            sys.exit("direct claim released the PR transition lock before its local recheck")
if args[0] == "fetch":`)
	claim = p23Envelope(t, startReadinessProcess(t, j, j.root, claimScript)())
	if p21PathString(t, claim, "result", "kind") != "rework" || p21PathString(t, claim, "result", "rework", "cause") != "default-behind" {
		t.Fatalf("direct claim of the draft did not return the update: %v", claim)
	}
	waitFile(t, filepath.Join(j.state, "direct-confirmed"))
	waitFile(t, filepath.Join(j.state, "direct-locked-recheck"))
	w.call("park", "--hold", p21PathString(t, claim, "result", "hold", "id"), "--actor", w.actor, "--interrupted", "--reason", "Interrupted direct claim", "--idempotency-key", "direct-interrupted")
	firstLoopAssertBehindUpdate(t, j, before, j.run(t, 0), 2, 2, "current")
	assertAssuredDraftCycle(t, j)
}

func startPausedReady(t *testing.T, j firstLoop, other string) func() string {
	t.Helper()
	// A ready action starts while the draft is eligible. Pause it just
	// before the GitHub request, after the loop's ledger and PR reads.
	if err := os.Remove(filepath.Join(j.state, "ready")); err != nil {
		t.Fatal(err)
	}
	readyScript := `import os, sys, time
from pathlib import Path
sys.path.insert(0, sys.argv[1])
import loop
real_run = loop.run

def pause_before_ready(cwd, *args, **kwargs):
    if args[:3] == ("gh", "pr", "ready"):
        marker = Path(os.environ["FIRST_LOOP_STATE"]) / "ready-request"
        marker.touch()
        deadline = time.monotonic() + 120
        while not (marker.parent / "release-ready-request").exists():
            if time.monotonic() > deadline: sys.exit("ready request never released")
            time.sleep(0.01)
    return real_run(cwd, *args, **kwargs)

loop.run = pause_before_ready
loop.done('.', 'agent:other-loop')
`
	waitReady := startReadinessProcess(t, j, other, readyScript)
	waitFile(t, filepath.Join(j.state, "ready-request"))
	return waitReady
}

func startReadinessProcess(t *testing.T, j firstLoop, cwd, script string) func() string {
	t.Helper()
	// Include the other invocation's bounded run during the deliberate pause.
	ctx, cancel := context.WithTimeout(t.Context(), 2*firstLoopRunTimeout)
	t.Cleanup(cancel)
	cmd := exec.CommandContext(ctx, "python3", "-B", "-c", script, filepath.Join(integrationRepositoryRoot(), "loops"))
	cmd.WaitDelay = 2 * time.Second
	cmd.Dir, cmd.Env = cwd, j.env
	var out bytes.Buffer
	cmd.Stdout, cmd.Stderr = &out, &out
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if cmd.ProcessState == nil {
			_ = cmd.Process.Kill()
			_ = cmd.Wait()
		}
	})
	return func() string {
		t.Helper()
		if err := cmd.Wait(); err != nil {
			t.Fatalf("loop process: %v: %s", err, out.String())
		}
		return out.String()
	}
}

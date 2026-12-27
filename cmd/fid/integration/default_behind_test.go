//go:build integration

package integration

import (
	"fmt"
	"path/filepath"
	"strings"
	"testing"

	"github.com/mbell-nzl/fid/internal/approvalrecord"
	"github.com/mbell-nzl/fid/internal/fingerprint"
	"github.com/mbell-nzl/fid/internal/gittest"
	"github.com/mbell-nzl/fid/internal/reviewwork"
)

func TestLoopDefaultBehindContract(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		edited        bool
		interruptions int
	}{{false, 0}, {true, 0}, {false, 2}, {true, 2}} {
		t.Run(fmt.Sprintf("edited=%t/interruptions=%d", tc.edited, tc.interruptions), func(t *testing.T) {
			t.Parallel()
			edited := tc.edited
			c := &loopContract{t: t, decl: readLoopDeclaration(t)}
			root, binary := handoffJourneyRepo(t, true)
			policy := string(readP21File(t, filepath.Join(root, ".fid.toml"))) + "\n[merge]\nrequired_github_checks=['quality']\n"
			// Zero permitted CHANGES rounds proves that this update is free.
			policy = strings.Replace(policy, "[lanes.standard]", "[lanes.standard]\nauto_merge=true\nrework_cap=0", 1)
			p22Write(t, root, ".fid.toml", policy)
			behindGit(t, root, "add", ".fid.toml")
			behindGit(t, root, "commit", "-qm", "Enable delegated merges")
			behindGit(t, root, "update-ref", "refs/remotes/origin/trunk", "HEAD")
			w := loopWorker{t, binary, root, "agent:builder"}
			task := w.create("task", "Update before merge", "")
			first := w.build("", task, "behind")
			reviewer := loopWorker{t, binary, gittest.AddWorktree(t, root), "agent:reviewer"}
			loopRound(reviewer, task, "APPROVE", "approved", []string{"code"})
			input := p21Input(t, t.TempDir(), "judge", map[string]any{
				"reviewer": map[string]any{"actor": "agent:judge", "model": "openai/gpt-6.1-sol", "session_id": "judge"},
				"stream":   "judge", "profiles": []string{"merge"}, "verdict": "MERGE", "reason": "Ready", "purpose": "Judge merge", "verification": "Inspected receipts", "findings": []any{},
			})
			w.call("review", "record", task, "--input", input, "--actor", "agent:judge", "--idempotency-key", "judge")
			if _, stderr, err := approvalCorpusCommand(t, root, binary, "--json", "approve", task, "--actor", "human:mark", "--reason", "Reviewed", "--idempotency-key", "approval"); err != nil {
				t.Fatalf("approve: %v %s", err, stderr)
			}
			if p21Path(t, w.call("show", task), "result", "merge_readiness", "ready") != true {
				t.Fatal("fixture is not merge ready")
			}
			main := gittest.AddWorktree(t, root)
			behindGit(t, main, "checkout", "--detach", "origin/trunk")
			p22Write(t, main, "unrelated.txt", "Default advanced\n")
			behindGit(t, main, "add", "unrelated.txt")
			behindGit(t, main, "commit", "-qm", "Advance default")
			behindGit(t, main, "update-ref", "refs/remotes/origin/trunk", "HEAD")
			taken := w.wantNext("", true, "rework", task)
			if p21PathString(t, taken, "result", "rework", "cause") != "default-behind" || p21PathString(t, taken, "result", "rework", "handoff_id") != p21PathString(t, first, "result", "handoff_id") {
				t.Fatalf("wrong update cause: %v", taken)
			}
			c.observe("default-behind", taken, 0)
			hold := p21PathString(t, taken, "result", "hold", "id")
			w.wantNext("", true, "resume", task)
			beforeMerge := w.call("next")
			if p21Path(t, beforeMerge, "result", "rework_fingerprint_unchanged") != false {
				t.Fatalf("unmerged default authorized shortcut: %v", beforeMerge)
			}
			c.observe("next-behind-before-merge", beforeMerge, 0)
			behindGit(t, root, "merge", "--no-edit", "origin/trunk")
			if edited {
				p22Write(t, root, "behind.txt", "Changed the implementation\n")
				behindGit(t, root, "add", "behind.txt")
				behindGit(t, root, "commit", "-qm", "Edit during update")
			}
			observation := w.call("next")
			if p21Path(t, observation, "result", "rework_fingerprint_unchanged") != !edited {
				t.Fatalf("wrong fingerprint observation: %v", observation)
			}
			c.observe(fmt.Sprintf("next-behind-after-merge-edited-%t", edited), observation, 0)
			for interruption := range tc.interruptions {
				w.call("park", "--hold", hold, "--actor", w.actor, "--interrupted", "--reason", "Usage limit", "--idempotency-key", fmt.Sprintf("update-interrupt-%d", interruption))
				resumed := w.wantNext("", true, "resume", task)
				if p21PathString(t, resumed, "result", "hold", "replaces") != hold {
					t.Fatalf("resume lost the interrupted hold: %v", resumed)
				}
				hold = p21PathString(t, resumed, "result", "hold", "id")
			}
			w.call("check", "--hold", hold, "--actor", w.actor, "--idempotency-key", "update-check")
			updated := w.call("handoff", "--hold", hold, "--actor", w.actor, "--pr", "https://github.com/mbell-nzl/fid/pull/63", "--idempotency-key", "update-handoff")
			for _, rebuilt := range []bool{false, true} {
				if rebuilt {
					w.call("rebuild")
				}
				shown := w.call("show", task)
				if p21Path(t, shown, "result", "merge_readiness", "ready") != !edited {
					t.Fatalf("merge readiness after update: %v", shown)
				}
				state := "current"
				if edited {
					state = "stale"
				}
				behindApproval(t, root, task, updated, state)
				rounds := p21Path(t, w.call("review", "list", task), "result", "rounds").([]any)
				if len(rounds) != 2 {
					t.Fatalf("update created a review: %v", rounds)
				}
				for _, round := range rounds {
					if round.(map[string]any)["current"] != !edited {
						t.Fatalf("round currency after update: %v", rounds)
					}
				}
			}
			if edited {
				c.observe("show-behind-edited", w.call("show", task), 0)
				reviewer.wantNext("", false, "review", task)
			} else {
				c.observe("show-behind-clean", w.call("show", task), 0)
				reviewer.wantNext("", false, "none", "")
				// A second clean update must retain the original judge through
				// both linked returns, without creating another round.
				p22Write(t, main, "unrelated.txt", "Default advanced again\n")
				behindGit(t, main, "add", "unrelated.txt")
				behindGit(t, main, "commit", "-qm", "Advance default again")
				behindGit(t, main, "update-ref", "refs/remotes/origin/trunk", "HEAD")
				taken = w.wantNext("", true, "rework", task)
				hold = p21PathString(t, taken, "result", "hold", "id")
				behindGit(t, root, "merge", "--no-edit", "origin/trunk")
				w.call("check", "--hold", hold, "--actor", w.actor, "--idempotency-key", "second-update-check")
				updated = w.call("handoff", "--hold", hold, "--actor", w.actor, "--pr", "https://github.com/mbell-nzl/fid/pull/63", "--idempotency-key", "second-update-handoff")
				if p21Path(t, w.call("show", task), "result", "merge_readiness", "ready") != true {
					t.Fatal("second clean update lost merge readiness")
				}
				behindApproval(t, root, task, updated, "current")
				reviewer.wantNext("", false, "none", "")
				// The automatic-merge command uses recorded evidence on replay,
				// so it must accept the inherited judge without local objects too.
				w.call("merge", "record", task, "--handoff", p21PathString(t, updated, "result", "handoff_id"), "--head", p21PathString(t, updated, "result", "head"), "--actor", "agent:loop", "--attempt", "behind-second")
			}
			archive := filepath.Join(t.TempDir(), "behind.zip")
			w.call("export", "create", archive)
			w.call("export", "validate", archive)
			destination := gittest.NewWorkspace(t)
			p21Run(t, binary, destination, "--json", "export", "import", archive, "--repository", destination, "--idempotency-key", "import-behind")
			query := "SELECT * FROM default_conflicts"
			before, _ := closureRunFID(t, binary, root, "sql", query)
			after, _ := closureRunFID(t, binary, destination, "sql", query)
			if before != after {
				t.Fatalf("import changed update receipts: %s != %s", before, after)
			}
		})
	}
}

// Standard approvals are retained but omitted from show's Assured-only panel.
// Check their currency with the same reader used by completion and approval.
func behindApproval(t *testing.T, root, task string, handed map[string]any, state string) {
	t.Helper()
	fp, err := fingerprint.Compute(root, p21PathString(t, handed, "result", "base"), p21PathString(t, handed, "result", "head"))
	if err != nil {
		t.Fatal(err)
	}
	conn, err := reviewwork.OpenProjection(root)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = conn.Close() }()
	approval, err := approvalrecord.Current(conn, task, fp)
	if err != nil || approval.State != state {
		t.Fatalf("approval after update: %v %v, want %s", approval, err, state)
	}
}

func behindGit(t *testing.T, root string, args ...string) {
	t.Helper()
	closureRun(t, root, "git", append([]string{"-c", "user.name=fid test", "-c", "user.email=fid@example.test"}, args...)...)
}

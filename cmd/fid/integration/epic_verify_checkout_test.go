//go:build integration

package integration

import (
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/mbell-nzl/fid/internal/epicplan"
	"github.com/mbell-nzl/fid/internal/gittest"
)

func TestEpicVerificationGoBuildWithStrayGit(t *testing.T) {
	t.Parallel()
	for _, row := range []struct {
		name, outcome string
		exit          int
		ancestor      bool
	}{
		{name: "passed", outcome: "passed"},
		{name: "passed-with-ancestor", outcome: "passed", ancestor: true},
		{name: "failed", outcome: "failed", exit: 7},
	} {
		t.Run(row.name, func(t *testing.T) {
			t.Parallel()
			state, tmp := t.TempDir(), t.TempDir()
			// Keep the stray .git empty, just like the sandbox mount target.
			if err := os.Mkdir(filepath.Join(tmp, ".git"), 0o700); err != nil {
				t.Fatal(err)
			}
			if row.ancestor {
				tmp = filepath.Join(tmp, "nested")
				if err := os.Mkdir(tmp, 0o700); err != nil {
					t.Fatal(err)
				}
			}
			script := fmt.Sprintf(`pwd > "$1"; go build -o probe . && ./probe || exit $?; exit %d`, row.exit)
			root, binary, epic := epicCheckoutRepo(t, []string{"sh", "-c", script, "check", filepath.Join(state, "checkout")})
			commit := p22GitOutput(t, root, "rev-parse", "HEAD")
			tree := p22GitOutput(t, root, "rev-parse", "HEAD^{tree}")
			// Verify from a linked worktree whose HEAD and dirty files differ from
			// the locally known default. Neither may leak into the check's build.
			workspace := gittest.AddWorktree(t, root)
			p22Write(t, workspace, "main.go", "package main\nfunc main() {}\n")
			p22Git(t, workspace, "add", "main.go")
			p22Git(t, workspace, "-c", "user.name=fid test", "-c", "user.email=fid@example.test", "commit", "-qm", "Unverified change")
			p22Write(t, workspace, "main.go", "dirty caller contents\n")
			before := closureRunOutput(t, workspace, "git", "status", "--porcelain")
			cmd := exec.CommandContext(t.Context(), binary, "--json", "epic", "validation", "verify", epic, "--actor", "agent:builder", "--idempotency-key", "verify")
			cmd.Dir = workspace
			cmd.Env = append(os.Environ(), "TMPDIR="+tmp, "XDG_CONFIG_HOME="+t.TempDir())
			raw, err := cmd.CombinedOutput()
			if err != nil {
				t.Fatalf("verify: %v %s", err, raw)
			}
			var reply struct{ Result epicplan.Result }
			if err := json.Unmarshal(raw, &reply); err != nil {
				t.Fatalf("decode verify: %v %s", err, raw)
			}
			if len(reply.Result.Checks) != 1 || reply.Result.Checks[0].Check == nil {
				t.Fatalf("missing check: %s", raw)
			}
			pass := reply.Result.Checks[0]
			check := pass.Check
			if pass.Outcome != row.outcome || check.Outcome != row.outcome || check.Counts != (row.exit == 0) || check.ExitCode == nil || *check.ExitCode != row.exit {
				t.Fatalf("verification outcome: %s", raw)
			}
			if pass.Commit != commit || check.Tree.Head != commit || check.Tree.Tree != tree || check.Tree.Dirty {
				t.Fatalf("check did not observe the verified clean tree: %s", raw)
			}
			if !strings.Contains(check.OutputExcerpt, "vcs.revision="+commit+"\n") || !strings.Contains(check.OutputExcerpt, "vcs.modified=false\n") {
				t.Fatalf("build did not stamp the verified clean commit: %q", check.OutputExcerpt)
			}
			checkout := strings.TrimSpace(string(readP21File(t, filepath.Join(state, "checkout"))))
			if _, err := os.Stat(filepath.Dir(checkout)); !os.IsNotExist(err) {
				t.Errorf("verification checkout was not removed: %s: %v", checkout, err)
			}
			if entries, err := filepath.Glob(filepath.Join(tmp, "fid-epic-verify-*")); err != nil || len(entries) != 0 {
				t.Errorf("verification temporary directories leaked: %v: %v", entries, err)
			}
			if after := closureRunOutput(t, workspace, "git", "status", "--porcelain"); after != before {
				t.Fatalf("caller changed: %q -> %q", before, after)
			}
		})
	}
}

func epicCheckoutRepo(t *testing.T, run []string) (root, binary, epic string) {
	t.Helper()
	root, binary = gittest.NewWorkspace(t), integrationFIDBinary(t)
	p21Run(t, binary, root, "--json", "init", "--prefix", "FID")
	p22Write(t, root, "go.mod", "module example.test/probe\n\ngo 1.26.2\n")
	p22Write(t, root, ".gitignore", "probe\n")
	p22Write(t, root, "main.go", `package main

import (
	"fmt"
	"runtime/debug"
	"strings"
)

func main() {
	info, _ := debug.ReadBuildInfo()
	for _, setting := range info.Settings {
		if strings.HasPrefix(setting.Key, "vcs.") {
			fmt.Println(setting.Key + "=" + setting.Value)
		}
	}
}
`)
	argv, err := json.Marshal(run)
	if err != nil {
		t.Fatal(err)
	}
	policy := string(readP21File(t, filepath.Join(root, ".fid.toml"))) + fmt.Sprintf("\n[checks.build]\nrun=%s\ntimeout='1m'\n", argv)
	p22Write(t, root, ".fid.toml", policy)
	p22Git(t, root, "add", ".")
	p22Git(t, root, "-c", "user.name=fid test", "-c", "user.email=fid@example.test", "commit", "-qm", "Verification fixture")
	p22Git(t, root, "remote", "add", "origin", root)
	p22Git(t, root, "update-ref", "refs/remotes/origin/trunk", "HEAD")
	p22Git(t, root, "symbolic-ref", "refs/remotes/origin/HEAD", "refs/remotes/origin/trunk")
	made := p21Run(t, binary, root, "--json", "issue", "create", "--kind", "epic", "--title", "Go verification", "--scheduling", "prioritised", "--actor", "human:test", "--idempotency-key", "epic")
	epic = p21PathString(t, made, "result", "issue", "id")
	p21Run(t, binary, root, "--json", "epic", "validation", "add", epic, "--claim", "Build the verified commit", "--verifier", "check:build", "--actor", "agent:builder", "--idempotency-key", "claim")
	return root, binary, epic
}

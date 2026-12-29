//go:build fid_epic_rehearsal

package main

import (
	"bytes"
	"context"
	"errors"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/mbell-nzl/fid/internal/epicwork"
	"github.com/mbell-nzl/fid/internal/github"
	fidmigrations "github.com/mbell-nzl/fid/migrations"
)

func TestPreApprovalRehearsalPreviewEvidenceUnavailable(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name, want string
		change     func(*testing.T, *statusFixture, string, string) string
	}{
		{"unknown epic", "no rows", func(_ *testing.T, _ *statusFixture, _, _ string) string {
			return "FID-missing"
		}},
		{"unknown default", "default branch is unknown", func(t *testing.T, f *statusFixture, epic, _ string) string {
			identityGit(t, f.workspace, "symbolic-ref", "--delete", "refs/remotes/origin/HEAD")
			return epic
		}},
		{"no committed policy", "must protect .fid.toml itself", func(t *testing.T, f *statusFixture, epic, _ string) string {
			identityGit(t, f.workspace, "rm", "--cached", ".fid.toml")
			identityGit(t, f.workspace, "commit", "-m", "Remove policy from default")
			identityGit(t, f.workspace, "update-ref", "refs/remotes/origin/trunk", "HEAD")
			return epic
		}},
		{"invalid protected path", "epic.protected_paths", func(t *testing.T, f *statusFixture, epic, _ string) string {
			commit := changePreApprovalPaths(t, f, `[".fid.toml"]`, `[".fid.toml", "../outside"]`)
			identityGit(t, f.workspace, "update-ref", "refs/remotes/origin/trunk", commit)
			return epic
		}},
		{"invalid origin", "origin must name a GitHub HTTPS or SSH repository", func(t *testing.T, f *statusFixture, epic, _ string) string {
			identityGit(t, f.workspace, "remote", "set-url", "origin", "/tmp/not-a-GitHub-repository")
			return epic
		}},
		{"non-regular document", "not a regular file", func(t *testing.T, f *statusFixture, epic, task string) string {
			commitPlanDocument(t, f, "docs/brief.md/entry", "Not the linked document\n")
			lifecycleResult(t, f.run("--json", "issue", "update", task, "--spec-md", "docs/brief.md", "--actor", "human:mark", "--idempotency-key", "brief"), "issue.update")
			return epic
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			f, epic, task := preApprovalFixture(t, "sequential", `[".fid.toml"]`, "")
			epic = tc.change(t, f, epic, task)
			before := startEventCount(t, f.workspace)
			o := epicwork.PreApprovalOptions{Options: epicwork.Options{WorkspaceRoot: f.workspace, MigrationsFS: fidmigrations.FS, EpicID: epic, Actor: "human:mark", Reason: "Reviewed", Clock: time.Now},
				Runner: func(context.Context, []string, []string) github.Result {
					t.Fatal("unavailable local evidence reached GitHub")
					return github.Result{}
				},
				ConfirmRun: func(epicwork.PreApprovalPreview) (bool, error) {
					t.Fatal("unavailable local evidence reached confirmation")
					return false, nil
				}}
			if _, err := epicwork.PreApprove(t.Context(), o); err == nil || !strings.Contains(err.Error(), tc.want) || startEventCount(t, f.workspace) != before {
				t.Fatalf("pre-approval = %v; want %q and no event", err, tc.want)
			}
		})
	}
}

func TestPreApprovalRehearsalGitHubUnavailable(t *testing.T) {
	t.Parallel()
	for _, request := range []string{"actions/runs?", "git/ref/heads/", "repos/example/practice --jq"} {
		t.Run(request, func(t *testing.T) {
			t.Parallel()
			f, epic, _ := preApprovalFixture(t, "sequential", `[".fid.toml"]`, "")
			green := preApprovalRunner(t, f, "success")
			before := startEventCount(t, f.workspace)
			r := runPreApproval(f, func(ctx context.Context, args, env []string) github.Result {
				if strings.Contains(strings.Join(args, " "), request) {
					return github.Result{Err: errors.New("network unavailable")}
				}
				return green(ctx, args, env)
			}, "human:mark", epic, epic+"\n", true, true)
			if r.err == nil || !strings.Contains(r.stderr, "gh network or API request failed") || strings.Contains(r.stderr, "Type "+epic+" to pre-approve") || startEventCount(t, f.workspace) != before {
				t.Fatalf("GitHub failure reached confirmation: %#v", r)
			}
		})
	}
}

type preApprovalFailedReader struct{ read bool }

func (r *preApprovalFailedReader) Read([]byte) (int, error) {
	r.read = true
	return 0, errors.New("confirmation read failed")
}

type preApprovalFailedWriter struct{}

func (preApprovalFailedWriter) Write([]byte) (int, error) {
	return 0, errors.New("preview write failed")
}

func TestPreApprovalRehearsalTerminalIO(t *testing.T) {
	t.Parallel()
	for _, fail := range []string{"preview", "confirmation"} {
		t.Run(fail, func(t *testing.T) {
			t.Parallel()
			f, epic, _ := preApprovalFixture(t, "sequential", `[".fid.toml"]`, "")
			cmd := newRootCommandAt(f.workspace)
			group, _, _ := cmd.Find([]string{"epic"})
			old, _, _ := group.Find([]string{"pre-approve"})
			group.RemoveCommand(old)
			group.AddCommand(newEpicPreApproveCommand(func(any) bool { return true }, preApprovalRunner(t, f, "success")))
			cmd.SetContext(context.WithValue(cmd.Context(), displayEnvironmentKey{}, f.commandEnvironment()))
			reader := &preApprovalFailedReader{}
			var stderr io.Writer = new(bytes.Buffer)
			if fail == "preview" {
				stderr = preApprovalFailedWriter{}
			}
			cmd.SetIn(reader)
			cmd.SetErr(stderr)
			cmd.SetOut(io.Discard)
			cmd.SetArgs([]string{"--json", "epic", "pre-approve", epic, "--actor", "human:mark", "--reason", "Reviewed plan"})
			before := startEventCount(t, f.workspace)
			err := cmd.Execute()
			if err == nil || reader.read != (fail == "confirmation") || startEventCount(t, f.workspace) != before {
				t.Fatalf("%s failure: err=%v, confirmation read=%t", fail, err, reader.read)
			}
		})
	}
}

func TestPreApprovalRehearsalPolicyFromDefault(t *testing.T) {
	t.Parallel()
	f, epic, _ := preApprovalFixture(t, "sequential", `[".fid.toml"]`, "")
	path := filepath.Join(f.workspace, ".fid.toml")
	policy := string(mustReadCommandFile(t, path))
	writeBackupTestFile(t, path, strings.Replace(policy, `protected_paths = [".fid.toml"]`, `protected_paths = ["other/**"]`, 1))
	r := runPreApproval(f, preApprovalRunner(t, f, "success"), "human:mark", epic, epic+"\n", true, true)
	if r.err != nil || !strings.Contains(r.stderr, ".fid.toml") || strings.Contains(r.stderr, "other/**") {
		t.Fatalf("local policy edit affected preview: %#v", r)
	}
}

// Exercise the second, independent read of the exact committed brief. A
// temporary Git shim models a failed or inconsistent object read after its
// digest was collected, without changing the real object store.
//
//nolint:paralleltest // the Git executable on PATH is process-global
func TestPreApprovalRehearsalDocumentReadAgain(t *testing.T) {
	for _, tc := range []struct{ name, response, want string }{
		{"changed bytes", "printf 'different bytes\\n'; exit 0", "requires readable, committed plan document"},
		{"unreadable", "exit 1", "read plan document"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f, epic, task := preApprovalFixture(t, "sequential", `[".fid.toml"]`, "")
			const path = "docs/brief.md"
			commit := commitPlanDocument(t, f, path, "Original committed brief\n")
			lifecycleResult(t, f.run("--json", "issue", "update", task, "--spec-md", path, "--actor", "human:mark", "--idempotency-key", "brief"), "issue.update")
			blob := strings.TrimSpace(identityGit(t, f.workspace, "rev-parse", commit+":"+path))
			realGit, err := exec.LookPath("git")
			if err != nil {
				t.Fatal(err)
			}
			dir := t.TempDir()
			marker := filepath.Join(dir, "first-read")
			shim := "#!/bin/sh\n" +
				"if [ \"$3\" = cat-file ] && [ \"$4\" = blob ] && [ \"$5\" = \"$FID_REHEARSAL_DOCUMENT_BLOB\" ]; then\n" +
				"  if [ -e \"$FID_REHEARSAL_DOCUMENT_MARKER\" ]; then " + tc.response + "; fi\n" +
				"  : > \"$FID_REHEARSAL_DOCUMENT_MARKER\"\n" +
				"fi\n" +
				"exec \"$FID_REHEARSAL_REAL_GIT\" \"$@\"\n"
			if err := os.WriteFile(filepath.Join(dir, "git"), []byte(shim), 0o700); err != nil {
				t.Fatal(err)
			}
			t.Setenv("FID_REHEARSAL_DOCUMENT_BLOB", blob)
			t.Setenv("FID_REHEARSAL_DOCUMENT_MARKER", marker)
			t.Setenv("FID_REHEARSAL_REAL_GIT", realGit)
			t.Setenv("PATH", dir+string(os.PathListSeparator)+os.Getenv("PATH"))
			before := startEventCount(t, f.workspace)
			r := runPreApproval(f, preApprovalRunner(t, f, "success"), "human:mark", epic, epic+"\n", true, true)
			if r.err == nil || !strings.Contains(r.stderr, tc.want) || strings.Contains(r.stderr, "Type "+epic+" to pre-approve") || startEventCount(t, f.workspace) != before {
				t.Fatalf("unstable document reached confirmation: %#v", r)
			}
			if _, err := os.Stat(marker); err != nil {
				t.Fatalf("document read was not intercepted: %v", err)
			}
		})
	}
}

func TestPreApprovalRehearsalCLIAdmission(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name, want string
		flags      []string
	}{
		{"agent", "person", []string{"--actor", "agent:builder", "--reason", "Reviewed"}},
		{"missing actor", "--actor is required", []string{"--reason", "Reviewed"}},
		{"missing reason", "--reason is required", []string{"--actor", "human:mark"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			f, epic, _ := preApprovalFixture(t, "sequential", `[".fid.toml"]`, "")
			cmd := newRootCommandAt(f.workspace)
			group, _, _ := cmd.Find([]string{"epic"})
			old, _, _ := group.Find([]string{"pre-approve"})
			group.RemoveCommand(old)
			group.AddCommand(newEpicPreApproveCommand(func(any) bool {
				t.Error("invalid request reached the terminal boundary")
				return false
			}, func(context.Context, []string, []string) github.Result {
				t.Fatal("invalid request reached GitHub")
				return github.Result{}
			}))
			var stderr bytes.Buffer
			cmd.SetContext(context.WithValue(cmd.Context(), displayEnvironmentKey{}, f.commandEnvironment()))
			cmd.SetErr(&stderr)
			cmd.SetIn(strings.NewReader(epic + "\n"))
			cmd.SetOut(io.Discard)
			cmd.SetArgs(append([]string{"--json", "epic", "pre-approve", epic}, tc.flags...))
			before := startEventCount(t, f.workspace)
			if err := cmd.Execute(); err == nil || !strings.Contains(stderr.String(), tc.want) || startEventCount(t, f.workspace) != before {
				t.Fatalf("invalid request: %v, %s", err, stderr.String())
			}
		})
	}
}

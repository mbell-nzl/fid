package main

import (
	"bytes"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/mbell-nzl/fid/internal/epicplan"
	"github.com/mbell-nzl/fid/internal/epicwork"
	"github.com/mbell-nzl/fid/internal/journal"
	fidmigrations "github.com/mbell-nzl/fid/migrations"
)

func TestEpicApprovalReadsDefaultBranchDocuments(t *testing.T) {
	t.Parallel()
	f, epic := newEpicCancellationFixture(t)
	f.clock = time.Now
	path := "brief.md"
	lifecycleResult(t, f.run("--json", "issue", "update", epic, "--spec-md", path, "--actor", "human:mark", "--idempotency-key", "link"), "issue.update")
	const original = "Original default brief\n"
	approvedCommit := commitPlanDocument(t, f, path, original)
	newDefault := commitPlanDocument(t, f, path, "Changed default brief\n")
	identityGit(t, f.workspace, "checkout", "-b", "task-branch", approvedCommit)
	commitPlanDocument(t, f, path, "Task branch brief\n")
	identityGit(t, f.workspace, "update-ref", "refs/remotes/origin/trunk", approvedCommit)
	approveTestEpic(t, f, epic)
	approval := readPlanApproval(t, f, epic)
	docs := approval.Binding.Snapshot.Documents
	want := epicplan.Document{Subject: epic, Path: path, Digest: fmt.Sprintf("sha256:%x", sha256.Sum256([]byte(original)))}
	if docs == nil || docs.Commit != approvedCommit || len(docs.Files) != 1 || docs.Files[0] != want {
		t.Fatalf("approval did not bind the default-branch commit and document: %+v, want %s and %+v", docs, approvedCommit, want)
	}
	if got := f.run("status"); got.err != nil || strings.Contains(got.stdout, "plan approval is stale") {
		t.Fatalf("different task-branch brief lapsed approval: %+v", got)
	}
	identityGit(t, f.workspace, "update-ref", "refs/remotes/origin/trunk", newDefault)
	if got := f.run("status"); got.err != nil || !strings.Contains(got.stdout, "plan approval is stale") || !strings.Contains(got.stdout, path) {
		t.Fatalf("default-only change not named: %+v", got)
	}
}

func TestStartedTaskKeepsMissingApprovedBriefAcrossReplay(t *testing.T) {
	t.Parallel()
	f, epic := newEpicCancellationFixture(t)
	f.clock = time.Now
	task := epicDoneChild(t, f, epic, "planned")
	path := "pending.md"
	lifecycleResult(t, f.run("--json", "issue", "update", task, "--spec-md", path, "--actor", "human:mark", "--idempotency-key", "link"), "issue.update")
	commit := strings.TrimSpace(identityGit(t, f.workspace, "rev-parse", "refs/remotes/origin/trunk"))
	approveTestEpic(t, f, epic)
	approval := readPlanApproval(t, f, epic).ID
	taken := selectionNext(t, f, "agent:builder")
	hold := taken["hold"].(map[string]any)["id"].(string)
	lifecycleResult(t, f.run("--json", "start", "--hold", hold, "--actor", "agent:builder", "--idempotency-key", "start"), "task.start")
	assertBrief := func(stage string) {
		t.Helper()
		shown, _ := lifecycleResult(t, f.run("--json", "show", task), "issue.show")
		b, ok := shown["approved_brief"].(map[string]any)
		_, hasDigest := b["digest"]
		if !ok || b["approval_id"] != approval || b["commit"] != commit || b["path"] != path || b["missing"] != true || hasDigest {
			t.Fatalf("%s: approved missing brief = %v, want %s at %s under %s with missing true and no digest", stage, b, path, commit, approval)
		}
	}
	assertBrief("first start")
	commitPlanDocument(t, f, path, "Brief added after start\n")
	assertBrief("file added")
	approveTestEpic(t, f, epic)
	assertBrief("reapproved")
	if got := f.run("rebuild"); got.err != nil {
		t.Fatalf("rebuild: %+v", got)
	}
	assertBrief("replayed")
}

// Replay accepts the envelope's case-insensitive struct field names. A bound
// receipt must still expose the original brief when its current link differs.
func useAlternateStartFieldsKey(t *testing.T, workspace string) {
	t.Helper()
	for _, file := range mustJournalPaths(t, workspace) {
		raw := mustReadCommandFile(t, file)
		for _, line := range splitJournalLines(raw) {
			var event journal.Event
			if err := json.Unmarshal([]byte(line), &event); err != nil {
				t.Fatal(err)
			}
			if event.EventType != "task.started" {
				continue
			}
			last := event.Effects[len(event.Effects)-1].Values
			receipt := last["result_json"].(string)
			if !strings.Contains(receipt, `"fields":`) {
				t.Fatal("start receipt has no fields key")
			}
			last["result_json"] = strings.Replace(receipt, `"fields":`, `"Fields":`, 1)
			edited, err := journal.MarshalCanonicalJSON(event)
			if err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(file, bytes.Replace(raw, []byte(line), edited, 1), 0o600); err != nil {
				t.Fatal(err)
			}
			return
		}
	}
	t.Fatal("fixture has no start receipt")
}

func TestEpicAddedBriefBlocksCloseWithLiteralPathspecs(t *testing.T) { //nolint:paralleltest // changes Git's environment
	f, epic := newEpicCancellationFixture(t)
	f.clock = time.Now
	path := "brief.md"
	lifecycleResult(t, f.run("--json", "issue", "update", epic, "--spec-md", path, "--actor", "human:mark", "--idempotency-key", "link"), "issue.update")
	approveTestEpic(t, f, epic)
	commitPlanDocument(t, f, path, "New brief\n")
	if got := f.run("status"); got.err != nil || !strings.Contains(got.stdout, "plan approval is stale") || !strings.Contains(got.stdout, path) {
		t.Fatalf("added brief did not lapse approval: %+v", got)
	}
	t.Setenv("GIT_LITERAL_PATHSPECS", "1")
	before := snapshotWorkspacePersistence(t, f.workspace)
	refused := f.run("--json", "done", epic, "--actor", "human:mark", "--reason", "Finished")
	if refused.err == nil {
		t.Fatalf("closed epic with a newly added brief: %+v", refused)
	}
	assertJSONFailureCode(t, refused.stderr, "task.done", "done-epic-evidence-required")
	if !before.equal(snapshotWorkspacePersistence(t, f.workspace)) {
		t.Fatal("refused epic close changed ledger")
	}
	approveTestEpic(t, f, epic)
	approval := readPlanApproval(t, f, epic)
	files := approval.Binding.Snapshot.Documents.Files
	if len(files) != 1 || files[0].Missing || files[0].Digest != fmt.Sprintf("sha256:%x", sha256.Sum256([]byte("New brief\n"))) {
		t.Fatalf("reapproval did not record the added brief: %+v", files)
	}
	lifecycleResult(t, f.run("--json", "done", epic, "--actor", "human:mark", "--reason", "Finished"), "task.done")
}

func TestEpicDocumentIgnoresPathspecEnvironment(t *testing.T) { //nolint:paralleltest // changes Git's environment
	f, _ := newEpicCancellationFixture(t)
	commitPlanDocument(t, f, "docs/a.md", "Other file")
	commit := commitPlanDocument(t, f, "docs/[a].md", "Literal file")
	for _, name := range []string{"GIT_LITERAL_PATHSPECS", "GIT_GLOB_PATHSPECS", "GIT_NOGLOB_PATHSPECS", "GIT_ICASE_PATHSPECS"} {
		t.Run(name, func(t *testing.T) {
			t.Setenv(name, "1")
			present, err := epicplan.ReadDocument(f.workspace, commit, "docs/[a].md")
			if err != nil || present.Missing || present.Digest != fmt.Sprintf("sha256:%x", sha256.Sum256([]byte("Literal file"))) {
				t.Errorf("literal document = %+v, %v", present, err)
			}
			absent, err := epicplan.ReadDocument(f.workspace, commit, "docs/[A].md")
			if err != nil || !absent.Missing || absent.Digest != "" {
				t.Errorf("absent document = %+v, %v", absent, err)
			}
		})
	}
}

func TestEpicRecipeDisplayMatchesPassWithReplacementRef(t *testing.T) {
	t.Parallel()
	f, epic := newEpicCancellationFixture(t)
	f.clock = time.Now
	const original = "Original recipe\n"
	const replacement = "Replacement recipe\n"
	commitPlanDocument(t, f, "recipe.md", original)
	commitPlanDocument(t, f, "other.md", replacement)
	identityGit(t, f.workspace, "replace", "HEAD:recipe.md", "HEAD:other.md")
	if got := identityGit(t, f.workspace, "show", "HEAD:recipe.md"); got != replacement {
		t.Fatalf("replacement ref is not active: %q", got)
	}
	lifecycleResult(t, f.run("--json", "epic", "validation", "add", epic, "--claim", "Inspect", "--verifier", "human", "--recipe", "recipe.md", "--actor", "human:mark", "--idempotency-key", "recipe"), "epic.validation.add")
	approveTestEpic(t, f, epic)
	shown, _ := lifecycleResult(t, f.run("--json", "show", epic), "issue.show")
	validation := shown["validations"].([]any)[0].(map[string]any)
	recipe, ok := validation["recipe_text"].(string)
	if !ok || validation["recipe_error"] != nil {
		t.Fatalf("could not display recipe: %v", validation)
	}
	lifecycleResult(t, f.runWithEpicTerminals("--json", "epic", "validation", "pass", epic, "V1", "--actor", "human:mark", "--reason", "Inspected", "--idempotency-key", "pass"), "epic.validation.pass")
	shown, _ = lifecycleResult(t, f.run("--json", "show", epic), "issue.show")
	validation = shown["validations"].([]any)[0].(map[string]any)
	pass := validation["pass"].(map[string]any)
	if pass["recipe_digest"] != fmt.Sprintf("sha256:%x", sha256.Sum256([]byte(recipe))) || recipe != original || validation["state"] != "current" {
		t.Fatalf("displayed recipe %q differs from current committed pass: %v", recipe, validation)
	}
}

func TestEpicDocumentRefusesCommittedSymlink(t *testing.T) {
	t.Parallel()
	for _, operation := range []string{"approve brief", "approve recipe", "pass recipe"} {
		t.Run(operation, func(t *testing.T) {
			t.Parallel()
			f, epic := newEpicCancellationFixture(t)
			f.clock = time.Now
			commitPlanDocument(t, f, "target.md", "Recipe or brief text")
			path := "link.md"
			if err := os.Symlink("target.md", filepath.Join(f.workspace, path)); err != nil {
				t.Fatal(err)
			}
			identityGit(t, f.workspace, "add", "--", path)
			identityGit(t, f.workspace, "-c", "user.name=fid test", "-c", "user.email=fid@example.test", "-c", "commit.gpgsign=false",
				"commit", "-m", "Commit symlink")
			identityGit(t, f.workspace, "update-ref", "refs/remotes/origin/trunk", "HEAD")
			if operation == "approve brief" {
				lifecycleResult(t, f.run("--json", "issue", "update", epic, "--spec-md", path, "--actor", "human:mark", "--idempotency-key", "link"), "issue.update")
			} else {
				lifecycleResult(t, f.run("--json", "epic", "validation", "add", epic, "--claim", "Inspect", "--verifier", "human", "--recipe", path, "--actor", "human:mark", "--idempotency-key", "recipe"), "epic.validation.add")
			}
			before := snapshotWorkspacePersistence(t, f.workspace)
			if operation == "pass recipe" {
				got := f.runWithEpicTerminals("--json", "epic", "validation", "pass", epic, "V1", "--actor", "human:mark", "--reason", "Inspected", "--idempotency-key", "pass")
				if got.err == nil || !strings.Contains(got.stderr, "not a regular file") {
					t.Fatalf("pass did not refuse symlink: %+v", got)
				}
			} else {
				_, err := epicwork.Approve(epicwork.Options{WorkspaceRoot: f.workspace, MigrationsFS: fidmigrations.FS, EpicID: epic, Actor: "human:mark", Reason: "Approve", Confirm: func(epicplan.Plan) (bool, error) { return true, nil }})
				if err == nil || !strings.Contains(err.Error(), "not a regular file") {
					t.Fatalf("approval did not refuse symlink: %v", err)
				}
			}
			if !before.equal(snapshotWorkspacePersistence(t, f.workspace)) {
				t.Fatal("refused symlink changed ledger")
			}
		})
	}
}

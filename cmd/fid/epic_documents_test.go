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

func commitPlanDocument(t *testing.T, f *statusFixture, path, contents string) string {
	t.Helper()
	file := filepath.Join(f.workspace, path)
	if err := os.MkdirAll(filepath.Dir(file), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(file, []byte(contents), 0o644); err != nil {
		t.Fatal(err)
	}
	identityGit(t, f.workspace, "add", "--", path)
	identityGit(t, f.workspace, "-c", "user.name=fid test", "-c", "user.email=fid@example.test", "-c", "commit.gpgsign=false",
		"commit", "-m", "Change plan document")
	commit := strings.TrimSpace(identityGit(t, f.workspace, "rev-parse", "HEAD"))
	identityGit(t, f.workspace, "update-ref", "refs/remotes/origin/trunk", commit)
	return commit
}

func TestEpicApprovalCommittedDocuments(t *testing.T) {
	t.Parallel()
	for _, kind := range []string{"epic", "task", "subtask", "recipe", "missing"} {
		t.Run(kind, func(t *testing.T) {
			t.Parallel()
			f, epic := newEpicCancellationFixture(t)
			f.clock = time.Now
			task := epicDoneChild(t, f, epic, "planned")
			path := "docs/" + kind + ".md"
			if kind == "missing" {
				path = "docs/pending.md"
			}
			if kind == "recipe" {
				lifecycleResult(t, f.run("--json", "epic", "validation", "add", epic, "--claim", "Inspect", "--verifier", "human", "--recipe", path, "--actor", "human:mark", "--idempotency-key", "recipe"), "epic.validation.add")
			} else {
				id := task
				switch kind {
				case "epic":
					id = epic
				case "subtask":
					created, _ := lifecycleResult(t, f.run("--json", "issue", "create", "--kind", "subtask", "--title", "Subtask", "--parent", task, "--actor", "human:mark", "--idempotency-key", "subtask"), "issue.create")
					id = created["issue"].(map[string]any)["id"].(string)
				}
				lifecycleResult(t, f.run("--json", "issue", "update", id, "--spec-md", path, "--actor", "human:mark", "--idempotency-key", "link"), "issue.update")
			}
			if kind != "missing" {
				commitPlanDocument(t, f, path, "Original\n")
			}
			_, err := epicwork.Approve(epicwork.Options{WorkspaceRoot: f.workspace, MigrationsFS: fidmigrations.FS, EpicID: epic, Actor: "human:mark", Reason: "Approved", Confirm: func(p epicplan.Plan) (bool, error) {
				cmd := newRootCommandAt(f.workspace)
				var out strings.Builder
				cmd.SetErr(&out)
				if err := writeEpicPreview(cmd, p); err != nil {
					t.Fatal(err)
				}
				want := "sha256:da6ebb36f271a5d57272dad287c24be912cfb710da4f20543ec4701583328bf0"
				if kind == "missing" {
					want = "missing"
				}
				docs := p.Binding.Snapshot.Documents
				if docs == nil || len(docs.Files) != 1 || docs.Files[0].Path != path || docs.Files[0].Missing != (kind == "missing") {
					t.Fatalf("preview binding = %+v", docs)
				}
				if !strings.Contains(out.String(), docs.Commit) || !strings.Contains(out.String(), path) || !strings.Contains(out.String(), want) {
					t.Fatalf("preview did not show committed document %s and %s: %s", path, want, out.String())
				}
				return true, nil
			}})
			if err != nil {
				t.Fatal(err)
			}
			if kind != "missing" {
				if err := os.WriteFile(filepath.Join(f.workspace, path), []byte("Local edit"), 0o644); err != nil {
					t.Fatal(err)
				}
				got := f.run("status")
				if got.err != nil || strings.Contains(got.stdout, "plan approval is stale") {
					t.Fatalf("local edit: %+v", got)
				}
			}
			taken := selectionNext(t, f, "agent:builder")
			hold := taken["hold"].(map[string]any)["id"].(string)
			commitPlanDocument(t, f, path, "Changed\n")
			got := f.run("status")
			if got.err != nil || !strings.Contains(got.stdout, "plan approval is stale") || !strings.Contains(got.stdout, path) {
				t.Fatalf("default-branch change not named: %+v", got)
			}
			if next := selectionNext(t, f, ""); next["kind"] != "none" {
				t.Fatalf("next served stale plan: %v", next)
			}
			before := startEventCount(t, f.workspace)
			refused := f.run("--json", "start", "--hold", hold, "--actor", "agent:builder", "--idempotency-key", "start")
			assertJSONFailureCode(t, refused.stderr, "task.start", "transition-not-permitted")
			if startEventCount(t, f.workspace) != before {
				t.Fatal("stale start wrote an Event")
			}
		})
	}
}

func TestEpicApprovalRejectsDocumentChangeAfterConfirmation(t *testing.T) {
	t.Parallel()
	f, epic := newEpicCancellationFixture(t)
	f.clock = time.Now
	path := "brief.md"
	lifecycleResult(t, f.run("--json", "issue", "update", epic, "--spec-md", path, "--actor", "human:mark", "--idempotency-key", "link"), "issue.update")
	commitPlanDocument(t, f, path, "Original")
	_, err := epicwork.Approve(epicwork.Options{WorkspaceRoot: f.workspace, MigrationsFS: fidmigrations.FS, EpicID: epic, Actor: "human:mark", Reason: "Approve", Confirm: func(epicplan.Plan) (bool, error) {
		commitPlanDocument(t, f, path, "Changed")
		return true, nil
	}})
	if err == nil || !strings.Contains(err.Error(), "changed after preview") {
		t.Fatalf("approval = %v", err)
	}
	if a := readPlanApproval(t, f, epic); a.State != "missing" {
		t.Fatalf("changed preview still recorded approval: %+v", a)
	}
}

func TestEpicRecipeEditStalesPass(t *testing.T) {
	t.Parallel()
	f, epic := newEpicCancellationFixture(t)
	f.clock = time.Now
	path := "recipe.md"
	commitPlanDocument(t, f, path, "Inspect one\n")
	lifecycleResult(t, f.run("--json", "epic", "validation", "add", epic, "--claim", "Inspect", "--verifier", "human", "--recipe", path, "--actor", "human:mark", "--idempotency-key", "recipe"), "epic.validation.add")
	approveTestEpic(t, f, epic)
	lifecycleResult(t, f.runWithEpicTerminals("--json", "epic", "validation", "pass", epic, "V1", "--actor", "human:mark", "--reason", "Inspected", "--idempotency-key", "pass"), "epic.validation.pass")
	shown, _ := lifecycleResult(t, f.run("--json", "show", epic), "issue.show")
	pass := shown["validations"].([]any)[0].(map[string]any)["pass"].(map[string]any)
	if pass["recipe_digest"] != "sha256:3d83a5a2e98781b3a877cd7e7aaa7d060f05ca114699a7dbf32cad2302b9c24e" {
		t.Fatalf("pass did not record recipe digest: %v", pass)
	}
	commitPlanDocument(t, f, "unrelated.md", "Unrelated\n")
	current := f.run("show", epic)
	if current.err != nil || !strings.Contains(current.stdout, "[current]") || !strings.Contains(current.stdout, "Approval    current") {
		t.Fatalf("unrelated commit: %+v", current)
	}
	commitPlanDocument(t, f, path, "Inspect two\n")
	approveTestEpic(t, f, epic)
	for _, rebuild := range []bool{false, true} {
		if rebuild {
			if got := f.run("rebuild"); got.err != nil {
				t.Fatalf("rebuild: %+v", got)
			}
		}
		got := f.run("show", epic)
		if got.err != nil || !strings.Contains(got.stdout, "[stale]") {
			t.Fatalf("pass after recipe edit: %+v", got)
		}
		refusal := f.run("--json", "done", epic, "--actor", "human:mark", "--reason", "Finished")
		assertJSONFailureCode(t, refusal.stderr, "task.done", "done-epic-evidence-required")
	}
	lifecycleResult(t, f.runWithEpicTerminals("--json", "epic", "validation", "pass", epic, "V1", "--actor", "human:mark", "--reason", "Inspected again", "--idempotency-key", "pass-again"), "epic.validation.pass")
	lifecycleResult(t, f.run("--json", "done", epic, "--actor", "human:mark", "--reason", "Finished"), "task.done")
}

func TestStartedTaskKeepsApprovedBriefAcrossReapprovalAndReplay(t *testing.T) {
	t.Parallel()
	f, epic := newEpicCancellationFixture(t)
	f.clock = time.Now
	task := epicDoneChild(t, f, epic, "planned")
	path := "task.md"
	lifecycleResult(t, f.run("--json", "issue", "update", task, "--spec-md", path, "--actor", "human:mark", "--idempotency-key", "link"), "issue.update")
	commit := commitPlanDocument(t, f, path, "Original\n")
	approveTestEpic(t, f, epic)
	prior := readPlanApproval(t, f, epic)
	taken := selectionNext(t, f, "agent:builder")
	hold := taken["hold"].(map[string]any)["id"].(string)
	lifecycleResult(t, f.run("--json", "start", "--hold", hold, "--actor", "agent:builder", "--idempotency-key", "start"), "task.start")
	assertBrief := func() {
		t.Helper()
		shown, _ := lifecycleResult(t, f.run("--json", "show", task), "issue.show")
		b, ok := shown["approved_brief"].(map[string]any)
		if !ok || b["approval_id"] != prior.ID || b["commit"] != commit || b["path"] != path || b["digest"] != "sha256:da6ebb36f271a5d57272dad287c24be912cfb710da4f20543ec4701583328bf0" {
			t.Fatalf("approved brief = %v", b)
		}
	}
	assertBrief()
	commitPlanDocument(t, f, "other.md", "Replacement")
	lifecycleResult(t, f.run("--json", "issue", "update", task, "--spec-md", "other.md", "--actor", "human:mark", "--idempotency-key", "change-link"), "issue.update")
	got := f.run("status")
	if got.err != nil || !strings.Contains(got.stdout, "plan approval is stale") || !strings.Contains(got.stdout, path) || !strings.Contains(got.stdout, "other.md") {
		t.Fatalf("changed brief link: %+v", got)
	}
	approveTestEpic(t, f, epic)
	lifecycleResult(t, f.run("--json", "park", "--hold", hold, "--actor", "agent:builder", "--interrupted", "--reason", "Resume later", "--idempotency-key", "park"), "hold.park")
	resumed := selectionNext(t, f, "agent:new")
	if resumed["kind"] != "resume" || resumed["task"].(map[string]any)["id"] != task {
		t.Fatalf("resume = %v", resumed)
	}
	lifecycleResult(t, f.run("--json", "start", "--hold", resumed["hold"].(map[string]any)["id"].(string), "--actor", "agent:new", "--idempotency-key", "resume"), "task.start")
	assertBrief()
	// Replaying the stored bindings must not resolve the current default ref.
	tip := strings.TrimSpace(identityGit(t, f.workspace, "rev-parse", "refs/remotes/origin/trunk"))
	for _, alternate := range []bool{false, true} {
		if alternate {
			useAlternateStartFieldsKey(t, f.workspace)
		}
		identityGit(t, f.workspace, "update-ref", "-d", "refs/remotes/origin/trunk")
		if got := f.run("rebuild"); got.err != nil {
			t.Fatalf("rebuild: %+v", got)
		}
		identityGit(t, f.workspace, "update-ref", "refs/remotes/origin/trunk", tip)
		assertBrief()
	}
}

func TestDiscoveredBlockerCannotChangeItsApprovedBriefLink(t *testing.T) {
	t.Parallel()
	f, epic := newEpicCancellationFixture(t)
	f.clock = time.Now
	target := epicDoneChild(t, f, epic, "target")
	commitPlanDocument(t, f, "epic.md", "Epic brief")
	commitPlanDocument(t, f, "target.md", "Target brief")
	lifecycleResult(t, f.run("--json", "issue", "update", epic, "--spec-md", "epic.md", "--actor", "human:mark", "--idempotency-key", "epic-link"), "issue.update")
	lifecycleResult(t, f.run("--json", "issue", "update", target, "--spec-md", "target.md", "--actor", "human:mark", "--idempotency-key", "target-link"), "issue.update")
	approveTestEpic(t, f, epic)
	created, _ := lifecycleResult(t, f.run("--json", "issue", "create", "--kind", "task", "--title", "Discovered blocker", "--lane", "standard", "--epic", epic, "--spec-md", "epic.md", "--actor", "agent:builder", "--idempotency-key", "blocker"), "issue.create")
	blocker := created["issue"].(map[string]any)["id"].(string)
	linkPlanBlocker(t, f, blocker, target)
	if got := f.run("status"); got.err != nil || strings.Contains(got.stdout, "plan approval is stale") {
		t.Fatalf("approved shared brief lapsed blocker exception: %+v", got)
	}
	lifecycleResult(t, f.run("--json", "issue", "update", blocker, "--spec-md", "target.md", "--actor", "agent:builder", "--idempotency-key", "change-blocker-link"), "issue.update")
	if got := f.run("status"); got.err != nil || !strings.Contains(got.stdout, "plan approval is stale") || !strings.Contains(got.stdout, "target.md") {
		t.Fatalf("changed blocker brief link did not lapse approval: %+v", got)
	}
}

func TestEpicApprovalCannotCountUnavailableDocumentEvidence(t *testing.T) {
	t.Parallel()
	f, epic := newEpicCancellationFixture(t)
	f.clock = time.Now
	task := epicDoneChild(t, f, epic, "planned")
	lifecycleResult(t, f.run("--json", "issue", "update", task, "--spec-md", "brief.md", "--actor", "human:mark", "--idempotency-key", "link"), "issue.update")
	tip := commitPlanDocument(t, f, "brief.md", "Original")
	approveTestEpic(t, f, epic)
	identityGit(t, f.workspace, "update-ref", "-d", "refs/remotes/origin/trunk")
	got := f.run("status")
	if got.err != nil || !strings.Contains(got.stdout, "plan approval is stale") || !strings.Contains(got.stdout, "plan documents unavailable") {
		t.Fatalf("status with unavailable default: %+v", got)
	}
	identityGit(t, f.workspace, "update-ref", "refs/remotes/origin/trunk", tip)
	if got := f.run("status"); got.err != nil || strings.Contains(got.stdout, "plan approval is stale") {
		t.Fatalf("restored default: %+v", got)
	}
	identityGit(t, f.workspace, "rm", "brief.md")
	identityGit(t, f.workspace, "-c", "user.name=fid test", "-c", "user.email=fid@example.test", "-c", "commit.gpgsign=false",
		"commit", "-m", "Remove brief")
	identityGit(t, f.workspace, "update-ref", "refs/remotes/origin/trunk", "HEAD")
	if got := f.run("status"); got.err != nil || !strings.Contains(got.stdout, "plan approval is stale") || !strings.Contains(got.stdout, "brief.md") {
		t.Fatalf("removed brief: %+v", got)
	}
}

func TestHistoricalHumanPassUsesItsRecordedRecipeCommit(t *testing.T) {
	t.Parallel()
	f, epic := newEpicCancellationFixture(t)
	f.clock = time.Now
	path := "recipe.md"
	commitPlanDocument(t, f, path, "Old recipe")
	lifecycleResult(t, f.run("--json", "epic", "validation", "add", epic, "--claim", "Inspect", "--verifier", "human", "--recipe", path, "--actor", "human:mark", "--idempotency-key", "recipe"), "epic.validation.add")
	lifecycleResult(t, f.runWithEpicTerminals("--json", "epic", "validation", "pass", epic, "V1", "--actor", "human:mark", "--reason", "Inspected", "--idempotency-key", "pass"), "epic.validation.pass")
	// Recreate the historical wire format before approving the document-bound plan.
	for _, file := range mustJournalPaths(t, f.workspace) {
		raw := mustReadCommandFile(t, file)
		for _, line := range splitJournalLines(raw) {
			var event journal.Event
			if err := json.Unmarshal([]byte(line), &event); err != nil {
				t.Fatal(err)
			}
			if event.EventType != "epic.validation.pass" {
				continue
			}
			for _, effect := range event.Effects {
				for _, key := range []string{"binding_json", "record_json"} {
					if value, ok := effect.Values[key].(string); ok {
						var pass epicplan.Pass
						if err := json.Unmarshal([]byte(value), &pass); err != nil {
							t.Fatal(err)
						}
						pass.RecipeDigest = ""
						encoded, err := json.Marshal(pass)
						if err != nil {
							t.Fatal(err)
						}
						effect.Values[key] = string(encoded)
					}
				}
			}
			edited, err := journal.MarshalCanonicalJSON(event)
			if err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(file, bytes.Replace(raw, []byte(line), edited, 1), 0o600); err != nil {
				t.Fatal(err)
			}
		}
	}
	if got := f.run("rebuild"); got.err != nil {
		t.Fatalf("rebuild historical pass: %+v", got)
	}
	approveTestEpic(t, f, epic)
	shown, _ := lifecycleResult(t, f.run("--json", "show", epic), "issue.show")
	pass := shown["validations"].([]any)[0].(map[string]any)["pass"].(map[string]any)
	if _, exists := pass["recipe_digest"]; exists {
		t.Fatalf("historical pass acquired a recipe digest on replay: %v", pass)
	}
	if got := f.run("show", epic); got.err != nil || !strings.Contains(got.stdout, "[current]") {
		t.Fatalf("historical pass at the same recipe: %+v", got)
	}
	commitPlanDocument(t, f, path, "New recipe")
	approveTestEpic(t, f, epic)
	if got := f.run("show", epic); got.err != nil || !strings.Contains(got.stdout, "[stale]") {
		t.Fatalf("historical pass after recipe edit: %+v", got)
	}
}

func TestHistoricalFullApprovalNeedsLinkedDocumentVersions(t *testing.T) {
	t.Parallel()
	f, epic := newEpicCancellationFixture(t)
	f.clock = time.Now
	task := epicDoneChild(t, f, epic, "planned")
	lifecycleResult(t, f.run("--json", "issue", "update", task, "--spec-md", "brief.md", "--actor", "human:mark", "--idempotency-key", "link"), "issue.update")
	commitPlanDocument(t, f, "brief.md", "Original")
	approveTestEpic(t, f, epic)
	prior := readPlanApproval(t, f, epic)
	// Strip only the document attestation to model a plan approved before
	// this version of fid, retaining the original task criteria and decision.
	for _, file := range mustJournalPaths(t, f.workspace) {
		raw := mustReadCommandFile(t, file)
		for _, line := range splitJournalLines(raw) {
			var event journal.Event
			if err := json.Unmarshal([]byte(line), &event); err != nil {
				t.Fatal(err)
			}
			if event.EventType != "epic.approve" {
				continue
			}
			decision := event.Effects[0].Values
			var b epicplan.Binding
			if err := json.Unmarshal([]byte(decision["binding_json"].(string)), &b); err != nil {
				t.Fatal(err)
			}
			b.Snapshot.Documents = nil
			snapshot, err := json.Marshal(b.Snapshot)
			if err != nil {
				t.Fatal(err)
			}
			b.Digest = fmt.Sprintf("sha256:%x", sha256.Sum256(snapshot))
			encoded, err := json.Marshal(b)
			if err != nil {
				t.Fatal(err)
			}
			decision["binding_id"], decision["binding_json"] = b.Digest, string(encoded)
			edited, err := journal.MarshalCanonicalJSON(event)
			if err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(file, bytes.Replace(raw, []byte(line), edited, 1), 0o600); err != nil {
				t.Fatal(err)
			}
		}
	}
	if got := f.run("rebuild"); got.err != nil {
		t.Fatalf("rebuild historical plan: %+v", got)
	}
	a := readPlanApproval(t, f, epic)
	if a.ID != prior.ID || a.Binding.Snapshot.Documents != nil || a.State != "current" {
		t.Fatalf("historical decision after replay: %+v", a)
	}
	if got := f.run("status"); got.err != nil || !strings.Contains(got.stdout, "plan approval is stale") || !strings.Contains(got.stdout, "brief.md") {
		t.Fatalf("historical plan with linked brief: %+v", got)
	}
	approveTestEpic(t, f, epic)
	if next := selectionNext(t, f, ""); next["kind"] != "new" {
		t.Fatalf("reapproved plan: %v", next)
	}
}

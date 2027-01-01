package export

import (
	"fmt"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/mbell-nzl/fid/internal/gittest"
	"github.com/mbell-nzl/fid/internal/holdwork"
	"github.com/mbell-nzl/fid/internal/issues"
	"github.com/mbell-nzl/fid/internal/journal"
	"github.com/mbell-nzl/fid/internal/reviewwork"
	"github.com/mbell-nzl/fid/internal/reworkrecord"
	"github.com/mbell-nzl/fid/internal/workrecord"
)

func TestWorkDecisionsSurviveExportImport(t *testing.T) {
	t.Parallel()
	var accepted, pending string
	f := newExportSourceFixture(t, func(t *testing.T, root string) string {
		t.Helper()
		lane := "standard"
		for i := range 2 {
			task, err := issues.Create(issues.CreateOptions{WorkspaceRoot: root, MigrationsFS: testMigrationsFS(t), Kind: "task", Title: "Agent discovery", Actor: "agent:orchestrator", Lane: &lane, IdempotencyKey: fmt.Sprintf("create-%d", i)})
			if err != nil {
				t.Fatal(err)
			}
			if i == 1 {
				pending = task.ID
				continue
			}
			accepted = task.ID
			if _, err := holdwork.Accept(holdwork.Options{WorkspaceRoot: root, MigrationsFS: testMigrationsFS(t), TaskID: accepted, Actor: "human:mark", Reason: "Approved discovery"}); err != nil {
				t.Fatal(err)
			}
			if _, err := holdwork.AllowRework(holdwork.Options{WorkspaceRoot: root, MigrationsFS: testMigrationsFS(t), TaskID: accepted, Actor: "human:mark", Reason: "Continue the fix", Rounds: 2}); err != nil {
				t.Fatal(err)
			}
		}
		return accepted
	})
	target := gittest.ResolvedPath(t, gittest.NewWorkspace(t))
	if _, err := Import(ImportOptions{ArchivePath: f.archive, RepositoryRoot: target, MigrationsFS: testMigrationsFS(t), IdempotencyKey: "work-decisions"}); err != nil {
		t.Fatal(err)
	}
	for _, root := range []string{f.workspace, target} {
		for _, rebuild := range []bool{false, true} {
			if rebuild {
				if _, err := journal.RebuildWorkspace(root, testMigrationsFS(t)); err != nil {
					t.Fatal(err)
				}
			}
			conn, err := reviewwork.OpenProjection(root)
			if err != nil {
				t.Fatal(err)
			}
			unaccepted, err := workrecord.Unaccepted(conn)
			if err != nil {
				t.Fatal(err)
			}
			cap, latest, err := reworkrecord.Allowances(conn, accepted, 3)
			if err := conn.Close(); err != nil {
				t.Fatal(err)
			}
			if err != nil || !reflect.DeepEqual(unaccepted, map[string]string{pending: "agent:orchestrator"}) || cap != 5 || latest.Reason != "Continue the fix" {
				t.Fatalf("%s restored %v/%d/%v/%v", filepath.Base(root), unaccepted, cap, latest, err)
			}
		}
	}
	assertImportedJournalEquals(t, f.workspace, target)
}

func TestSingleAcceptanceCurrencySurvivesExportImport(t *testing.T) {
	t.Parallel()
	var renewed, lapsed, original, second, lapsedDecision string
	f := newExportSourceFixture(t, func(t *testing.T, root string) string {
		t.Helper()
		lane := "standard"
		for _, name := range []string{"Renewed", "Lapsed"} {
			task, err := issues.Create(issues.CreateOptions{WorkspaceRoot: root, MigrationsFS: testMigrationsFS(t), Kind: "task", Title: name, Actor: "agent:orchestrator", Lane: &lane, IdempotencyKey: "create-" + name})
			if err != nil {
				t.Fatal(err)
			}
			options := holdwork.Options{WorkspaceRoot: root, MigrationsFS: testMigrationsFS(t), TaskID: task.ID, Actor: "human:mark"}
			first, err := holdwork.Accept(options)
			if err != nil {
				t.Fatal(err)
			}
			_, err = issues.AddAcceptanceCriterion(issues.AddAcceptanceCriterionOptions{WorkspaceRoot: root, MigrationsFS: testMigrationsFS(t), IssueID: task.ID, Text: "A requirement added after acceptance", Ordinal: 1, Actor: "agent:orchestrator", IdempotencyKey: "criterion-" + name})
			if err != nil {
				t.Fatal(err)
			}
			if name == "Lapsed" {
				lapsed, lapsedDecision = task.ID, first.Fields["decision_id"].(string)
				continue
			}
			renewal, err := holdwork.Accept(options)
			if err != nil {
				t.Fatal(err)
			}
			renewed, original, second = task.ID, first.Fields["decision_id"].(string), renewal.Fields["decision_id"].(string)
		}
		return renewed
	})
	if original == second {
		t.Fatal("re-acceptance did not record a new decision")
	}
	target := gittest.ResolvedPath(t, gittest.NewWorkspace(t))
	if _, err := Import(ImportOptions{ArchivePath: f.archive, RepositoryRoot: target, MigrationsFS: testMigrationsFS(t), IdempotencyKey: "acceptance-currency"}); err != nil {
		t.Fatal(err)
	}
	conn, err := reviewwork.OpenProjection(target)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = conn.Close() }()
	pending, err := workrecord.NeedsAcceptance(conn)
	if err != nil || len(pending) != 1 || pending[lapsed].Actor != "agent:orchestrator" || !strings.Contains(strings.Join(pending[lapsed].Changes, " "), "A requirement added after acceptance") {
		t.Fatalf("imported acceptance needs = %v/%v", pending, err)
	}
	for task, decision := range map[string]string{renewed: second, lapsed: lapsedDecision} {
		a, err := workrecord.SingleAcceptance(conn, task)
		if err != nil || a.DecisionID != decision || (len(a.Changes) != 0) != (task == lapsed) {
			t.Fatalf("imported %s acceptance = %+v/%v", task, a, err)
		}
	}
	var count int
	if err := conn.QueryRow(`SELECT count(*) FROM person_decisions WHERE kind='accept' AND subject_id=? AND id IN (?,?)`, renewed, original, second).Scan(&count); err != nil || count != 2 {
		t.Fatalf("imported renewal history = %d/%v", count, err)
	}
	assertImportedJournalEquals(t, f.workspace, target)
}

func TestHistoricalSingleAcceptanceLapsesOnImport(t *testing.T) {
	t.Parallel()
	var taskID, decisionID string
	f := newExportSourceFixture(t, func(t *testing.T, root string) string {
		t.Helper()
		lane := "standard"
		task, err := issues.Create(issues.CreateOptions{WorkspaceRoot: root, MigrationsFS: testMigrationsFS(t), Kind: "task", Title: "Historical discovery", Actor: "agent:orchestrator", Lane: &lane, IdempotencyKey: "create"})
		if err != nil {
			t.Fatal(err)
		}
		first, err := holdwork.Accept(holdwork.Options{WorkspaceRoot: root, MigrationsFS: testMigrationsFS(t), TaskID: task.ID, Actor: "human:mark"})
		if err != nil {
			t.Fatal(err)
		}
		taskID, decisionID = task.ID, first.Fields["decision_id"].(string)
		_, err = issues.AddAcceptanceCriterion(issues.AddAcceptanceCriterionOptions{WorkspaceRoot: root, MigrationsFS: testMigrationsFS(t), IssueID: task.ID, Text: "Historical new criterion", Ordinal: 1, Actor: "agent:orchestrator", IdempotencyKey: "criterion"})
		if err != nil {
			t.Fatal(err)
		}
		return taskID
	})
	// Every Event in this archive uses the pre-change encoding. Declare the
	// earlier profile to exercise its validation followed by today's rebuild.
	entries := archiveContents(t, f.archive)
	manifest := decodeManifestMap(t, entries["manifest.json"])
	manifest["projection_schema"] = 59
	entries["manifest.json"] = encodeManifestMap(t, manifest)
	archive := filepath.Join(t.TempDir(), "historical-acceptance.zip")
	writeTestArchive(t, archive, entries)
	target := gittest.ResolvedPath(t, gittest.NewWorkspace(t))
	if _, err := Import(ImportOptions{ArchivePath: archive, RepositoryRoot: target, MigrationsFS: testMigrationsFS(t), IdempotencyKey: "historical-acceptance"}); err != nil {
		t.Fatal(err)
	}
	conn, err := reviewwork.OpenProjection(target)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = conn.Close() }()
	a, err := workrecord.SingleAcceptance(conn, taskID)
	if err != nil || a.DecisionID != decisionID || len(a.Changes) != 1 || !strings.Contains(a.Changes[0], "Historical new criterion") {
		t.Fatalf("historical acceptance = %+v/%v", a, err)
	}
	pending, err := workrecord.Unaccepted(conn)
	if err != nil || pending[taskID] != "agent:orchestrator" {
		t.Fatalf("historical task is not awaiting acceptance: %v/%v", pending, err)
	}
	assertImportedJournalEquals(t, f.workspace, target)
}

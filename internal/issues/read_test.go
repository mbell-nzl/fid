package issues

import (
	"errors"
	"fmt"
	"io/fs"
	"path/filepath"
	"reflect"
	"testing"

	"github.com/mbell-nzl/fid/internal/config"
	"github.com/mbell-nzl/fid/internal/journal"
)

//nolint:paralleltest // Replaces the package's freshness function for this test.
func TestListIssueSummariesChecksFreshnessOnce(t *testing.T) {
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	workspace := newIssueWorkspace(t)
	conn := openIssueDB(t, filepath.Join(config.LedgerDir(workspace), config.DatabaseFileName))
	defer closeIssueTestDB(t, conn)

	original := ensureIssueProjectionFresh
	t.Cleanup(func() { ensureIssueProjectionFresh = original })
	checks := 0
	ensureIssueProjectionFresh = func(root string, migrations fs.FS) (journal.EnsureProjectionResult, error) {
		checks++
		return original(root, migrations)
	}

	for _, count := range []int{0, 1, 50} {
		t.Run(fmt.Sprintf("%d issues", count), func(t *testing.T) {
			if _, err := conn.Exec(`DELETE FROM issues`); err != nil {
				t.Fatal(err)
			}
			for i := 0; i < count; i++ {
				if _, err := conn.Exec(`INSERT INTO issues (id, kind, title, workflow_id, status)
					VALUES (?, 'task', 'Freshness check', 'task-default', 'todo')`, fmt.Sprintf("FID-list-%06d", i)); err != nil {
					t.Fatal(err)
				}
			}
			checks = 0
			items, err := ListIssueSummaries(ListOptions{WorkspaceRoot: workspace, MigrationsFS: testIssueMigrationsFS(t)})
			if err != nil {
				t.Fatalf("ListIssueSummaries() error = %v", err)
			}
			if len(items) != count {
				t.Fatalf("ListIssueSummaries() count = %d, want %d", len(items), count)
			}
			if checks != 1 {
				t.Fatalf("ListIssueSummaries() freshness checks = %d, want 1", checks)
			}
		})
	}
}

func TestListIssueSummariesPreservesSummaryFields(t *testing.T) {
	t.Parallel()
	workspace := newIssueWorkspace(t)
	seedIssueListFixture(t, workspace)
	conn := openIssueDB(t, filepath.Join(config.LedgerDir(workspace), config.DatabaseFileName))
	defer closeIssueTestDB(t, conn)
	if _, err := conn.Exec(`UPDATE issues SET lane = 'standard', spec_md_path = 'docs/spec.md', revision = 4
		WHERE id = 'FID-task01'`); err != nil {
		t.Fatal(err)
	}
	items, err := ListIssueSummaries(ListOptions{
		WorkspaceRoot: workspace, MigrationsFS: testIssueMigrationsFS(t),
		Kind: "task", Status: "todo", Labels: []string{"core"}, Order: "priority",
	})
	if err != nil {
		t.Fatalf("ListIssueSummaries() error = %v", err)
	}
	want := []IssueSummary{{
		Lane: stringPointer("standard"), ID: "FID-task01", Kind: "task", Title: "Inbox task",
		Status: "todo", StatusCategory: "unstarted", WorkflowID: "task-default",
		ParentID: stringPointer("FID-epic01"), Priority: intPointer(1), Sequence: intPointer(2),
		SpecMDPath: stringPointer("docs/spec.md"), Revision: 4, Labels: []string{"backend", "core"},
		CreatedAt: "2026-06-09T09:01:00Z", UpdatedAt: "2026-06-09T09:03:00Z",
	}}
	if !reflect.DeepEqual(items, want) {
		t.Fatalf("ListIssueSummaries() = %#v, want %#v", items, want)
	}
}

func TestListIssueSummariesRejectsOverCollectionLimit(t *testing.T) {
	t.Parallel()
	workspace := newIssueWorkspace(t)
	conn := openIssueDB(t, filepath.Join(config.LedgerDir(workspace), config.DatabaseFileName))
	defer closeIssueTestDB(t, conn)
	if _, err := conn.Exec(`WITH RECURSIVE numbers(n) AS (
		VALUES(1) UNION ALL SELECT n + 1 FROM numbers WHERE n < ?
	) INSERT INTO issues (id, kind, title, workflow_id, status)
		SELECT printf('FID-list-%06d', n), 'task', 'Collection limit', 'task-default', 'todo' FROM numbers`, ReadCollectionLimit+1); err != nil {
		t.Fatal(err)
	}
	_, err := ListIssueSummaries(ListOptions{WorkspaceRoot: workspace, MigrationsFS: testIssueMigrationsFS(t)})
	var limitErr *ResultLimitExceededError
	if !errors.As(err, &limitErr) {
		t.Fatalf("ListIssueSummaries() error = %v, want ResultLimitExceededError", err)
	}
	if limitErr.Collection != "issues" || limitErr.Limit != ReadCollectionLimit || limitErr.Observed != ReadCollectionLimit+1 {
		t.Fatalf("ListIssueSummaries() limit error = %#v", limitErr)
	}
}

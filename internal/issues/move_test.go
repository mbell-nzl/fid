package issues

import (
	"testing"
	"time"

	"github.com/mbell-nzl/fid/internal/journal"
)

func TestMoveTaskCreatedAtMidnight(t *testing.T) {
	t.Parallel()
	root := newIssueWorkspace(t)
	midnight := func() time.Time { return time.Now().UTC().Truncate(24 * time.Hour) }
	create := func(kind, parent, scheduling, key string) string {
		t.Helper()
		o := CreateOptions{WorkspaceRoot: root, MigrationsFS: testIssueMigrationsFS(t), Kind: kind, Title: key, Actor: "human:mark", IdempotencyKey: key, Scheduling: scheduling, Clock: midnight}
		if parent != "" {
			o.ParentID = &parent
		}
		r, err := Create(o)
		if err != nil {
			t.Fatal(err)
		}
		return r.ID
	}
	from := create("epic", "", "prioritised", "source")
	to := create("epic", "", "sequential", "target")
	task := create("task", from, "", "task")
	if _, err := Move(MoveOptions{WorkspaceRoot: root, MigrationsFS: testIssueMigrationsFS(t), TaskID: task, EpicID: to, Actor: "human:mark", Reason: "Regroup"}); err != nil {
		t.Fatal(err)
	}
	if _, err := journal.RebuildWorkspace(root, testIssueMigrationsFS(t)); err != nil {
		t.Fatal(err)
	}
	got, err := Get(GetOptions{WorkspaceRoot: root, MigrationsFS: testIssueMigrationsFS(t), ID: task})
	if err != nil || got.ParentID == nil || *got.ParentID != to || got.Sequence == nil || *got.Sequence != 1 {
		t.Fatalf("moved task=%+v,%v", got, err)
	}
}

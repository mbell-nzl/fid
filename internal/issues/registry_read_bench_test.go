package issues

import (
	"fmt"
	"io/fs"
	"path/filepath"
	"testing"
	"time"

	"github.com/mbell-nzl/fid/internal/bootstrap"
	"github.com/mbell-nzl/fid/internal/config"
	fiddb "github.com/mbell-nzl/fid/internal/db"
	"github.com/mbell-nzl/fid/internal/gittest"
	fidmigrations "github.com/mbell-nzl/fid/migrations"
)

func BenchmarkList10kIssuesWithRegistry(b *testing.B) {
	workspace := gittest.NewWorkspace(b)
	if _, err := bootstrap.InitializeWorkspace(bootstrap.InitOptions{
		WorkspaceRoot: workspace,
		MigrationsFS:  benchmarkIssueMigrationsFS(b),
	}); err != nil {
		b.Fatalf("InitializeWorkspace() error = %v", err)
	}

	conn, err := fiddb.Open(filepath.Join(config.LedgerDir(workspace), "fid.sqlite"))
	if err != nil {
		b.Fatalf("open projection: %v", err)
	}
	for index := 0; index < 10000; index++ {
		if _, err := conn.Exec(`
			INSERT INTO issues (id, kind, title, workflow_id, status, created_at, updated_at)
			VALUES (?, 'task', ?, 'task-default', 'todo', '2026-07-19T00:00:00Z', '2026-07-19T00:00:00Z')
		`, fmt.Sprintf("FID-registry-read-%05d", index), fmt.Sprintf("Registry read %05d", index)); err != nil {
			_ = conn.Close()
			b.Fatalf("seed issue %d: %v", index, err)
		}
	}
	if err := conn.Close(); err != nil {
		b.Fatalf("close seeded projection: %v", err)
	}

	options := ListOptions{WorkspaceRoot: workspace, MigrationsFS: benchmarkIssueMigrationsFS(b)}
	b.ReportAllocs()
	b.ResetTimer()
	var total time.Duration
	for iteration := 0; iteration < b.N; iteration++ {
		startedAt := time.Now()
		readConn, registry, err := openIssueList(options)
		if err != nil {
			b.Fatalf("openIssueList() error = %v", err)
		}
		items, err := readIssueList(readConn, registry, options)
		closeIssueDB(readConn)
		total += time.Since(startedAt)
		if err != nil {
			b.Fatalf("readIssueList() error = %v", err)
		}
		if len(items) != 10000 {
			b.Fatalf("readIssueList() count = %d, want 10000", len(items))
		}
	}
	b.StopTimer()
	if b.N > 0 {
		average := total / time.Duration(b.N)
		b.ReportMetric(float64(average.Microseconds())/1000, "ms/registry-read")
		if average >= 500*time.Millisecond {
			b.Fatalf("10k registry-backed read = %s, want <500ms", average)
		}
	}
}

func benchmarkIssueMigrationsFS(tb testing.TB) fs.FS {
	tb.Helper()
	return fidmigrations.FS
}
